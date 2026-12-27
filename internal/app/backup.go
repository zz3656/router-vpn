package app

// backup.go：数据备份的 HTTP 导出/导入。导出把受管数据文件（含 state.key）
// 打包成带 SHA-256 清单的 .zip；导入校验清单、归档结构与 state 可用性后，
// 用同一套 RestoreManaged 逻辑原子替换数据目录，并冻结所有持久化写点——
// 旧进程内存里的状态/账本/历史/事件不能把刚恢复的文件覆盖回去，面板必须重启。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/store"
	"router-vpn/internal/usage"
)

// errPersistenceFrozen 是导入备份后、重启前面板拒绝一切状态/事件写盘时返回的
// 错误（saveLocked 等写点共用）。
var errPersistenceFrozen = errors.New("面板正在重启，暂停写入数据")

func (a *App) freezePersistence() {
	a.frozen.Store(true)
	if a.system != nil {
		a.system.Freeze()
	}
	if a.usage != nil {
		a.usage.Freeze()
	}
}

func (a *App) unfreezePersistence() {
	if a.usage != nil {
		a.usage.Unfreeze()
	}
	if a.system != nil {
		a.system.Unfreeze()
	}
	a.frozen.Store(false)
	a.mu.Lock()
	if a.eventsDirty {
		a.markEventsDirtyLocked()
	}
	a.mu.Unlock()
}

func (a *App) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	a.backupMu.Lock()
	defer a.backupMu.Unlock()
	if a.frozen.Load() {
		api.WriteAPIError(w, http.StatusConflict, "backup.restart_required", "已导入备份，请先重启面板")
		return
	}
	dir := filepath.Dir(statePath)
	names := snapshotNames(dir)
	snap, err := store.Snapshot(dir, names, 0)
	if err != nil {
		log.Printf("backup export snapshot failed: %v", err)
		api.WriteAPIError(w, http.StatusInternalServerError, "backup.export_failed", "导出备份失败")
		return
	}
	defer os.RemoveAll(snap)
	var buf bytes.Buffer
	manifest, err := store.WriteArchive(&buf, snap)
	if err != nil {
		log.Printf("backup export archive failed: %v", err)
		api.WriteAPIError(w, http.StatusInternalServerError, "backup.export_failed", "导出备份失败")
		return
	}
	filename := "router-vpn-backup-" + time.Now().UTC().Format("20060102-150405") + ".zip"
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", fmt.Sprintf("%d", buf.Len()))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(buf.Bytes()); err != nil {
		log.Printf("backup export write warning: %v", err)
	}
	a.appendEventC("info", "audit", "导出数据备份", fmt.Sprintf("remote=%s files=%d bytes=%d", api.ClientIP(r), len(manifest.Files), buf.Len()))
}

func (a *App) handleBackupImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	if a.frozen.Load() {
		api.WriteAPIError(w, http.StatusConflict, "backup.restart_required", "已导入备份，请先重启面板再执行其它导入")
		return
	}
	if !a.backupMu.TryLock() {
		api.WriteAPIError(w, http.StatusConflict, "backup.in_progress", "已有备份导入正在进行，请稍候")
		return
	}
	defer a.backupMu.Unlock()
	if a.frozen.Load() {
		api.WriteAPIError(w, http.StatusConflict, "backup.restart_required", "已导入备份，请先重启面板再执行其它导入")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, store.ArchiveMaxBytes+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			api.WriteAPIError(w, http.StatusRequestEntityTooLarge, "backup.too_large", "备份文件过大")
			return
		}
		api.WriteAPIError(w, http.StatusBadRequest, "backup.bad_upload", "上传内容格式不正确")
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, header, err := r.FormFile("file")
	if err != nil {
		api.WriteAPIError(w, http.StatusBadRequest, "backup.missing_file", "请选择要导入的备份文件")
		return
	}
	defer file.Close()
	if header.Size <= 0 {
		api.WriteAPIError(w, http.StatusBadRequest, "backup.invalid_archive", "备份文件为空或已损坏")
		return
	}
	if header.Size > store.ArchiveMaxBytes {
		api.WriteAPIError(w, http.StatusRequestEntityTooLarge, "backup.too_large", "备份文件过大")
		return
	}
	// 导入会替换管理员账号与密码，必须先校验当前管理员密码。
	password := r.FormValue("password")
	a.mu.Lock()
	ok := adminPasswordMatches(a.State, password)
	if !ok {
		a.appendEventLockedC("warn", "auth", "导入备份失败：当前密码错误", "user="+a.State.AdminUser+" remote="+api.ClientIP(r))
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "auth.wrong_password", "当前密码错误")
		return
	}
	a.mu.Unlock()

	dir := filepath.Dir(statePath)
	knownList := snapshotNames(dir)
	known := make(map[string]bool, len(knownList))
	for _, name := range knownList {
		known[name] = true
	}
	snap, manifest, err := store.ImportArchive(dir, file, header.Size, snapshotKeep)
	if err != nil {
		log.Printf("backup import rejected: %v", err)
		api.WriteAPIError(w, http.StatusBadRequest, "backup.invalid_archive", "备份文件无效或已损坏")
		return
	}
	keepSnap := false
	defer func() {
		if !keepSnap {
			_ = os.RemoveAll(snap)
		}
	}()
	for _, f := range manifest.Files {
		if !known[f.Name] {
			api.WriteAPIError(w, http.StatusBadRequest, "backup.invalid_archive", "备份包含无法识别的文件："+f.Name)
			return
		}
	}
	if !manifestHasFile(manifest, filepath.Base(statePath)) {
		api.WriteAPIError(w, http.StatusBadRequest, "backup.invalid_archive", "备份中缺少 "+filepath.Base(statePath))
		return
	}
	if _, err := decodeSnapshotState(snap, manifest); err != nil {
		log.Printf("backup import state rejected: %v", err)
		api.WriteAPIError(w, http.StatusBadRequest, "backup.invalid_archive", "备份中的状态文件无法使用："+err.Error())
		return
	}

	// 从这里开始不再让旧进程写任何受管数据文件。
	a.freezePersistence()
	opts := store.RestoreOptions{
		Managed:  knownList,
		Preserve: []string{filepath.Base(stateKeyFile())},
	}
	res, err := store.RestoreManaged(dir, snap, opts)
	if err != nil {
		log.Printf("backup import restore failed: %v", err)
		msg := "写入备份失败，请重启面板并检查数据目录"
		if res.PreSnapshot != "" {
			if _, rerr := store.RestoreManaged(dir, res.PreSnapshot, opts); rerr == nil {
				a.unfreezePersistence()
				msg = "写入备份失败，已回滚到导入前的数据，请稍后重试"
			} else {
				log.Printf("backup import rollback failed: %v", rerr)
				msg = "写入备份失败且回滚失败，请重启面板并检查数据目录"
			}
		}
		api.WriteAPIError(w, http.StatusInternalServerError, "backup.apply_failed", msg)
		return
	}
	keepSnap = true
	// 备份可能替换了管理员凭据：作废内存中待使用的单次登录令牌。
	a.mu.Lock()
	a.clearLoginTokenLocked()
	a.mu.Unlock()
	// 账本要么随备份恢复、要么被移除后重新开始，旧的不可信标记都该清掉。
	usage.RemoveMarker(usagePath)
	a.recordBackupImportAudit(api.ClientIP(r), len(manifest.Files), res)

	restarting := panelCanRestart()
	message := "备份已导入，面板正在重启，请使用备份中的管理员账号重新登录"
	if !restarting {
		message = "备份已导入，请手动重启面板后使用备份中的管理员账号登录"
	}
	api.WriteData(w, http.StatusOK, map[string]interface{}{
		"ok":         true,
		"restarting": restarting,
		"files":      len(manifest.Files),
		"written":    len(res.Written),
		"removed":    len(res.Removed),
		"message":    message,
	})
	if restarting {
		schedulePanelRestart()
	}
}

// recordBackupImportAudit appends the import event directly to the restored
// events.json (the in-memory ring belongs to the pre-import state and the
// persistence freeze keeps it from flushing over the restored file).
func (a *App) recordBackupImportAudit(remote string, files int, res store.RestoreResult) {
	var events []domain.Event
	raw, err := os.ReadFile(eventsPath)
	if err == nil && len(bytes.TrimSpace(raw)) > 0 {
		if json.Unmarshal(raw, &events) != nil {
			if moved, qerr := store.Quarantine(eventsPath); qerr != nil {
				log.Printf("backup import events quarantine warning: %v", qerr)
			} else {
				log.Printf("restored events file unreadable; kept a copy at %s", moved)
			}
			events = nil
		}
	}
	events = append(events, domain.Event{
		Time:     time.Now().Format(time.RFC3339),
		Level:    "info",
		Category: "audit",
		Message:  "导入数据备份",
		Details:  fmt.Sprintf("remote=%s files=%d written=%d removed=%d", remote, files, len(res.Written), len(res.Removed)),
	})
	if len(events) > maxEventLog {
		events = events[len(events)-maxEventLog:]
	}
	if err := store.WriteJSON(eventsPath, events, store.FilePerm); err != nil {
		log.Printf("backup import events write warning: %v", err)
	}
	a.mu.Lock()
	a.events = events
	a.eventsDirty = false
	if a.eventsTimer != nil {
		a.eventsTimer.Stop()
		a.eventsTimer = nil
	}
	a.mu.Unlock()
}

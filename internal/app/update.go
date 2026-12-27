package app

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"router-vpn/internal/update"
	"strings"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/store"
)

// Update checks query the public GitHub repository. The URLs and paths are
// variables so tests (and preview instances) can override them safely.
var (
	updateRepoAPI = envOrDefault("ROUTER_VPN_GITHUB_API", "https://api.github.com/repos/zz3656/router-vpn")
	updateCache   = envOrDefault("ROUTER_VPN_UPDATE_CACHE", filepath.Join(filepath.Dir(statePath), "update.json"))
	updateBinary  = envOrDefault("ROUTER_VPN_BINARY_PATH", filepath.Join(baseDir, "router-vpn"))
)

type updateCacheFile struct {
	LatestVersion  string `json:"latest_version,omitempty"`
	LatestTag      string `json:"latest_tag,omitempty"`
	ReleaseNotes   string `json:"release_notes,omitempty"`
	ReleaseURL     string `json:"release_url,omitempty"`
	PublishedAt    string `json:"published_at,omitempty"`
	CheckedAt      string `json:"checked_at,omitempty"`
	IgnoredVersion string `json:"ignored_version,omitempty"`
	Error          string `json:"error,omitempty"`
}

func loadUpdateCache() updateCacheFile {
	var c updateCacheFile
	data, err := os.ReadFile(updateCache)
	if err != nil {
		return c
	}
	_ = json.Unmarshal(data, &c)
	return c
}

func saveUpdateCache(c updateCacheFile) {
	if err := store.WriteJSONIndent(updateCache, c, store.FilePerm); err != nil {
		log.Printf("update cache write warning: %v", err)
	}
}

func computeUpdateStatus(st update.Status, now time.Time) update.Status {
	st.CurrentVersion = version
	st.UpdateAvailable = st.LatestVersion != "" && update.IsNewerVersion(st.LatestVersion, version)
	st.UpdateIgnored = st.UpdateAvailable && update.IsIgnored(st.LatestVersion, st.IgnoredVersion)
	st.NextCheckAt = update.NextMidnight(now).Format(time.RFC3339)
	return st
}

func updateCacheFromStatus(st update.Status) updateCacheFile {
	return updateCacheFile{
		LatestVersion:  st.LatestVersion,
		LatestTag:      st.LatestTag,
		ReleaseNotes:   st.ReleaseNotes,
		ReleaseURL:     st.ReleaseURL,
		PublishedAt:    st.PublishedAt,
		CheckedAt:      st.CheckedAt,
		IgnoredVersion: st.IgnoredVersion,
		Error:          st.Error,
	}
}

func (a *App) updateStatus() update.Status {
	a.updateMu.Lock()
	st := a.update
	a.updateMu.Unlock()
	return computeUpdateStatus(st, time.Now())
}

func (a *App) startUpdateScheduler() {
	a.updateMu.Lock()
	st := a.update
	a.updateMu.Unlock()
	// Catch up if the panel was offline at 00:00 or has never checked.
	if st.CheckedAt == "" || !sameLocalDay(st.CheckedAt, time.Now()) {
		go func() {
			time.Sleep(5 * time.Second)
			a.checkForUpdates()
		}()
	}
	go func() {
		for {
			wait := time.Until(update.NextMidnight(time.Now()))
			if wait < time.Second {
				wait = time.Second
			}
			timer := time.NewTimer(wait)
			<-timer.C
			a.checkForUpdates()
		}
	}()
}

func sameLocalDay(rfc3339 string, now time.Time) bool {
	t, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		return false
	}
	y1, m1, d1 := t.Local().Date()
	y2, m2, d2 := now.Local().Date()
	return y1 == y2 && m1 == m2 && d1 == d2
}

func (a *App) checkForUpdates() update.Status {
	if a.frozen.Load() {
		return a.updateStatus()
	}
	a.updateMu.Lock()
	if a.update.Checking || a.update.Applying {
		st := a.update
		a.updateMu.Unlock()
		return computeUpdateStatus(st, time.Now())
	}
	a.update.Checking = true
	a.updateMu.Unlock()

	rel, err := fetchLatestRelease()
	now := time.Now().Format(time.RFC3339)

	a.updateMu.Lock()
	st := a.update
	st.Checking = false
	st.CheckedAt = now
	if err != nil {
		st.Error = "检查更新失败：" + err.Error()
		a.update = st
		a.updateMu.Unlock()
		saveUpdateCache(updateCacheFromStatus(st))
		a.appendEvent("warn", "检查更新失败："+err.Error())
		return a.updateStatus()
	}
	st.Error = ""
	st.LatestTag = rel.TagName
	st.LatestVersion = update.NormalizeVersion(rel.TagName)
	st.ReleaseNotes = rel.Body
	st.ReleaseURL = rel.HTMLURL
	st.PublishedAt = rel.PublishedAt
	st.CurrentVersion = version
	st.UpdateAvailable = update.IsNewerVersion(st.LatestVersion, version)
	a.update = st
	a.updateMu.Unlock()

	saveUpdateCache(updateCacheFromStatus(st))
	if st.UpdateAvailable {
		a.appendEvent("info", fmt.Sprintf("检测到新版本 %s（当前 %s）", st.LatestVersion, version))
	}
	return a.updateStatus()
}

func fetchLatestRelease() (*update.Release, error) {
	url := strings.TrimRight(updateRepoAPI, "/") + "/releases/latest"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "RouterVPN/"+version)
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API 返回 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var rel update.Release
	if err := json.Unmarshal(data, &rel); err != nil {
		return nil, err
	}
	if rel.TagName == "" {
		return nil, errors.New("Release 缺少版本号")
	}
	if _, ok := update.ParseVersion(rel.TagName); !ok {
		return nil, fmt.Errorf("无法识别版本号 %q", rel.TagName)
	}
	return &rel, nil
}

func (a *App) handleUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	api.WriteData(w, http.StatusOK, a.updateStatus())
}

func (a *App) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	api.WriteData(w, http.StatusOK, a.checkForUpdates())
}

func (a *App) handleUpdateIgnore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	var req struct {
		Ignored *bool `json:"ignored"`
	}
	if err := api.DecodeJSONBody(w, r, &req); err != nil {
		api.WriteErr(w, err)
		return
	}
	if req.Ignored == nil {
		api.WriteAPIError(w, http.StatusBadRequest, "update.bad_json", "缺少 ignored 参数")
		return
	}

	a.updateMu.Lock()
	st := a.update
	if *req.Ignored {
		if st.LatestVersion == "" || !update.IsNewerVersion(st.LatestVersion, version) {
			a.updateMu.Unlock()
			api.WriteAPIError(w, http.StatusBadRequest, "update.no_release", "当前没有可忽略的新版本")
			return
		}
		st.IgnoredVersion = update.NormalizeVersion(st.LatestVersion)
	} else {
		st.IgnoredVersion = ""
	}
	changed := st.IgnoredVersion != a.update.IgnoredVersion
	a.update = st
	a.updateMu.Unlock()

	if changed {
		saveUpdateCache(updateCacheFromStatus(st))
		if *req.Ignored {
			a.appendEvent("info", "已忽略版本 "+st.LatestVersion+" 的更新提示")
		} else {
			a.appendEvent("info", "已恢复版本更新提示")
		}
	}
	api.WriteData(w, http.StatusOK, a.updateStatus())
}

func (a *App) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	if os.Getenv("ROUTER_VPN_PREVIEW") == "1" || os.Geteuid() != 0 {
		api.WriteAPIError(w, http.StatusBadRequest, "update.env", "仅支持 root 运行的正式部署环境更新")
		return
	}
	a.updateMu.Lock()
	if a.update.Applying {
		a.updateMu.Unlock()
		api.WriteAPIError(w, http.StatusConflict, "update.in_progress", "更新正在进行中")
		return
	}
	st := a.update
	a.updateMu.Unlock()

	if st.LatestVersion == "" || !update.IsNewerVersion(st.LatestVersion, version) {
		st = a.checkForUpdates()
	}
	if st.LatestVersion == "" {
		msg := st.Error
		if msg == "" {
			msg = "尚未检测到最新版本，请先检查更新"
		}
		api.WriteAPIError(w, http.StatusBadRequest, "update.no_release", msg)
		return
	}
	if !update.IsNewerVersion(st.LatestVersion, version) {
		api.WriteData(w, http.StatusOK, map[string]interface{}{
			"ok": true, "restarting": false, "version": version,
			"message": "当前已是最新版本",
		})
		return
	}

	rel, err := fetchLatestRelease()
	if err != nil {
		api.WriteAPIError(w, http.StatusBadGateway, "update.check_failed", "获取最新 Release 失败："+err.Error())
		return
	}
	if update.NormalizeVersion(rel.TagName) != st.LatestVersion {
		// A new release appeared between check and apply; refuse to install an
		// unexpected version and ask the user to refresh the check result.
		a.checkForUpdates()
		api.WriteAPIError(w, http.StatusConflict, "update.version_changed", "最新版本已变化，请刷新后重试")
		return
	}

	a.updateMu.Lock()
	if a.update.Applying {
		a.updateMu.Unlock()
		api.WriteAPIError(w, http.StatusConflict, "update.in_progress", "更新正在进行中")
		return
	}
	a.update.Applying = true
	a.updateMu.Unlock()
	defer func() {
		a.updateMu.Lock()
		a.update.Applying = false
		a.updateMu.Unlock()
	}()

	if err := downloadAndInstallRelease(rel, updateBinary); err != nil {
		a.updateMu.Lock()
		a.update.Error = "更新失败：" + err.Error()
		a.updateMu.Unlock()
		a.appendEvent("error", "更新到 "+update.NormalizeVersion(rel.TagName)+" 失败："+err.Error())
		api.WriteAPIError(w, http.StatusInternalServerError, "update.apply_failed", "更新失败："+err.Error())
		return
	}
	a.appendEvent("info", fmt.Sprintf("已安装新版本 %s，正在重启面板", update.NormalizeVersion(rel.TagName)))
	api.WriteData(w, http.StatusOK, map[string]interface{}{
		"ok": true, "restarting": true, "version": update.NormalizeVersion(rel.TagName),
	})
	schedulePanelRestart()
}

func downloadAndInstallRelease(rel *update.Release, binaryPath string) error {
	assetURL, digest, ok := update.ReleaseAsset(rel, update.AssetName)
	if !ok {
		return fmt.Errorf("Release %s 中找不到资产 %s", rel.TagName, update.AssetName)
	}
	if err := update.URLAllowed(assetURL); err != nil {
		return err
	}
	wantDigest, err := update.ParseDigest(digest)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodGet, assetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("User-Agent", "RouterVPN/"+version)
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载更新包返回 HTTP %d", resp.StatusCode)
	}
	dir := filepath.Dir(binaryPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp := binaryPath + ".update.tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 64<<20))
	if copyErr == nil && n == 64<<20 {
		copyErr = errors.New("更新包超过大小限制")
	}
	if copyErr == nil {
		copyErr = f.Sync()
	}
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	defer os.Remove(tmp)
	data, err := os.ReadFile(tmp)
	if err != nil {
		return err
	}
	if err := update.ValidateBinary(data); err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(h.Sum(nil), wantDigest) != 1 {
		return fmt.Errorf("更新包校验失败（sha256 不匹配）")
	}
	return replaceBinary(tmp, binaryPath)
}

func replaceBinary(tmp, binaryPath string) error {
	if _, err := os.Stat(binaryPath); err != nil {
		return fmt.Errorf("找不到当前面板二进制 %s: %w", binaryPath, err)
	}
	if err := os.Chmod(tmp, 0755); err != nil {
		return err
	}
	backup := binaryPath + ".prev." + time.Now().Format("20060102150405")
	if err := os.Rename(binaryPath, backup); err != nil {
		return err
	}
	if err := os.Rename(tmp, binaryPath); err != nil {
		_ = os.Rename(backup, binaryPath)
		return err
	}
	return nil
}

package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"router-vpn/internal/store"
)

// Update checks query the public GitHub repository. The URLs and paths are
// variables so tests (and preview instances) can override them safely.
var (
	updateRepoAPI = envOrDefault("ROUTER_VPN_GITHUB_API", "https://api.github.com/repos/zz3656/router-vpn")
	updateCache   = envOrDefault("ROUTER_VPN_UPDATE_CACHE", filepath.Join(filepath.Dir(statePath), "update.json"))
	updateBinary  = envOrDefault("ROUTER_VPN_BINARY_PATH", filepath.Join(baseDir, "router-vpn"))
)

const updateAssetName = "router-vpn-linux-amd64"

type UpdateStatus struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	LatestTag       string `json:"latest_tag"`
	ReleaseNotes    string `json:"release_notes"`
	ReleaseURL      string `json:"release_url"`
	PublishedAt     string `json:"published_at"`
	CheckedAt       string `json:"checked_at"`
	NextCheckAt     string `json:"next_check_at"`
	UpdateAvailable bool   `json:"update_available"`
	Error           string `json:"error,omitempty"`
	Checking        bool   `json:"checking,omitempty"`
	Applying        bool   `json:"applying,omitempty"`
}

type updateCacheFile struct {
	LatestVersion string `json:"latest_version,omitempty"`
	LatestTag     string `json:"latest_tag,omitempty"`
	ReleaseNotes  string `json:"release_notes,omitempty"`
	ReleaseURL    string `json:"release_url,omitempty"`
	PublishedAt   string `json:"published_at,omitempty"`
	CheckedAt     string `json:"checked_at,omitempty"`
	Error         string `json:"error,omitempty"`
}

type githubRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		URL                string `json:"url"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
		Size               int64  `json:"size"`
	} `json:"assets"`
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

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(normalizeVersion(v), ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		if p == "" {
			return out, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// isNewerVersion reports whether latest is numerically newer than current.
func isNewerVersion(latest, current string) bool {
	l, lok := parseVersion(latest)
	c, cok := parseVersion(current)
	if !lok || !cok {
		return false
	}
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// nextMidnight returns the next local 00:00:00 strictly after now.
func nextMidnight(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, now.Location())
}

func (a *App) updateStatus() UpdateStatus {
	now := time.Now()
	a.updateMu.Lock()
	st := a.update
	a.updateMu.Unlock()
	st.CurrentVersion = version
	st.UpdateAvailable = st.LatestVersion != "" && isNewerVersion(st.LatestVersion, version)
	st.NextCheckAt = nextMidnight(now).Format(time.RFC3339)
	return st
}

func (a *App) setUpdateStatus(st UpdateStatus) {
	a.updateMu.Lock()
	a.update = st
	a.updateMu.Unlock()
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
			wait := time.Until(nextMidnight(time.Now()))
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

func (a *App) checkForUpdates() UpdateStatus {
	a.updateMu.Lock()
	if a.update.Checking || a.update.Applying {
		st := a.update
		a.updateMu.Unlock()
		st.CurrentVersion = version
		st.UpdateAvailable = st.LatestVersion != "" && isNewerVersion(st.LatestVersion, version)
		st.NextCheckAt = nextMidnight(time.Now()).Format(time.RFC3339)
		return st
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
		a.updateMu.Unlock()
		saveUpdateCache(updateCacheFile{
			LatestVersion: st.LatestVersion, LatestTag: st.LatestTag, ReleaseNotes: st.ReleaseNotes,
			ReleaseURL: st.ReleaseURL, PublishedAt: st.PublishedAt, CheckedAt: st.CheckedAt, Error: st.Error,
		})
		a.appendEvent("warn", "检查更新失败："+err.Error())
		return a.updateStatus()
	}
	st.Error = ""
	st.LatestTag = rel.TagName
	st.LatestVersion = normalizeVersion(rel.TagName)
	st.ReleaseNotes = rel.Body
	st.ReleaseURL = rel.HTMLURL
	st.PublishedAt = rel.PublishedAt
	st.CurrentVersion = version
	st.UpdateAvailable = isNewerVersion(st.LatestVersion, version)
	a.update = st
	a.updateMu.Unlock()

	saveUpdateCache(updateCacheFile{
		LatestVersion: st.LatestVersion, LatestTag: st.LatestTag, ReleaseNotes: st.ReleaseNotes,
		ReleaseURL: st.ReleaseURL, PublishedAt: st.PublishedAt, CheckedAt: st.CheckedAt,
	})
	if st.UpdateAvailable {
		a.appendEvent("info", fmt.Sprintf("检测到新版本 %s（当前 %s）", st.LatestVersion, version))
	}
	return a.updateStatus()
}

func fetchLatestRelease() (*githubRelease, error) {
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
	var rel githubRelease
	if err := json.Unmarshal(data, &rel); err != nil {
		return nil, err
	}
	if rel.TagName == "" {
		return nil, errors.New("Release 缺少版本号")
	}
	if _, ok := parseVersion(rel.TagName); !ok {
		return nil, fmt.Errorf("无法识别版本号 %q", rel.TagName)
	}
	return &rel, nil
}

func (a *App) handleUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	writeData(w, http.StatusOK, a.updateStatus())
}

func (a *App) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	writeData(w, http.StatusOK, a.checkForUpdates())
}

func (a *App) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	if os.Getenv("ROUTER_VPN_PREVIEW") == "1" || os.Geteuid() != 0 {
		writeAPIError(w, http.StatusBadRequest, "update.env", "仅支持 root 运行的正式部署环境更新")
		return
	}
	a.updateMu.Lock()
	if a.update.Applying {
		a.updateMu.Unlock()
		writeAPIError(w, http.StatusConflict, "update.in_progress", "更新正在进行中")
		return
	}
	st := a.update
	a.updateMu.Unlock()

	if st.LatestVersion == "" || !isNewerVersion(st.LatestVersion, version) {
		st = a.checkForUpdates()
	}
	if st.LatestVersion == "" {
		msg := st.Error
		if msg == "" {
			msg = "尚未检测到最新版本，请先检查更新"
		}
		writeAPIError(w, http.StatusBadRequest, "update.no_release", msg)
		return
	}
	if !isNewerVersion(st.LatestVersion, version) {
		writeData(w, http.StatusOK, map[string]interface{}{
			"ok": true, "restarting": false, "version": version,
			"message": "当前已是最新版本",
		})
		return
	}

	rel, err := fetchLatestRelease()
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, "update.check_failed", "获取最新 Release 失败："+err.Error())
		return
	}
	if normalizeVersion(rel.TagName) != st.LatestVersion {
		// A new release appeared between check and apply; refuse to install an
		// unexpected version and ask the user to refresh the check result.
		a.checkForUpdates()
		writeAPIError(w, http.StatusConflict, "update.version_changed", "最新版本已变化，请刷新后重试")
		return
	}

	a.updateMu.Lock()
	if a.update.Applying {
		a.updateMu.Unlock()
		writeAPIError(w, http.StatusConflict, "update.in_progress", "更新正在进行中")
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
		a.appendEvent("error", "更新到 "+normalizeVersion(rel.TagName)+" 失败："+err.Error())
		writeAPIError(w, http.StatusInternalServerError, "update.apply_failed", "更新失败："+err.Error())
		return
	}
	a.appendEvent("info", fmt.Sprintf("已安装新版本 %s，正在重启面板", normalizeVersion(rel.TagName)))
	writeData(w, http.StatusOK, map[string]interface{}{
		"ok": true, "restarting": true, "version": normalizeVersion(rel.TagName),
	})
	schedulePanelRestart()
}

func releaseAsset(rel *githubRelease, name string) (url, digest string, ok bool) {
	for _, asset := range rel.Assets {
		if asset.Name != name {
			continue
		}
		url = asset.BrowserDownloadURL
		if url == "" {
			url = asset.URL
		}
		return url, asset.Digest, url != ""
	}
	return "", "", false
}

// parseUpdateDigest 解析 GitHub Release 资产的 digest 字段（形如
// "sha256:<64 位十六进制>"）。缺失、算法未知或格式不对一律拒绝：自更新必须校验
// 摘要，不能因为上游没提供就跳过校验（Phase 4a）。
func parseUpdateDigest(digest string) ([]byte, error) {
	algo, hexPart, ok := strings.Cut(strings.TrimSpace(digest), ":")
	if !ok || !strings.EqualFold(algo, "sha256") {
		return nil, fmt.Errorf("Release 未提供可用的 sha256 摘要，拒绝安装更新包")
	}
	want, err := hex.DecodeString(strings.ToLower(strings.TrimSpace(hexPart)))
	if err != nil || len(want) != sha256.Size {
		return nil, fmt.Errorf("Release 提供的 sha256 摘要格式不正确，拒绝安装更新包")
	}
	return want, nil
}

// updateURLAllowed 拒绝从明文 http 下载更新包（防止 TLS 降级/中间人替换）。
// 回环地址例外：单测和本机镜像都跑在 127.0.0.1，不涉及网络攻击面。
func updateURLAllowed(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("更新包下载地址无效")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		switch u.Hostname() {
		case "127.0.0.1", "::1", "localhost":
			return nil
		}
	}
	return fmt.Errorf("更新包下载地址必须使用 https（当前：%s）", u.Scheme)
}

func downloadAndInstallRelease(rel *githubRelease, binaryPath string) error {
	assetURL, digest, ok := releaseAsset(rel, updateAssetName)
	if !ok {
		return fmt.Errorf("Release %s 中找不到资产 %s", rel.TagName, updateAssetName)
	}
	if err := updateURLAllowed(assetURL); err != nil {
		return err
	}
	wantDigest, err := parseUpdateDigest(digest)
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
	if err := validateUpdateBinary(data); err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(h.Sum(nil), wantDigest) != 1 {
		return fmt.Errorf("更新包校验失败（sha256 不匹配）")
	}
	return replaceBinary(tmp, binaryPath)
}

func validateUpdateBinary(data []byte) error {
	if len(data) < 4 || string(data[:4]) != "\x7fELF" {
		return errors.New("下载的文件不是有效的 ELF 二进制")
	}
	return nil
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

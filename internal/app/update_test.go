package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"router-vpn/internal/update"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/domain"
)

func TestUpdateCheckUsesReleaseNotesAndCache(t *testing.T) {
	oldAPI, oldCache := updateRepoAPI, updateCache
	defer func() { updateRepoAPI, updateCache = oldAPI, oldCache }()
	dir := t.TempDir()
	updateCache = filepath.Join(dir, "update.json")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/latest" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "RouterVPN/") {
			t.Errorf("missing user agent")
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"tag_name":     "v9.8.7",
			"body":         "## 新增功能\n- 面板自动更新\n## 修复 Bug\n- 测试问题",
			"html_url":     "https://github.com/zz3656/router-vpn/releases/tag/v9.8.7",
			"published_at": "2026-12-24T00:00:00Z",
			"assets": []map[string]interface{}{
				{"name": update.AssetName, "browser_download_url": "http://example.invalid/bin", "digest": "sha256:abc"},
			},
		})
	}))
	defer srv.Close()
	updateRepoAPI = srv.URL

	a := &App{State: domain.State{AdminUser: "admin", AdminPassword: "pass"}}
	st := a.checkForUpdates()
	if st.LatestVersion != "9.8.7" || st.LatestTag != "v9.8.7" {
		t.Fatalf("unexpected latest: %+v", st)
	}
	if !st.UpdateAvailable {
		t.Fatalf("expected update available, got %+v", st)
	}
	if !strings.Contains(st.ReleaseNotes, "面板自动更新") {
		t.Fatalf("release notes not copied: %q", st.ReleaseNotes)
	}
	if st.CheckedAt == "" || st.NextCheckAt == "" {
		t.Fatalf("missing check timestamps: %+v", st)
	}
	cached := loadUpdateCache()
	if cached.LatestVersion != "9.8.7" || cached.ReleaseNotes == "" {
		t.Fatalf("cache not persisted: %+v", cached)
	}
}

func TestReleaseAssetAndDigest(t *testing.T) {
	payload := []byte("\x7fELFfake-binary-content")
	sum := sha256.Sum256(payload)
	assetURL := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download" {
			_, _ = w.Write(payload)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	assetURL = srv.URL + "/download"

	var rel update.Release
	rel.TagName = "v2.0.0"
	rel.Assets = append(rel.Assets, struct {
		Name               string `json:"name"`
		URL                string `json:"url"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
		Size               int64  `json:"size"`
	}{Name: update.AssetName, BrowserDownloadURL: assetURL, Digest: "sha256:" + hex.EncodeToString(sum[:])})

	dir := t.TempDir()
	bin := filepath.Join(dir, "router-vpn")
	if err := os.WriteFile(bin, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := downloadAndInstallRelease(&rel, bin); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	got, _ := os.ReadFile(bin)
	if string(got) != string(payload) {
		t.Fatalf("binary not replaced: %q", got)
	}
	matches, _ := filepath.Glob(bin + ".prev.*")
	if len(matches) != 1 {
		t.Fatalf("expected one backup, got %v", matches)
	}

	// A corrupt digest must fail before replacing the running binary.
	rel.Assets[0].Digest = "sha256:" + strings.Repeat("0", 64)
	if err := os.WriteFile(bin, []byte("current"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := downloadAndInstallRelease(&rel, bin); err == nil {
		t.Fatal("expected digest mismatch error")
	}
	got, _ = os.ReadFile(bin)
	if string(got) != "current" {
		t.Fatalf("binary modified on failed digest: %q", got)
	}
}

func TestUpdateApplyRejectsPreview(t *testing.T) {
	t.Setenv("ROUTER_VPN_PREVIEW", "1")
	a := &App{State: domain.State{AdminUser: "admin", AdminPassword: "pass"}}
	req := httptest.NewRequest(http.MethodPost, "/api/update/apply", nil)
	rec := httptest.NewRecorder()
	a.handleUpdateApply(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// TestUpdateRequiresDigestAndHTTPS：自更新必须校验摘要，且拒绝明文 http 下载；
// 缺失/未知算法/格式错误/非 https 都要在替换二进制之前失败（Phase 4a）。
func TestUpdateRequiresDigestAndHTTPS(t *testing.T) {
	payload := []byte("\x7fELFfake-binary-content")
	sum := sha256.Sum256(payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	assetURL := srv.URL + "/download"

	mk := func(url, digest string) *update.Release {
		rel := &update.Release{TagName: "v2.0.0"}
		rel.Assets = append(rel.Assets, struct {
			Name               string `json:"name"`
			URL                string `json:"url"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Digest             string `json:"digest"`
			Size               int64  `json:"size"`
		}{Name: update.AssetName, BrowserDownloadURL: url, Digest: digest})
		return rel
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "router-vpn")
	reset := func() {
		if err := os.WriteFile(bin, []byte("current"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	untouched := func(name string) {
		t.Helper()
		got, _ := os.ReadFile(bin)
		if string(got) != "current" {
			t.Fatalf("%s：二进制被改写了：%q", name, got)
		}
	}
	good := "sha256:" + hex.EncodeToString(sum[:])

	for _, tc := range []struct {
		name, url, digest string
	}{
		{"缺失摘要", assetURL, ""},
		{"未知算法", assetURL, "md5:" + hex.EncodeToString(sum[:])},
		{"摘要格式不对", assetURL, "sha256:xyz"},
		{"明文 http 下载", "http://example.com/router-vpn", good},
	} {
		reset()
		if err := downloadAndInstallRelease(mk(tc.url, tc.digest), bin); err == nil {
			t.Errorf("%s：应当拒绝安装", tc.name)
		}
		untouched(tc.name)
	}

	reset()
	if err := downloadAndInstallRelease(mk(assetURL, good), bin); err != nil {
		t.Fatalf("回环 http + 正确摘要应当可以安装：%v", err)
	}
	got, _ := os.ReadFile(bin)
	if string(got) != string(payload) {
		t.Fatal("合法更新没有写入二进制")
	}
}

func TestUpdateIgnoreLifecycle(t *testing.T) {
	oldAPI, oldCache := updateRepoAPI, updateCache
	defer func() { updateRepoAPI, updateCache = oldAPI, oldCache }()
	dir := t.TempDir()
	updateCache = filepath.Join(dir, "update.json")

	latest := "9.9.9"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"tag_name": "v" + latest, "body": "notes",
			"html_url": "https://github.com/zz3656/router-vpn/releases/tag/v" + latest,
		})
	}))
	defer srv.Close()
	updateRepoAPI = srv.URL

	a := &App{State: domain.State{AdminUser: "admin", AdminPassword: "pass"}}
	st := a.checkForUpdates()
	if !st.UpdateAvailable || st.UpdateIgnored || st.IgnoredVersion != "" {
		t.Fatalf("initial status: %+v", st)
	}

	post := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/update/ignore", bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		a.handleUpdateIgnore(rec, req)
		return rec
	}

	rec := post(`{"ignored":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("ignore status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ignored struct {
		Data update.Status `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ignored); err != nil {
		t.Fatal(err)
	}
	if !ignored.Data.UpdateIgnored || ignored.Data.IgnoredVersion != latest || !ignored.Data.UpdateAvailable {
		t.Fatalf("ignored status: %+v", ignored.Data)
	}
	if cached := loadUpdateCache(); cached.IgnoredVersion != latest {
		t.Fatalf("ignored version not cached: %+v", cached)
	}

	// A newer release must be announced again even though an older version is
	// still recorded as ignored.
	latest = "9.10.0"
	st = a.checkForUpdates()
	if !st.UpdateAvailable || st.UpdateIgnored || st.IgnoredVersion != "9.9.9" {
		t.Fatalf("newer release should clear ignored display: %+v", st)
	}

	// A failed check keeps the ignored version and must not leave checking stuck.
	srv.Close()
	st = a.checkForUpdates()
	if st.Checking || !strings.Contains(st.Error, "检查更新失败") {
		t.Fatalf("failed check status: %+v", st)
	}
	if cached := loadUpdateCache(); cached.IgnoredVersion != "9.9.9" || cached.Error == "" {
		t.Fatalf("failed check cache: %+v", cached)
	}

	// Clearing the ignore is allowed and persists.
	rec = post(`{"ignored":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", rec.Code, rec.Body.String())
	}
	if cached := loadUpdateCache(); cached.IgnoredVersion != "" {
		t.Fatalf("ignored version not cleared: %+v", cached)
	}

	if rec := post(`{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing ignored should be 400: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(`not-json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json should be 400: %d %s", rec.Code, rec.Body.String())
	}

	// Ignoring before any newer release is known is rejected.
	b := &App{State: domain.State{AdminUser: "admin", AdminPassword: "pass"}}
	req := httptest.NewRequest(http.MethodPost, "/api/update/ignore", bytes.NewBufferString(`{"ignored":true}`))
	rec = httptest.NewRecorder()
	b.handleUpdateIgnore(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "update.no_release") {
		t.Fatalf("no release should be rejected: %d %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateStatusComputesIgnored(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.Local)
	st := computeUpdateStatus(update.Status{LatestVersion: "9.0.0", IgnoredVersion: "9.0.0"}, now)
	if !st.UpdateAvailable || !st.UpdateIgnored {
		t.Fatalf("expected ignored available update: %+v", st)
	}
	st = computeUpdateStatus(update.Status{LatestVersion: "9.1.0", IgnoredVersion: "9.0.0"}, now)
	if !st.UpdateAvailable || st.UpdateIgnored {
		t.Fatalf("newer version must not stay ignored: %+v", st)
	}
	// Once the panel catches up, no update is available and the ignored flag is off.
	old := version
	version = "9.0.0"
	defer func() { version = old }()
	st = computeUpdateStatus(update.Status{LatestVersion: "9.0.0", IgnoredVersion: "9.0.0"}, now)
	if st.UpdateAvailable || st.UpdateIgnored {
		t.Fatalf("current version must not report an update: %+v", st)
	}
}

func TestSameLocalDay(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.Local)
	same := time.Date(2026, 5, 10, 0, 0, 1, 0, time.Local)
	prev := time.Date(2026, 5, 9, 23, 59, 59, 0, time.Local)
	next := time.Date(2026, 5, 11, 0, 0, 0, 0, time.Local)
	if !sameLocalDay(same.Format(time.RFC3339), now) {
		t.Error("same local day should match")
	}
	if sameLocalDay(prev.Format(time.RFC3339), now) || sameLocalDay(next.Format(time.RFC3339), now) {
		t.Error("different local day must not match")
	}
	// 同一时刻换用其它时区书写，按本地日期比较仍算同一天。
	other := same.In(time.FixedZone("UTC-11", -11*3600)).Format(time.RFC3339)
	if !sameLocalDay(other, now) {
		t.Errorf("timezone-shifted instant %s should match", other)
	}
	for _, bad := range []string{"", "not-a-time", "2026-05-10"} {
		if sameLocalDay(bad, now) {
			t.Errorf("invalid time %q must be false", bad)
		}
	}
}

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/domain"
)

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"1.2.0", "1.1.1", true},
		{"v1.2.0", "1.1.1", true},
		{"1.1.1", "1.1.1", false},
		{"1.1.0", "1.1.1", false},
		{"2.0.0", "1.9.9", true},
		{"1.10.0", "1.9.0", true},
		{"bad", "1.0.0", false},
	}
	for _, tc := range cases {
		if got := isNewerVersion(tc.latest, tc.current); got != tc.want {
			t.Errorf("isNewerVersion(%q,%q)=%v want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestNextMidnight(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 23, 23, 59, 30, 0, loc)
	got := nextMidnight(now)
	want := time.Date(2026, 12, 24, 0, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("nextMidnight=%v want %v", got, want)
	}
	now = time.Date(2026, 12, 24, 0, 0, 0, 0, loc)
	if got := nextMidnight(now); !got.Equal(time.Date(2026, 12, 25, 0, 0, 0, 0, loc)) {
		t.Fatalf("midnight edge nextMidnight=%v", got)
	}
}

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
				{"name": updateAssetName, "browser_download_url": "http://example.invalid/bin", "digest": "sha256:abc"},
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

	var rel githubRelease
	rel.TagName = "v2.0.0"
	rel.Assets = append(rel.Assets, struct {
		Name               string `json:"name"`
		URL                string `json:"url"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
		Size               int64  `json:"size"`
	}{Name: updateAssetName, BrowserDownloadURL: assetURL, Digest: "sha256:" + hex.EncodeToString(sum[:])})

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

	mk := func(url, digest string) *githubRelease {
		rel := &githubRelease{TagName: "v2.0.0"}
		rel.Assets = append(rel.Assets, struct {
			Name               string `json:"name"`
			URL                string `json:"url"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Digest             string `json:"digest"`
			Size               int64  `json:"size"`
		}{Name: updateAssetName, BrowserDownloadURL: url, Digest: digest})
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

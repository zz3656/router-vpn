package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"router-vpn/internal/auth"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"router-vpn/internal/domain"
	"router-vpn/internal/problems"
	"router-vpn/internal/service"
)

func TestGenerateEntryPath(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		p, err := generateEntryPath()
		if err != nil {
			t.Fatal(err)
		}
		if len(p) != entryLength {
			t.Fatalf("entry length = %d, want %d", len(p), entryLength)
		}
		if !validEntryPath(p) {
			t.Fatalf("generated entry %q should be valid", p)
		}
		if seen[p] {
			t.Fatalf("duplicate entry %q", p)
		}
		seen[p] = true
	}
	for _, bad := range []string{"", "abc", "ABCDEF", "has space", "api", "assets", "index.html", strings.Repeat("a", 33)} {
		if validEntryPath(bad) {
			t.Errorf("entry %q should be invalid", bad)
		}
	}
	if !validEntryPath("abc123") || !validEntryPath("a1b2c3d4e5f6") {
		t.Error("expected 6-32 lowercase alnum entries to be valid")
	}
}

func TestEntryGate(t *testing.T) {
	app := &App{State: domain.State{Schema: 10, EntryEnabled: true, EntryPath: "abc123", AdminUser: "admin", AdminPasswordHash: auth.HashPassword("pw")},
		sessions: map[string]*adminSession{}}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK); w.Write([]byte("ok")) })
	h := app.withEntryGate(ok)

	// no entry, no cookie, no session -> 404
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("plain request status = %d, want 404", rec.Code)
	}

	// entry URL -> 302 + cookie
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/abc123", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("entry request status = %d, want 302", rec.Code)
	}
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == entryCookieName {
			cookie = c
		}
	}
	if cookie == nil || cookie.Value != "abc123" || !cookie.HttpOnly {
		t.Fatalf("entry cookie missing or wrong: %+v", cookie)
	}

	// trailing slash works too
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/abc123/", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("entry with slash status = %d, want 302", rec.Code)
	}

	// cookie passes
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: entryCookieName, Value: "abc123"})
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cookie request status = %d, want 200", rec.Code)
	}

	// wrong cookie -> 404
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.AddCookie(&http.Cookie{Name: entryCookieName, Value: "wrong"})
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("wrong cookie status = %d, want 404", rec.Code)
	}

	// valid admin session passes without cookie (e.g. logged-in browser)
	app.sessions["tok"] = &adminSession{Token: "tok", Username: "admin", CSRF: "c", Expires: time.Now().Add(time.Hour)}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "tok"})
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("session request status = %d, want 200", rec.Code)
	}

	// gate disabled -> open
	app.State.EntryEnabled = false
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("disabled gate status = %d, want 200", rec.Code)
	}
}

func TestSetupPasswordAndComplete(t *testing.T) {
	oldState := statePath
	statePath = filepath.Join(t.TempDir(), "state.json")
	defer func() { statePath = oldState }()
	app := &App{State: domain.State{Schema: 10, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("initpass1234"), InitialPassword: true,
		EnabledServices: map[string]bool{"openvpn": true, "l2tp": true, "wireguard": true}},
		sessions: map[string]*adminSession{}}
	app.State.SetupDone = false
	app.skipApplyFiles = true

	post := func(h http.HandlerFunc, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		return rec
	}
	// same as initial password rejected
	rec := post(app.handleSetupPassword, `{"new_password":"initpass1234"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("same password status = %d, want 400", rec.Code)
	}
	// complete refused before password change
	rec = post(app.handleSetupComplete, `{}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "密码") {
		t.Fatalf("complete before password change = %d %s", rec.Code, rec.Body.String())
	}
	// change password ok
	rec = post(app.handleSetupPassword, `{"new_password":"newpass9999"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("password change status = %d %s", rec.Code, rec.Body.String())
	}
	if app.State.AdminPassword != "" || app.State.AdminPasswordHash == "" || app.State.InitialPassword {
		t.Fatalf("password not hashed/cleared: plain=%q hash=%q initial=%v", app.State.AdminPassword, app.State.AdminPasswordHash, app.State.InitialPassword)
	}
	if !adminPasswordMatches(app.State, "newpass9999") || adminPasswordMatches(app.State, "initpass1234") {
		t.Fatal("hashed password does not match the new password only")
	}
	// complete now ok
	rec = post(app.handleSetupComplete, `{}`)
	if rec.Code != http.StatusOK || !app.State.SetupDone {
		t.Fatalf("complete status = %d %s setup_done=%v", rec.Code, rec.Body.String(), app.State.SetupDone)
	}
	// setup status endpoint
	rec = httptest.NewRecorder()
	app.handleSetupStatus(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var resp map[string]interface{}
	decodeData(t, rec, &resp)
	if resp["setup_completed"] != true || resp["initial_password"] != false {
		t.Fatalf("setup status unexpected: %+v", resp)
	}
}

func TestSetupAllowedRequest(t *testing.T) {
	cases := map[string]bool{
		"GET /api/status":            true,
		"POST /api/setup/password":   true,
		"PUT /api/security/entry":    true,
		"POST /api/billing/rules":    true,
		"POST /api/users":            true,
		"POST /api/services/openvpn": false,
		"PUT /api/settings":          false,
	}
	for k, want := range cases {
		parts := strings.SplitN(k, " ", 2)
		if got := setupAllowedRequest(parts[0], parts[1]); got != want {
			t.Errorf("setupAllowedRequest(%s) = %v, want %v", k, got, want)
		}
	}
}

func TestProblemsSkipDisabledServices(t *testing.T) {
	svcs := map[string]problems.ServiceState{
		"openvpn":   {Active: true},
		"l2tp":      {Active: false},
		"wireguard": {Active: false},
	}
	in := problems.Input{Services: svcs, EnabledServices: map[string]bool{"openvpn": true, "l2tp": false, "wireguard": false}}
	out := problems.Build(in)
	for _, p := range out {
		if strings.HasPrefix(p.Code, "service.") {
			t.Errorf("disabled services should not raise problems: %+v", p)
		}
	}
	// enabled but stopped still reports
	in.EnabledServices = map[string]bool{"openvpn": true, "l2tp": true, "wireguard": false}
	found := false
	for _, p := range problems.Build(in) {
		if p.Code == "service.stopped" && p.Protocol == "l2tp" {
			found = true
		}
		if p.Code == "service.stopped" && p.Protocol == "wireguard" {
			t.Error("wireguard disabled should not report stopped")
		}
	}
	if !found {
		t.Error("enabled but stopped l2tp should report service.stopped")
	}
	// legacy nil map = all enabled
	in2 := problems.Input{Services: svcs}
	if len(problems.Build(in2)) == 0 {
		t.Error("legacy nil map should still report stopped services")
	}
}

func TestSetupMutatingEndpointsClosedAfterComplete(t *testing.T) {
	app := &App{State: domain.State{Schema: 11, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("newpass9999"),
		InitialPassword: false, SetupDone: true,
		EnabledServices: map[string]bool{"openvpn": true, "l2tp": true, "wireguard": true}},
		sessions: map[string]*adminSession{}}
	post := func(h http.HandlerFunc, body string) int {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		return rec.Code
	}
	if code := post(app.handleSetupPassword, `{"new_password":"anotherpass"}`); code != http.StatusConflict {
		t.Errorf("setup password after complete = %d, want 409", code)
	}
	if code := post(app.handleSetupServices, `{"services":{"openvpn":true,"l2tp":false,"wireguard":false}}`); code != http.StatusConflict {
		t.Errorf("setup services after complete = %d, want 409", code)
	}
	if code := post(app.handleSetupComplete, `{}`); code != http.StatusConflict {
		t.Errorf("setup complete twice = %d, want 409", code)
	}
	if !adminPasswordMatches(app.State, "newpass9999") {
		t.Error("password must not have been changed by the rejected calls")
	}
	if !app.State.EnabledServices["l2tp"] {
		t.Error("enabled services must not have been changed by the rejected calls")
	}
}

func TestProblemsCacheHonorsGeneration(t *testing.T) {
	app := &App{}
	app.problemsCache = []problems.Problem{{Code: "cached.test", Level: "info", Title: "cached"}}
	app.problemsCacheAt = time.Now()
	app.problemsCacheSeen = atomic.LoadUint64(&app.problemsCacheGen)
	got := app.collectProblemsCached()
	if len(got) != 1 || got[0].Code != "cached.test" {
		t.Fatalf("expected cached problems, got %+v", got)
	}
	// returned slice is a copy: mutating it must not poison the cache
	got[0].Code = "mutated"
	again := app.collectProblemsCached()
	if len(again) != 1 || again[0].Code != "cached.test" {
		t.Fatalf("cache was mutated through returned slice: %+v", again)
	}
	before := atomic.LoadUint64(&app.problemsCacheGen)
	app.invalidateCaches()
	if after := atomic.LoadUint64(&app.problemsCacheGen); after == before {
		t.Error("invalidateCaches should bump problems generation")
	}
}

func TestEffectiveEnabledServices(t *testing.T) {
	// 旧状态没有该字段：所有协议视为启用。
	for _, legacy := range []map[string]bool{nil, map[string]bool{}} {
		all := effectiveEnabledServices(legacy)
		if len(all) != len(service.AllServiceKeys) {
			t.Fatalf("legacy map should enable all: %v", all)
		}
		for _, k := range service.AllServiceKeys {
			if !all[k] || !serviceEnabledIn(legacy, k) {
				t.Errorf("legacy map should treat %s as enabled", k)
			}
		}
	}
	partial := map[string]bool{"openvpn": false, "l2tp": true}
	got := effectiveEnabledServices(partial)
	if got["openvpn"] || !got["l2tp"] || !got["wireguard"] {
		t.Fatalf("partial map = %v", got)
	}
	if serviceEnabledIn(partial, "openvpn") || !serviceEnabledIn(partial, "l2tp") || !serviceEnabledIn(partial, "wireguard") {
		t.Fatal("serviceEnabledIn must mirror effectiveEnabledServices")
	}
}

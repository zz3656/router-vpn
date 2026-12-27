package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"router-vpn/internal/auth"
	"router-vpn/internal/throttle"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/domain"
)

func TestHandleLoginRateLimitsByRemoteIP(t *testing.T) {
	app := &App{
		State:    domain.State{Schema: 3, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("correct-password")},
		sessions: make(map[string]*adminSession),
	}
	badBody := `{"username":"admin","password":"wrong"}`
	post := func(remote, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
		req.RemoteAddr = remote
		app.handleLogin(rec, req)
		return rec
	}
	for i := 0; i < throttle.LoginFailureLimit-1; i++ {
		if rec := post("203.0.113.9:40000", badBody); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i+1, rec.Code)
		}
	}
	rec := post("203.0.113.9:40001", badBody)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("limit-triggering attempt: status = %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 response should include Retry-After")
	}
	// While locked, even the correct password is refused from that IP.
	if rec := post("203.0.113.9:40002", `{"username":"admin","password":"correct-password"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("locked IP with valid password: status = %d, want 429", rec.Code)
	}
	// A different client IP can still log in.
	rec = post("203.0.113.10:40000", `{"username":"admin","password":"correct-password"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("other IP login: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestNextFreeHostReusesFreedAddress(t *testing.T) {
	users := []domain.User{
		{Username: "a", WGAddress: "10.66.0.2"},
		{Username: "b", WGAddress: "10.66.0.3"},
		{Username: "c", WGAddress: "10.66.0.5"},
	}
	got, ok := domain.NextFreeHost(users, "10.66.0", func(u domain.User) string { return u.WGAddress })
	if !ok || got != "10.66.0.4" {
		t.Fatalf("NextFreeHost = %q, %v; want 10.66.0.4, true", got, ok)
	}
}

func TestNextFreeHostIgnoresOtherPoolAndBadValues(t *testing.T) {
	users := []domain.User{
		{Username: "a", WGAddress: "10.77.0.2"},
		{Username: "b", WGAddress: "10.66.0.1"},
		{Username: "c", WGAddress: "10.66.0.300"},
		{Username: "d", WGAddress: "10.66.0.2.5"},
		{Username: "e", WGAddress: ""},
	}
	got, ok := domain.NextFreeHost(users, "10.66.0", func(u domain.User) string { return u.WGAddress })
	if !ok || got != "10.66.0.2" {
		t.Fatalf("NextFreeHost = %q, %v; want 10.66.0.2, true", got, ok)
	}
}

func TestNextFreeHostFullPool(t *testing.T) {
	users := make([]domain.User, 0, 253)
	for host := 2; host <= 254; host++ {
		users = append(users, domain.User{Username: fmt.Sprintf("u%d", host), WGAddress: fmt.Sprintf("10.66.0.%d", host)})
	}
	if got, ok := domain.NextFreeHost(users, "10.66.0", func(u domain.User) string { return u.WGAddress }); ok || got != "" {
		t.Fatalf("full pool returned %q, %v; want empty, false", got, ok)
	}
}

func TestHostOctet(t *testing.T) {
	cases := []struct {
		address string
		host    int
	}{
		{"10.66.0.2", 2},
		{"10.66.0.254", 254},
		{"10.66.0.1", 0},
		{"10.66.0.255", 0},
		{"10.77.0.5", 0},
		{"10.66.0.5.1", 0},
		{"", 0},
	}
	for _, c := range cases {
		if got := domain.HostOctet(c.address, "10.66.0"); got != c.host {
			t.Errorf("HostOctet(%q) = %d, want %d", c.address, got, c.host)
		}
	}
}

// TestLoginAccountLockAcrossIPs：账号维度锁定——多个 IP 各试一次永远不触发 IP
// 锁定，但累计到账号阈值后该账号被锁；锁定状态落盘，重启面板后仍然生效（Phase 4d）。
func TestLoginAccountLockAcrossIPs(t *testing.T) {
	oldPath := loginLockPath
	loginLockPath = filepath.Join(t.TempDir(), "login-lock.json")
	defer func() { loginLockPath = oldPath }()

	mkApp := func() *App {
		return &App{
			State:    domain.State{Schema: 11, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("correct-password")},
			sessions: make(map[string]*adminSession),
		}
	}
	app := mkApp()
	post := func(a *App, remote, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
		req.RemoteAddr = remote
		a.handleLogin(rec, req)
		return rec
	}
	bad := `{"username":"admin","password":"wrong"}`
	for i := 0; i < throttle.AccountFailureLimit-1; i++ {
		if rec := post(app, fmt.Sprintf("198.51.100.%d:40000", i+1), bad); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i+1, rec.Code)
		}
	}
	// 触发账号锁定的那一次直接回 429（每个 IP 只失败一次，所以不是 IP 锁定）。
	if rec := post(app, fmt.Sprintf("198.51.100.%d:40000", throttle.AccountFailureLimit), bad); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("lock-triggering attempt: status = %d, want 429", rec.Code)
	}
	// 全新 IP + 正确密码也要被账号锁定拒绝。
	if rec := post(app, "203.0.113.50:40000", `{"username":"admin","password":"correct-password"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("account-locked login: status = %d, want 429", rec.Code)
	}
	// 模拟面板重启：新 App 实例从 loginLockPath 读回锁定。
	restarted := mkApp()
	if allowed, _ := restarted.loginLimits().Allow(throttle.UserKey("admin"), time.Now()); allowed {
		t.Fatal("account lockout should survive a panel restart")
	}
}

// TestLoginRejectsMalformedUsername：形状不对的用户名直接 401，不写事件（防日志注入
// 与事件膨胀），也不消耗限速额度以外的资源。
func TestLoginRejectsMalformedUsername(t *testing.T) {
	app := &App{State: domain.State{Schema: 11, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("x-pass-1234")},
		sessions: map[string]*adminSession{}}
	for _, name := range []string{"", "a\nb", "a b", strings.Repeat("x", 65), `ad"min`, "adm\tin"} {
		body := fmt.Sprintf(`{"username":%q,"password":"x-pass-1234"}`, name)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
		app.handleLogin(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("username %q: status = %d, want 401", name, rec.Code)
		}
	}
	app.mu.Lock()
	events := len(app.events)
	app.mu.Unlock()
	if events != 0 {
		t.Fatalf("malformed usernames must not append events, got %d", events)
	}
}

// TestEntryGateRateLimitsProbing：安全入口被连续试探后，连正确的入口地址也先回
// 404（不泄露入口是否存在），窗口过后才恢复（Phase 4d）。
func TestEntryGateRateLimitsProbing(t *testing.T) {
	oldPath := loginLockPath
	loginLockPath = filepath.Join(t.TempDir(), "login-lock.json")
	defer func() { loginLockPath = oldPath }()

	app := &App{State: domain.State{Schema: 11, EntryEnabled: true, EntryPath: "abc12345"},
		sessions: map[string]*adminSession{}}
	gate := app.withEntryGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	hit := func(path string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "203.0.113.77:5555"
		gate.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := hit("/abc12345"); code != http.StatusFound {
		t.Fatalf("entry path status = %d, want 302", code)
	}
	for i := 0; i < throttle.EntryMissLimit; i++ {
		if code := hit("/"); code != http.StatusNotFound {
			t.Fatalf("probe %d status = %d, want 404", i, code)
		}
	}
	if code := hit("/abc12345"); code != http.StatusNotFound {
		t.Fatalf("after probe limit, entry path status = %d, want 404", code)
	}
	// 另一个 IP 不受影响。
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/abc12345", nil)
	req.RemoteAddr = "203.0.113.78:5555"
	gate.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("other IP entry status = %d, want 302", rec.Code)
	}
}

func TestAdminUsernameChange(t *testing.T) {
	oldPath := loginLockPath
	loginLockPath = filepath.Join(t.TempDir(), "login-lock.json")
	defer func() { loginLockPath = oldPath }()

	a := newContractApp(t)
	a.sessions = map[string]*adminSession{
		"cur":   {Token: "cur", Username: "admin", CSRF: "csrf-cur", Expires: time.Now().Add(time.Hour)},
		"other": {Token: "other", Username: "admin", CSRF: "csrf-other", Expires: time.Now().Add(time.Hour)},
	}
	do := func(method, body, token, csrf string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/auth/username", strings.NewReader(body))
		req.RemoteAddr = "203.0.113.9:40000"
		if token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		rec := httptest.NewRecorder()
		a.withSession(a.handleAdminUsername)(rec, req)
		return rec
	}
	assertErr(t, do(http.MethodGet, "", "cur", "csrf-cur"), http.StatusMethodNotAllowed, "method_not_allowed")
	assertErr(t, do(http.MethodPost, `{"username":"root_admin","password":"pass1234"}`, "", ""), http.StatusUnauthorized, "auth.unauthenticated")
	assertErr(t, do(http.MethodPost, `{"username":"root_admin","password":"pass1234"}`, "cur", ""), http.StatusForbidden, "auth.csrf")
	assertErr(t, do(http.MethodPost, `{`, "cur", "csrf-cur"), http.StatusBadRequest, "bad_json")
	for _, bad := range []string{"a", "has space", "中文名", strings.Repeat("x", 33)} {
		body := fmt.Sprintf(`{"username":%q,"password":"pass1234"}`, bad)
		assertErr(t, do(http.MethodPost, body, "cur", "csrf-cur"), http.StatusBadRequest, "auth.invalid_username")
	}
	assertErr(t, do(http.MethodPost, `{"username":"root_admin","password":"wrong"}`, "cur", "csrf-cur"), http.StatusBadRequest, "auth.wrong_password")
	assertErr(t, do(http.MethodPost, `{"username":"admin","password":"pass1234"}`, "cur", "csrf-cur"), http.StatusBadRequest, "auth.same_username")
	if a.State.AdminUser != "admin" || len(a.sessions) != 2 {
		t.Fatalf("失败请求不应改状态或踢会话：user=%q sessions=%d", a.State.AdminUser, len(a.sessions))
	}

	rec := do(http.MethodPost, `{"username":" root_admin ","password":"pass1234"}`, "cur", "csrf-cur")
	if rec.Code != http.StatusOK {
		t.Fatalf("改用户名 status = %d body=%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			OK   bool   `json:"ok"`
			User string `json:"user"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || !env.Data.OK || env.Data.User != "root_admin" {
		t.Fatalf("响应不符合契约：%s (%v)", rec.Body.String(), err)
	}
	a.mu.Lock()
	cur, curOK := a.sessions["cur"]
	_, otherOK := a.sessions["other"]
	eventOK := false
	for _, ev := range a.events {
		if ev.Message == "管理员修改登录用户名" {
			if strings.Contains(ev.Details, "from=admin") && strings.Contains(ev.Details, "to=root_admin") &&
				!strings.Contains(ev.Details, "pass1234") {
				eventOK = true
			}
		}
	}
	a.mu.Unlock()
	if a.State.AdminUser != "root_admin" || !curOK || cur.Username != "root_admin" || otherOK {
		t.Fatalf("改用户名后状态/会话不符：user=%q cur=%v other=%v", a.State.AdminUser, cur, otherOK)
	}
	if !eventOK {
		t.Fatal("缺少不含密码的管理员改名审计事件")
	}
	plain, err := decodeStateFile()
	if err != nil {
		t.Fatal(err)
	}
	var persisted domain.State
	if err := json.Unmarshal(plain, &persisted); err != nil || persisted.AdminUser != "root_admin" {
		t.Fatalf("持久化用户名 = %q, err=%v", persisted.AdminUser, err)
	}

	login := func(username string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"username":%q,"password":"pass1234"}`, username)
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
		req.RemoteAddr = "203.0.113.10:40000"
		rec := httptest.NewRecorder()
		a.handleLogin(rec, req)
		return rec
	}
	if rec := login("admin"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("旧用户名登录 status = %d，want 401", rec.Code)
	}
	if rec := login("root_admin"); rec.Code != http.StatusOK {
		t.Fatalf("新用户名登录 status = %d body=%s", rec.Code, rec.Body.String())
	}
}

package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"router-vpn/internal/auth"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/domain"
)

func TestLoginLimiterLocksAndRecovers(t *testing.T) {
	l := newLoginLimiter()
	now := time.Unix(1_700_000_000, 0)
	for i := 0; i < loginFailureLimit; i++ {
		locked := l.fail("203.0.113.9", now)
		if locked != (i == loginFailureLimit-1) {
			t.Fatalf("attempt %d: locked = %v", i+1, locked)
		}
	}
	if ok, wait := l.allow("203.0.113.9", now.Add(time.Minute)); ok || wait <= 0 {
		t.Fatalf("locked IP should be denied, ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.allow("203.0.113.10", now); !ok {
		t.Error("other IP should not be affected")
	}
	if ok, _ := l.allow("203.0.113.9", now.Add(loginLockoutPeriod+time.Second)); !ok {
		t.Error("IP should be allowed after lockout expires")
	}
}

func TestLoginLimiterSucceedClearsFailures(t *testing.T) {
	l := newLoginLimiter()
	now := time.Unix(1_700_000_000, 0)
	for i := 0; i < loginFailureLimit-1; i++ {
		l.fail("198.51.100.7", now)
	}
	l.succeed("198.51.100.7")
	for i := 0; i < loginFailureLimit-1; i++ {
		if locked := l.fail("198.51.100.7", now); locked {
			t.Fatalf("attempt %d after success should not lock yet", i+1)
		}
	}
	if ok, _ := l.allow("198.51.100.7", now); !ok {
		t.Error("failures below the limit should not lock the IP")
	}
}

func TestLoginLimiterWindowExpires(t *testing.T) {
	l := newLoginLimiter()
	start := time.Unix(1_700_000_000, 0)
	for i := 0; i < loginFailureLimit-1; i++ {
		l.fail("192.0.2.5", start)
	}
	// After the failure window passes, the old attempts no longer count.
	later := start.Add(loginFailureWindow + time.Second)
	if locked := l.fail("192.0.2.5", later); locked {
		t.Error("stale failures should not trigger a lockout")
	}
}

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
	for i := 0; i < loginFailureLimit-1; i++ {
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
	for i := 0; i < loginAccountFailureLimit-1; i++ {
		if rec := post(app, fmt.Sprintf("198.51.100.%d:40000", i+1), bad); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i+1, rec.Code)
		}
	}
	// 触发账号锁定的那一次直接回 429（每个 IP 只失败一次，所以不是 IP 锁定）。
	if rec := post(app, fmt.Sprintf("198.51.100.%d:40000", loginAccountFailureLimit), bad); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("lock-triggering attempt: status = %d, want 429", rec.Code)
	}
	// 全新 IP + 正确密码也要被账号锁定拒绝。
	if rec := post(app, "203.0.113.50:40000", `{"username":"admin","password":"correct-password"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("account-locked login: status = %d, want 429", rec.Code)
	}
	// 模拟面板重启：新 App 实例从 loginLockPath 读回锁定。
	restarted := mkApp()
	if allowed, _ := restarted.loginLimits().allowKey(loginKeyUserPrefix+"admin", time.Now()); allowed {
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
	for i := 0; i < entryMissLimit; i++ {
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

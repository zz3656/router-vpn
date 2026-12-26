package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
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
		State:    domain.State{Schema: 3, AdminUser: "admin", AdminPasswordHash: hashAdminPassword("correct-password")},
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

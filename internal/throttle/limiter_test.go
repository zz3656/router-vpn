package throttle

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLoginLimiterLocksAndRecovers(t *testing.T) {
	l := NewLimiter("")
	now := time.Unix(1_700_000_000, 0)
	ip := IPKey("203.0.113.9")
	for i := 0; i < LoginFailureLimit; i++ {
		locked := l.Fail(ip, now, LoginFailureLimit, LoginFailureWindow, LoginLockoutPeriod)
		if locked != (i == LoginFailureLimit-1) {
			t.Fatalf("attempt %d: locked = %v", i+1, locked)
		}
	}
	if ok, wait := l.Allow(ip, now.Add(time.Minute)); ok || wait <= 0 {
		t.Fatalf("locked IP should be denied, ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.Allow(IPKey("203.0.113.10"), now); !ok {
		t.Error("other IP should not be affected")
	}
	if ok, _ := l.Allow(ip, now.Add(LoginLockoutPeriod+time.Second)); !ok {
		t.Error("IP should be allowed after lockout expires")
	}
}

func TestLoginLimiterSucceedClearsFailures(t *testing.T) {
	l := NewLimiter("")
	now := time.Unix(1_700_000_000, 0)
	key := IPKey("198.51.100.7")
	for i := 0; i < LoginFailureLimit-1; i++ {
		l.Fail(key, now, LoginFailureLimit, LoginFailureWindow, LoginLockoutPeriod)
	}
	l.Clear(key)
	for i := 0; i < LoginFailureLimit-1; i++ {
		if locked := l.Fail(key, now, LoginFailureLimit, LoginFailureWindow, LoginLockoutPeriod); locked {
			t.Fatalf("attempt %d after success should not lock yet", i+1)
		}
	}
	if ok, _ := l.Allow(key, now); !ok {
		t.Error("failures below the limit should not lock the IP")
	}
}

func TestLoginLimiterWindowExpires(t *testing.T) {
	l := NewLimiter("")
	start := time.Unix(1_700_000_000, 0)
	key := IPKey("192.0.2.5")
	for i := 0; i < LoginFailureLimit-1; i++ {
		l.Fail(key, start, LoginFailureLimit, LoginFailureWindow, LoginLockoutPeriod)
	}
	// After the failure window passes, the old attempts no longer count.
	later := start.Add(LoginFailureWindow + time.Second)
	if locked := l.Fail(key, later, LoginFailureLimit, LoginFailureWindow, LoginLockoutPeriod); locked {
		t.Error("stale failures should not trigger a lockout")
	}
}

func TestLimiterPersistsAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "login-lock.json")
	l := NewLimiter(path)
	now := time.Now()
	key := UserKey("admin")
	for i := 0; i < AccountFailureLimit; i++ {
		l.Fail(key, now, AccountFailureLimit, AccountFailureWindow, AccountLockoutPeriod)
	}
	reloaded := NewLimiter(path)
	if ok, wait := reloaded.Allow(key, now.Add(time.Minute)); ok || wait <= 0 {
		t.Fatalf("lockout should survive restart, ok=%v wait=%v", ok, wait)
	}
}

func TestAuthThrottleLocksPerUsername(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth-throttle.json")
	th := NewAuthThrottle(path)
	if th.Blocked("alice") {
		t.Fatal("fresh throttle should not block")
	}
	for i := 0; i < AuthThrottleLimit; i++ {
		th.Fail("alice")
	}
	if !th.Blocked("alice") {
		t.Fatal("username should be blocked after reaching the limit")
	}
	if th.Blocked("bob") {
		t.Fatal("throttle must be per username")
	}
	th.Success("alice")
	if th.Blocked("alice") {
		t.Fatal("success should clear the record")
	}
}

// Package throttle holds the panel's rate-limiting primitives: the persistent
// login lockout table (per IP, per account, security-entry probing, public
// subscription tokens) and the cross-process auth-file throttle used by the
// OpenVPN data plane.
package throttle

import (
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"

	"router-vpn/internal/store"
)

const (
	// LoginFailureLimit failed logins from one IP inside LoginFailureWindow
	// temporarily lock that IP out for LoginLockoutPeriod.
	LoginFailureLimit  = 10
	LoginFailureWindow = 5 * time.Minute
	LoginLockoutPeriod = 5 * time.Minute

	// 账号维度阈值比 IP 维度宽：只有多台机器同时对同一个账号试错才会触发。
	AccountFailureLimit  = 20
	AccountFailureWindow = 15 * time.Minute
	AccountLockoutPeriod = 15 * time.Minute

	// 安全入口探测限速：同一 IP 在窗口内连续踩到 404 太多次就暂停处理入口请求。
	EntryMissLimit   = 30
	EntryMissWindow  = 10 * time.Minute
	EntryMissLockout = 10 * time.Minute
)

// IPKey / UserKey / EntryKey / LoginTokenKey 是限速表里不同维度的键，同一张表里互不冲突。
func IPKey(ip string) string         { return "ip:" + ip }
func UserKey(name string) string     { return "user:" + name }
func EntryKey(ip string) string      { return "entry:" + ip }
func LoginTokenKey(ip string) string { return "login-token:" + ip }

type Attempt struct {
	Failures     int       `json:"failures"`
	WindowStart  time.Time `json:"window_start"`
	BlockedUntil time.Time `json:"blocked_until"`
}

// Limiter throttles password guessing per client IP and per account, and also
// rate-limits security-entry and subscription probing. Its state is persisted
// to path (0600) so a panel restart does not clear an active lockout.
type Limiter struct {
	mu       sync.Mutex
	path     string
	attempts map[string]*Attempt
}

func NewLimiter(path string) *Limiter {
	l := &Limiter{path: path, attempts: make(map[string]*Attempt)}
	l.loadFromDisk()
	return l
}

type lockFile struct {
	Version  int                 `json:"version"`
	Attempts map[string]*Attempt `json:"attempts"`
}

func (l *Limiter) loadFromDisk() {
	if l.path == "" {
		return
	}
	data, err := os.ReadFile(l.path)
	if err != nil {
		return
	}
	var f lockFile
	if err := json.Unmarshal(data, &f); err != nil {
		return
	}
	now := time.Now()
	for key, a := range f.Attempts {
		if a == nil {
			continue
		}
		// 丢弃早已过期的记录，避免重启后被陈旧数据锁住。
		if now.After(a.BlockedUntil) && now.Sub(a.WindowStart) > AccountFailureWindow {
			continue
		}
		l.attempts[key] = a
	}
}

// saveLocked 把未过期记录落盘（0600 + 原子写）。失败只记日志：限速不能因为
// 磁盘问题把登录整个弄挂。
func (l *Limiter) saveLocked(now time.Time) {
	if l.path == "" {
		return
	}
	f := lockFile{Version: 1, Attempts: make(map[string]*Attempt)}
	for key, a := range l.attempts {
		if !now.Before(a.BlockedUntil) && now.Sub(a.WindowStart) > AccountFailureWindow {
			continue
		}
		f.Attempts[key] = a
	}
	data, err := json.Marshal(f)
	if err != nil {
		return
	}
	if err := store.WriteFileAtomic(l.path, data, 0600); err != nil {
		log.Printf("login lock persist warning: %v", err)
	}
}

// Allow reports whether key may try again at now; when denied it also returns
// how long the caller should wait.
func (l *Limiter) Allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.attempts[key]
	if !ok {
		return true, 0
	}
	if now.Before(a.BlockedUntil) {
		return false, a.BlockedUntil.Sub(now)
	}
	return true, 0
}

// Fail records one failed attempt and reports whether this attempt triggered
// a lockout.
func (l *Limiter) Fail(key string, now time.Time, limit int, window, lockout time.Duration) (locked bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.attempts) > 512 {
		for k, old := range l.attempts {
			if now.After(old.BlockedUntil) && now.Sub(old.WindowStart) > 2*AccountFailureWindow {
				delete(l.attempts, k)
			}
		}
	}
	a := l.attempts[key]
	if a == nil || (!a.BlockedUntil.IsZero() && !now.Before(a.BlockedUntil)) ||
		(a.BlockedUntil.IsZero() && now.Sub(a.WindowStart) > window) {
		a = &Attempt{WindowStart: now}
		l.attempts[key] = a
	}
	a.Failures++
	if a.Failures >= limit {
		a.Failures = 0
		a.WindowStart = now
		a.BlockedUntil = now.Add(lockout)
		l.saveLocked(now)
		return true
	}
	l.saveLocked(now)
	return false
}

// Clear drops all recorded failures for key (used after a successful login or
// a valid entry/subscription token).
func (l *Limiter) Clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.attempts[key]; ok {
		delete(l.attempts, key)
		l.saveLocked(time.Now())
	}
}

package throttle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// 数据面认证限速（Phase 4e）：OpenVPN 每次校验账号都会以独立进程调用
// `router-vpn auth-file <file>`，内存里的限速器跨进程不共享，所以这里用一个小
// 文件 + flock 记录每个用户名的失败次数。放在 /run（tmpfs）里：重启即清空，不需要
// 长期持久化，也避免磁盘写入。
const (
	AuthThrottleLimit   = 10
	AuthThrottleWindow  = 10 * time.Minute
	AuthThrottleLockout = 10 * time.Minute
	authThrottleMaxSize = 1024
)

type authThrottleRecord struct {
	Failures     int       `json:"failures"`
	WindowStart  time.Time `json:"window_start"`
	BlockedUntil time.Time `json:"blocked_until"`
}

type authThrottleFile struct {
	Records map[string]*authThrottleRecord `json:"records"`
}

// AuthThrottle is the file-backed, cross-process throttle used by
// `router-vpn auth-file`.
type AuthThrottle struct {
	Path string
}

func NewAuthThrottle(path string) *AuthThrottle {
	return &AuthThrottle{Path: path}
}

// with 在独占 flock 下读-改-写限速文件。fn 拿到当前记录表并返回是否需要落盘。
// 文件不存在 / 损坏都从空表开始（限速失败不能挡住正常认证）。
func (t *AuthThrottle) with(fn func(recs map[string]*authThrottleRecord, now time.Time) bool) {
	if t == nil || t.Path == "" {
		return
	}
	now := time.Now()
	if err := os.MkdirAll(filepath.Dir(t.Path), 0755); err != nil {
		return
	}
	lock, err := os.OpenFile(t.Path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	recs := map[string]*authThrottleRecord{}
	if data, err := os.ReadFile(t.Path); err == nil {
		var f authThrottleFile
		if json.Unmarshal(data, &f) == nil && f.Records != nil {
			recs = f.Records
		}
	}
	if !fn(recs, now) {
		return
	}
	// 清理过期记录，防止文件无限增长。
	for name, r := range recs {
		if r == nil {
			delete(recs, name)
			continue
		}
		if !now.Before(r.BlockedUntil) && now.Sub(r.WindowStart) > AuthThrottleWindow {
			delete(recs, name)
		}
	}
	if len(recs) > authThrottleMaxSize {
		recs = map[string]*authThrottleRecord{}
	}
	out, err := json.Marshal(authThrottleFile{Records: recs})
	if err != nil {
		return
	}
	tmp := t.Path + ".tmp"
	if err := os.WriteFile(tmp, out, 0600); err == nil {
		_ = os.Rename(tmp, t.Path)
	}
}

// Blocked reports whether username is currently locked out.
func (t *AuthThrottle) Blocked(username string) bool {
	blocked := false
	t.with(func(recs map[string]*authThrottleRecord, now time.Time) bool {
		if r, ok := recs[username]; ok && r != nil && now.Before(r.BlockedUntil) {
			blocked = true
		}
		return false
	})
	return blocked
}

// Fail records one failed authentication; reaching the threshold locks the
// username for AuthThrottleLockout.
func (t *AuthThrottle) Fail(username string) {
	t.with(func(recs map[string]*authThrottleRecord, now time.Time) bool {
		r := recs[username]
		if r == nil || (!r.BlockedUntil.IsZero() && !now.Before(r.BlockedUntil)) ||
			(r.BlockedUntil.IsZero() && now.Sub(r.WindowStart) > AuthThrottleWindow) {
			r = &authThrottleRecord{WindowStart: now}
			recs[username] = r
		}
		r.Failures++
		if r.Failures >= AuthThrottleLimit {
			r.Failures = 0
			r.WindowStart = now
			r.BlockedUntil = now.Add(AuthThrottleLockout)
		}
		return true
	})
}

// Success clears the failure record for username.
func (t *AuthThrottle) Success(username string) {
	t.with(func(recs map[string]*authThrottleRecord, now time.Time) bool {
		if _, ok := recs[username]; !ok {
			return false
		}
		delete(recs, username)
		return true
	})
}

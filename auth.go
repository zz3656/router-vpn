package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"router-vpn/internal/domain"
	"router-vpn/internal/store"
)

const (
	sessionCookie = "rv_session"

	// loginFailureLimit failed logins from one IP inside loginFailureWindow
	// temporarily lock that IP out for loginLockoutPeriod.
	loginFailureLimit  = 10
	loginFailureWindow = 5 * time.Minute
	loginLockoutPeriod = 5 * time.Minute
)

type adminSession struct {
	Token    string
	Username string
	CSRF     string
	Expires  time.Time
}

type loginAttempt struct {
	Failures     int       `json:"failures"`
	WindowStart  time.Time `json:"window_start"`
	BlockedUntil time.Time `json:"blocked_until"`
}

// 限速键前缀：同一张表里同时累计「按 IP」「按账号」「安全入口探测」三类计数。
const (
	loginKeyIPPrefix    = "ip:"
	loginKeyUserPrefix  = "user:"
	loginKeyEntryPrefix = "entry:"

	// 账号维度阈值比 IP 维度宽：只有多台机器同时对同一个账号试错才会触发。
	loginAccountFailureLimit  = 20
	loginAccountFailureWindow = 15 * time.Minute
	loginAccountLockoutPeriod = 15 * time.Minute

	// 安全入口探测限速：同一 IP 在窗口内连续踩到 404 太多次就暂停处理入口请求。
	entryMissLimit   = 30
	entryMissWindow  = 10 * time.Minute
	entryMissLockout = 10 * time.Minute
)

// loginLimiter throttles password guessing per client IP and per account, and
// also rate-limits security-entry probing. Its state is persisted to
// loginLockPath (0600) so a panel restart does not clear an active lockout
// (Phase 4d).
type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string]*loginAttempt
}

func newLoginLimiter() *loginLimiter {
	l := &loginLimiter{attempts: make(map[string]*loginAttempt)}
	l.loadFromDisk()
	return l
}

type loginLockFile struct {
	Version  int                      `json:"version"`
	Attempts map[string]*loginAttempt `json:"attempts"`
}

func (l *loginLimiter) loadFromDisk() {
	if loginLockPath == "" {
		return
	}
	data, err := os.ReadFile(loginLockPath)
	if err != nil {
		return
	}
	var f loginLockFile
	if err := json.Unmarshal(data, &f); err != nil {
		return
	}
	now := time.Now()
	for key, a := range f.Attempts {
		if a == nil {
			continue
		}
		// 丢弃早已过期的记录，避免重启后被陈旧数据锁住。
		if now.After(a.BlockedUntil) && now.Sub(a.WindowStart) > loginAccountFailureWindow {
			continue
		}
		l.attempts[key] = a
	}
}

// saveLocked 把未过期记录落盘（0600 + 原子写）。失败只记日志：限速不能因为
// 磁盘问题把登录整个弄挂。
func (l *loginLimiter) saveLocked(now time.Time) {
	if loginLockPath == "" {
		return
	}
	f := loginLockFile{Version: 1, Attempts: make(map[string]*loginAttempt)}
	for key, a := range l.attempts {
		if !now.Before(a.BlockedUntil) && now.Sub(a.WindowStart) > loginAccountFailureWindow {
			continue
		}
		f.Attempts[key] = a
	}
	data, err := json.Marshal(f)
	if err != nil {
		return
	}
	if err := store.WriteFileAtomic(loginLockPath, data, 0600); err != nil {
		log.Printf("login lock persist warning: %v", err)
	}
}

// allow reports whether ip may try to log in at now; when denied it also
// returns how long the caller should wait.
func (l *loginLimiter) allow(ip string, now time.Time) (bool, time.Duration) {
	return l.allowKey(loginKeyIPPrefix+ip, now)
}

func (l *loginLimiter) allowKey(key string, now time.Time) (bool, time.Duration) {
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

// fail records one failed attempt and reports whether this attempt triggered
// a lockout.
func (l *loginLimiter) fail(ip string, now time.Time) (locked bool) {
	return l.failKey(loginKeyIPPrefix+ip, now, loginFailureLimit, loginFailureWindow, loginLockoutPeriod)
}

func (l *loginLimiter) failKey(key string, now time.Time, limit int, window, lockout time.Duration) (locked bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.attempts) > 512 {
		for k, old := range l.attempts {
			if now.After(old.BlockedUntil) && now.Sub(old.WindowStart) > 2*loginAccountFailureWindow {
				delete(l.attempts, k)
			}
		}
	}
	a := l.attempts[key]
	if a == nil || (!a.BlockedUntil.IsZero() && !now.Before(a.BlockedUntil)) ||
		(a.BlockedUntil.IsZero() && now.Sub(a.WindowStart) > window) {
		a = &loginAttempt{WindowStart: now}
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

func (l *loginLimiter) succeed(ip string) {
	l.clearKey(loginKeyIPPrefix + ip)
}

func (l *loginLimiter) clearKey(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.attempts[key]; ok {
		delete(l.attempts, key)
		l.saveLocked(time.Now())
	}
}

// validLoginUsername 约束登录用户名的形状：用户名会写进日志与事件，放任任意字符
// 会导致日志注入和事件膨胀（Phase 4d）。
func validLoginUsername(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '"' || r == '\\' {
			return false
		}
	}
	return true
}

// statusRecorder lets the access log middleware observe API response codes
// without changing handler behaviour.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// withAccessLog writes a compact audit line to the service journal for admin
// API mutations and any 5xx response. It deliberately skips routine polling
// GETs (/api/status, /api/system, /api/sessions) to avoid flooding the journal.
func withAccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		isAPI := strings.HasPrefix(r.URL.Path, "/api/")
		if isAPI && (r.Method != http.MethodGet || status >= 500) {
			query := ""
			if r.URL.RawQuery != "" {
				query = " query=" + r.URL.RawQuery
			}
			log.Printf("access[api]: status=%d method=%s path=%s remote=%s dur=%s%s",
				status, r.Method, r.URL.Path, clientIP(r), time.Since(start).Round(time.Millisecond), query)
		}
	})
}

func (a *App) loginLimits() *loginLimiter {
	a.limiterOnce.Do(func() {
		if a.limiter == nil {
			a.limiter = newLoginLimiter()
		}
	})
	return a.limiter
}

func normalizeState(st *domain.State) bool {
	changed := false
	if st.Schema < 2 {
		for i := range st.Users {
			st.Users[i].Enabled = true
		}
		st.Schema = 2
		changed = true
	}
	if len(st.DNS) == 0 {
		st.DNS = append([]string(nil), domain.DefaultDNS...)
		changed = true
	}
	if st.OpenVPNPort < 1 || st.OpenVPNPort > 65535 {
		st.OpenVPNPort = domain.DefaultOpenVPNPort
		changed = true
	}
	if st.L2TPPort < 1 || st.L2TPPort > 65535 {
		st.L2TPPort = domain.DefaultL2TPPort
		changed = true
	}
	if st.WireGuardPort < 1 || st.WireGuardPort > 65535 {
		st.WireGuardPort = domain.DefaultWireGuardPort
		changed = true
	}
	if st.Schema < 3 {
		st.Schema = 3
		changed = true
	}
	if st.Schema < 4 {
		st.Schema = 4
		changed = true
	}
	if st.Schema < 5 {
		st.Schema = 5
		changed = true
	}
	if st.Schema < 6 {
		st.Schema = 6
		if len(st.BillingRules) == 0 {
			st.BillingRules = defaultBillingRules()
		}
		changed = true
	}
	if st.Schema < 7 {
		st.Schema = 7
		if findBillingRule(st.BillingRules, "r_unlimited_quarter") == nil {
			for _, r := range defaultBillingRules() {
				if r.ID == "r_unlimited_quarter" {
					st.BillingRules = append(st.BillingRules, r)
					break
				}
			}
		}
		changed = true
	}
	if st.Schema < 8 {
		st.Schema = 8
		changed = true
	}
	if domain.NormalizePools(st) {
		changed = true
	}
	if st.Schema < 9 {
		st.Schema = 9
		changed = true
	}
	if st.Schema < 10 {
		// Schema 10 adds the access entry, the first-run setup wizard and the
		// enabled-services map. Existing installs keep their current behaviour:
		// no entry gate, wizard already done, protocols treated as enabled.
		st.Schema = 10
		st.SetupDone = true
		changed = true
	}
	if st.Schema < 11 {
		// Schema 11 hashes the admin password and removes the plaintext copy.
		if st.AdminPassword != "" {
			setAdminPassword(st, st.AdminPassword)
		}
		st.Schema = 11
		changed = true
	}
	// 任何版本都不允许残留明文 admin_password（手工改过的 state 也在启动时迁移）。
	if st.AdminPassword != "" {
		setAdminPassword(st, st.AdminPassword)
		changed = true
	}
	return changed
}

func (a *App) appendEvent(level, message string) {
	a.appendEventC(level, "system", message, "")
}

func (a *App) appendEventC(level, category, message, details string) {
	a.mu.Lock()
	a.appendEventLockedC(level, category, message, details)
	a.mu.Unlock()
}

const maxEventLog = 1000

func normalizeEventCategory(category string) string {
	switch category {
	case "system", "auth", "client", "user", "service", "billing", "settings", "audit":
		return category
	default:
		return "system"
	}
}

// appendEventLocked keeps the historical signature for existing callers.
func (a *App) appendEventLocked(level, message string) {
	a.appendEventLockedC(level, "system", message, "")
}

func (a *App) appendEventLockedC(level, category, message, details string) {
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "" {
		level = "info"
	}
	category = normalizeEventCategory(category)
	// Mirror events into the service journal (systemd) so operators can see
	// structured client connect/disconnect records with `journalctl -u router-vpn`.
	if details != "" {
		log.Printf("event[%s][%s]: %s | %s", level, category, message, details)
	} else {
		log.Printf("event[%s][%s]: %s", level, category, message)
	}
	a.events = append(a.events, domain.Event{
		Time:     time.Now().Format(time.RFC3339),
		Level:    level,
		Category: category,
		Message:  message,
		Details:  details,
	})
	if len(a.events) > maxEventLog {
		a.events = append([]domain.Event(nil), a.events[len(a.events)-maxEventLog:]...)
	}
	a.markEventsDirtyLocked()
}

// loadEventsFile reads the persisted event log. A corrupt file is moved aside
// rather than silently treated as empty, so the next event write cannot
// destroy the only copy of the log.
func loadEventsFile(path string) []domain.Event {
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("events read warning: %v", err)
		}
		return nil
	}
	trimmed := bytes.TrimSpace(data)
	var events []domain.Event
	if len(trimmed) == 0 || trimmed[0] != '[' || json.Unmarshal(trimmed, &events) != nil {
		if moved, qerr := store.Quarantine(path); qerr != nil {
			log.Printf("events quarantine warning: %v", qerr)
		} else {
			log.Printf("events file was unreadable; kept a copy at %s", moved)
		}
		return nil
	}
	if len(events) > maxEventLog {
		events = events[len(events)-maxEventLog:]
	}
	return events
}

// eventsFlushDelay 是事件日志合并写盘的窗口；变量便于单测缩短等待。
var eventsFlushDelay = time.Second

// markEventsDirtyLocked schedules a coalesced events.json write. Callers
// already hold a.mu. 事件只在内存里追加并标脏，最多 1s 后由 flushEvents
// 整写一次，避免每次连接/断开都在锁内 fsync 整个事件环形缓冲。
func (a *App) markEventsDirtyLocked() {
	if !a.eventsDirty {
		a.eventsDirty = true
		a.eventsFlushPath = eventsPath
	}
	if a.eventsTimer == nil {
		a.eventsTimer = time.AfterFunc(eventsFlushDelay, a.flushEvents)
	}
}

// flushEvents writes the latest event ring when dirty. Failure is non-fatal:
// logging must never break a panel operation. Lock order is fixed:
// eventsFileMu → a.mu, so snapshots can never be published out of order.
func (a *App) flushEvents() {
	a.eventsFileMu.Lock()
	defer a.eventsFileMu.Unlock()
	a.mu.Lock()
	a.eventsTimer = nil
	if !a.eventsDirty {
		a.mu.Unlock()
		return
	}
	a.eventsDirty = false
	path := a.eventsFlushPath
	snapshot := append([]domain.Event(nil), a.events...)
	a.mu.Unlock()
	if err := store.WriteJSON(path, snapshot, store.FilePerm); err != nil {
		log.Printf("events persist warning: %v", err)
	}
}

// flushEventsNow cancels a pending debounce and writes any dirty events
// immediately (graceful shutdown and tests).
func (a *App) flushEventsNow() {
	a.mu.Lock()
	if a.eventsTimer != nil {
		a.eventsTimer.Stop()
		a.eventsTimer = nil
	}
	a.mu.Unlock()
	a.flushEvents()
}

func (a *App) currentSession(r *http.Request) (*adminSession, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return nil, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessions == nil {
		a.sessions = make(map[string]*adminSession)
	}
	s, ok := a.sessions[cookie.Value]
	if !ok {
		return nil, false
	}
	if time.Now().After(s.Expires) {
		delete(a.sessions, cookie.Value)
		return nil, false
	}
	return s, true
}

func (a *App) withSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, ok := a.currentSession(r)
		if !ok {
			writeAPIError(w, http.StatusUnauthorized, "auth.unauthenticated", "未登录")
			return
		}
		if a.setupPending() && !setupAllowedRequest(r.Method, r.URL.Path) {
			writeAPIError(w, http.StatusConflict, "auth.setup_pending", "请先完成首次设置向导")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			csrf := r.Header.Get("X-CSRF-Token")
			if subtle.ConstantTimeCompare([]byte(csrf), []byte(s.CSRF)) != 1 {
				writeAPIError(w, http.StatusForbidden, "auth.csrf", "CSRF 校验失败")
				return
			}
		}
		next(w, r)
	}
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "auth.bad_json", "请求格式错误")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if !validLoginUsername(req.Username) {
		// 用户名会写进日志和事件：形状不对直接拒绝，不落事件（防日志注入与事件膨胀）。
		writeAPIError(w, http.StatusUnauthorized, "auth.invalid_credentials", "用户名或密码错误")
		return
	}
	ip := clientIP(r)
	now := time.Now()
	limits := a.loginLimits()
	userKey := loginKeyUserPrefix + req.Username
	if allowed, wait := limits.allow(ip, now); !allowed {
		retryAfter := int(wait/time.Second) + 1
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeAPIError(w, http.StatusTooManyRequests, "auth.locked", fmt.Sprintf("登录失败次数过多，请在 %d 秒后重试", retryAfter))
		return
	}
	if allowed, wait := limits.allowKey(userKey, now); !allowed {
		// 账号维度锁定：换 IP 也救不了，必须等锁定过期。
		retryAfter := int(wait/time.Second) + 1
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeAPIError(w, http.StatusTooManyRequests, "auth.locked", fmt.Sprintf("该账号登录失败次数过多，请在 %d 秒后重试", retryAfter))
		return
	}
	a.mu.Lock()
	adminUser := a.State.AdminUser
	ok := subtle.ConstantTimeCompare([]byte(req.Username), []byte(adminUser)) == 1 &&
		adminPasswordMatches(a.State, req.Password)
	if !ok {
		a.appendEventLockedC("warn", "auth", "管理员登录失败："+req.Username, "remote="+ip)
		a.mu.Unlock()
		lockedIP := limits.fail(ip, now)
		lockedUser := limits.failKey(userKey, now, loginAccountFailureLimit, loginAccountFailureWindow, loginAccountLockoutPeriod)
		if lockedIP {
			a.appendEventC("warn", "auth", "登录失败次数过多，暂时拒绝客户端 "+ip, "remote="+ip)
			w.Header().Set("Retry-After", strconv.Itoa(int(loginLockoutPeriod/time.Second)))
			writeAPIError(w, http.StatusTooManyRequests, "auth.locked", "登录失败次数过多，请 5 分钟后再试")
			return
		}
		if lockedUser {
			a.appendEventC("warn", "auth", "账号 "+req.Username+" 登录失败次数过多，暂时锁定该账号", "user="+req.Username)
			w.Header().Set("Retry-After", strconv.Itoa(int(loginAccountLockoutPeriod/time.Second)))
			writeAPIError(w, http.StatusTooManyRequests, "auth.locked", "该账号登录失败次数过多，请 15 分钟后再试")
			return
		}
		writeAPIError(w, http.StatusUnauthorized, "auth.invalid_credentials", "用户名或密码错误")
		return
	}
	limits.succeed(ip)
	limits.clearKey(userKey)
	if adminPasswordNeedsUpgrade(a.State.AdminPasswordHash) {
		// 旧哈希（加盐单次 SHA-256 或迭代次数偏低）在登录成功后顺手升级。
		setAdminPassword(&a.State, req.Password)
		if err := a.saveLocked(); err != nil {
			log.Printf("admin password hash upgrade warning: %v", err)
		}
	}
	for token, old := range a.sessions {
		if now.After(old.Expires) {
			delete(a.sessions, token)
		}
	}
	token, err := randomToken(32)
	if err != nil {
		a.mu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "auth.session", "无法创建会话")
		return
	}
	csrf, err := randomToken(24)
	if err != nil {
		a.mu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "auth.session", "无法创建会话")
		return
	}
	if a.sessions == nil {
		a.sessions = make(map[string]*adminSession)
	}
	a.sessions[token] = &adminSession{
		Token:    token,
		Username: adminUser,
		CSRF:     csrf,
		Expires:  time.Now().Add(12 * time.Hour),
	}
	a.appendEventLockedC("info", "auth", "管理员登录", "user="+adminUser+" remote="+ip)
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   12 * 60 * 60,
	})
	a.mu.Lock()
	setupCompleted := a.State.SetupDone || a.State.Schema < 10
	a.mu.Unlock()
	writeData(w, http.StatusOK, map[string]interface{}{"user": adminUser, "csrf": csrf, "setup_completed": setupCompleted})
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		a.mu.Lock()
		delete(a.sessions, cookie.Value)
		a.appendEventLockedC("info", "auth", "管理员退出登录", "user="+a.State.AdminUser+" remote="+clientIP(r))
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeData(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	s, ok := a.currentSession(r)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "auth.unauthenticated", "未登录")
		return
	}
	a.mu.Lock()
	setupCompleted := a.State.SetupDone || a.State.Schema < 10
	a.mu.Unlock()
	writeData(w, http.StatusOK, map[string]interface{}{"user": s.Username, "csrf": s.CSRF, "setup_completed": setupCompleted})
}

func (a *App) handleAdminPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "auth.bad_json", "请求格式错误")
		return
	}
	if !domain.ValidPassword(req.NewPassword) {
		writeAPIError(w, http.StatusBadRequest, "auth.password", "新密码长度 4-64，且不能含空白、引号或反斜杠")
		return
	}
	s, _ := a.currentSession(r)
	// 全程不写 HTTP 响应：慢客户端会把 a.mu 拖住（Phase 3b）。
	a.mu.Lock()
	if !adminPasswordMatches(a.State, req.OldPassword) {
		a.appendEventLockedC("warn", "auth", "修改管理员密码失败", "user="+a.State.AdminUser+" remote="+clientIP(r))
		a.mu.Unlock()
		writeAPIError(w, http.StatusBadRequest, "auth.wrong_password", "当前密码错误")
		return
	}
	prevHash, prevPlain, prevInitial := a.State.AdminPasswordHash, a.State.AdminPassword, a.State.InitialPassword
	setAdminPassword(&a.State, req.NewPassword)
	a.State.InitialPassword = false
	if err := a.saveLocked(); err != nil {
		a.State.AdminPasswordHash, a.State.AdminPassword, a.State.InitialPassword = prevHash, prevPlain, prevInitial
		a.mu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "auth.save", "保存失败")
		return
	}
	for token, other := range a.sessions {
		if s != nil && token == s.Token {
			continue
		}
		delete(a.sessions, token)
		_ = other
	}
	a.appendEventLockedC("info", "auth", "管理员修改密码", "user="+a.State.AdminUser+" remote="+clientIP(r))
	a.mu.Unlock()
	writeData(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= maxEventLog {
			limit = n
		}
	}
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	level := strings.TrimSpace(r.URL.Query().Get("level"))
	a.mu.Lock()
	events := append([]domain.Event(nil), a.events...)
	a.mu.Unlock()
	if category != "" || level != "" {
		filtered := make([]domain.Event, 0, len(events))
		for _, e := range events {
			if category != "" && normalizeEventCategory(e.Category) != normalizeEventCategory(category) {
				continue
			}
			if level != "" && !strings.EqualFold(e.Level, level) {
				continue
			}
			filtered = append(filtered, e)
		}
		events = filtered
	}
	if len(events) > limit {
		events = events[len(events)-limit:]
	}
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	writeData(w, http.StatusOK, map[string]interface{}{"events": events})
}

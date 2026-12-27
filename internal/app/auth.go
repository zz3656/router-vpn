package app

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"router-vpn/internal/auth"
	"strconv"
	"strings"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/store"
	"router-vpn/internal/throttle"
)

const sessionCookie = "rv_session"

type adminSession struct {
	Token    string
	Username string
	CSRF     string
	Expires  time.Time
}

func (a *App) loginLimits() *throttle.Limiter {
	a.limiterOnce.Do(func() {
		if a.limiter == nil {
			a.limiter = throttle.NewLimiter(loginLockPath)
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
	if a.frozen.Load() {
		return
	}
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
	if !a.eventsDirty || a.frozen.Load() {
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
			api.WriteAPIError(w, http.StatusUnauthorized, "auth.unauthenticated", "未登录")
			return
		}
		if a.setupPending() && !setupAllowedRequest(r.Method, r.URL.Path) {
			api.WriteAPIError(w, http.StatusConflict, "auth.setup_pending", "请先完成首次设置向导")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			csrf := r.Header.Get("X-CSRF-Token")
			if subtle.ConstantTimeCompare([]byte(csrf), []byte(s.CSRF)) != 1 {
				api.WriteAPIError(w, http.StatusForbidden, "auth.csrf", "CSRF 校验失败")
				return
			}
		}
		next(w, r)
	}
}

// rejectLoginLocked 统一处理登录失败（含两步验证码错误）：记录事件、累计 IP 与
// 账号失败次数，并按锁定状态响应 401 或 429。调用前必须持有 a.mu；函数返回前已释放。
func (a *App) rejectLoginLocked(w http.ResponseWriter, ip, username, userKey string, limits *throttle.Limiter, now time.Time, eventMsg, code, message string) {
	a.appendEventLockedC("warn", "auth", eventMsg, "remote="+ip)
	a.mu.Unlock()
	lockedIP := limits.Fail(throttle.IPKey(ip), now, throttle.LoginFailureLimit, throttle.LoginFailureWindow, throttle.LoginLockoutPeriod)
	lockedUser := limits.Fail(userKey, now, throttle.AccountFailureLimit, throttle.AccountFailureWindow, throttle.AccountLockoutPeriod)
	if lockedIP {
		a.appendEventC("warn", "auth", "登录失败次数过多，暂时拒绝客户端 "+ip, "remote="+ip)
		w.Header().Set("Retry-After", strconv.Itoa(int(throttle.LoginLockoutPeriod/time.Second)))
		api.WriteAPIError(w, http.StatusTooManyRequests, "auth.locked", "登录失败次数过多，请 5 分钟后再试")
		return
	}
	if lockedUser {
		a.appendEventC("warn", "auth", "账号 "+username+" 登录失败次数过多，暂时锁定该账号", "user="+username)
		w.Header().Set("Retry-After", strconv.Itoa(int(throttle.AccountLockoutPeriod/time.Second)))
		api.WriteAPIError(w, http.StatusTooManyRequests, "auth.locked", "该账号登录失败次数过多，请 15 分钟后再试")
		return
	}
	api.WriteAPIError(w, http.StatusUnauthorized, code, message)
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		api.WriteAPIError(w, http.StatusBadRequest, "auth.bad_json", "请求格式错误")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if !auth.ValidLoginUsername(req.Username) {
		// 用户名会写进日志和事件：形状不对直接拒绝，不落事件（防日志注入与事件膨胀）。
		api.WriteAPIError(w, http.StatusUnauthorized, "auth.invalid_credentials", "用户名或密码错误")
		return
	}
	ip := api.ClientIP(r)
	now := time.Now()
	limits := a.loginLimits()
	userKey := throttle.UserKey(req.Username)
	if allowed, wait := limits.Allow(throttle.IPKey(ip), now); !allowed {
		retryAfter := int(wait/time.Second) + 1
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		api.WriteAPIError(w, http.StatusTooManyRequests, "auth.locked", fmt.Sprintf("登录失败次数过多，请在 %d 秒后重试", retryAfter))
		return
	}
	if allowed, wait := limits.Allow(userKey, now); !allowed {
		// 账号维度锁定：换 IP 也救不了，必须等锁定过期。
		retryAfter := int(wait/time.Second) + 1
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		api.WriteAPIError(w, http.StatusTooManyRequests, "auth.locked", fmt.Sprintf("该账号登录失败次数过多，请在 %d 秒后重试", retryAfter))
		return
	}
	a.mu.Lock()
	adminUser := a.State.AdminUser
	ok := subtle.ConstantTimeCompare([]byte(req.Username), []byte(adminUser)) == 1 &&
		adminPasswordMatches(a.State, req.Password)
	if !ok {
		a.rejectLoginLocked(w, ip, req.Username, userKey, limits, now,
			"管理员登录失败："+req.Username, "auth.invalid_credentials", "用户名或密码错误")
		return
	}
	totpEnabled := a.State.AdminTOTPSecret != ""
	totpStep := int64(0)
	if totpEnabled {
		if totpLoginCodeRequired(req.TOTPCode) {
			// 密码正确但尚未提交验证码：提示前端展开验证码输入框，不计失败次数。
			a.mu.Unlock()
			api.WriteAPIError(w, http.StatusUnauthorized, "auth.totp_required", "请输入两步验证码")
			return
		}
		step, valid := auth.VerifyTOTP(a.State.AdminTOTPSecret, req.TOTPCode, now, a.State.AdminTOTPLastStep)
		if !valid {
			a.rejectLoginLocked(w, ip, req.Username, userKey, limits, now,
				"管理员登录两步验证失败", "auth.invalid_totp", "两步验证码错误或已过期")
			return
		}
		totpStep = step
	}
	limits.Clear(throttle.IPKey(ip))
	limits.Clear(userKey)
	stateDirty := false
	if totpEnabled {
		// 记录已使用的时间步，同一验证码不能再次登录（防重放）。
		a.State.AdminTOTPLastStep = totpStep
		stateDirty = true
	}
	if auth.PasswordNeedsUpgrade(a.State.AdminPasswordHash) {
		// 旧哈希（加盐单次 SHA-256 或迭代次数偏低）在登录成功后顺手升级。
		setAdminPassword(&a.State, req.Password)
		stateDirty = true
	}
	if stateDirty {
		if err := a.saveLocked(); err != nil {
			log.Printf("admin login state save warning: %v", err)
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
		api.WriteAPIError(w, http.StatusInternalServerError, "auth.session", "无法创建会话")
		return
	}
	csrf, err := randomToken(24)
	if err != nil {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusInternalServerError, "auth.session", "无法创建会话")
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
		Secure:   api.IsHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   12 * 60 * 60,
	})
	a.mu.Lock()
	setupCompleted := a.State.SetupDone || a.State.Schema < 10
	a.mu.Unlock()
	api.WriteData(w, http.StatusOK, map[string]interface{}{"user": adminUser, "csrf": csrf, "setup_completed": setupCompleted})
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		a.mu.Lock()
		delete(a.sessions, cookie.Value)
		a.appendEventLockedC("info", "auth", "管理员退出登录", "user="+a.State.AdminUser+" remote="+api.ClientIP(r))
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   api.IsHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	api.WriteData(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	s, ok := a.currentSession(r)
	if !ok {
		api.WriteAPIError(w, http.StatusUnauthorized, "auth.unauthenticated", "未登录")
		return
	}
	a.mu.Lock()
	setupCompleted := a.State.SetupDone || a.State.Schema < 10
	a.mu.Unlock()
	api.WriteData(w, http.StatusOK, map[string]interface{}{"user": s.Username, "csrf": s.CSRF, "setup_completed": setupCompleted})
}

func (a *App) handleAdminPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		api.WriteAPIError(w, http.StatusBadRequest, "auth.bad_json", "请求格式错误")
		return
	}
	if !domain.ValidPassword(req.NewPassword) {
		api.WriteAPIError(w, http.StatusBadRequest, "auth.password", "新密码长度 4-64，且不能含空白、引号或反斜杠")
		return
	}
	s, _ := a.currentSession(r)
	// 全程不写 HTTP 响应：慢客户端会把 a.mu 拖住（Phase 3b）。
	a.mu.Lock()
	if !adminPasswordMatches(a.State, req.OldPassword) {
		a.appendEventLockedC("warn", "auth", "修改管理员密码失败", "user="+a.State.AdminUser+" remote="+api.ClientIP(r))
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "auth.wrong_password", "当前密码错误")
		return
	}
	prevHash, prevPlain, prevInitial := a.State.AdminPasswordHash, a.State.AdminPassword, a.State.InitialPassword
	setAdminPassword(&a.State, req.NewPassword)
	a.State.InitialPassword = false
	if err := a.saveLocked(); err != nil {
		a.State.AdminPasswordHash, a.State.AdminPassword, a.State.InitialPassword = prevHash, prevPlain, prevInitial
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusInternalServerError, "auth.save", "保存失败")
		return
	}
	keepToken := ""
	if s != nil {
		keepToken = s.Token
	}
	a.revokeOtherSessionsLocked(keepToken)
	a.appendEventLockedC("info", "auth", "管理员修改密码", "user="+a.State.AdminUser+" remote="+api.ClientIP(r))
	a.mu.Unlock()
	api.WriteData(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleAdminUsername(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := api.DecodeJSONBody(w, r, &req); err != nil {
		api.WriteErr(w, err)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if !domain.UsernameRE.MatchString(req.Username) {
		api.WriteAPIError(w, http.StatusBadRequest, "auth.invalid_username", "用户名需为 2-32 位字母、数字、下划线、点或短横线")
		return
	}
	s, ok := a.currentSession(r)
	if !ok || s == nil {
		api.WriteAPIError(w, http.StatusUnauthorized, "auth.unauthenticated", "未登录")
		return
	}
	// 全程不写 HTTP 响应：慢客户端会把 a.mu 拖住（Phase 3b）。
	a.mu.Lock()
	if !adminPasswordMatches(a.State, req.Password) {
		a.appendEventLockedC("warn", "auth", "修改管理员用户名失败", "user="+a.State.AdminUser+" remote="+api.ClientIP(r))
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "auth.wrong_password", "当前密码错误")
		return
	}
	oldUser := a.State.AdminUser
	if req.Username == oldUser {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "auth.same_username", "新用户名与当前用户名相同")
		return
	}
	a.State.AdminUser = req.Username
	if err := a.saveLocked(); err != nil {
		a.State.AdminUser = oldUser
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusInternalServerError, "auth.save", "保存失败")
		return
	}
	if cur, ok := a.sessions[s.Token]; ok {
		cur.Username = req.Username
	}
	a.revokeOtherSessionsLocked(s.Token)
	a.appendEventLockedC("info", "auth", "管理员修改登录用户名", "from="+oldUser+" to="+req.Username+" remote="+api.ClientIP(r))
	a.mu.Unlock()
	// 新用户名此前可能因他人误试而被账号维度限速，密码已校验通过则清零。
	a.loginLimits().Clear(throttle.UserKey(req.Username))
	api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "user": req.Username})
}

func (a *App) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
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
	api.WriteData(w, http.StatusOK, map[string]interface{}{"events": events})
}

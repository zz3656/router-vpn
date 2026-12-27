package app

// auth_login_token.go：管理员单次登录令牌（P3 #9）。
// 已登录管理员再次输入当前密码后生成一个 5 分钟有效、仅可使用一次的随机令牌，
// 用于在另一台设备/浏览器免密登录，而无需把管理员密码交给对方。
// 令牌只存 SHA-256 摘要于内存（不落盘、不写事件日志），使用一次即作废；
// 面板重启、退出登录、修改密码/用户名、开启/关闭 2FA、恢复备份后也会失效。

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/throttle"
)

const (
	// loginTokenTTL 是单次登录令牌的有效期。
	loginTokenTTL = 5 * time.Minute
	// adminSessionTTL 是管理员登录会话的有效期（密码登录与令牌登录共用）。
	adminSessionTTL = 12 * time.Hour
)

func loginTokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// clearLoginTokenLocked 作废当前待使用的单次登录令牌（调用方持有 a.mu）。
func (a *App) clearLoginTokenLocked() {
	a.loginTokenHash = ""
	a.loginTokenExp = time.Time{}
}

// issueAdminSessionLocked 清理过期会话并创建一个新的管理员会话（调用方持有 a.mu）。
func (a *App) issueAdminSessionLocked(now time.Time, username string) (*adminSession, error) {
	for token, old := range a.sessions {
		if now.After(old.Expires) {
			delete(a.sessions, token)
		}
	}
	token, err := randomToken(32)
	if err != nil {
		return nil, err
	}
	csrf, err := randomToken(24)
	if err != nil {
		return nil, err
	}
	if a.sessions == nil {
		a.sessions = make(map[string]*adminSession)
	}
	s := &adminSession{
		Token:    token,
		Username: username,
		CSRF:     csrf,
		Expires:  now.Add(adminSessionTTL),
	}
	a.sessions[token] = s
	return s, nil
}

func setAdminSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   api.IsHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(adminSessionTTL / time.Second),
	})
}

// handleLoginTokenCreate 是 POST /api/auth/login-token：已登录（withSession 校验会话
// 与 CSRF）并再次校验当前管理员密码后生成新的单次登录令牌；重复生成会覆盖旧令牌。
func (a *App) handleLoginTokenCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := api.DecodeJSONBody(w, r, &req); err != nil {
		api.WriteErr(w, err)
		return
	}
	remote := api.ClientIP(r)
	a.mu.Lock()
	if !adminPasswordMatches(a.State, req.Password) {
		a.appendEventLockedC("warn", "auth", "生成管理员单次登录令牌失败：密码错误",
			"user="+a.State.AdminUser+" remote="+remote)
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "auth.wrong_password", "当前密码错误")
		return
	}
	token, err := randomToken(32)
	if err != nil {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusInternalServerError, "auth.login_token", "无法生成单次登录令牌")
		return
	}
	now := time.Now()
	expiry := now.Add(loginTokenTTL)
	a.loginTokenHash = loginTokenDigest(token)
	a.loginTokenExp = expiry
	a.appendEventLockedC("info", "auth", "生成管理员单次登录令牌",
		"user="+a.State.AdminUser+" remote="+remote)
	a.mu.Unlock()

	w.Header().Set("Cache-Control", "no-store")
	api.WriteData(w, http.StatusOK, map[string]interface{}{
		"token":       token,
		"expires_at":  expiry.Format(time.RFC3339),
		"ttl_seconds": int(loginTokenTTL / time.Second),
	})
}

// handleLoginTokenConsume 是 POST /api/auth/login-token/consume：公开登录端点
// （与 /api/auth/login 一样受安全入口门禁保护，不走会话/CSRF）。令牌匹配即消费，
// 后续即使创建会话失败也不会再次可用；失败按独立 IP 维度限速。
func (a *App) handleLoginTokenConsume(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Token string `json:"token"`
	}
	if err := api.DecodeJSONBody(w, r, &req); err != nil {
		api.WriteErr(w, err)
		return
	}
	token := strings.TrimSpace(req.Token)
	ip := api.ClientIP(r)
	now := time.Now()
	limits := a.loginLimits()
	key := throttle.LoginTokenKey(ip)
	if allowed, wait := limits.Allow(key, now); !allowed {
		retryAfter := int(wait/time.Second) + 1
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		api.WriteAPIError(w, http.StatusTooManyRequests, "auth.locked", fmt.Sprintf("登录令牌尝试次数过多，请在 %d 秒后重试", retryAfter))
		return
	}

	var issued *adminSession
	var username string
	setupCompleted := false
	matched := false
	a.mu.Lock()
	if a.loginTokenHash != "" {
		if !now.Before(a.loginTokenExp) {
			a.clearLoginTokenLocked()
		} else if token != "" && len(token) <= 512 &&
			subtle.ConstantTimeCompare([]byte(loginTokenDigest(token)), []byte(a.loginTokenHash)) == 1 {
			matched = true
			// 先消费令牌再创建会话：无论后续成功与否，同一令牌都不能再用。
			a.clearLoginTokenLocked()
			s, err := a.issueAdminSessionLocked(now, a.State.AdminUser)
			if err != nil {
				a.mu.Unlock()
				api.WriteAPIError(w, http.StatusInternalServerError, "auth.session", "无法创建会话")
				return
			}
			issued = s
			username = s.Username
			setupCompleted = a.State.SetupDone || a.State.Schema < 10
			a.appendEventLockedC("info", "auth", "管理员通过单次登录令牌登录",
				"user="+username+" remote="+ip)
		}
	}
	if !matched {
		a.appendEventLockedC("warn", "auth", "单次登录令牌登录失败", "remote="+ip)
	}
	a.mu.Unlock()

	if issued == nil {
		locked := limits.Fail(key, now, throttle.LoginFailureLimit, throttle.LoginFailureWindow, throttle.LoginLockoutPeriod)
		if locked {
			a.appendEventC("warn", "auth", "登录令牌失败次数过多，暂时拒绝客户端 "+ip, "remote="+ip)
			w.Header().Set("Retry-After", strconv.Itoa(int(throttle.LoginLockoutPeriod/time.Second)))
			api.WriteAPIError(w, http.StatusTooManyRequests, "auth.locked", "登录令牌尝试次数过多，请 5 分钟后再试")
			return
		}
		api.WriteAPIError(w, http.StatusUnauthorized, "auth.invalid_token", "单次登录令牌无效或已过期")
		return
	}
	limits.Clear(key)
	limits.Clear(throttle.IPKey(ip))
	setAdminSessionCookie(w, r, issued.Token)
	api.WriteData(w, http.StatusOK, map[string]interface{}{
		"user":            username,
		"csrf":            issued.CSRF,
		"setup_completed": setupCompleted,
	})
}

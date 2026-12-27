package app

// auth_totp.go：管理员两步验证（TOTP）的绑定 / 开启 / 关闭接口。
// 所有接口都要求已登录（withSession 负责会话与 CSRF），且开启与关闭都要再次
// 校验当前管理员密码，避免仅有会话者直接劫持两步验证设置。

import (
	"net/http"
	"router-vpn/internal/auth"
	"strings"
	"time"

	"router-vpn/internal/api"
)

const (
	// 绑定中的临时密钥保留 10 分钟；超时或重启后需要重新生成。
	totpPendingTTL = 10 * time.Minute
	// 同一绑定最多允许输错 5 次验证码，超过后废弃 pending 密钥。
	totpPendingMaxFailures = 5
)

// revokeOtherSessionsLocked 结束除 keepToken 以外的所有管理员会话（调用方持有 a.mu）。
func (a *App) revokeOtherSessionsLocked(keepToken string) {
	for token := range a.sessions {
		if token != keepToken {
			delete(a.sessions, token)
		}
	}
}

func (a *App) clearTOTPPendingLocked() {
	a.totpPendingSecret = ""
	a.totpPendingToken = ""
	a.totpPendingAt = time.Time{}
	a.totpPendingFails = 0
}

func (a *App) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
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
	sessionToken := ""
	if s, ok := a.currentSession(r); ok {
		sessionToken = s.Token
	}

	a.mu.Lock()
	if a.State.AdminTOTPSecret != "" {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusConflict, "auth.totp_already_enabled", "两步验证已开启，请先关闭再重新绑定")
		return
	}
	if !adminPasswordMatches(a.State, req.Password) {
		a.appendEventLockedC("warn", "auth", "生成管理员两步验证绑定密钥失败：密码错误",
			"user="+a.State.AdminUser+" remote="+api.ClientIP(r))
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "auth.wrong_password", "当前密码错误")
		return
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusInternalServerError, "auth.totp_generate", "无法生成两步验证密钥")
		return
	}
	account := a.State.AdminUser
	a.totpPendingSecret = secret
	a.totpPendingToken = sessionToken
	a.totpPendingAt = time.Now()
	a.totpPendingFails = 0
	a.appendEventLockedC("info", "auth", "生成管理员两步验证绑定密钥",
		"user="+account+" remote="+api.ClientIP(r))
	a.mu.Unlock()

	w.Header().Set("Cache-Control", "no-store")
	api.WriteData(w, http.StatusOK, map[string]interface{}{
		"secret":      secret,
		"otpauth_uri": auth.ProvisioningURI(account, secret),
		"account":     account,
		"issuer":      auth.Issuer,
		"period":      auth.Period,
		"digits":      auth.Digits,
	})
}

func (a *App) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := api.DecodeJSONBody(w, r, &req); err != nil {
		api.WriteErr(w, err)
		return
	}
	sessionToken := ""
	if s, ok := a.currentSession(r); ok {
		sessionToken = s.Token
	}

	a.mu.Lock()
	if a.State.AdminTOTPSecret != "" {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusConflict, "auth.totp_already_enabled", "两步验证已开启，请先关闭再重新绑定")
		return
	}
	now := time.Now()
	pendingAge := now.Sub(a.totpPendingAt)
	pendingExpired := a.totpPendingSecret == "" || a.totpPendingAt.IsZero() ||
		pendingAge > totpPendingTTL || pendingAge < -time.Minute
	if pendingExpired || a.totpPendingToken != sessionToken {
		// 只有真正过期的 pending 才清理；别的会话试探不应打断当前绑定会话。
		if pendingExpired {
			a.clearTOTPPendingLocked()
		}
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusConflict, "auth.totp_setup_expired", "绑定已过期，请重新生成密钥")
		return
	}
	step, ok := auth.VerifyTOTP(a.totpPendingSecret, req.Code, now, 0)
	if !ok {
		a.totpPendingFails++
		if a.totpPendingFails >= totpPendingMaxFailures {
			a.clearTOTPPendingLocked()
			a.mu.Unlock()
			api.WriteAPIError(w, http.StatusBadRequest, "auth.totp_setup_failed", "验证码错误次数过多，请重新生成密钥")
			return
		}
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "auth.invalid_totp", "验证码错误或已过期")
		return
	}
	prevSecret, prevLast := a.State.AdminTOTPSecret, a.State.AdminTOTPLastStep
	a.State.AdminTOTPSecret = a.totpPendingSecret
	a.State.AdminTOTPLastStep = step
	if err := a.saveLocked(); err != nil {
		a.State.AdminTOTPSecret, a.State.AdminTOTPLastStep = prevSecret, prevLast
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusInternalServerError, "auth.totp_save", "保存失败")
		return
	}
	a.clearTOTPPendingLocked()
	a.revokeOtherSessionsLocked(sessionToken)
	a.clearLoginTokenLocked()
	user := a.State.AdminUser
	a.appendEventLockedC("info", "auth", "开启管理员两步验证",
		"user="+user+" remote="+api.ClientIP(r))
	a.mu.Unlock()
	api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "totp_enabled": true})
}

func (a *App) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := api.DecodeJSONBody(w, r, &req); err != nil {
		api.WriteErr(w, err)
		return
	}
	sessionToken := ""
	if s, ok := a.currentSession(r); ok {
		sessionToken = s.Token
	}

	a.mu.Lock()
	if a.State.AdminTOTPSecret == "" {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusConflict, "auth.totp_not_enabled", "两步验证当前未开启")
		return
	}
	user := a.State.AdminUser
	remote := api.ClientIP(r)
	if !adminPasswordMatches(a.State, req.Password) {
		a.appendEventLockedC("warn", "auth", "关闭管理员两步验证失败：密码错误",
			"user="+user+" remote="+remote)
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "auth.wrong_password", "当前密码错误")
		return
	}
	// lastStep-1：允许直接使用刚登录用过的当前验证码（关闭仍要求密码）。
	now := time.Now()
	if _, ok := auth.VerifyTOTP(a.State.AdminTOTPSecret, req.Code, now, a.State.AdminTOTPLastStep-1); !ok {
		a.appendEventLockedC("warn", "auth", "关闭管理员两步验证失败：验证码错误",
			"user="+user+" remote="+remote)
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "auth.invalid_totp", "验证码错误或已过期")
		return
	}
	prevSecret, prevLast := a.State.AdminTOTPSecret, a.State.AdminTOTPLastStep
	a.State.AdminTOTPSecret, a.State.AdminTOTPLastStep = "", 0
	if err := a.saveLocked(); err != nil {
		a.State.AdminTOTPSecret, a.State.AdminTOTPLastStep = prevSecret, prevLast
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusInternalServerError, "auth.totp_save", "保存失败")
		return
	}
	a.clearTOTPPendingLocked()
	a.revokeOtherSessionsLocked(sessionToken)
	a.clearLoginTokenLocked()
	a.appendEventLockedC("info", "auth", "关闭管理员两步验证",
		"user="+user+" remote="+remote)
	a.mu.Unlock()
	api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "totp_enabled": false})
}

// totpLoginCodeRequired 供登录流程判断请求里的验证码是否为空。
func totpLoginCodeRequired(code string) bool {
	return strings.TrimSpace(code) == ""
}

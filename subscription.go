package main

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
)

// 订阅链接（Phase 5a）：每个用户可以生成一条私密链接 /s/<token>，客户端/用户
// 拿它能直接取到自己的协议配置（OpenVPN / WireGuard / L2TP 参数），不需要登录面板。
// 令牌可随时轮换或吊销，失效后同一地址立刻 404。
const (
	loginKeySubPrefix  = "sub:"
	subBadTokenLimit   = 30
	subBadTokenWindow  = 10 * time.Minute
	subBadTokenLockout = 10 * time.Minute
)

var subTokenRE = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

// setSubscriptionToken 为用户生成/轮换（非空）或吊销（空串）订阅令牌。只改 state
// 与落盘，没有系统副作用。
func (a *App) setSubscriptionToken(username, token string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.State.Users {
		if a.State.Users[i].Username != username {
			continue
		}
		prev := a.State.Users[i].SubToken
		a.State.Users[i].SubToken = token
		if err := a.saveLocked(); err != nil {
			a.State.Users[i].SubToken = prev
			return api.AsInternal("user.save", err)
		}
		return nil
	}
	return api.NotFound("user.not_found", "用户不存在")
}

// handleUserSubscription 服务 POST /api/users/{name}/subscription（生成/轮换）与
// DELETE（吊销）。返回的 sub_token 只在这一次响应里出现，之后不再随任何 DTO 下发。
func (a *App) handleUserSubscription(w http.ResponseWriter, r *http.Request, name string) {
	switch r.Method {
	case http.MethodPost:
		token, err := randomToken(24)
		if err != nil {
			api.WriteErr(w, api.AsInternal("user.subscription", err))
			return
		}
		if err := a.setSubscriptionToken(name, token); err != nil {
			api.WriteErr(w, err)
			return
		}
		a.appendEventC("info", "user", "生成用户订阅令牌："+name, "user="+name)
		api.WriteData(w, http.StatusOK, map[string]interface{}{"sub_token": token, "sub_path": "/s/" + token})
	case http.MethodDelete:
		if err := a.setSubscriptionToken(name, ""); err != nil {
			api.WriteErr(w, err)
			return
		}
		a.appendEventC("info", "user", "吊销用户订阅令牌："+name, "user="+name)
		w.WriteHeader(http.StatusNoContent)
	default:
		api.WriteMethodNotAllowed(w, http.MethodPost, http.MethodDelete)
	}
}

// subscriptionL2TP 是订阅里给的 L2TP/IPsec 拨号参数（客户端需要手工填写）。
type subscriptionL2TP struct {
	Server   string `json:"server"`
	Port     int    `json:"port"`
	PSK      string `json:"psk"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// subscriptionPayload 是 GET /s/<token> 的响应（公开端点，不走 {"data": …} 信封）。
type subscriptionPayload struct {
	Username  string            `json:"username"`
	Generated string            `json:"generated_at"`
	OpenVPN   string            `json:"openvpn,omitempty"`
	WireGuard string            `json:"wireguard,omitempty"`
	L2TP      *subscriptionL2TP `json:"l2tp,omitempty"`
	Errors    map[string]string `json:"errors,omitempty"`
}

// handleSubscriptionPublic 服务 GET /s/<token>。令牌无效、用户被停用或已吊销一律
// 回 404（不区分原因，避免枚举）；无效令牌按 IP 限速，防止拿订阅端点当 oracle。
func (a *App) handleSubscriptionPublic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	token := strings.TrimPrefix(r.URL.Path, "/s/")
	ip := api.ClientIP(r)
	now := time.Now()
	limits := a.loginLimits()
	limKey := loginKeySubPrefix + ip
	if allowed, _ := limits.allowKey(limKey, now); !allowed {
		api.WriteAPIError(w, http.StatusNotFound, "subscription.not_found", "订阅不存在")
		return
	}
	var user domain.User
	found := false
	if subTokenRE.MatchString(token) {
		st := a.snapshot()
		for _, u := range st.Users {
			if u.SubToken != "" && subtle.ConstantTimeCompare([]byte(u.SubToken), []byte(token)) == 1 {
				user = u
				found = true
				break
			}
		}
	}
	if !found {
		limits.failKey(limKey, now, subBadTokenLimit, subBadTokenWindow, subBadTokenLockout)
		api.WriteAPIError(w, http.StatusNotFound, "subscription.not_found", "订阅不存在")
		return
	}
	if !user.Enabled {
		// 停用的账号（配额用尽/余额不足/管理员停用）订阅同样停用。
		api.WriteAPIError(w, http.StatusNotFound, "subscription.not_found", "订阅不存在")
		return
	}
	limits.clearKey(limKey)

	st := a.snapshot()
	payload := subscriptionPayload{Username: user.Username, Generated: now.Format(time.RFC3339)}
	if user.AllowsService("openvpn") {
		cfg, err := openVPNClientConfig(st.PublicHost, domain.OpenVPNPortOf(st), user, st.OpenVPNAdvanced)
		if err != nil {
			payload.setError("openvpn", "OpenVPN 配置暂不可用（证书或密钥尚未生成）")
		} else {
			payload.OpenVPN = cfg
		}
	}
	if user.AllowsService("wireguard") && strings.TrimSpace(user.WGPrivateKey) != "" {
		payload.WireGuard = wireGuardClientConfig(st.PublicHost, domain.WireGuardPortOf(st), st.WGServerPublicKey, user, st.DNS, st.WireGuardAdvanced)
	}
	if user.AllowsService("l2tp") {
		payload.L2TP = &subscriptionL2TP{
			Server: st.PublicHost, Port: domain.L2TPPortOf(st), PSK: domain.UserL2TPPSK(user, st),
			Username: user.Username, Password: user.Password,
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(payload)
}

func (p *subscriptionPayload) setError(proto, msg string) {
	if p.Errors == nil {
		p.Errors = map[string]string{}
	}
	p.Errors[proto] = msg
}

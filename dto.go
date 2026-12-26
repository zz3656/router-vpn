package main

import (
	"net/http"
	"strings"

	"router-vpn/internal/domain"
)

// DTO 脱敏
//
// state.json 里的 User 带着全套秘密：明文口令、个人 L2TP PSK、WireGuard 私钥与
// 预共享密钥、每用户 OpenVPN CA 私钥和客户端私钥。这些字段只属于服务端：认证要
// 用、配置渲染要用，但没有任何理由随列表或详情响应发给浏览器。
//
// 改造前 GET /api/users 直接把 []User 序列化出去（还会把全局 PSK 填进空字段），
// 面板上任何一次刷新都把全部账号的凭据写进 DOM 和浏览器内存；前端只用到了其中
// 的密码和 PSK 两个字段。现在：
//
//   - 列表与详情一律走 userDTO（不含任何秘密）；
//   - 凭据只在管理员点「显示/复制」时走 GET /api/users/{name}/credentials，
//     每次读取都写一条 audit 事件；
//   - 全局兼容 PSK 同理走 GET /api/settings/l2tp-psk，不再混在 /api/status 与
//     /api/settings 里（那两个端点每 2 秒被轮询一次）。
//
// 新增字段时先问：它是秘密吗？是就放进 credentials 端点，不要放进 DTO。

// userDTO 是用户对象对外的唯一形状。字段与 User 的公开部分一一对应，
// 秘密字段（Password / L2TPPSK / WGPrivateKey / WGPreSharedKey / OVPNCAKey /
// OVPNClientKey）、证书正文和内部记账游标（ChargedCents）都不在这里。
type userDTO struct {
	Username    string `json:"username"`
	Note        string `json:"note,omitempty"`
	Enabled     bool   `json:"enabled"`
	WGPublicKey string `json:"wg_public_key"`
	WGAddress   string `json:"wg_address"`
	L2TPAddress string `json:"l2tp_address"`
	CreatedAt   string `json:"created_at"`

	QuotaBytes      int64  `json:"quota_bytes,omitempty"`
	CycleMode       string `json:"cycle_mode,omitempty"`
	CycleDays       int    `json:"cycle_days,omitempty"`
	CycleAnchor     string `json:"cycle_anchor,omitempty"`
	UploadKbps      int    `json:"upload_kbps,omitempty"`
	DownloadKbps    int    `json:"download_kbps,omitempty"`
	PricePerGBCents int64  `json:"price_per_gb_cents,omitempty"`
	BalanceCents    int64  `json:"balance_cents,omitempty"`
	DisabledReason  string `json:"disabled_reason,omitempty"`
	BillingRuleID   string `json:"billing_rule_id,omitempty"`

	AllowedServices []string `json:"allowed_services,omitempty"`
	MaxSessions     int      `json:"max_sessions,omitempty"`

	// HasL2TPPSK 只说明「这个账号有个人 PSK」，不含内容：前端据此提示文案，
	// 真要看内容仍然得走 credentials 端点。
	HasL2TPPSK bool `json:"has_l2tp_psk"`
	// HasSubscription 只说明已生成订阅令牌，令牌本身不入 DTO。
	HasSubscription bool `json:"has_subscription,omitempty"`
}

func toUserDTO(u domain.User) userDTO {
	return userDTO{
		Username:        u.Username,
		Note:            u.Note,
		Enabled:         u.Enabled,
		WGPublicKey:     u.WGPublicKey,
		WGAddress:       u.WGAddress,
		L2TPAddress:     u.L2TPAddress,
		CreatedAt:       u.CreatedAt,
		QuotaBytes:      u.QuotaBytes,
		CycleMode:       u.CycleMode,
		CycleDays:       u.CycleDays,
		CycleAnchor:     u.CycleAnchor,
		UploadKbps:      u.UploadKbps,
		DownloadKbps:    u.DownloadKbps,
		PricePerGBCents: u.PricePerGBCents,
		BalanceCents:    u.BalanceCents,
		DisabledReason:  u.DisabledReason,
		BillingRuleID:   u.BillingRuleID,
		AllowedServices: append([]string(nil), u.AllowedServices...),
		MaxSessions:     u.MaxSessions,
		HasL2TPPSK:      strings.TrimSpace(u.L2TPPSK) != "",
		HasSubscription: strings.TrimSpace(u.SubToken) != "",
	}
}

func toUserDTOs(users []domain.User) []userDTO {
	out := make([]userDTO, 0, len(users))
	for _, u := range users {
		out = append(out, toUserDTO(u))
	}
	return out
}

// userCredentials 是 GET /api/users/{name}/credentials 的响应：只有管理员主动
// 索取时才发出，且每次都留审计事件。L2TPPSK 是「生效值」——个人 PSK 优先，
// 没有个人 PSK 的老账号回落到全局兼容 PSK，L2TPPSKSource 说明它来自哪里。
type userCredentials struct {
	Username      string `json:"username"`
	Password      string `json:"password"`
	L2TPPSK       string `json:"l2tp_psk"`
	L2TPPSKSource string `json:"l2tp_psk_source"` // user | global | none
}

// l2tpPSKSource 描述生效 PSK 的来源，供凭据端点与审计文案使用。
func l2tpPSKSource(u domain.User, st domain.State) string {
	if strings.TrimSpace(u.L2TPPSK) != "" {
		return "user"
	}
	if strings.TrimSpace(st.L2TPPSK) != "" {
		return "global"
	}
	return "none"
}

// handleSettingsPSK 按需返回全局 L2TP 兼容 PSK（没有个人 PSK 的老账号用它拨号）。
// 之所以单独开一个端点：/api/status 与 /api/settings 每 2 秒被轮询一次，秘密
// 不该跟着轮询走。每次读取写一条 audit 事件。
func (a *App) handleSettingsPSK(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	a.mu.Lock()
	psk := a.State.L2TPPSK
	a.mu.Unlock()
	a.appendEventC("info", "audit", "导出凭据：全局 L2TP 兼容 PSK", "kind=l2tp_psk ip="+clientIP(r))
	writeData(w, http.StatusOK, map[string]interface{}{"l2tp_psk": psk})
}

// Package domain 是 RouterVPN 的纯模型与规则：State / User / BillingRule / Event、
// 三个协议的高级参数结构，以及不触碰文件、进程、网络的纯计算（校验、计费周期与
// 费用换算、地址池分配、端口取值）。任何系统副作用都属于 internal/sysops 或 main。
package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	OpenVPNPort          = 1194
	DefaultOpenVPNPort   = 1194
	WireGuardPort        = 51820
	DefaultWireGuardPort = 51820
	L2TPPort             = 1701
	DefaultL2TPPort      = 1701
)

func OpenVPNPortOf(st State) int {
	if st.OpenVPNPort >= 1 && st.OpenVPNPort <= 65535 {
		return st.OpenVPNPort
	}
	return DefaultOpenVPNPort
}

func L2TPPortOf(st State) int {
	if st.L2TPPort >= 1 && st.L2TPPort <= 65535 {
		return st.L2TPPort
	}
	return DefaultL2TPPort
}

func OpenVPNLZOOf(st State) bool {
	if st.OpenVPNLZO == nil {
		return true
	}
	return *st.OpenVPNLZO
}

func WireGuardPortOf(st State) int {
	if st.WireGuardPort >= 1 && st.WireGuardPort <= 65535 {
		return st.WireGuardPort
	}
	return DefaultWireGuardPort
}

func PanelPortOf(st State) int {
	if st.PanelPort >= 1 && st.PanelPort <= 65535 {
		return st.PanelPort
	}
	return 8080
}

var UsernameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]{2,32}$`)

var VPNServices = []string{"openvpn", "l2tp", "wireguard"}

const MaxSessionsLimit = 100

func ValidateAllowedServices(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, errors.New("至少需要开通一个服务（OpenVPN / L2TP / WireGuard）")
	}
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		valid := false
		for _, svc := range VPNServices {
			if name == svc {
				valid = true
				break
			}
		}
		if !valid {
			return nil, fmt.Errorf("未知服务：%s（可用：openvpn、l2tp、wireguard）", raw)
		}
		seen[name] = true
	}
	if len(seen) == 0 {
		return nil, errors.New("至少需要开通一个服务（OpenVPN / L2TP / WireGuard）")
	}
	out := make([]string, 0, len(seen))
	for _, svc := range VPNServices {
		if seen[svc] {
			out = append(out, svc)
		}
	}
	return out, nil
}

func (u User) AllowsService(name string) bool {
	if len(u.AllowedServices) == 0 {
		return true
	}
	for _, svc := range u.AllowedServices {
		if svc == name {
			return true
		}
	}
	return false
}

func (u User) EffectiveServices() []string {
	if len(u.AllowedServices) == 0 {
		return append([]string(nil), VPNServices...)
	}
	return append([]string(nil), u.AllowedServices...)
}

func SameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type User struct {
	Username       string `json:"username"`
	Password       string `json:"password"`
	L2TPPSK        string `json:"l2tp_psk,omitempty"`
	Note           string `json:"note,omitempty"`
	Enabled        bool   `json:"enabled"`
	WGPrivateKey   string `json:"wg_private_key"`
	WGPublicKey    string `json:"wg_public_key"`
	WGPreSharedKey string `json:"wg_preshared_key"`
	WGAddress      string `json:"wg_address"`
	L2TPAddress    string `json:"l2tp_address"`
	CreatedAt      string `json:"created_at"`

	// Per-user OpenVPN PKI: each user has a personal CA that signs that
	// user's client certificate. The server trusts the union of all user CAs
	// (ca-bundle.crt) and requires a client certificate, so credentials are
	// per-user and revocable one by one.
	OVPNCACert     string `json:"ovpn_ca_cert,omitempty"`
	OVPNCAKey      string `json:"ovpn_ca_key,omitempty"`
	OVPNClientCert string `json:"ovpn_client_cert,omitempty"`
	OVPNClientKey  string `json:"ovpn_client_key,omitempty"`

	// Billing / traffic policy. Zero values keep existing users unlimited:
	// quota 0 = no cycle cap, upload/download 0 = no rate cap, price 0 = no
	// prepaid monetary billing. BalanceCents is maintained by admin recharge
	// and usage cost settlement; DisabledReason distinguishes automatic
	// billing suspension from a manual admin disable.
	QuotaBytes      int64  `json:"quota_bytes,omitempty"`
	CycleMode       string `json:"cycle_mode,omitempty"` // "month" (default) or "custom"
	CycleDays       int    `json:"cycle_days,omitempty"`
	CycleAnchor     string `json:"cycle_anchor,omitempty"` // YYYY-MM-DD local date
	UploadKbps      int    `json:"upload_kbps,omitempty"`
	DownloadKbps    int    `json:"download_kbps,omitempty"`
	PricePerGBCents int64  `json:"price_per_gb_cents,omitempty"`
	BalanceCents    int64  `json:"balance_cents,omitempty"`
	DisabledReason  string `json:"disabled_reason,omitempty"` // "quota" or "balance"
	BillingRuleID   string `json:"billing_rule_id,omitempty"`

	// ChargedCents records how much of each period's usage cost has already
	// been deducted from BalanceCents, keyed by period key. The marker moves
	// in the same atomic state.json write as the balance, so a crash can
	// neither lose a charge nor charge twice: usage.json holds the cost owed,
	// state.json holds the cost applied, and the difference is retried.
	ChargedCents map[string]int64 `json:"charged_cents,omitempty"`

	// SubToken 是订阅链接的私密令牌（/s/<token>，Phase 5a）：可随时轮换或吊销。
	// 它同样是凭据，不进 userDTO。
	SubToken string `json:"sub_token,omitempty"`

	// AllowedServices restricts which VPN protocols this account may use.
	// Empty means all services for legacy users; new accounts must choose at
	// least one. MaxSessions caps concurrent OpenVPN + L2TP dial sessions
	// (0 = legacy behaviour / no aggregate cap).
	AllowedServices []string `json:"allowed_services,omitempty"`
	MaxSessions     int      `json:"max_sessions,omitempty"`
}

type BillingRule struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	QuotaBytes      int64  `json:"quota_bytes,omitempty"`
	CycleMode       string `json:"cycle_mode,omitempty"` // "month" or "custom"
	CycleDays       int    `json:"cycle_days,omitempty"`
	UploadKbps      int    `json:"upload_kbps,omitempty"`
	DownloadKbps    int    `json:"download_kbps,omitempty"`
	PricePerGBCents int64  `json:"price_per_gb_cents,omitempty"`
	CreatedAt       string `json:"created_at,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

type State struct {
	Schema            int    `json:"schema"`
	AdminUser         string `json:"admin_user"`
	AdminPassword     string `json:"admin_password,omitempty"` // legacy plaintext; migrated to hash on load
	AdminPasswordHash string `json:"admin_password_hash,omitempty"`
	// 管理员 TOTP 两步验证（RFC 6238）：Base32 secret 与最近一次已使用的时间步，
	// 后者用于拒绝同一验证码重放。为空表示未开启。
	AdminTOTPSecret    string            `json:"admin_totp_secret,omitempty"`
	AdminTOTPLastStep  int64             `json:"admin_totp_last_step,omitempty"`
	PublicHost         string            `json:"public_host"`
	OpenVPNPort        int               `json:"openvpn_port,omitempty"`
	L2TPPort           int               `json:"l2tp_port,omitempty"`
	WireGuardPort      int               `json:"wireguard_port,omitempty"`
	PanelPort          int               `json:"panel_port,omitempty"`
	OpenVPNLZO         *bool             `json:"openvpn_lzo,omitempty"`
	OpenVPNAdvanced    OpenVPNAdvanced   `json:"openvpn_advanced,omitempty"`
	L2TPAdvanced       L2TPAdvanced      `json:"l2tp_advanced,omitempty"`
	WireGuardAdvanced  WireGuardAdvanced `json:"wireguard_advanced,omitempty"`
	DNS                []string          `json:"dns"`
	L2TPPSK            string            `json:"l2tp_psk"`
	WGServerPrivateKey string            `json:"wg_server_private_key"`
	WGServerPublicKey  string            `json:"wg_server_public_key"`
	WGNextIP           int               `json:"wg_next_ip"`
	L2TPNextIP         int               `json:"l2tp_next_ip"`
	OpenVPNPoolStart   string            `json:"openvpn_pool_start,omitempty"`
	OpenVPNPoolEnd     string            `json:"openvpn_pool_end,omitempty"`
	L2TPPoolStart      string            `json:"l2tp_pool_start,omitempty"`
	L2TPPoolEnd        string            `json:"l2tp_pool_end,omitempty"`
	WGPoolStart        string            `json:"wg_pool_start,omitempty"`
	WGPoolEnd          string            `json:"wg_pool_end,omitempty"`
	Users              []User            `json:"users"`
	BillingRules       []BillingRule     `json:"billing_rules,omitempty"`
	EntryEnabled       bool              `json:"entry_enabled,omitempty"`
	EntryPath          string            `json:"entry_path,omitempty"`
	SetupDone          bool              `json:"setup_done,omitempty"`
	InitialPassword    bool              `json:"initial_password,omitempty"`
	EnabledServices    map[string]bool   `json:"enabled_services,omitempty"`
}

type Event struct {
	Time     string `json:"time"`
	Level    string `json:"level"`
	Category string `json:"category,omitempty"`
	Message  string `json:"message"`
	Details  string `json:"details,omitempty"`
}

// clone 深拷贝一份 State。快照要带出 a.mu 临界区（写 /etc 配置、跑 systemctl、
// 等单元 active 都在锁外做），浅拷贝会和写方共享 Users / DNS / 各种 map 与指针
// 字段，`go test -race` 会直接报数据竞争。
func (s State) Clone() State {
	out := s
	if s.OpenVPNLZO != nil {
		v := *s.OpenVPNLZO
		out.OpenVPNLZO = &v
	}
	out.DNS = append([]string(nil), s.DNS...)
	out.OpenVPNAdvanced.DataCiphers = append([]string(nil), s.OpenVPNAdvanced.DataCiphers...)
	out.OpenVPNAdvanced.PushDNS = append([]string(nil), s.OpenVPNAdvanced.PushDNS...)
	out.OpenVPNAdvanced.PushRoutes = append([]string(nil), s.OpenVPNAdvanced.PushRoutes...)
	out.L2TPAdvanced.DNS = append([]string(nil), s.L2TPAdvanced.DNS...)
	out.WireGuardAdvanced.AllowedIPs = append([]string(nil), s.WireGuardAdvanced.AllowedIPs...)
	if s.Users != nil {
		out.Users = make([]User, len(s.Users))
		for i, u := range s.Users {
			out.Users[i] = u.Clone()
		}
	}
	out.BillingRules = append([]BillingRule(nil), s.BillingRules...)
	if s.EnabledServices != nil {
		out.EnabledServices = make(map[string]bool, len(s.EnabledServices))
		for k, v := range s.EnabledServices {
			out.EnabledServices[k] = v
		}
	}
	return out
}

// clone 深拷贝一个用户（ChargedCents 与 AllowedServices 是引用类型）。
func (u User) Clone() User {
	out := u
	out.AllowedServices = append([]string(nil), u.AllowedServices...)
	if u.ChargedCents != nil {
		out.ChargedCents = make(map[string]int64, len(u.ChargedCents))
		for k, v := range u.ChargedCents {
			out.ChargedCents[k] = v
		}
	}
	return out
}

// UserL2TPPSK 返回账号生效的 L2TP 预共享密钥：账号自己的优先，否则回落到全局 PSK。
func UserL2TPPSK(u User, st State) string {
	if psk := strings.TrimSpace(u.L2TPPSK); psk != "" {
		return psk
	}
	return strings.TrimSpace(st.L2TPPSK)
}

package domain

import (
	"fmt"
	"net"
	"strings"
)

type OpenVPNAdvanced struct {
	Proto              string   `json:"proto,omitempty"`                // "udp" (default) or "tcp"
	Topology           string   `json:"topology,omitempty"`             // "subnet" (default) or "net30"
	DataCiphers        []string `json:"data_ciphers,omitempty"`         // ordered; first is used as client cipher
	AuthDigest         string   `json:"auth_digest,omitempty"`          // "SHA256" (default) or "SHA1"
	TLSVersionMin      string   `json:"tls_version_min,omitempty"`      // "1.2" (default) or "1.3"
	TLSMode            string   `json:"tls_mode,omitempty"`             // "tls-auth" (default), "tls-crypt", "off"
	VerifyClientCert   string   `json:"verify_client_cert,omitempty"`   // "require" (default) or "none"
	AuthMode           string   `json:"auth_mode,omitempty"`            // "user-pass" (default) or "cert-only"
	DisableDuplicateCN bool     `json:"disable_duplicate_cn,omitempty"` // default false = allow multi-login
	TUNMTU             int      `json:"tun_mtu,omitempty"`              // 0 = default; 1400-1500
	KeepalivePing      int      `json:"keepalive_ping,omitempty"`       // 0 = 5
	KeepaliveTimeout   int      `json:"keepalive_timeout,omitempty"`    // 0 = 180
	RenegSec           int      `json:"reneg_sec,omitempty"`            // 0 = disabled
	MaxClients         int      `json:"max_clients,omitempty"`          // 0 = unlimited
	ClientToClient     bool     `json:"client_to_client,omitempty"`
	PushDNS            []string `json:"push_dns,omitempty"`     // empty = use State.DNS
	PushRoutes         []string `json:"push_routes,omitempty"`  // CIDR strings
	ExtraConfig        string   `json:"extra_config,omitempty"` // whitelisted extra server directives
}

var DefaultOpenVPNCiphers = []string{"AES-256-GCM", "AES-128-GCM", "AES-256-CBC", "AES-128-CBC"}

// AllowedOpenVPNCiphers 是可写进 OpenVPN data-ciphers 的算法（AEAD 与 CBC 两类；
// CFB/OFB 变体不是合法数据信道模式，BF/DES/RC2/CAST5/SEED 在 OpenSSL 3 已移除，
// 爱快下拉里虽能看到也不要选）。前端下拉按「AEAD 优先 → CBC」排列，全部列出。
var AllowedOpenVPNCiphers = map[string]bool{
	"AES-256-GCM":       true,
	"AES-192-GCM":       true,
	"AES-128-GCM":       true,
	"CHACHA20-POLY1305": true,
	"AES-256-CBC":       true,
	"AES-192-CBC":       true,
	"AES-128-CBC":       true,
	"CAMELLIA-256-CBC":  true,
	"CAMELLIA-192-CBC":  true,
	"CAMELLIA-128-CBC":  true,
}

// effective fills zero values with the historical defaults.
func (o OpenVPNAdvanced) Effective() OpenVPNAdvanced {
	if o.Proto != "tcp" {
		o.Proto = "udp"
	}
	if o.Topology != "net30" {
		o.Topology = "subnet"
	}
	if len(o.DataCiphers) == 0 {
		o.DataCiphers = append([]string(nil), DefaultOpenVPNCiphers...)
	}
	if o.AuthDigest == "" {
		o.AuthDigest = "SHA256"
	}
	if o.TLSVersionMin == "" {
		o.TLSVersionMin = "1.2"
	}
	switch o.TLSMode {
	case "tls-crypt", "off":
	default:
		o.TLSMode = "tls-auth"
	}
	if o.VerifyClientCert == "" {
		o.VerifyClientCert = "require"
	}
	if o.AuthMode != "cert-only" {
		o.AuthMode = "user-pass"
	}
	if o.AuthMode == "cert-only" {
		// Cert-only authenticates by client certificate CN; a certificate must
		// be presented and verified, so verify-client-cert is forced to require.
		o.VerifyClientCert = "require"
	}
	if o.KeepalivePing == 0 {
		o.KeepalivePing = 5
	}
	if o.KeepaliveTimeout == 0 {
		o.KeepaliveTimeout = 180
	}
	return o
}

func NormalizeOpenVPNAdvanced(in OpenVPNAdvanced) (OpenVPNAdvanced, error) {
	adv := in.Effective()
	switch in.Proto {
	case "", "udp", "tcp":
	default:
		return adv, fmt.Errorf("隧道协议只能是 udp 或 tcp")
	}
	switch in.Topology {
	case "", "subnet", "net30":
	default:
		return adv, fmt.Errorf("拓扑只能是 subnet 或 net30")
	}
	// keep only allowed ciphers, dedupe, preserve order
	seen := map[string]bool{}
	ciphers := make([]string, 0, len(in.DataCiphers))
	for _, c := range in.DataCiphers {
		c = strings.ToUpper(strings.TrimSpace(c))
		if c == "" || seen[c] {
			continue
		}
		if !AllowedOpenVPNCiphers[c] {
			return adv, fmt.Errorf("不支持的加密算法：%s", c)
		}
		seen[c] = true
		ciphers = append(ciphers, c)
	}
	if len(ciphers) == 0 {
		ciphers = append([]string(nil), DefaultOpenVPNCiphers...)
	}
	adv.DataCiphers = ciphers

	switch in.AuthDigest {
	case "", "SHA256", "SHA1":
	default:
		return adv, fmt.Errorf("认证摘要只能是 SHA256 或 SHA1")
	}
	switch in.TLSVersionMin {
	case "", "1.2", "1.3":
	default:
		return adv, fmt.Errorf("TLS 最低版本只能是 1.2 或 1.3")
	}
	switch in.TLSMode {
	case "", "tls-auth", "tls-crypt", "off":
	default:
		return adv, fmt.Errorf("TLS 认证方式只能是 tls-auth、tls-crypt 或 off")
	}
	switch in.VerifyClientCert {
	case "", "require", "none":
	default:
		return adv, fmt.Errorf("客户端证书校验只能是 require 或 none")
	}
	switch in.AuthMode {
	case "", "user-pass", "cert-only":
	default:
		return adv, fmt.Errorf("客户端认证方式只能是 user-pass 或 cert-only")
	}
	if adv.AuthMode == "cert-only" {
		// iKuai static-key modes (tls-auth / tls-crypt) send no username/password,
		// so the server must authenticate by certificate CN alone. That requires
		// a verified client certificate; reject the contradictory "none" combo.
		if in.VerifyClientCert == "none" {
			return adv, fmt.Errorf("仅客户端证书认证时，证书校验不能设为 none")
		}
		adv.VerifyClientCert = "require"
	}
	if in.TUNMTU != 0 && (in.TUNMTU < 1400 || in.TUNMTU > 1500) {
		return adv, fmt.Errorf("MTU 需在 1400-1500 之间")
	}
	if in.KeepalivePing < 0 || in.KeepalivePing > 120 {
		return adv, fmt.Errorf("keepalive ping 需在 1-120 秒之间")
	}
	if in.KeepaliveTimeout != 0 && (in.KeepaliveTimeout < 15 || in.KeepaliveTimeout > 3600) {
		return adv, fmt.Errorf("keepalive 超时需在 15-3600 秒之间")
	}
	if in.RenegSec < 0 || in.RenegSec > 86400 {
		return adv, fmt.Errorf("重协商间隔需在 0-86400 秒之间")
	}
	if in.MaxClients < 0 || in.MaxClients > 4096 {
		return adv, fmt.Errorf("最大客户端数需在 0-4096 之间")
	}
	dns := make([]string, 0, len(in.PushDNS))
	seenDNS := map[string]bool{}
	for _, d := range in.PushDNS {
		d = strings.TrimSpace(d)
		if d == "" || seenDNS[d] {
			continue
		}
		if net.ParseIP(d) == nil {
			return adv, fmt.Errorf("推送 DNS 格式错误：%s", d)
		}
		seenDNS[d] = true
		dns = append(dns, d)
	}
	if len(dns) > 4 {
		return adv, fmt.Errorf("推送 DNS 最多 4 条")
	}
	adv.PushDNS = dns
	routes := make([]string, 0, len(in.PushRoutes))
	for _, r := range in.PushRoutes {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		_, _, cidr, err := ParsePushRouteCIDR(r)
		if err != nil {
			return adv, err
		}
		routes = append(routes, cidr)
	}
	if len(routes) > 32 {
		return adv, fmt.Errorf("推送路由最多 32 条")
	}
	adv.PushRoutes = routes
	extra, err := NormalizeExtraConfig("openvpn", in.ExtraConfig)
	if err != nil {
		return adv, err
	}
	adv.ExtraConfig = extra
	return adv, nil
}

// ParsePushRouteCIDR validates an IPv4 CIDR and returns network string,
// dotted netmask and canonical CIDR.
func ParsePushRouteCIDR(s string) (string, string, string, error) {
	ip, ipnet, err := net.ParseCIDR(s)
	if err != nil || ip.To4() == nil {
		return "", "", "", fmt.Errorf("推送路由格式错误（需要 IPv4 CIDR，例如 192.168.10.0/24）：%s", s)
	}
	ones, bits := ipnet.Mask.Size()
	if bits != 32 {
		return "", "", "", fmt.Errorf("推送路由格式错误：%s", s)
	}
	mask := net.IP(net.CIDRMask(ones, 32)).String()
	netStr := ipnet.IP.String()
	return netStr, mask, fmt.Sprintf("%s/%d", netStr, ones), nil
}

func OpenVPNProtoOf(st State) string {
	if st.OpenVPNAdvanced.Proto == "tcp" {
		return "tcp"
	}
	return "udp"
}

// L2TPAdvanced holds L2TP/IPsec server knobs exposed in the advanced modal.
// Zero values = historical defaults.
type L2TPAdvanced struct {
	MTU             int      `json:"mtu,omitempty"`               // 0 = 1400
	MRU             int      `json:"mru,omitempty"`               // 0 = 1400
	DNS             []string `json:"dns,omitempty"`               // empty = State.DNS
	LocalID         string   `json:"local_id,omitempty"`          // ipsec leftid
	RemoteID        string   `json:"remote_id,omitempty"`         // ipsec rightid
	IKESuites       string   `json:"ike_suites,omitempty"`        // ike=
	ESPSuites       string   `json:"esp_suites,omitempty"`        // esp=
	DisableCHAP     bool     `json:"disable_chap,omitempty"`      // default false = allow CHAP
	DisableMSCHAPv2 bool     `json:"disable_mschapv2,omitempty"`  // default false = allow MSCHAPv2
	LCPEchoInterval int      `json:"lcp_echo_interval,omitempty"` // 0 = 10
	LCPEchoFailure  int      `json:"lcp_echo_failure,omitempty"`  // 0 = never tear down
	ExtraConfig     string   `json:"extra_config,omitempty"`      // whitelisted extra pppd options
}

const (
	DefaultL2TPIKESuites = "aes128-sha256-modp3072,aes256-sha256-modp3072,aes128-sha256-modp2048,aes256-sha256-modp2048,aes256-sha1-modp2048,aes128-sha1-modp2048,3des-sha1-modp1024!"
	DefaultL2TPESPSuites = "aes256-sha256,aes128-sha256,aes256-sha1,aes128-sha1,3des-sha1!"
)

func (a L2TPAdvanced) Effective() L2TPAdvanced {
	if a.MTU == 0 {
		a.MTU = 1400
	}
	if a.MRU == 0 {
		a.MRU = 1400
	}
	if a.IKESuites == "" {
		a.IKESuites = DefaultL2TPIKESuites
	}
	if a.ESPSuites == "" {
		a.ESPSuites = DefaultL2TPESPSuites
	}
	if a.LCPEchoInterval == 0 {
		a.LCPEchoInterval = 10
	}
	return a
}

func ValidL2TPID(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '-' || r == '_' || r == '@' || r == ':' || r == '/' || r == '+' || r == '=':
		default:
			return false
		}
	}
	return true
}

func ValidL2TPSuiteList(s string) bool {
	if len(s) > 512 || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == ',' || r == '!':
		default:
			return false
		}
	}
	return true
}

func NormalizeL2TPAdvanced(in L2TPAdvanced) (L2TPAdvanced, error) {
	adv := in.Effective()
	if in.MTU != 0 && (in.MTU < 1000 || in.MTU > 1500) {
		return adv, fmt.Errorf("MTU 需在 1000-1500 之间")
	}
	if in.MRU != 0 && (in.MRU < 1000 || in.MRU > 1500) {
		return adv, fmt.Errorf("MRU 需在 1000-1500 之间")
	}
	if in.DisableCHAP && in.DisableMSCHAPv2 {
		return adv, fmt.Errorf("CHAP 与 MSCHAPv2 至少允许一种认证方式")
	}
	if in.LCPEchoInterval < 0 || in.LCPEchoInterval > 120 {
		return adv, fmt.Errorf("LCP echo 间隔需在 1-120 秒之间")
	}
	if in.LCPEchoFailure < 0 || in.LCPEchoFailure > 10 {
		return adv, fmt.Errorf("LCP echo 失败次数需在 0-10 之间")
	}
	dns := make([]string, 0, 2)
	seen := map[string]bool{}
	for _, d := range in.DNS {
		d = strings.TrimSpace(d)
		if d == "" || seen[d] {
			continue
		}
		if net.ParseIP(d) == nil {
			return adv, fmt.Errorf("L2TP DNS 格式错误：%s", d)
		}
		seen[d] = true
		dns = append(dns, d)
	}
	if len(dns) > 2 {
		return adv, fmt.Errorf("L2TP DNS 最多 2 条（首选/备选）")
	}
	adv.DNS = dns
	adv.LocalID = strings.TrimSpace(in.LocalID)
	adv.RemoteID = strings.TrimSpace(in.RemoteID)
	if adv.LocalID != "" && !ValidL2TPID(adv.LocalID) {
		return adv, fmt.Errorf("本地标识格式错误（仅字母数字 . - _ @ : / + =，最多 64 字符）")
	}
	if adv.RemoteID != "" && !ValidL2TPID(adv.RemoteID) {
		return adv, fmt.Errorf("对方标识格式错误（仅字母数字 . - _ @ : / + =，最多 64 字符）")
	}
	adv.IKESuites = strings.TrimSpace(in.IKESuites)
	if adv.IKESuites == "" {
		adv.IKESuites = DefaultL2TPIKESuites
	} else if !ValidL2TPSuiteList(adv.IKESuites) {
		return adv, fmt.Errorf("IKE 提案格式错误（算法用逗号分隔，如 aes256-sha256-modp3072）")
	}
	adv.ESPSuites = strings.TrimSpace(in.ESPSuites)
	if adv.ESPSuites == "" {
		adv.ESPSuites = DefaultL2TPESPSuites
	} else if !ValidL2TPSuiteList(adv.ESPSuites) {
		return adv, fmt.Errorf("ESP 提案格式错误（算法用逗号分隔，如 aes256-sha256）")
	}
	extra, err := NormalizeExtraConfig("l2tp", in.ExtraConfig)
	if err != nil {
		return adv, err
	}
	adv.ExtraConfig = extra
	return adv, nil
}

// WireGuardAdvanced holds WireGuard server knobs exposed in the advanced modal.
// Zero values = defaults (MTU 1420, keepalive 10s, AllowedIPs 0.0.0.0/0, PSK on).
type WireGuardAdvanced struct {
	MTU            int      `json:"mtu,omitempty"`              // 0 = 1420
	Keepalive      int      `json:"keepalive,omitempty"`        // 0 = default 10s; -1 = off
	AllowedIPsMode string   `json:"allowed_ips_mode,omitempty"` // "all" (default) | "tunnel" | "custom"
	AllowedIPs     []string `json:"allowed_ips,omitempty"`      // used when mode = custom
	DisablePSK     bool     `json:"disable_psk,omitempty"`
	ExtraConfig    string   `json:"extra_config,omitempty"` // whitelisted extra [Interface] keys
}

func (a WireGuardAdvanced) Effective() WireGuardAdvanced {
	if a.MTU == 0 {
		a.MTU = 1420
	}
	if a.Keepalive == 0 {
		a.Keepalive = 10
	}
	switch a.AllowedIPsMode {
	case "tunnel", "custom":
	default:
		a.AllowedIPsMode = "all"
	}
	return a
}

func (a WireGuardAdvanced) AllowedIPsText() string {
	a = a.Effective()
	switch a.AllowedIPsMode {
	case "tunnel":
		return "10.66.0.0/24"
	case "custom":
		return strings.Join(a.AllowedIPs, ", ")
	default:
		return "0.0.0.0/0"
	}
}

func NormalizeWireGuardAdvanced(in WireGuardAdvanced) (WireGuardAdvanced, error) {
	adv := in.Effective()
	if in.MTU != 0 && (in.MTU < 1280 || in.MTU > 1500) {
		return adv, fmt.Errorf("WireGuard MTU 需在 1280-1500 之间")
	}
	if in.Keepalive < -1 || in.Keepalive > 65535 {
		return adv, fmt.Errorf("心跳间隔需在 1-65535 秒之间（0 = 关闭）")
	}
	switch in.AllowedIPsMode {
	case "", "all", "tunnel", "custom":
	default:
		return adv, fmt.Errorf("允许目标网段模式只能是 all、tunnel 或 custom")
	}
	list := make([]string, 0, len(in.AllowedIPs))
	seen := map[string]bool{}
	for _, raw := range in.AllowedIPs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		_, ipnet, err := net.ParseCIDR(raw)
		if err != nil {
			return adv, fmt.Errorf("允许目标网段格式错误（需要 CIDR，如 192.168.10.0/24）：%s", raw)
		}
		cidr := ipnet.String()
		if seen[cidr] {
			continue
		}
		seen[cidr] = true
		list = append(list, cidr)
	}
	if len(list) > 16 {
		return adv, fmt.Errorf("允许目标网段最多 16 条")
	}
	if adv.AllowedIPsMode == "custom" {
		if len(list) == 0 {
			return adv, fmt.Errorf("允许目标网段选择“自定义”时至少填一条 CIDR")
		}
		adv.AllowedIPs = list
	} else {
		adv.AllowedIPs = nil
	}
	extra, err := NormalizeExtraConfig("wireguard", in.ExtraConfig)
	if err != nil {
		return adv, err
	}
	adv.ExtraConfig = extra
	return adv, nil
}

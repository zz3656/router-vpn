package main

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

var defaultOpenVPNCiphers = []string{"AES-256-GCM", "AES-128-GCM", "AES-256-CBC", "AES-128-CBC"}

var allowedOpenVPNCiphers = map[string]bool{
	"AES-256-GCM":       true,
	"AES-128-GCM":       true,
	"CHACHA20-POLY1305": true,
	"AES-256-CBC":       true,
	"AES-128-CBC":       true,
}

// effective fills zero values with the historical defaults.
func (o OpenVPNAdvanced) effective() OpenVPNAdvanced {
	if o.Proto != "tcp" {
		o.Proto = "udp"
	}
	if o.Topology != "net30" {
		o.Topology = "subnet"
	}
	if len(o.DataCiphers) == 0 {
		o.DataCiphers = append([]string(nil), defaultOpenVPNCiphers...)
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

func normalizeOpenVPNAdvanced(in OpenVPNAdvanced) (OpenVPNAdvanced, error) {
	adv := in.effective()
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
		if !allowedOpenVPNCiphers[c] {
			return adv, fmt.Errorf("不支持的加密算法：%s", c)
		}
		seen[c] = true
		ciphers = append(ciphers, c)
	}
	if len(ciphers) == 0 {
		ciphers = append([]string(nil), defaultOpenVPNCiphers...)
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
		_, _, cidr, err := parsePushRouteCIDR(r)
		if err != nil {
			return adv, err
		}
		routes = append(routes, cidr)
	}
	if len(routes) > 32 {
		return adv, fmt.Errorf("推送路由最多 32 条")
	}
	adv.PushRoutes = routes
	extra, err := normalizeExtraConfig("openvpn", in.ExtraConfig)
	if err != nil {
		return adv, err
	}
	adv.ExtraConfig = extra
	return adv, nil
}

// parsePushRouteCIDR validates an IPv4 CIDR and returns network string,
// dotted netmask and canonical CIDR.
func parsePushRouteCIDR(s string) (string, string, string, error) {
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

func openVPNProtoOf(st State) string {
	if st.OpenVPNAdvanced.Proto == "tcp" {
		return "tcp"
	}
	return "udp"
}

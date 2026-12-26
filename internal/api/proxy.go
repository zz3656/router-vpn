package api

import (
	"net"
	"net/http"
	"os"
	"strings"
)

// 可信反向代理白名单（Phase 4f）：只有来自这些地址（逗号分隔的 IP 或 CIDR）的请求
// 才采信 X-Forwarded-Proto / X-Forwarded-For。默认空 = 谁都不信：客户端自己伪造的
// 头不能影响 cookie 的 Secure 标记、HSTS，也不能改变登录限速用的客户端 IP。
var trustedProxies = ParseTrustedProxies(os.Getenv("ROUTER_VPN_TRUSTED_PROXIES"))

// ParseTrustedProxies 解析逗号分隔的 IP / CIDR 白名单，非法条目直接忽略。
func ParseTrustedProxies(raw string) []*net.IPNet {
	var out []*net.IPNet
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !strings.Contains(item, "/") {
			ip := net.ParseIP(item)
			if ip == nil {
				continue
			}
			if ip.To4() != nil {
				item += "/32"
			} else {
				item += "/128"
			}
		}
		if _, n, err := net.ParseCIDR(item); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// TrustedProxies 返回当前白名单快照（供测试保存/恢复）。
func TrustedProxies() []*net.IPNet {
	return trustedProxies
}

// SetTrustedProxies 替换当前白名单（测试注入用；运行时只从环境变量初始化）。
func SetTrustedProxies(nets []*net.IPNet) {
	trustedProxies = nets
}

// IsTrustedProxy 报告 ip 是否属于可信反向代理白名单。
func IsTrustedProxy(ip string) bool {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, n := range trustedProxies {
		if n.Contains(parsed) {
			return true
		}
	}
	return false
}

// RemoteIP 是 TCP 直连对端的地址（不计任何转发头）。
func RemoteIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

// ClientIP 返回用于限速与审计的客户端地址。直连对端不是可信代理时就是它本身
// （转发头一律忽略，防伪造）；是可信代理时取 X-Forwarded-For 里从右往左第一个
// 不在白名单里的地址——左侧条目客户端可以随意填写，不能信。
func ClientIP(r *http.Request) string {
	ip := RemoteIP(r)
	if !IsTrustedProxy(ip) {
		return ip
	}
	var hops []string
	for _, value := range r.Header.Values("X-Forwarded-For") {
		for _, part := range strings.Split(value, ",") {
			hops = append(hops, strings.TrimSpace(part))
		}
	}
	for i := len(hops) - 1; i >= 0; i-- {
		hop := hops[i]
		if host, _, err := net.SplitHostPort(hop); err == nil {
			hop = host
		}
		if net.ParseIP(hop) == nil || IsTrustedProxy(hop) {
			continue
		}
		return hop
	}
	return ip
}

// IsHTTPSRequest reports whether the browser reached the panel over HTTPS: a real
// TLS connection, or X-Forwarded-Proto: https from a trusted reverse proxy.
func IsHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !IsTrustedProxy(RemoteIP(r)) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

// PanelTLSConfig 返回内置 HTTPS 的证书/私钥路径（ROUTER_VPN_TLS_CERT /
// ROUTER_VPN_TLS_KEY）；两者都为空表示纯 HTTP（默认，由反代终止 TLS）。
func PanelTLSConfig() (cert, key string, enabled bool) {
	cert = strings.TrimSpace(os.Getenv("ROUTER_VPN_TLS_CERT"))
	key = strings.TrimSpace(os.Getenv("ROUTER_VPN_TLS_KEY"))
	return cert, key, cert != "" && key != ""
}

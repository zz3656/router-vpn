package config

import (
	"fmt"
	"strings"

	"router-vpn/internal/domain"
)

// OpenVPNCABundleText 是服务端信任的 CA 列表：签发服务端证书的共享 CA（serverCA，
// 由调用方读取 ca.crt 传入）加上每个开通 OpenVPN 用户的个人 CA。
func OpenVPNCABundleText(st domain.State, serverCA string) string {
	var b strings.Builder
	if t := strings.TrimSpace(serverCA); t != "" {
		b.WriteString(t)
		b.WriteString("\n")
	}
	for _, u := range st.Users {
		if !u.Enabled || !u.AllowsService("openvpn") {
			continue
		}
		if t := strings.TrimSpace(u.OVPNCACert); t != "" {
			b.WriteString(t)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func OpenVPNServerConfigText(st domain.State) string {
	adv := st.OpenVPNAdvanced.Effective()
	ovpnPoolStart, ovpnPoolEnd := domain.PoolForService(st, "openvpn")
	var dnsPushes strings.Builder
	pushDNS := adv.PushDNS
	if len(pushDNS) == 0 {
		pushDNS = st.DNS
	}
	for _, dns := range pushDNS {
		fmt.Fprintf(&dnsPushes, "push \"dhcp-option DNS %s\"\n", dns)
	}
	for _, r := range adv.PushRoutes {
		netIP, mask, _, err := domain.ParsePushRouteCIDR(r)
		if err == nil {
			fmt.Fprintf(&dnsPushes, "push \"route %s %s\"\n", netIP, mask)
		}
	}
	compression := "allow-compression no"
	if domain.OpenVPNLZOOf(st) {
		// iKuai OpenVPN clients enable LZO compression by default; migrate mode
		// accepts those clients and pushes a compatible compression stub while
		// still supporting clients that connect without compression.
		compression = "compress migrate"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "port %d\n", domain.OpenVPNPortOf(st))
	if adv.Proto == "tcp" {
		b.WriteString("proto tcp-server\n")
	} else {
		b.WriteString("proto udp\n")
	}
	b.WriteString("dev tun\ndisable-dco\n")
	fmt.Fprintf(&b, "topology %s\n", adv.Topology)
	b.WriteString("server 10.8.0.0 255.255.255.0 nopool\n")
	if adv.Topology == "net30" {
		fmt.Fprintf(&b, "ifconfig-pool %s %s\n", ovpnPoolStart, ovpnPoolEnd)
	} else {
		fmt.Fprintf(&b, "ifconfig-pool %s %s 255.255.255.0\n", ovpnPoolStart, ovpnPoolEnd)
	}
	fmt.Fprintf(&b, "ca %s/ca-bundle.crt\n", OpenVPNDir)
	fmt.Fprintf(&b, "cert %s/server.crt\n", OpenVPNDir)
	fmt.Fprintf(&b, "key %s/server.key\n", OpenVPNDir)
	switch adv.TLSMode {
	case "off":
		// no tls-auth / tls-crypt
	case "tls-crypt":
		fmt.Fprintf(&b, "tls-crypt %s/ta.key\n", OpenVPNDir)
	default:
		fmt.Fprintf(&b, "tls-auth %s/ta.key 0\n", OpenVPNDir)
	}
	b.WriteString("dh none\ntls-server\n")
	fmt.Fprintf(&b, "tls-version-min %s\n", adv.TLSVersionMin)
	fmt.Fprintf(&b, "reneg-sec %d\n", adv.RenegSec)
	fmt.Fprintf(&b, "keepalive %d %d\n", adv.KeepalivePing, adv.KeepaliveTimeout)
	fmt.Fprintf(&b, "verify-client-cert %s\n", adv.VerifyClientCert)
	if !adv.DisableDuplicateCN {
		b.WriteString("duplicate-cn\n")
	}
	if adv.AuthMode == "cert-only" {
		// Authenticate by client certificate CN (= username) only. iKuai's
		// static-key OpenVPN modes (tls-auth / tls-crypt) send no username or
		// password, so auth-user-pass-verify must be absent: OpenVPN 2.5 still
		// runs the verify script when it is configured (even with
		// auth-user-pass-optional) and rejects the empty credentials. Without
		// username-as-common-name the certificate CN becomes the session common
		// name, which sessions.go maps back to the username. No external auth
		// script runs in this mode, so script-security is not needed.
	} else {
		b.WriteString("username-as-common-name\n")
		fmt.Fprintf(&b, "auth-user-pass-verify %s via-file\n", OpenVPNAuthSh)
		b.WriteString("script-security 3\n")
	}
	fmt.Fprintf(&b, "data-ciphers %s\n", strings.Join(adv.DataCiphers, ":"))
	fmt.Fprintf(&b, "auth %s\n", adv.AuthDigest)
	if adv.TUNMTU > 0 {
		fmt.Fprintf(&b, "tun-mtu %d\n", adv.TUNMTU)
	}
	if adv.ClientToClient {
		b.WriteString("client-to-client\n")
	}
	if adv.MaxClients > 0 {
		fmt.Fprintf(&b, "max-clients %d\n", adv.MaxClients)
	}
	fmt.Fprintf(&b, "push \"reneg-sec %d\"\n", adv.RenegSec)
	b.WriteString(compression + "\n")
	b.WriteString(dnsPushes.String())
	if adv.ExtraConfig != "" {
		b.WriteString(adv.ExtraConfig + "\n")
	}
	b.WriteString("persist-key\npersist-tun\n")
	b.WriteString("management /var/run/router-vpn-openvpn.sock unix\n")
	b.WriteString("status /var/lib/router-vpn/openvpn-status.txt 2\nstatus-version 3\nverb 3\n")
	return b.String()
}

func OpenVPNClientConfigText(publicHost, ca, ta string, user domain.User, port int, adv domain.OpenVPNAdvanced) string {
	if port < 1 || port > 65535 {
		port = domain.DefaultOpenVPNPort
	}
	adv = adv.Effective()
	extra := ""
	if cert := strings.TrimSpace(user.OVPNClientCert); cert != "" {
		extra += fmt.Sprintf("<cert>\n%s\n</cert>\n", cert)
	}
	if key := strings.TrimSpace(user.OVPNClientKey); key != "" {
		extra += fmt.Sprintf("<key>\n%s\n</key>\n", key)
	}
	protoLine := "proto udp\n"
	if adv.Proto == "tcp" {
		protoLine = "proto tcp-client\n"
	}
	mtuLine := ""
	if adv.TUNMTU > 0 {
		mtuLine = fmt.Sprintf("tun-mtu %d\n", adv.TUNMTU)
	}
	tlsHeader := ""
	tlsBlock := ""
	switch adv.TLSMode {
	case "off":
	case "tls-crypt":
		tlsHeader = "tls-crypt [inline]\n"
		tlsBlock = fmt.Sprintf("<tls-crypt>\n%s\n</tls-crypt>\n", strings.TrimSpace(ta))
	default:
		tlsHeader = "key-direction 1\ntls-auth [inline] 1\n"
		tlsBlock = fmt.Sprintf("<tls-auth>\n%s\n</tls-auth>\n", strings.TrimSpace(ta))
	}
	// In cert-only mode the server ignores username/password, so don't prompt
	// standard clients for credentials they won't use.
	authLine := "auth-user-pass\n"
	if adv.AuthMode == "cert-only" {
		authLine = ""
	}
	first := adv.DataCiphers[0]
	ciphers := strings.Join(adv.DataCiphers, ":")
	return fmt.Sprintf(`client
dev tun
%sremote %s %d
resolv-retry infinite
hand-window 120
connect-retry 2 10
nobind
persist-key
persist-tun
remote-cert-tls server
tls-version-min %s
topology %s
%s%s%s
cipher %s
data-ciphers %s
auth %s
verb 3
<ca>
%s
</ca>
%s%s`, protoLine, publicHost, port, adv.TLSVersionMin, adv.Topology, mtuLine, tlsHeader, authLine, first, ciphers, adv.AuthDigest, strings.TrimSpace(ca), extra, tlsBlock)
}

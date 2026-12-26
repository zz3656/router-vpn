package config

import (
	"fmt"
	"strings"

	"router-vpn/internal/domain"
)

func WireGuardConfigText(st domain.State) string {
	adv := st.WireGuardAdvanced.Effective()
	var b strings.Builder
	b.WriteString("# Managed by RouterVPN\n")
	b.WriteString("[Interface]\n")
	b.WriteString("Address = 10.66.0.1/24\n")
	fmt.Fprintf(&b, "ListenPort = %d\n", domain.WireGuardPortOf(st))
	fmt.Fprintf(&b, "MTU = %d\n", adv.MTU)
	fmt.Fprintf(&b, "PrivateKey = %s\n", st.WGServerPrivateKey)
	b.WriteString("SaveConfig = false\n")
	if adv.ExtraConfig != "" {
		b.WriteString(adv.ExtraConfig + "\n")
	}
	b.WriteString("\n")
	for _, u := range st.Users {
		if !u.Enabled || !u.AllowsService("wireguard") {
			continue
		}
		if u.WGPublicKey == "" {
			continue
		}
		fmt.Fprintf(&b, "# user: %s\n[Peer]\n", u.Username)
		fmt.Fprintf(&b, "PublicKey = %s\n", u.WGPublicKey)
		if u.WGPreSharedKey != "" && !adv.DisablePSK {
			fmt.Fprintf(&b, "PresharedKey = %s\n", u.WGPreSharedKey)
		}
		fmt.Fprintf(&b, "AllowedIPs = %s/32\n\n", u.WGAddress)
	}
	return b.String()
}

// WireGuardClientConfigText 渲染单个用户的 WireGuard 客户端 .conf 文本。
func WireGuardClientConfigText(publicHost string, port int, serverPub string, user domain.User, dns []string, adv domain.WireGuardAdvanced) string {
	if port < 1 || port > 65535 {
		port = domain.DefaultWireGuardPort
	}
	adv = adv.Effective()
	var b strings.Builder
	b.WriteString("[Interface]\n")
	fmt.Fprintf(&b, "PrivateKey = %s\n", user.WGPrivateKey)
	fmt.Fprintf(&b, "Address = %s/24\n", user.WGAddress)
	fmt.Fprintf(&b, "MTU = %d\n", adv.MTU)
	if len(dns) == 0 {
		dns = domain.DefaultDNS
	}
	fmt.Fprintf(&b, "DNS = %s\n\n", strings.Join(dns, ", "))
	b.WriteString("[Peer]\n")
	fmt.Fprintf(&b, "PublicKey = %s\n", serverPub)
	if user.WGPreSharedKey != "" && !adv.DisablePSK {
		fmt.Fprintf(&b, "PresharedKey = %s\n", user.WGPreSharedKey)
	}
	fmt.Fprintf(&b, "Endpoint = %s:%d\n", publicHost, port)
	fmt.Fprintf(&b, "AllowedIPs = %s\n", adv.AllowedIPsText())
	if adv.Keepalive > 0 {
		fmt.Fprintf(&b, "PersistentKeepalive = %d\n", adv.Keepalive)
	}
	return b.String()
}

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

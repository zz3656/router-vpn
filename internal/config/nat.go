package config

import (
	"fmt"

	"router-vpn/internal/domain"
)

func NATScriptText(st domain.State) string {
	return fmt.Sprintf(`#!/bin/sh
set -u
PATH=/usr/sbin:/usr/bin:/sbin:/bin
WAN=$(ip -4 route show default | awk '{print $5}' | head -n1)
if [ -z "${WAN:-}" ]; then
    echo "RouterVPN: no default route; NAT skipped" >&2
    exit 0
fi
sysctl -w net.ipv4.ip_forward=1 >/dev/null
iptables -w -C FORWARD -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT 2>/dev/null || \
    iptables -w -I FORWARD 1 -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
for net in 10.8.0.0/24 10.66.0.0/24 10.77.0.0/24; do
    iptables -w -C FORWARD -s "$net" -j ACCEPT 2>/dev/null || \
        iptables -w -I FORWARD 1 -s "$net" -j ACCEPT
    iptables -w -t nat -C POSTROUTING -s "$net" -o "$WAN" -j MASQUERADE 2>/dev/null || \
        iptables -w -t nat -A POSTROUTING -s "$net" -o "$WAN" -j MASQUERADE
done
# Pin VPN client subnets to the main routing table before any policy routing
# rules (for example Clash/Mihomo TUN's table 2022 at pref 9000+). Without
# this, forwarded OpenVPN/WireGuard/L2TP traffic can be hijacked into the
# proxy TUN interface where the WAN MASQUERADE rule does not apply, which
# makes tunnel gateway pings work while public internet access times out.
ip rule show | grep -q '^8000:.*from 10.8.0.0/24 lookup main' || \
    ip rule add from 10.8.0.0/24 lookup main pref 8000
ip rule show | grep -q '^8001:.*from 10.66.0.0/24 lookup main' || \
    ip rule add from 10.66.0.0/24 lookup main pref 8001
ip rule show | grep -q '^8002:.*from 10.77.0.0/24 lookup main' || \
    ip rule add from 10.77.0.0/24 lookup main pref 8002
# Hosts with UFW enabled (common on fresh cloud images) default to dropping
# inbound traffic. Open the VPN protocol ports so a fresh deployment is
# reachable without manual firewall edits. The panel port is deliberately NOT
# opened here: the admin UI is the highest-value target, so exposing it stays
# an explicit operator decision (reverse proxy, SSH tunnel or cloud security
# group) instead of a side effect of enabling a VPN protocol.
if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then
    for rule in %d/%s %d/udp %d/udp 500/udp 4500/udp; do
        ufw allow "$rule" >/dev/null 2>&1 || true
    done
fi
`, domain.OpenVPNPortOf(st), domain.OpenVPNProtoOf(st), domain.L2TPPortOf(st), domain.WireGuardPortOf(st))
}

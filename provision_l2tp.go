package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"router-vpn/internal/domain"
	"router-vpn/internal/sysops"
)

func l2tpIPSecSecretsText(st domain.State) string {
	var b strings.Builder
	b.WriteString("# Managed by RouterVPN\n")
	seen := make(map[string]bool)
	for _, u := range st.Users {
		if !u.Enabled || !u.AllowsService("l2tp") {
			continue
		}
		psk := userL2TPPSK(u, st)
		if psk == "" || seen[psk] {
			continue
		}
		seen[psk] = true
		fmt.Fprintf(&b, ": PSK \"%s\"\n", psk)
	}
	if len(seen) == 0 && st.L2TPPSK != "" {
		fmt.Fprintf(&b, ": PSK \"%s\"\n", st.L2TPPSK)
	}
	return b.String()
}

func writeL2TPConfigs(st domain.State) error {
	if err := sysops.WriteConfig(ipsecConf, []byte(l2tpIPSecConfigText(st)), 0644); err != nil {
		return err
	}
	secrets := l2tpIPSecSecretsText(st)
	if err := sysops.WriteConfig(ipsecSecrets, []byte(secrets), 0600); err != nil {
		return err
	}
	_ = exec.Command("ipsec", "rereadsecrets").Run()
	l2tpAuth := fmt.Sprintf("* * %s\n", st.L2TPPSK)
	if err := sysops.WriteConfig(l2tpSecrets, []byte(l2tpAuth), 0600); err != nil {
		return err
	}
	if err := sysops.WriteConfig(xl2tpdConf, []byte(xl2tpdConfText(st)), 0644); err != nil {
		return err
	}
	if err := sysops.WriteConfig(pppOptions, []byte(l2tpPPPOptionsText(st)), 0644); err != nil {
		return err
	}
	if err := writePPPUpHook(); err != nil {
		return err
	}
	return sysops.WriteConfig(pppChapSecrets, []byte(l2tpChapSecretsText(st)), 0600)
}

func xl2tpdConfText(st domain.State) string {
	l2tpPoolStart, l2tpPoolEnd := domain.PoolForService(st, "l2tp")
	return fmt.Sprintf(`[global]
port = %d
access control = no
auth file = %s
max retries = 100
force userspace = yes

[lns default]
challenge = no
assign ip = yes
ip range = %s-%s
require chap = yes
refuse pap = yes
require authentication = yes
name = router-vpn
pppoptfile = %s
length bit = yes
`, domain.L2TPPortOf(st), l2tpSecrets, l2tpPoolStart, l2tpPoolEnd, pppOptions)
}

func l2tpIPSecConfigText(st domain.State) string {
	adv := st.L2TPAdvanced.Effective()
	idLines := ""
	if adv.LocalID != "" {
		idLines += fmt.Sprintf("    leftid=%s\n", adv.LocalID)
	}
	if adv.RemoteID != "" {
		idLines += fmt.Sprintf("    rightid=%s\n", adv.RemoteID)
	}
	return fmt.Sprintf(`# Managed by RouterVPN
config setup
    uniqueids=yes
    charondebug="ike 1, cfg 1, net 1"

conn %%default
    keyexchange=ikev1
    authby=secret
    type=transport
    left=%s
    leftprotoport=17/%d
    right=%%any
    rightprotoport=17/%%any
    rekey=no
    # iKuai L2TP clients behind NAT complete IKE Main Mode but do not answer
    # server DPD probes reliably. Clearing the IKE SA on DPD timeout made the
    # L2TP tunnel drop every ~4 minutes; keep the SA instead and let the L2TP
    # reaper clean up only sessions with no IKE SA and no IPsec SA.
    dpdaction=none
    dpddelay=60s
    dpdtimeout=180s
    fragmentation=yes
    forceencaps=no

conn routervpn-l2tp
    auto=add
%s    ike=%s
    esp=%s
`, st.PublicHost, domain.L2TPPortOf(st), idLines, adv.IKESuites, adv.ESPSuites)
}

func l2tpExtraLines(extra string) string {
	if strings.TrimSpace(extra) == "" {
		return ""
	}
	return extra + "\n"
}

func l2tpPPPOptionsText(st domain.State) string {
	adv := st.L2TPAdvanced.Effective()
	var dnsLines strings.Builder
	dns := adv.DNS
	if len(dns) == 0 {
		dns = st.DNS
	}
	for _, d := range dns {
		fmt.Fprintf(&dnsLines, "ms-dns %s\n", d)
	}
	authLines := ""
	chap, mschap := !adv.DisableCHAP, !adv.DisableMSCHAPv2
	switch {
	case chap && mschap:
		authLines = "require-mschap-v2\nrequire-chap\n"
	case chap:
		authLines = "require-chap\nrefuse-mschap-v2\n"
	case mschap:
		authLines = "require-mschap-v2\nrefuse-chap\n"
	}
	return fmt.Sprintf(`name router-vpn
10.77.0.1:
auth
%srefuse-pap
refuse-mschap
refuse-eap
noccp
nodefaultroute
noipdefault
mtu %d
mru %d
%s
# iKuai L2TP clients do not answer server LCP echo-requests; server-side
# keepalive failure would drop every session after about two minutes and
# trigger endless redials. The ppp-up hook below cleans up stale duplicates.
# Still send LCP echo-requests (failure count 0 = never tear down) so the
# peer keeps seeing traffic on a lossy path.
lcp-echo-interval %d
lcp-echo-failure %d
connect-delay 5000
%s`, authLines, adv.MTU, adv.MRU, dnsLines.String(), adv.LCPEchoInterval, adv.LCPEchoFailure, l2tpExtraLines(adv.ExtraConfig))
}

func writePPPUpHook() error {
	// /etc/ppp/ip-up.d 必须保持 0755：pppd 以非 root 身份跑 hook 目录里的脚本。
	if err := os.MkdirAll(filepath.Dir(pppUpHook), 0755); err != nil {
		return err
	}
	if err := sysops.WriteConfig(pppUpHook, []byte(pppUpHookText()), 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(pppDownHook), 0755); err != nil {
		return err
	}
	return sysops.WriteConfig(pppDownHook, []byte(pppDownHookText()), 0755)
}

func pppUpHookText() string {
	return `#!/bin/sh
# Managed by RouterVPN. L2TP clients that redial (iKuai, etc.) can leave the
# old ppp interface alive until its IKE/LCP timeout; two ppp interfaces with
# the same peer IP break return routing. When a newer interface finishes
# IPCP for the same peer address, terminate the older pppd process.
PATH=/usr/sbin:/usr/bin:/sbin:/bin

IFACE="${PPP_IFACE:-$1}"
PEER="${PPP_REMOTE:-$5}"
case "$IFACE" in
ppp*) ;;
*) exit 0 ;;
esac
[ -n "$PEER" ] || exit 0
MAPDIR=/run/router-vpn-l2tp
mkdir -p "$MAPDIR" 2>/dev/null || true
if [ -n "${PEERNAME:-}" ]; then
	printf '%s\n%s\n' "$PEERNAME" "$PEER" > "$MAPDIR/$IFACE" 2>/dev/null || true
fi
MY_INDEX=$(cat "/sys/class/net/$IFACE/ifindex" 2>/dev/null) || exit 0
[ -n "$MY_INDEX" ] || exit 0

for dir in /sys/class/net/ppp*; do
	[ -d "$dir" ] || continue
	OTHER=${dir##*/}
	[ "$OTHER" = "$IFACE" ] && continue
	OTHER_INDEX=$(cat "$dir/ifindex" 2>/dev/null) || continue
	# Only reap older interfaces so simultaneous dials cannot kill each other.
	[ "$OTHER_INDEX" -lt "$MY_INDEX" ] 2>/dev/null || continue
	ip -4 -o addr show dev "$OTHER" 2>/dev/null | grep -Fq " peer $PEER/32 " || continue
	PID=""
	for pf in "/run/${OTHER}.pid" "/run/ppp${OTHER#ppp}.pid" "/run/ppp-${OTHER}.pid"; do
		if [ -r "$pf" ]; then
			PID=$(cat "$pf" 2>/dev/null)
			[ -n "$PID" ] && break
		fi
	done
	case "$PID" in
	'' | *[!0-9]*) continue ;;
	esac
	kill -TERM "$PID" 2>/dev/null || continue
	logger -t router-vpn "closed duplicate L2TP session $OTHER for $PEER (new session $IFACE)" 2>/dev/null || true
done
exit 0
`
}

func pppDownHookText() string {
	return `#!/bin/sh
# Managed by RouterVPN. Remove the per-interface L2TP username mapping.
IFACE="${PPP_IFACE:-$1}"
case "$IFACE" in
ppp*) ;;
*) exit 0 ;;
esac
rm -f "/run/router-vpn-l2tp/$IFACE" 2>/dev/null || true
exit 0
`
}

func l2tpChapSecretsText(st domain.State) string {
	var b strings.Builder
	b.WriteString("# Managed by RouterVPN\n")
	for _, u := range st.Users {
		if !u.Enabled || !u.AllowsService("l2tp") {
			continue
		}
		// Addresses are assigned from the xl2tpd DHCP pool per dial-in; no
		// per-user static IP is written here.
		fmt.Fprintf(&b, "%s * \"%s\" *\n", u.Username, u.Password)
	}
	return b.String()
}

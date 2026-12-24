package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	openVPNDir     = "/etc/router-vpn/openvpn"
	openVPNServer  = "/etc/router-vpn/openvpn/server.conf"
	openVPNAuthSh  = "/opt/router-vpn/openvpn-auth.sh"
	wireGuardConf  = "/etc/wireguard/wg0.conf"
	ipsecConf      = "/etc/ipsec.conf"
	ipsecSecrets   = "/etc/ipsec.secrets"
	xl2tpdConf     = "/etc/xl2tpd/xl2tpd.conf"
	pppOptions     = "/etc/ppp/options.xl2tpd"
	pppChapSecrets = "/etc/ppp/chap-secrets"
	l2tpSecrets    = "/etc/xl2tpd/l2tp-secrets"
	pppUpHook      = "/etc/ppp/ip-up.d/router-vpn"
	pppDownHook    = "/etc/ppp/ip-down.d/router-vpn"
)

func initPanelPortFromEnv() (int, error) {
	raw := strings.TrimSpace(os.Getenv("ROUTER_VPN_PANEL_PORT"))
	if raw == "" {
		return 8080, nil
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1024 || port > 65535 {
		return 0, fmt.Errorf("ROUTER_VPN_PANEL_PORT 需为 1024-65535 之间的整数")
	}
	if port == 500 || port == 4500 || port == defaultOpenVPNPort || port == defaultL2TPPort || port == defaultWireGuardPort {
		return 0, fmt.Errorf("ROUTER_VPN_PANEL_PORT 不能与 VPN 服务端口或 500/4500 冲突")
	}
	return port, nil
}

func initInstall() error {
	if _, err := os.Stat(statePath); err == nil {
		return fmt.Errorf("state already exists at %s", statePath)
	}
	panelPort, err := initPanelPortFromEnv()
	if err != nil {
		return err
	}
	publicHost := strings.TrimSpace(os.Getenv("ROUTER_VPN_PUBLIC_HOST"))
	if publicHost == "" {
		publicHost = "172.16.0.2"
	}
	for _, d := range []string{baseDir, dataDir, etcDir, openVPNDir, "/etc/wireguard", filepath.Join(etcDir, "backup")} {
		if err := os.MkdirAll(d, 0700); err != nil {
			return err
		}
	}
	backupOnce(ipsecConf)
	backupOnce(ipsecSecrets)
	backupOnce(xl2tpdConf)
	backupOnce(pppChapSecrets)
	if err := generateOpenVPNCerts(publicHost); err != nil {
		return err
	}
	wgPriv, err := wgGenKey()
	if err != nil {
		return err
	}
	wgPub, err := wgPubKey(wgPriv)
	if err != nil {
		return err
	}
	psk, err := randomToken(24)
	if err != nil {
		return err
	}
	adminPass, err := randomToken(12)
	if err != nil {
		return err
	}
	st := State{
		Schema:             3,
		AdminUser:          "admin",
		AdminPassword:      adminPass,
		PublicHost:         publicHost,
		OpenVPNPort:        defaultOpenVPNPort,
		L2TPPort:           defaultL2TPPort,
		WireGuardPort:      defaultWireGuardPort,
		PanelPort:          panelPort,
		DNS:                append([]string(nil), defaultDNS...),
		L2TPPSK:            psk,
		WGServerPrivateKey: wgPriv,
		WGServerPublicKey:  wgPub,
		WGNextIP:           2,
		L2TPNextIP:         2,
		Users:              []User{},
	}
	a := &App{State: st}
	if err := a.saveLocked(); err != nil {
		return err
	}
	if err := writeOpenVPNAuthScript(); err != nil {
		return err
	}
	if err := writeOpenVPNServerConfig(st); err != nil {
		return err
	}
	if err := writeL2TPConfigs(st); err != nil {
		return err
	}
	if err := writeWireGuardConfig(st); err != nil {
		return err
	}
	if err := writeNATScript(st); err != nil {
		return err
	}
	if err := writeSystemdUnits(); err != nil {
		return err
	}
	if err := runCmdOK("systemctl", "daemon-reload"); err != nil {
		return err
	}
	_ = runCmdOK("systemctl", "disable", "--now", "strongswan-starter.service")
	_ = runCmdOK("systemctl", "disable", "--now", "xl2tpd.service")
	_ = runCmdOK("systemctl", "enable", "--now", "router-vpn-nat.service")
	fmt.Printf("RouterVPN initialized\n")
	fmt.Printf("Panel:      http://%s:%d/\n", publicHost, panelPortOf(st))
	fmt.Printf("Admin:      %s\n", st.AdminUser)
	fmt.Printf("Password:   %s\n", st.AdminPassword)
	fmt.Printf("L2TP PSK:   %s\n", st.L2TPPSK)
	fmt.Printf("WG public:  %s\n", st.WGServerPublicKey)
	return nil
}

func backupOnce(path string) {
	src, err := os.ReadFile(path)
	if err != nil {
		return
	}
	dst := filepath.Join(etcDir, "backup", filepath.Base(path)+".orig")
	if _, err := os.Stat(dst); err == nil {
		return
	}
	_ = os.WriteFile(dst, src, 0600)
}

func execute(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func runCmdOK(name string, args ...string) error {
	_, err := execute(name, args...)
	return err
}

func generateOpenVPNCerts(publicHost string) error {
	if err := os.MkdirAll(openVPNDir, 0700); err != nil {
		return err
	}
	caKey := filepath.Join(openVPNDir, "ca.key")
	caCert := filepath.Join(openVPNDir, "ca.crt")
	srvKey := filepath.Join(openVPNDir, "server.key")
	srvCSR := filepath.Join(openVPNDir, "server.csr")
	srvCert := filepath.Join(openVPNDir, "server.crt")
	if _, err := runCmdOK2("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-sha256", "-days", "3650",
		"-keyout", caKey, "-out", caCert, "-subj", "/CN=RouterVPN-CA",
		"-addext", "basicConstraints=critical,CA:TRUE",
		"-addext", "keyUsage=critical,keyCertSign,cRLSign"); err != nil {
		return err
	}
	if _, err := runCmdOK2("openssl", "req", "-newkey", "rsa:2048", "-nodes", "-sha256",
		"-keyout", srvKey, "-out", srvCSR, "-subj", "/CN=router-vpn"); err != nil {
		return err
	}
	san := "IP:172.16.0.2"
	if ip := net.ParseIP(publicHost); ip != nil {
		if publicHost != "172.16.0.2" {
			san += ",IP:" + publicHost
		}
	} else {
		san += ",DNS:" + publicHost
	}
	extPath := filepath.Join(openVPNDir, "server.ext")
	ext := "basicConstraints=CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\nsubjectAltName=" + san + "\n"
	if err := os.WriteFile(extPath, []byte(ext), 0600); err != nil {
		return err
	}
	if _, err := runCmdOK2("openssl", "x509", "-req", "-in", srvCSR, "-CA", caCert, "-CAkey", caKey,
		"-CAcreateserial", "-out", srvCert, "-days", "3650", "-sha256", "-extfile", extPath); err != nil {
		return err
	}
	return nil
}

func runCmdOK2(name string, args ...string) (string, error) {
	return execute(name, args...)
}

func writeOpenVPNAuthScript() error {
	script := "#!/bin/sh\nexec /opt/router-vpn/router-vpn auth-file \"$1\"\n"
	if err := os.WriteFile(openVPNAuthSh, []byte(script), 0755); err != nil {
		return err
	}
	return nil
}

func writeOpenVPNServerConfig(st State) error {
	return os.WriteFile(openVPNServer, []byte(openVPNServerConfigText(st)), 0644)
}

func openVPNServerConfigText(st State) string {
	ovpnPoolStart, ovpnPoolEnd := poolForService(st, "openvpn")
	var dnsPushes strings.Builder
	for _, dns := range st.DNS {
		fmt.Fprintf(&dnsPushes, "push \"dhcp-option DNS %s\"\n", dns)
	}
	compression := "allow-compression no"
	if openVPNLZOOf(st) {
		// iKuai OpenVPN clients enable LZO compression by default; migrate mode
		// accepts those clients and pushes a compatible compression stub while
		// still supporting clients that connect without compression.
		compression = "compress migrate"
	}
	return fmt.Sprintf(`port %d
proto udp
dev tun
disable-dco
topology subnet
server 10.8.0.0 255.255.255.0 nopool
ifconfig-pool %s %s 255.255.255.0
ca %s/ca.crt
cert %s/server.crt
key %s/server.key
dh none
tls-server
tls-version-min 1.2
reneg-sec 0
verify-client-cert none
username-as-common-name
duplicate-cn
auth-user-pass-verify %s via-file
script-security 3
data-ciphers AES-256-GCM:AES-128-GCM:AES-256-CBC:AES-128-CBC
push "reneg-sec 0"
%s
%s
persist-key
persist-tun
management /var/run/router-vpn-openvpn.sock unix
status /var/lib/router-vpn/openvpn-status.txt 2
status-version 3
verb 3
`, openVPNPortOf(st), ovpnPoolStart, ovpnPoolEnd, openVPNDir, openVPNDir, openVPNDir, openVPNAuthSh, compression, dnsPushes.String())
}

func openVPNClientConfig(publicHost string, port int, user User) (string, error) {
	if port < 1 || port > 65535 {
		port = defaultOpenVPNPort
	}
	ca, err := os.ReadFile(filepath.Join(openVPNDir, "ca.crt"))
	if err != nil {
		return "", err
	}
	return openVPNClientConfigText(publicHost, string(ca), user, port), nil
}

func openVPNClientConfigText(publicHost, ca string, user User, port int) string {
	if port < 1 || port > 65535 {
		port = defaultOpenVPNPort
	}
	return fmt.Sprintf(`client
dev tun
proto udp
remote %s %d
resolv-retry infinite
nobind
persist-key
persist-tun
remote-cert-tls server
tls-version-min 1.2
auth-user-pass
cipher AES-256-GCM
auth SHA256
verb 3
<ca>
%s
</ca>
`, publicHost, port, strings.TrimSpace(ca))
}

func l2tpIPSecSecretsText(st State) string {
	var b strings.Builder
	b.WriteString("# Managed by RouterVPN\n")
	seen := make(map[string]bool)
	for _, u := range st.Users {
		if !u.Enabled || !u.allowsService("l2tp") {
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

func writeL2TPConfigs(st State) error {
	if err := os.WriteFile(ipsecConf, []byte(l2tpIPSecConfigText(st)), 0644); err != nil {
		return err
	}
	secrets := l2tpIPSecSecretsText(st)
	if err := os.WriteFile(ipsecSecrets, []byte(secrets), 0600); err != nil {
		return err
	}
	_ = exec.Command("ipsec", "rereadsecrets").Run()
	l2tpAuth := fmt.Sprintf("* * %s\n", st.L2TPPSK)
	if err := os.WriteFile(l2tpSecrets, []byte(l2tpAuth), 0600); err != nil {
		return err
	}
	if err := os.WriteFile(xl2tpdConf, []byte(xl2tpdConfText(st)), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(pppOptions, []byte(l2tpPPPOptionsText(st)), 0644); err != nil {
		return err
	}
	if err := writePPPUpHook(); err != nil {
		return err
	}
	return os.WriteFile(pppChapSecrets, []byte(l2tpChapSecretsText(st)), 0600)
}

func xl2tpdConfText(st State) string {
	l2tpPoolStart, l2tpPoolEnd := poolForService(st, "l2tp")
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
`, l2tpPortOf(st), l2tpSecrets, l2tpPoolStart, l2tpPoolEnd, pppOptions)
}

func l2tpIPSecConfigText(st State) string {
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
    ike=aes128-sha256-modp3072,aes256-sha256-modp3072,aes128-sha256-modp2048,aes256-sha256-modp2048,aes256-sha1-modp2048,aes128-sha1-modp2048,3des-sha1-modp1024!
    esp=aes256-sha256,aes128-sha256,aes256-sha1,aes128-sha1,3des-sha1!
`, st.PublicHost, l2tpPortOf(st))
}

func l2tpPPPOptionsText(st State) string {
	var dnsLines strings.Builder
	for _, dns := range st.DNS {
		fmt.Fprintf(&dnsLines, "ms-dns %s\n", dns)
	}
	return fmt.Sprintf(`name router-vpn
10.77.0.1:
auth
require-mschap-v2
require-chap
refuse-pap
refuse-mschap
refuse-eap
noccp
nodefaultroute
noipdefault
mtu 1400
mru 1400
%s
# iKuai L2TP clients do not answer server LCP echo-requests; server-side
# keepalive failure would drop every session after about two minutes and
# trigger endless redials. The ppp-up hook below cleans up stale duplicates.
lcp-echo-interval 0
lcp-echo-failure 0
connect-delay 5000
`, dnsLines.String())
}

// writePPPUpHook installs a pppd ip-up hook that closes older duplicate ppp
// interfaces when a client redials before the previous session is gone.
func writePPPUpHook() error {
	if err := os.MkdirAll(filepath.Dir(pppUpHook), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(pppUpHook, []byte(pppUpHookText()), 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(pppDownHook), 0755); err != nil {
		return err
	}
	return os.WriteFile(pppDownHook, []byte(pppDownHookText()), 0755)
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

func l2tpChapSecretsText(st State) string {
	var b strings.Builder
	b.WriteString("# Managed by RouterVPN\n")
	for _, u := range st.Users {
		if !u.Enabled || !u.allowsService("l2tp") {
			continue
		}
		// Addresses are assigned from the xl2tpd DHCP pool per dial-in; no
		// per-user static IP is written here.
		fmt.Fprintf(&b, "%s * \"%s\" *\n", u.Username, u.Password)
	}
	return b.String()
}

func writeWireGuardConfig(st State) error {
	if err := os.MkdirAll("/etc/wireguard", 0700); err != nil {
		return err
	}
	return os.WriteFile(wireGuardConf, []byte(wireGuardConfigText(st)), 0600)
}

func wireGuardConfigText(st State) string {
	var b strings.Builder
	b.WriteString("# Managed by RouterVPN\n")
	b.WriteString("[Interface]\n")
	b.WriteString("Address = 10.66.0.1/24\n")
	fmt.Fprintf(&b, "ListenPort = %d\n", wireGuardPortOf(st))
	fmt.Fprintf(&b, "PrivateKey = %s\n", st.WGServerPrivateKey)
	b.WriteString("SaveConfig = false\n\n")
	for _, u := range st.Users {
		if !u.Enabled || !u.allowsService("wireguard") {
			continue
		}
		if u.WGPublicKey == "" {
			continue
		}
		fmt.Fprintf(&b, "# user: %s\n[Peer]\n", u.Username)
		fmt.Fprintf(&b, "PublicKey = %s\n", u.WGPublicKey)
		if u.WGPreSharedKey != "" {
			fmt.Fprintf(&b, "PresharedKey = %s\n", u.WGPreSharedKey)
		}
		fmt.Fprintf(&b, "AllowedIPs = %s/32\n\n", u.WGAddress)
	}
	return b.String()
}

func syncWireGuard() error {
	if err := exec.Command("wg", "show", "wg0").Run(); err != nil {
		return nil
	}
	strip := exec.Command("wg-quick", "strip", "wg0")
	data, err := strip.Output()
	if err != nil {
		return fmt.Errorf("wg-quick strip wg0: %v", err)
	}
	cmd := exec.Command("wg", "syncconf", "wg0", "/dev/stdin")
	cmd.Stdin = bytes.NewReader(data)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("wg syncconf wg0: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func wireGuardClientConfig(publicHost string, port int, serverPub string, user User, dns []string) string {
	if port < 1 || port > 65535 {
		port = defaultWireGuardPort
	}
	var b strings.Builder
	b.WriteString("[Interface]\n")
	fmt.Fprintf(&b, "PrivateKey = %s\n", user.WGPrivateKey)
	fmt.Fprintf(&b, "Address = %s/24\n", user.WGAddress)
	if len(dns) == 0 {
		dns = defaultDNS
	}
	fmt.Fprintf(&b, "DNS = %s\n\n", strings.Join(dns, ", "))
	b.WriteString("[Peer]\n")
	fmt.Fprintf(&b, "PublicKey = %s\n", serverPub)
	if user.WGPreSharedKey != "" {
		fmt.Fprintf(&b, "PresharedKey = %s\n", user.WGPreSharedKey)
	}
	fmt.Fprintf(&b, "Endpoint = %s:%d\n", publicHost, port)
	b.WriteString("AllowedIPs = 0.0.0.0/0\n")
	b.WriteString("PersistentKeepalive = 25\n")
	return b.String()
}

func wgGenKey() (string, error) {
	return execute("wg", "genkey")
}

func wgPubKey(privateKey string) (string, error) {
	cmd := exec.Command("wg", "pubkey")
	cmd.Stdin = strings.NewReader(privateKey + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("wg pubkey: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func wgGenPSK() (string, error) {
	return execute("wg", "genpsk")
}

func writeNATScript(st State) error {
	return os.WriteFile(filepath.Join(baseDir, "nat.sh"), []byte(natScriptText(st)), 0755)
}

func natScriptText(st State) string {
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
# inbound traffic. Open the panel and protocol ports so a fresh deployment is
# reachable without manual firewall edits.
if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then
    for rule in %d/tcp %d/udp %d/udp %d/udp 500/udp 4500/udp; do
        ufw allow "$rule" >/dev/null 2>&1 || true
    done
fi
`, panelPortOf(st), openVPNPortOf(st), l2tpPortOf(st), wireGuardPortOf(st))
}

func writeSystemdUnits() error {
	natUnit := `[Unit]
Description=RouterVPN NAT and forwarding
After=network-online.target
Wants=network-online.target
Before=router-vpn-openvpn.service wg-quick@wg0.service strongswan-starter.service xl2tpd.service

[Service]
Type=oneshot
ExecStart=/opt/router-vpn/nat.sh
RemainAfterExit=yes

[Install]
WantedBy=multi-user.target
`
	panelUnit := `[Unit]
Description=RouterVPN panel
After=network-online.target router-vpn-nat.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=/opt/router-vpn/router-vpn serve
Restart=on-failure
RestartSec=2

[Install]
WantedBy=multi-user.target
`
	ovpnUnit := `[Unit]
Description=RouterVPN OpenVPN server
After=network-online.target router-vpn-nat.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/sbin/openvpn --config /etc/router-vpn/openvpn/server.conf
Restart=on-failure
RestartSec=2
LimitNPROC=100

[Install]
WantedBy=multi-user.target
`
	for path, content := range map[string]string{
		"/etc/systemd/system/router-vpn-nat.service":     natUnit,
		"/etc/systemd/system/router-vpn.service":         panelUnit,
		"/etc/systemd/system/router-vpn-openvpn.service": ovpnUnit,
	} {
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			return err
		}
	}
	return nil
}

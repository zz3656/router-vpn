package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"router-vpn/internal/domain"
	"router-vpn/internal/sysops"
)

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
	if err := sysops.WriteConfig(extPath, []byte(ext), 0600); err != nil {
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
	return sysops.WriteConfig(openVPNAuthSh, []byte(script), 0755)
}

// ensureOpenVPNTLSKey creates the tls-auth key on first use. tls-auth wraps
// every OpenVPN packet with an HMAC header so a DPI device can no longer
// recognise the plaintext OpenVPN opcode/handshake and drop the flow.
func ensureOpenVPNTLSKey() (string, error) {
	taKey := filepath.Join(openVPNDir, "ta.key")
	if _, err := os.Stat(taKey); err == nil {
		return taKey, nil
	}
	if _, err := runCmdOK2("openvpn", "--genkey", "secret", taKey); err != nil {
		return "", err
	}
	_ = os.Chmod(taKey, 0600)
	return taKey, nil
}

// ensureOpenVPNUserCerts generates a personal CA for the user and a client
// certificate signed by that CA (stored as PEM on the user record). Existing
// fields are kept; only missing material is created.
func ensureOpenVPNUserCerts(u *domain.User) error {
	if strings.TrimSpace(u.OVPNCACert) != "" && strings.TrimSpace(u.OVPNCAKey) != "" &&
		strings.TrimSpace(u.OVPNClientCert) != "" && strings.TrimSpace(u.OVPNClientKey) != "" {
		return nil
	}
	dir, err := os.MkdirTemp("", "rv-userca-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	caKey := filepath.Join(dir, "ca.key")
	caCert := filepath.Join(dir, "ca.crt")
	cliKey := filepath.Join(dir, "client.key")
	cliCSR := filepath.Join(dir, "client.csr")
	cliCert := filepath.Join(dir, "client.crt")
	extPath := filepath.Join(dir, "client.ext")
	cn := u.Username
	if _, err := runCmdOK2("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-sha256", "-days", "3650",
		"-keyout", caKey, "-out", caCert, "-subj", "/CN=RouterVPN-domain.User-"+cn+"-CA",
		"-addext", "basicConstraints=critical,CA:TRUE",
		"-addext", "keyUsage=critical,keyCertSign,cRLSign"); err != nil {
		return err
	}
	if _, err := runCmdOK2("openssl", "req", "-newkey", "rsa:2048", "-nodes", "-sha256",
		"-keyout", cliKey, "-out", cliCSR, "-subj", "/CN="+cn); err != nil {
		return err
	}
	ext := "basicConstraints=CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=clientAuth\n"
	if err := sysops.WriteConfig(extPath, []byte(ext), 0600); err != nil {
		return err
	}
	if _, err := runCmdOK2("openssl", "x509", "-req", "-in", cliCSR, "-CA", caCert, "-CAkey", caKey,
		"-CAcreateserial", "-out", cliCert, "-days", "3650", "-sha256", "-extfile", extPath); err != nil {
		return err
	}
	read := func(p string) (string, error) {
		b, rerr := os.ReadFile(p)
		return string(b), rerr
	}
	if u.OVPNCACert, err = read(caCert); err != nil {
		return err
	}
	if u.OVPNCAKey, err = read(caKey); err != nil {
		return err
	}
	if u.OVPNClientCert, err = read(cliCert); err != nil {
		return err
	}
	if u.OVPNClientKey, err = read(cliKey); err != nil {
		return err
	}
	return nil
}

// openVPNCABundleText is the CA list the server trusts for client
// certificates: the shared CA (which signs the server certificate) plus each
// OpenVPN-enabled user's personal CA.
func openVPNCABundleText(st domain.State) string {
	var b strings.Builder
	if ca, err := os.ReadFile(filepath.Join(openVPNDir, "ca.crt")); err == nil {
		if t := strings.TrimSpace(string(ca)); t != "" {
			b.WriteString(t)
			b.WriteString("\n")
		}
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

func writeOpenVPNServerConfig(st domain.State) error {
	if _, err := ensureOpenVPNTLSKey(); err != nil {
		return err
	}
	if err := sysops.WriteConfig(filepath.Join(openVPNDir, "ca-bundle.crt"), []byte(openVPNCABundleText(st)), 0644); err != nil {
		return err
	}
	return sysops.WriteConfig(openVPNServer, []byte(openVPNServerConfigText(st)), 0644)
}

func openVPNServerConfigText(st domain.State) string {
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
	fmt.Fprintf(&b, "ca %s/ca-bundle.crt\n", openVPNDir)
	fmt.Fprintf(&b, "cert %s/server.crt\n", openVPNDir)
	fmt.Fprintf(&b, "key %s/server.key\n", openVPNDir)
	switch adv.TLSMode {
	case "off":
		// no tls-auth / tls-crypt
	case "tls-crypt":
		fmt.Fprintf(&b, "tls-crypt %s/ta.key\n", openVPNDir)
	default:
		fmt.Fprintf(&b, "tls-auth %s/ta.key 0\n", openVPNDir)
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
		fmt.Fprintf(&b, "auth-user-pass-verify %s via-file\n", openVPNAuthSh)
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

func openVPNClientConfig(publicHost string, port int, user domain.User, adv domain.OpenVPNAdvanced) (string, error) {
	if port < 1 || port > 65535 {
		port = domain.DefaultOpenVPNPort
	}
	ca, err := os.ReadFile(filepath.Join(openVPNDir, "ca.crt"))
	if err != nil {
		return "", err
	}
	ta, err := os.ReadFile(filepath.Join(openVPNDir, "ta.key"))
	if err != nil {
		return "", err
	}
	return openVPNClientConfigText(publicHost, string(ca), string(ta), user, port, adv), nil
}

func openVPNClientConfigText(publicHost, ca, ta string, user domain.User, port int, adv domain.OpenVPNAdvanced) string {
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

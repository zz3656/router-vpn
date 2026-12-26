package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"

	"router-vpn/internal/config"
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

func writeOpenVPNServerConfig(st domain.State) error {
	if _, err := ensureOpenVPNTLSKey(); err != nil {
		return err
	}
	serverCA, _ := os.ReadFile(filepath.Join(openVPNDir, "ca.crt"))
	if err := sysops.WriteConfig(filepath.Join(openVPNDir, "ca-bundle.crt"), []byte(config.OpenVPNCABundleText(st, string(serverCA))), 0644); err != nil {
		return err
	}
	return sysops.WriteConfig(openVPNServer, []byte(config.OpenVPNServerConfigText(st)), 0644)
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
	return config.OpenVPNClientConfigText(publicHost, string(ca), string(ta), user, port, adv), nil
}

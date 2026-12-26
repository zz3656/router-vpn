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

// openVPNServerSAN 返回服务端证书的 subjectAltName：固定内网地址 172.16.0.2
// 加上 public_host（IPv4 用 IP:，域名用 DNS:；公网地址为空时只保留内网地址）。
func openVPNServerSAN(publicHost string) string {
	host := strings.TrimSpace(publicHost)
	san := "IP:172.16.0.2"
	if ip := net.ParseIP(host); ip != nil {
		if host != "172.16.0.2" {
			san += ",IP:" + host
		}
	} else if host != "" {
		san += ",DNS:" + host
	}
	return san
}

func openVPNServerExtText(publicHost string) string {
	return "basicConstraints=CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\nsubjectAltName=" + openVPNServerSAN(publicHost) + "\n"
}

// nonEmptyFile reports whether path is an existing non-empty regular file.
func nonEmptyFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() > 0
}

// openVPNSecretsReady reports whether the OpenVPN server CA, certificate and
// key are all present. Missing server.crt/server.key must trigger provisioning
// (ensureServiceSecrets) instead of leaving OpenVPN unable to start.
func openVPNSecretsReady(dir string) bool {
	return nonEmptyFile(filepath.Join(dir, "ca.crt")) &&
		nonEmptyFile(filepath.Join(dir, "server.crt")) &&
		nonEmptyFile(filepath.Join(dir, "server.key"))
}

// generateOpenVPNCertsIn 在 dir 下新建 CA 与服务端证书/密钥（首次启用或 CA 缺失时）。
func generateOpenVPNCertsIn(dir, publicHost string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	caKey := filepath.Join(dir, "ca.key")
	caCert := filepath.Join(dir, "ca.crt")
	if _, err := runCmdOK2("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-sha256", "-days", "3650",
		"-keyout", caKey, "-out", caCert, "-subj", "/CN=RouterVPN-CA",
		"-addext", "basicConstraints=critical,CA:TRUE",
		"-addext", "keyUsage=critical,keyCertSign,cRLSign"); err != nil {
		return err
	}
	return issueOpenVPNServerCert(dir, publicHost)
}

// issueOpenVPNServerCert 用 dir 下已有的 CA 重签服务端证书（SAN 取 publicHost），
// 保持同一 CA，已分发的客户端无需重新导入 CA。文件先全部生成到临时目录，命令
// 都成功后再 rename 到位，失败时不会留下新旧不匹配的 server.key / server.crt。
func issueOpenVPNServerCert(dir, publicHost string) error {
	caKey := filepath.Join(dir, "ca.key")
	caCert := filepath.Join(dir, "ca.crt")
	tmpDir, err := os.MkdirTemp(dir, ".server-cert-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	srvKey := filepath.Join(tmpDir, "server.key")
	srvCSR := filepath.Join(tmpDir, "server.csr")
	srvCert := filepath.Join(tmpDir, "server.crt")
	extPath := filepath.Join(tmpDir, "server.ext")
	if _, err := runCmdOK2("openssl", "req", "-newkey", "rsa:2048", "-nodes", "-sha256",
		"-keyout", srvKey, "-out", srvCSR, "-subj", "/CN=router-vpn"); err != nil {
		return err
	}
	if err := sysops.WriteConfig(extPath, []byte(openVPNServerExtText(publicHost)), 0600); err != nil {
		return err
	}
	if _, err := runCmdOK2("openssl", "x509", "-req", "-in", srvCSR, "-CA", caCert, "-CAkey", caKey,
		"-CAcreateserial", "-out", srvCert, "-days", "3650", "-sha256", "-extfile", extPath); err != nil {
		return err
	}
	for _, name := range []string{"server.key", "server.csr", "server.crt", "server.ext"} {
		src := filepath.Join(tmpDir, name)
		if name == "server.key" {
			_ = os.Chmod(src, 0600)
		}
		if err := os.Rename(src, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// openVPNServerCertCurrentIn reports whether dir already has a complete TLS set
// matching publicHost. server.ext is stored next to the cert and records the
// SAN it was signed for, so the check is cheap and needs no openssl call. The
// CA key is deliberately not required here: a current cert keeps working even
// if ca.key went missing, and must not rotate the CA on unrelated saves.
func openVPNServerCertCurrentIn(dir, publicHost string) bool {
	if !nonEmptyFile(filepath.Join(dir, "ca.crt")) || !nonEmptyFile(filepath.Join(dir, "server.crt")) || !nonEmptyFile(filepath.Join(dir, "server.key")) {
		return false
	}
	ext, err := os.ReadFile(filepath.Join(dir, "server.ext"))
	return err == nil && string(ext) == openVPNServerExtText(publicHost)
}

// ensureOpenVPNServerCertIn makes sure dir has a server certificate/key whose
// SAN matches publicHost, returning whether the server cert was (re)issued.
// An existing CA (ca.crt + ca.key) is reused so only the server cert is
// re-signed; if a re-sign is needed but the CA key is missing, the CA and
// server cert are rebuilt from scratch (the old CA can no longer sign).
func ensureOpenVPNServerCertIn(dir, publicHost string) (bool, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return false, err
	}
	if openVPNServerCertCurrentIn(dir, publicHost) {
		return false, nil
	}
	caCert := filepath.Join(dir, "ca.crt")
	caKey := filepath.Join(dir, "ca.key")
	if nonEmptyFile(caCert) && nonEmptyFile(caKey) {
		if err := issueOpenVPNServerCert(dir, publicHost); err != nil {
			return false, err
		}
		return true, nil
	}
	if err := generateOpenVPNCertsIn(dir, publicHost); err != nil {
		return false, err
	}
	return true, nil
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

// writeOpenVPNServerConfig 重写 OpenVPN 服务端配置。若服务端证书与当前
// public_host 不匹配（或缺失）会先用同一 CA 重签，返回是否重签了证书——调用方
// 据此决定要不要重启 OpenVPN 让新证书生效（OpenVPN 只在启动时读证书）。
func writeOpenVPNServerConfig(st domain.State) (bool, error) {
	if _, err := ensureOpenVPNTLSKey(); err != nil {
		return false, err
	}
	certChanged, err := ensureOpenVPNServerCertIn(openVPNDir, st.PublicHost)
	if err != nil {
		return false, err
	}
	serverCA, _ := os.ReadFile(filepath.Join(openVPNDir, "ca.crt"))
	if err := sysops.WriteConfig(filepath.Join(openVPNDir, "ca-bundle.crt"), []byte(config.OpenVPNCABundleText(st, string(serverCA))), 0644); err != nil {
		return false, err
	}
	if err := sysops.WriteConfig(openVPNServer, []byte(config.OpenVPNServerConfigText(st)), 0644); err != nil {
		return false, err
	}
	return certChanged, nil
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

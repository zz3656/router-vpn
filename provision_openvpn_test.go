package main

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenVPNServerSAN(t *testing.T) {
	cases := []struct {
		host string
		want string
	}{
		{"vpn.example.com", "IP:172.16.0.2,DNS:vpn.example.com"},
		{"203.0.113.10", "IP:172.16.0.2,IP:203.0.113.10"},
		{"172.16.0.2", "IP:172.16.0.2"},
		{"  vpn.example.com  ", "IP:172.16.0.2,DNS:vpn.example.com"},
		{"", "IP:172.16.0.2"},
	}
	for _, c := range cases {
		if got := openVPNServerSAN(c.host); got != c.want {
			t.Errorf("openVPNServerSAN(%q) = %q, want %q", c.host, got, c.want)
		}
	}
	if got := openVPNServerExtText("vpn.example.com"); !strings.Contains(got, "subjectAltName=IP:172.16.0.2,DNS:vpn.example.com\n") {
		t.Errorf("server.ext text missing SAN: %q", got)
	}
}

func TestOpenVPNSecretsReady(t *testing.T) {
	dir := t.TempDir()
	if openVPNSecretsReady(dir) {
		t.Fatal("empty dir must not be ready")
	}
	for _, name := range []string{"ca.crt", "server.crt", "server.key"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !openVPNSecretsReady(dir) {
		t.Fatal("ca.crt + server.crt + server.key should be ready")
	}
	// 缺 server.key 必须判定未就绪：旧实现只看 ca.crt/server.crt，缺失私钥时不会自愈。
	if err := os.Remove(filepath.Join(dir, "server.key")); err != nil {
		t.Fatal(err)
	}
	if openVPNSecretsReady(dir) {
		t.Fatal("missing server.key must report unprovisioned")
	}
	if err := os.WriteFile(filepath.Join(dir, "server.key"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if openVPNSecretsReady(dir) {
		t.Fatal("empty server.key must report unprovisioned")
	}
}

func readOpenVPNServerCert(t *testing.T, dir string) *x509.Certificate {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "server.crt"))
	if err != nil {
		t.Fatalf("read server.crt: %v", err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		t.Fatalf("server.crt is not PEM:\n%s", raw)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parse server.crt: %v", err)
	}
	return cert
}

func assertOpenVPNServerCertMatches(t *testing.T, dir, host string, caPEM []byte) *x509.Certificate {
	t.Helper()
	cert := readOpenVPNServerCert(t, dir)
	if ip := net.ParseIP(host); ip != nil {
		if !certHasIP(cert, ip) {
			t.Fatalf("server.crt IP SAN missing %s: %v", host, cert.IPAddresses)
		}
	} else if !certHasDNS(cert, host) {
		t.Fatalf("server.crt DNS SAN missing %s: %v", host, cert.DNSNames)
	}
	if !certHasIP(cert, net.ParseIP("172.16.0.2")) {
		t.Fatalf("server.crt missing fixed IP SAN 172.16.0.2: %v", cert.IPAddresses)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatalf("ca.crt is not a valid PEM certificate:\n%s", caPEM)
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, DNSName: host}); err != nil {
		t.Fatalf("server.crt does not chain to ca.crt for %s: %v", host, err)
	}
	assertOpenVPNServerKeyMatchesCert(t, dir, cert)
	return cert
}

func assertOpenVPNServerKeyMatchesCert(t *testing.T, dir string, cert *x509.Certificate) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "server.key"))
	if err != nil {
		t.Fatalf("read server.key: %v", err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		t.Fatalf("server.key is not PEM")
	}
	var priv interface{}
	if k, perr := x509.ParsePKCS1PrivateKey(block.Bytes); perr == nil {
		priv = k
	} else if k2, perr2 := x509.ParsePKCS8PrivateKey(block.Bytes); perr2 == nil {
		priv = k2
	} else {
		t.Fatalf("parse server.key: pkcs1=%v pkcs8=%v", perr, perr2)
	}
	pub, ok := priv.(interface{ Public() crypto.PublicKey })
	if !ok {
		t.Fatalf("server.key has no public key accessor")
	}
	certPub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		t.Fatalf("server.crt public key is %T, want RSA", cert.PublicKey)
	}
	keyPub, ok := pub.Public().(*rsa.PublicKey)
	if !ok {
		t.Fatalf("server.key public key is %T, want RSA", pub.Public())
	}
	if !certPub.Equal(keyPub) {
		t.Fatal("server.key does not match server.crt")
	}
	if fi, err := os.Stat(filepath.Join(dir, "server.key")); err != nil {
		t.Fatalf("stat server.key: %v", err)
	} else if fi.Mode().Perm() != 0600 {
		t.Fatalf("server.key mode = %o, want 600", fi.Mode().Perm())
	}
}

func certHasIP(cert *x509.Certificate, ip net.IP) bool {
	for _, got := range cert.IPAddresses {
		if got.Equal(ip) {
			return true
		}
	}
	return false
}

func certHasDNS(cert *x509.Certificate, host string) bool {
	for _, got := range cert.DNSNames {
		if got == host {
			return true
		}
	}
	return false
}

func requireOpenSSL(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not installed")
	}
}

func TestEnsureOpenVPNServerCertLifecycle(t *testing.T) {
	requireOpenSSL(t)
	dir := t.TempDir()

	changed, err := ensureOpenVPNServerCertIn(dir, "vpn.example.com")
	if err != nil || !changed {
		t.Fatalf("initial ensure changed=%v err=%v", changed, err)
	}
	caPEM, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("read ca.crt: %v", err)
	}
	first := assertOpenVPNServerCertMatches(t, dir, "vpn.example.com", caPEM)
	firstPEM, err := os.ReadFile(filepath.Join(dir, "server.crt"))
	if err != nil {
		t.Fatalf("read server.crt: %v", err)
	}

	// 同一 host 再次 ensure 必须幂等：不重签、不改证书文件。
	changed, err = ensureOpenVPNServerCertIn(dir, "vpn.example.com")
	if err != nil || changed {
		t.Fatalf("idempotent ensure changed=%v err=%v", changed, err)
	}
	againPEM, err := os.ReadFile(filepath.Join(dir, "server.crt"))
	if err != nil {
		t.Fatalf("read server.crt: %v", err)
	}
	if !bytes.Equal(firstPEM, againPEM) {
		t.Fatal("same-host ensure must not reissue server.crt")
	}

	// 公网地址变化：沿用同一 CA 重签服务端证书，SAN 换成新地址。
	changed, err = ensureOpenVPNServerCertIn(dir, "203.0.113.10")
	if err != nil || !changed {
		t.Fatalf("host change ensure changed=%v err=%v", changed, err)
	}
	caAfterHost, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("read ca.crt: %v", err)
	}
	if !bytes.Equal(caPEM, caAfterHost) {
		t.Fatal("public_host change must keep the existing CA")
	}
	second := assertOpenVPNServerCertMatches(t, dir, "203.0.113.10", caAfterHost)
	if second.DNSNames != nil && certHasDNS(second, "vpn.example.com") {
		t.Fatalf("reissued cert still carries old DNS SAN: %v", second.DNSNames)
	}
	if first.SerialNumber.Cmp(second.SerialNumber) == 0 {
		t.Fatalf("reissued cert reused serial %s", first.SerialNumber)
	}

	// 自愈 1：server.crt 与 server.key 都缺失，CA 仍在 → 同一 CA 重签。
	if err := os.Remove(filepath.Join(dir, "server.crt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "server.key")); err != nil {
		t.Fatal(err)
	}
	changed, err = ensureOpenVPNServerCertIn(dir, "203.0.113.10")
	if err != nil || !changed {
		t.Fatalf("missing cert/key ensure changed=%v err=%v", changed, err)
	}
	caAfterHeal, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("read ca.crt: %v", err)
	}
	if !bytes.Equal(caPEM, caAfterHeal) {
		t.Fatal("missing server.crt/key should not replace the CA")
	}
	assertOpenVPNServerCertMatches(t, dir, "203.0.113.10", caAfterHeal)

	// 自愈 2：只缺 server.key（旧实现判定已初始化，不会修复）。
	if err := os.Remove(filepath.Join(dir, "server.key")); err != nil {
		t.Fatal(err)
	}
	changed, err = ensureOpenVPNServerCertIn(dir, "203.0.113.10")
	if err != nil || !changed {
		t.Fatalf("missing key ensure changed=%v err=%v", changed, err)
	}
	caAfterKey, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("read ca.crt: %v", err)
	}
	if !bytes.Equal(caPEM, caAfterKey) {
		t.Fatal("missing server.key should not replace the CA")
	}
	assertOpenVPNServerCertMatches(t, dir, "203.0.113.10", caAfterKey)

	// server.ext 丢失（无法确认证书 SAN 是否匹配）时重签，CA 依旧不变。
	if err := os.Remove(filepath.Join(dir, "server.ext")); err != nil {
		t.Fatal(err)
	}
	changed, err = ensureOpenVPNServerCertIn(dir, "203.0.113.10")
	if err != nil || !changed {
		t.Fatalf("missing ext ensure changed=%v err=%v", changed, err)
	}
	caAfterExt, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("read ca.crt: %v", err)
	}
	if !bytes.Equal(caPEM, caAfterExt) {
		t.Fatal("missing server.ext should not replace the CA")
	}
	assertOpenVPNServerCertMatches(t, dir, "203.0.113.10", caAfterExt)

	// ca.crt 缺失时 ca-bundle 会失去服务端 CA，必须整套重建并返回 changed。
	if err := os.Remove(filepath.Join(dir, "ca.crt")); err != nil {
		t.Fatal(err)
	}
	changed, err = ensureOpenVPNServerCertIn(dir, "203.0.113.10")
	if err != nil || !changed {
		t.Fatalf("missing ca.crt ensure changed=%v err=%v", changed, err)
	}
	caAfterMissingCA, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("read ca.crt: %v", err)
	}
	if bytes.Equal(caPEM, caAfterMissingCA) {
		t.Fatal("missing ca.crt should rebuild the CA")
	}
	assertOpenVPNServerCertMatches(t, dir, "203.0.113.10", caAfterMissingCA)
}

func TestEnsureOpenVPNServerCertMissingCAKey(t *testing.T) {
	requireOpenSSL(t)
	dir := t.TempDir()
	changed, err := ensureOpenVPNServerCertIn(dir, "vpn.example.com")
	if err != nil || !changed {
		t.Fatalf("initial ensure changed=%v err=%v", changed, err)
	}
	oldCA, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("read ca.crt: %v", err)
	}
	// ca.key 缺失但现有服务端证书仍匹配当前 host：不能因为无关保存/启动就
	// 轮换 CA（否则已分发 .ovpn 全部失效）。
	if err := os.Remove(filepath.Join(dir, "ca.key")); err != nil {
		t.Fatal(err)
	}
	changed, err = ensureOpenVPNServerCertIn(dir, "vpn.example.com")
	if err != nil || changed {
		t.Fatalf("current cert without ca.key must be left alone: changed=%v err=%v", changed, err)
	}
	caStill, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("read ca.crt: %v", err)
	}
	if !bytes.Equal(oldCA, caStill) {
		t.Fatal("current cert without ca.key must not rotate the CA")
	}
	// 确实需要重签（public_host 变更）而 ca.key 缺失：旧 CA 无法续签，只能整套
	// 重建并返回 changed；新证书能通过新 CA 校验。
	changed, err = ensureOpenVPNServerCertIn(dir, "new.example.com")
	if err != nil || !changed {
		t.Fatalf("host change without CA key changed=%v err=%v", changed, err)
	}
	newCA, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("read ca.crt: %v", err)
	}
	if bytes.Equal(oldCA, newCA) {
		t.Fatal("re-sign without ca.key should rebuild the CA")
	}
	assertOpenVPNServerCertMatches(t, dir, "new.example.com", newCA)
}

package app

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"regexp"
	"router-vpn/internal/auth"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/config"
	"router-vpn/internal/domain"
	"router-vpn/internal/probe"
	"router-vpn/internal/service"
)

func TestValidPassword(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"abcd", true},
		{"pass-word_123", true},
		{"abc", false},
		{strings.Repeat("a", 64), true},
		{strings.Repeat("a", 65), false},
		{"has space", false},
		{"quote\"x", false},
		{"semi;colon", true},
		{"back\\slash", false},
		{"ctrl\x01char", false},
	}
	for _, c := range cases {
		if got := domain.ValidPassword(c.in); got != c.want {
			t.Errorf("ValidPassword(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestUsernamePattern(t *testing.T) {
	for _, name := range []string{"ab", "alice", "a.b-c_d", "User_01"} {
		if !domain.UsernameRE.MatchString(name) {
			t.Errorf("username %q should be valid", name)
		}
	}
	for _, name := range []string{"a", "", "has space", "中文", "a/b", strings.Repeat("a", 33)} {
		if domain.UsernameRE.MatchString(name) {
			t.Errorf("username %q should be invalid", name)
		}
	}
}

func TestValidPublicHost(t *testing.T) {
	for _, host := range []string{"172.16.0.2", "vpn.example.com", "a", "my-host.internal"} {
		if !domain.ValidPublicHost(host) {
			t.Errorf("host %q should be valid", host)
		}
	}
	for _, host := range []string{"", " ", "172.16.0.2:8080", "host:1194", "-bad.example", "bad-.example", "::1", "host/path", strings.Repeat("a", 254)} {
		if domain.ValidPublicHost(host) {
			t.Errorf("host %q should be invalid", host)
		}
	}
}

func TestNormalizeDNS(t *testing.T) {
	out, err := normalizeDNS([]string{" 223.5.5.5 ", "223.5.5.5", "", "1.1.1.1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 2 || out[0] != "223.5.5.5" || out[1] != "1.1.1.1" {
		t.Fatalf("out = %v", out)
	}
	if _, err := normalizeDNS(nil); err == nil {
		t.Error("expected error for empty DNS list")
	}
	if _, err := normalizeDNS([]string{"not-an-ip"}); err == nil {
		t.Error("expected error for invalid DNS")
	}
	if _, err := normalizeDNS([]string{"2001:db8::1"}); err == nil {
		t.Error("expected error for IPv6 DNS")
	}
	if _, err := normalizeDNS([]string{"1.1.1.1", "1.0.0.1", "8.8.8.8", "8.8.4.4", "9.9.9.9"}); err == nil {
		t.Error("expected error for more than 4 DNS servers")
	}
}

func TestNormalizeStateMigration(t *testing.T) {
	st := domain.State{Schema: 1, Users: []domain.User{{Username: "old", Enabled: false}}}
	if !normalizeState(&st) {
		t.Fatal("expected state to change")
	}
	if st.Schema != 11 {
		t.Errorf("schema = %d, want 11", st.Schema)
	}
	if !st.SetupDone || st.EntryEnabled {
		t.Errorf("legacy install should be marked setup done with entry disabled: setup_done=%v entry_enabled=%v", st.SetupDone, st.EntryEnabled)
	}
	if st.OpenVPNPoolStart != "10.8.0.2" || st.OpenVPNPoolEnd != "10.8.0.253" || st.L2TPPoolStart != "10.77.0.2" || st.WGPoolStart != "10.66.0.2" {
		t.Errorf("default pools not migrated: %+v", st)
	}
	if len(st.BillingRules) != 4 {
		t.Fatalf("default billing rules = %d, want 4", len(st.BillingRules))
	}
	if st.BillingRules[0].CycleMode != "none" || st.BillingRules[1].QuotaBytes != 500*domain.BytesPerGiB || st.BillingRules[2].DownloadKbps != 4096 || st.BillingRules[3].CycleMode != "quarter" {
		t.Errorf("unexpected default rules: %+v", st.BillingRules)
	}
	if !st.Users[0].Enabled {
		t.Error("legacy users should be enabled during migration")
	}
	if len(st.DNS) != len(domain.DefaultDNS) || st.DNS[0] != domain.DefaultDNS[0] {
		t.Errorf("dns = %v", st.DNS)
	}
	if normalizeState(&st) {
		t.Error("normalized state should be stable")
	}
}

func TestNormalizeStateKeepsConfiguredDNS(t *testing.T) {
	st := domain.State{Schema: 11, DNS: []string{"1.1.1.1"}, OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820,
		OpenVPNPoolStart: "10.8.0.2", OpenVPNPoolEnd: "10.8.0.253", L2TPPoolStart: "10.77.0.2", L2TPPoolEnd: "10.77.0.254", WGPoolStart: "10.66.0.2", WGPoolEnd: "10.66.0.254"}
	if normalizeState(&st) {
		t.Error("no changes expected")
	}
	if len(st.DNS) != 1 || st.DNS[0] != "1.1.1.1" {
		t.Errorf("dns = %v", st.DNS)
	}
}

func TestNormalizeStateDefaultsOpenVPNPort(t *testing.T) {
	st := domain.State{Schema: 8, DNS: []string{"1.1.1.1"}}
	if !normalizeState(&st) {
		t.Error("expected state with missing openvpn_port to be migrated")
	}
	if st.OpenVPNPort != 1194 || st.L2TPPort != 1701 || st.WireGuardPort != 51820 {
		t.Errorf("openvpn port = %d, want 1194; l2tp=%d want 1701; wireguard=%d want 51820", st.OpenVPNPort, st.L2TPPort, st.WireGuardPort)
	}
	st2 := domain.State{Schema: 8, DNS: []string{"1.1.1.1"}, OpenVPNPort: 70000, L2TPPort: -1, WireGuardPort: 70001}
	normalizeState(&st2)
	if st2.OpenVPNPort != 1194 || st2.L2TPPort != 1701 || st2.WireGuardPort != 51820 {
		t.Errorf("invalid ports not reset: %+v", []int{st2.OpenVPNPort, st2.L2TPPort, st2.WireGuardPort})
	}
}

func TestServicePortUpdatesAndConflicts(t *testing.T) {
	dir := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath, eventsPath = dir+"/state.json", dir+"/events.json"
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	a := &App{State: domain.State{Schema: 8, DNS: []string{"1.1.1.1"}, OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820}, skipApplyFiles: true}
	if err := a.setServicePort("openvpn", 8443); err != nil {
		t.Fatalf("openvpn port update: %v", err)
	}
	if a.State.OpenVPNPort != 8443 {
		t.Fatalf("openvpn port = %d, want 8443", a.State.OpenVPNPort)
	}
	if err := a.setServicePort("l2tp", 8443); err == nil {
		t.Fatal("expected duplicate port to be rejected")
	}
	if err := a.setServicePort("l2tp", 1702); err != nil {
		t.Fatalf("l2tp port update: %v", err)
	}
	if err := a.setServicePort("wireguard", 51821); err != nil {
		t.Fatalf("wireguard port update: %v", err)
	}
	if a.State.L2TPPort != 1702 || a.State.WireGuardPort != 51821 {
		t.Fatalf("ports = %d/%d, want 1702/51821", a.State.L2TPPort, a.State.WireGuardPort)
	}
	// Settings save without port fields must preserve custom service ports.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"public_host":"vpn.example.com","dns":["1.1.1.1"]}`))
	a.handleSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings save status = %d body=%s", rec.Code, rec.Body.String())
	}
	if a.State.OpenVPNPort != 8443 || a.State.L2TPPort != 1702 || a.State.WireGuardPort != 51821 {
		t.Fatalf("settings save reset custom ports: %+v", []int{a.State.OpenVPNPort, a.State.L2TPPort, a.State.WireGuardPort})
	}
}

func TestCustomL2TPAndWireGuardPorts(t *testing.T) {
	st := domain.State{DNS: []string{"1.1.1.1"}, L2TPPort: 1702, WireGuardPort: 51821}
	if xl2tp := config.XL2TPDConfText(st); !strings.Contains(xl2tp, "port = 1702\n") || strings.Contains(xl2tp, "port = 1701\n") {
		t.Errorf("xl2tpd config missing custom port:\n%s", xl2tp)
	}
	if ipsec := config.L2TPIPSecConfigText(st); !strings.Contains(ipsec, "leftprotoport=17/1702\n") {
		t.Errorf("ipsec config missing custom l2tp port:\n%s", ipsec)
	}
	if wg := config.WireGuardConfigText(st); !strings.Contains(wg, "ListenPort = 51821\n") || strings.Contains(wg, "ListenPort = 51820\n") {
		t.Errorf("wireguard server config missing custom port:\n%s", wg)
	}
	user := domain.User{Username: "alice", WGPrivateKey: "priv", WGAddress: "10.66.0.2"}
	if client := wireGuardClientConfig("vpn.example.com", 51821, "pub", user, nil, domain.WireGuardAdvanced{}); !strings.Contains(client, "Endpoint = vpn.example.com:51821\n") {
		t.Errorf("wireguard client config missing custom port:\n%s", client)
	}
}

func TestOpenVPNServerConfigUsesCustomPort(t *testing.T) {
	cfg := config.OpenVPNServerConfigText(domain.State{Schema: 8, DNS: []string{"223.5.5.5"}, OpenVPNPort: 8443})
	if !strings.Contains(cfg, "port 8443\n") || strings.Contains(cfg, "port 1194\n") {
		t.Errorf("server config did not use custom port:\n%s", cfg)
	}
}

func TestOpenVPNServerConfigText(t *testing.T) {
	st := domain.State{
		Schema: 3,
		DNS:    []string{"223.5.5.5", "119.29.29.29"},
		Users:  []domain.User{{Username: "alice", Password: "secret", Enabled: true}},
	}
	cfg := config.OpenVPNServerConfigText(st)
	for _, want := range []string{
		"port 1194",
		"server 10.8.0.0 255.255.255.0 nopool",
		"ifconfig-pool 10.8.0.2 10.8.0.253 255.255.255.0",
		"status /var/lib/router-vpn/openvpn-status.txt 2",
		"status-version 3",
		"data-ciphers AES-256-GCM:AES-128-GCM:AES-256-CBC:AES-128-CBC",
		"reneg-sec 0",
		"keepalive 5 180",
		`push "reneg-sec 0"`,
		"compress migrate",
		"topology subnet",
		"management /var/run/router-vpn-openvpn.sock unix",
		"\nauth SHA256\n",
		`push "dhcp-option DNS 223.5.5.5"`,
		`push "dhcp-option DNS 119.29.29.29"`,
		"auth-user-pass-verify /opt/router-vpn/openvpn-auth.sh via-file",
		"verify-client-cert require",
		"ca /etc/router-vpn/openvpn/ca-bundle.crt",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("server config missing %q", want)
		}
	}
	if strings.Contains(cfg, "verify-client-cert none") {
		t.Error("server config must require the per-user client certificate")
	}

	if !strings.Contains(cfg, "tls-auth ") || strings.Contains(cfg, "tls-crypt") {
		t.Error("server config should enable tls-auth (iKuai supports tls_auth) and not tls-crypt")
	}
}

func TestOpenVPNServerConfigLZOSwitch(t *testing.T) {
	off := false
	cfg := config.OpenVPNServerConfigText(domain.State{Schema: 8, DNS: []string{"223.5.5.5"}, OpenVPNLZO: &off})
	if !strings.Contains(cfg, "allow-compression no") || strings.Contains(cfg, "compress migrate") {
		t.Errorf("LZO off config should disallow compression:\n%s", cfg)
	}
	on := true
	cfg = config.OpenVPNServerConfigText(domain.State{Schema: 8, DNS: []string{"223.5.5.5"}, OpenVPNLZO: &on})
	if !strings.Contains(cfg, "compress migrate") || strings.Contains(cfg, "allow-compression no") {
		t.Errorf("LZO on config should enable compression migration:\n%s", cfg)
	}
}

func TestOpenVPNClientConfigText(t *testing.T) {
	user := domain.User{Username: "alice", Password: "secret", Enabled: true,
		OVPNClientCert: "-----BEGIN CERTIFICATE-----\nCLICERT\n-----END CERTIFICATE-----\n",
		OVPNClientKey:  "-----BEGIN PRIVATE KEY-----\nCLIKEY\n-----END PRIVATE KEY-----\n"}
	cfg := config.OpenVPNClientConfigText("vpn.example.com", "-----BEGIN CERTIFICATE-----\nABC\n-----END CERTIFICATE-----\n", "-----BEGIN OpenVPN Static key V1-----\nKEY\n-----END OpenVPN Static key V1-----\n", user, 1194, domain.OpenVPNAdvanced{})
	for _, want := range []string{
		"remote vpn.example.com 1194",
		"auth-user-pass",
		"remote-cert-tls server",
		"cipher AES-256-GCM",
		"<ca>\n-----BEGIN CERTIFICATE-----",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("client config missing %q", want)
		}
	}
	if !strings.Contains(cfg, "tls-auth [inline] 1") || !strings.Contains(cfg, "<tls-auth>") || strings.Contains(cfg, "tls-crypt") {
		t.Error("client config must carry the tls-auth key")
	}
	if !strings.Contains(cfg, "<cert>\n-----BEGIN CERTIFICATE-----\nCLICERT") || !strings.Contains(cfg, "<key>\n-----BEGIN PRIVATE KEY-----\nCLIKEY") {
		t.Error("client config must carry the per-user client certificate and key")
	}
	custom := config.OpenVPNClientConfigText("vpn.example.com", "CA", "KEY", user, 8443, domain.OpenVPNAdvanced{})
	if !strings.Contains(custom, "remote vpn.example.com 8443") {
		t.Errorf("client config did not use custom port:\n%s", custom)
	}
}

func TestL2TPConfigTexts(t *testing.T) {
	st := domain.State{PublicHost: "vpn.example.com", DNS: []string{"1.1.1.1", "8.8.8.8"}}
	ppp := config.L2TPPPPOptionsText(st)
	for _, want := range []string{
		"name router-vpn",
		"10.77.0.1:",
		"ms-dns 1.1.1.1",
		"ms-dns 8.8.8.8",
		"mtu 1400",
		"lcp-echo-interval 10",
		"lcp-echo-failure 0",
	} {
		if !strings.Contains(ppp, want) {
			t.Errorf("ppp options missing %q", want)
		}
	}
	if strings.Contains(ppp, "lcp-echo-interval 30") || strings.Contains(ppp, "lcp-echo-failure 4") {
		t.Error("ppp options still enable LCP echo failure that iKuai clients fail")
	}
	xl2tpd := config.XL2TPDConfText(st)
	for _, want := range []string{"force userspace = yes", "require chap = yes", "assign ip = yes", "ip range = 10.77.0.2-10.77.0.254", "pppoptfile = /etc/ppp/options.xl2tpd"} {
		if !strings.Contains(xl2tpd, want) {
			t.Errorf("xl2tpd config missing %q", want)
		}
	}
	ipsec := config.L2TPIPSecConfigText(st)
	for _, want := range []string{"uniqueids=yes", "left=vpn.example.com", "leftprotoport=17/1701", "dpdaction=none"} {
		if !strings.Contains(ipsec, want) {
			t.Errorf("ipsec config missing %q", want)
		}
	}
	if !strings.Contains(ipsec, "dpddelay=60s") || !strings.Contains(ipsec, "dpdtimeout=180s") {
		t.Error("ipsec config must use dpddelay=60s with dpdtimeout=180s (dpdtimeout must exceed dpddelay or iKuai SAs drop every ~6 minutes)")
	}
	if strings.Contains(ipsec, "dpddelay=300s") || strings.Contains(ipsec, "dpdtimeout=120s") {
		t.Error("ipsec config still has the old 300s/120s DPD timers that kill iKuai L2TP SAs after ~5 minutes")
	}
	if strings.Contains(ipsec, "uniqueids=no") {
		t.Error("ipsec config must replace old SAs from the same peer (uniqueids=yes)")
	}
	hook := config.PPPUpHookText()
	for _, want := range []string{
		"#!/bin/sh",
		"PPP_IFACE",
		"PPP_REMOTE",
		"ip -4 -o addr show dev \"$OTHER\"",
		"peer $PEER/32",
		"/run/ppp${OTHER#ppp}.pid",
		"kill -TERM \"$PID\"",
	} {
		if !strings.Contains(hook, want) {
			t.Errorf("ppp-up hook missing %q", want)
		}
	}
}

func TestWireGuardConfigTextOnlyEnabledUsers(t *testing.T) {
	st := domain.State{
		WGServerPrivateKey: "SERVERPRIVATE",
		Users: []domain.User{
			{Username: "alice", Enabled: true, WGPublicKey: "ALICEPUB", WGPreSharedKey: "ALICEPSK", WGAddress: "10.66.0.2"},
			{Username: "bob", Enabled: false, WGPublicKey: "BOBPUB", WGPreSharedKey: "BOBPSK", WGAddress: "10.66.0.3"},
		},
	}
	cfg := config.WireGuardConfigText(st)
	for _, want := range []string{"PrivateKey = SERVERPRIVATE", "PublicKey = ALICEPUB", "PresharedKey = ALICEPSK", "AllowedIPs = 10.66.0.2/32"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("wg config missing %q", want)
		}
	}
	if strings.Contains(cfg, "BOBPUB") || strings.Contains(cfg, "bob") {
		t.Error("disabled user should not be present in wg config")
	}
}

func TestL2TPChapSecretsTextOnlyEnabledUsers(t *testing.T) {
	st := domain.State{Users: []domain.User{
		{Username: "alice", Password: "pw1", Enabled: true, L2TPAddress: "10.77.0.2"},
		{Username: "bob", Password: "pw2", Enabled: false, L2TPAddress: "10.77.0.3"},
	}}
	text := config.L2TPChapSecretsText(st)
	if !strings.Contains(text, `alice * "pw1" *`) {
		t.Errorf("missing enabled user (with address wildcard): %q", text)
	}
	if strings.Contains(text, "10.77.0.") {
		t.Errorf("chap-secrets must not contain static L2TP addresses: %q", text)
	}
	if strings.Contains(text, "bob") {
		t.Errorf("disabled user leaked: %q", text)
	}
}

func TestWithSecurityHeaders(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := api.WithSecurityHeaders(next)

	for _, path := range []string{"/api/status", "/"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		h := rec.Header()
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: missing nosniff", path)
		}
		if h.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: missing X-Frame-Options", path)
		}
		if h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: missing Referrer-Policy", path)
		}
		if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s: unexpected CSP %q", path, csp)
		}
		if h.Get("Permissions-Policy") == "" {
			t.Errorf("%s: missing Permissions-Policy", path)
		}
		if h.Get("Strict-Transport-Security") != "" {
			t.Errorf("%s: HSTS should only be sent over HTTPS", path)
		}
	}
	httpsReq := httptest.NewRequest(http.MethodGet, "https://example/", nil)
	httpsReq.TLS = &tls.ConnectionState{}
	httpsRec := httptest.NewRecorder()
	handler.ServeHTTP(httpsRec, httpsReq)
	if httpsRec.Header().Get("Strict-Transport-Security") != "max-age=31536000" {
		t.Errorf("HTTPS response missing HSTS: %q", httpsRec.Header().Get("Strict-Transport-Security"))
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/users", nil))
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("api Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Header().Get("Cache-Control") == "no-store" {
		t.Error("index should not inherit API no-store header")
	}
}

func TestIsHTTPSRequest(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example/", nil)
	if api.IsHTTPSRequest(req) {
		t.Error("plain HTTP should not be HTTPS")
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	// 默认不信任任何代理：伪造的 X-Forwarded-Proto 不算 HTTPS（Phase 4f）。
	if api.IsHTTPSRequest(req) {
		t.Error("X-Forwarded-Proto from an untrusted peer must be ignored")
	}
	oldProxies := api.TrustedProxies()
	api.SetTrustedProxies(api.ParseTrustedProxies("192.0.2.0/24"))
	defer api.SetTrustedProxies(oldProxies)
	if !api.IsHTTPSRequest(req) {
		t.Error("X-Forwarded-Proto: https from a trusted proxy should be detected")
	}
	req2 := httptest.NewRequest(http.MethodGet, "https://example/", nil)
	req2.TLS = &tls.ConnectionState{}
	if !api.IsHTTPSRequest(req2) {
		t.Error("TLS connection should be detected")
	}
}

// TestTrustedProxyClientIP：只有可信代理的 X-Forwarded-For 才会被采信，且只取
// 从右往左第一个不在白名单里的地址（左侧条目客户端可伪造）。
func TestTrustedProxyClientIP(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "198.51.100.7:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := api.ClientIP(req); got != "198.51.100.7" {
		t.Fatalf("untrusted peer: clientIP = %q, want direct remote", got)
	}
	oldProxies := api.TrustedProxies()
	api.SetTrustedProxies(api.ParseTrustedProxies("10.0.0.0/8, 192.168.1.10"))
	defer api.SetTrustedProxies(oldProxies)
	req.RemoteAddr = "10.1.2.3:5555"
	req.Header.Set("X-Forwarded-For", "1.2.3.4, 203.0.113.9")
	if got := api.ClientIP(req); got != "203.0.113.9" {
		t.Fatalf("trusted peer: clientIP = %q, want rightmost untrusted hop", got)
	}
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 10.9.9.9")
	if got := api.ClientIP(req); got != "203.0.113.9" {
		t.Fatalf("clientIP = %q, want to skip trusted hops", got)
	}
	req.Header.Set("X-Forwarded-For", "not-an-ip")
	if got := api.ClientIP(req); got != "10.1.2.3" {
		t.Fatalf("clientIP = %q, want fallback to proxy address", got)
	}
}

func TestLoginCookieSecureFlag(t *testing.T) {
	newApp := func() *App {
		return &App{
			State:    domain.State{Schema: 3, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("pass")},
			sessions: make(map[string]*adminSession),
		}
	}
	body := `{"username":"admin","password":"pass"}`

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://example/api/auth/login", strings.NewReader(body))
	newApp().handleLogin(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		User string `json:"user"`
		CSRF string `json:"csrf"`
	}
	decodeData(t, rec, &payload)
	if payload.CSRF == "" {
		t.Fatalf("unexpected login body: %s", rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Secure {
		t.Fatalf("http cookie should not be Secure: %+v", cookies)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "https://example/api/auth/login", strings.NewReader(body))
	req.TLS = &tls.ConnectionState{}
	newApp().handleLogin(rec, req)
	cookies = rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatalf("https cookie should be Secure+HttpOnly: %+v", cookies)
	}
}

func TestHandleSessionCloseValidation(t *testing.T) {
	app := &App{}
	call := func(method, body string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/sessions/close", strings.NewReader(body))
		app.handleSessionClose(rec, req)
		return rec.Code
	}
	if code := call(http.MethodGet, ""); code != http.StatusMethodNotAllowed {
		t.Errorf("GET status = %d, want 405", code)
	}
	if code := call(http.MethodPost, "{bad"); code != http.StatusBadRequest {
		t.Errorf("malformed body status = %d, want 400", code)
	}
	if code := call(http.MethodPost, `{}`); code != http.StatusBadRequest {
		t.Errorf("empty interface status = %d, want 400", code)
	}
	for _, body := range []string{
		`{"protocol":"openvpn"}`,
		`{"protocol":"openvpn","client_id":"../../x"}`,
		`{"protocol":"sstp"}`,
	} {
		if code := call(http.MethodPost, body); code != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400", body, code)
		}
	}
	for _, iface := range []string{"eth0", "ppp0;id", "../ppp0", "ppp"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/close", strings.NewReader(`{"interface":"`+iface+`"}`))
		app.handleSessionClose(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("interface %q status = %d, want 400", iface, rec.Code)
		}
	}
}

func TestWithSessionRejectsMissingCSRF(t *testing.T) {
	app := &App{
		State:    domain.State{AdminUser: "admin", AdminPasswordHash: auth.HashPassword("pass")},
		sessions: map[string]*adminSession{},
	}
	called := false
	h := app.withSession(func(w http.ResponseWriter, r *http.Request) { called = true })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(`{}`))
	h(rec, req)
	if rec.Code != http.StatusUnauthorized || called {
		t.Fatalf("expected 401 without session, got %d", rec.Code)
	}

	session := &adminSession{Token: "tok", Username: "admin", CSRF: "csrf", Expires: time.Now().Add(time.Hour)}
	app.sessions["tok"] = session
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(`{}`))
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "tok"})
	h(rec, req)
	if rec.Code != http.StatusForbidden || called {
		t.Fatalf("expected 403 without CSRF header, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(`{}`))
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "tok"})
	req.Header.Set("X-CSRF-Token", "csrf")
	h(rec, req)
	if rec.Code != http.StatusOK || !called {
		t.Fatalf("expected handler to run with valid CSRF, got %d", rec.Code)
	}
}

func TestSettingsUpdatesOpenVPNPort(t *testing.T) {
	dir := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath, eventsPath = dir+"/state.json", dir+"/events.json"
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	a := &App{State: domain.State{Schema: 8, PublicHost: "vpn.example.com", DNS: []string{"1.1.1.1"}, OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820}, skipApplyFiles: true}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"public_host":"vpn.example.com","openvpn_port":8443,"dns":["1.1.1.1"]}`))
	a.handleSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if a.State.OpenVPNPort != 8443 {
		t.Fatalf("port = %d, want 8443", a.State.OpenVPNPort)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"public_host":"vpn.example.com","openvpn_port":8080,"dns":["1.1.1.1"]}`))
	a.handleSettings(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("reserved port status = %d, want 400", rec.Code)
	}
}

func TestNATScriptOpensUFWPorts(t *testing.T) {
	script := config.NATScriptText(domain.State{})
	for _, want := range []string{
		"net.ipv4.ip_forward=1",
		"10.8.0.0/24", "10.66.0.0/24", "10.77.0.0/24",
		"ip rule add from 10.8.0.0/24 lookup main pref 8000",
		"ip rule add from 10.66.0.0/24 lookup main pref 8001",
		"ip rule add from 10.77.0.0/24 lookup main pref 8002",
		"ufw status", "1194/udp", "1701/udp", "500/udp", "4500/udp", "51820/udp",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("nat.sh missing %q", want)
		}
	}
	// 面板端口绝不自动放行：暴露管理面必须是运维的显式决定（Phase 4b）。
	if strings.Contains(script, "8080/tcp") || strings.Contains(script, "for rule in 8080") {
		t.Errorf("nat.sh must not open the panel port:\n%s", script)
	}
	custom := config.NATScriptText(domain.State{OpenVPNPort: 8443})
	if !strings.Contains(custom, "8443/udp") || strings.Contains(custom, "1194/udp") {
		t.Errorf("nat.sh did not use custom OpenVPN port:\n%s", custom)
	}
}

func TestPanelPortSetting(t *testing.T) {
	if got := domain.PanelPortOf(domain.State{}); got != 8080 {
		t.Fatalf("default panel port = %d, want 8080", got)
	}
	if got := domain.PanelPortOf(domain.State{PanelPort: 28472}); got != 28472 {
		t.Fatalf("custom panel port = %d, want 28472", got)
	}
	nat := config.NATScriptText(domain.State{PanelPort: 28472})
	if strings.Contains(nat, "28472") || strings.Contains(nat, "8080") {
		t.Fatalf("NAT script must not reference the panel port at all:\n%s", nat)
	}
}

func TestInitPanelPortFromEnv(t *testing.T) {
	t.Setenv("ROUTER_VPN_PANEL_PORT", "")
	if port, err := initPanelPortFromEnv(); err != nil || port != 8080 {
		t.Fatalf("default init panel port = %d, err=%v; want 8080", port, err)
	}
	t.Setenv("ROUTER_VPN_PANEL_PORT", "28473")
	if port, err := initPanelPortFromEnv(); err != nil || port != 28473 {
		t.Fatalf("custom init panel port = %d, err=%v; want 28473", port, err)
	}
	// Service ports are randomized into 20000-59999 at install time, so the
	// well-known VPN ports no longer conflict with the panel port; only the
	// IPsec fixed ports and out-of-range values are rejected here.
	for _, bad := range []string{"80", "500", "4500", "70000", "abc"} {
		t.Setenv("ROUTER_VPN_PANEL_PORT", bad)
		if _, err := initPanelPortFromEnv(); err == nil {
			t.Errorf("ROUTER_VPN_PANEL_PORT=%q should be rejected", bad)
		}
	}
}

func TestDefaultVersion(t *testing.T) {
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(version) {
		t.Fatalf("version %q is not x.y.z", version)
	}
	a := &App{}
	req := httptest.NewRequest(http.MethodGet, "/api/version", nil)
	rec := httptest.NewRecorder()
	a.handleVersion(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct {
		Version string `json:"version"`
	}
	decodeData(t, rec, &body)
	if body.Version != version {
		t.Fatalf("version body = %q, want %q", body.Version, version)
	}
	req2 := httptest.NewRequest(http.MethodPost, "/api/version", nil)
	rec2 := httptest.NewRecorder()
	a.handleVersion(rec2, req2)
	if rec2.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec2.Code)
	}
}

func TestProbeStats(t *testing.T) {
	now := time.Now()
	samples := []probe.Sample{
		{At: now.Add(-30 * time.Second), OK: true, RTTms: 10},
		{At: now.Add(-20 * time.Second), OK: false},
		{At: now.Add(-10 * time.Second), OK: true, RTTms: 20},
		{At: now.Add(-90 * time.Second), OK: false},
	}
	count, fails, loss, rtt := probe.Stats(samples, now)
	if count != 3 || fails != 1 {
		t.Fatalf("probe.Stats count=%d fails=%d, want 3/1", count, fails)
	}
	if loss < 33 || loss > 34 {
		t.Errorf("probe.Stats loss=%v, want ~33.3", loss)
	}
	if rtt != 15 {
		t.Errorf("probe.Stats avgRtt=%v, want 15", rtt)
	}
}

func TestOpenVPNCABundleTextIncludesUserCAs(t *testing.T) {
	st := domain.State{Users: []domain.User{
		{Username: "alice", Enabled: true, AllowedServices: []string{"openvpn"}, OVPNCACert: "CERT-ALICE"},
		{Username: "bob", Enabled: true, AllowedServices: []string{"l2tp"}, OVPNCACert: "CERT-BOB"},
	}}
	bundle := config.OpenVPNCABundleText(st, "CERT-SERVER")
	if !strings.Contains(bundle, "CERT-SERVER") {
		t.Error("bundle missing server CA")
	}
	if !strings.Contains(bundle, "CERT-ALICE") {
		t.Error("bundle missing enabled openvpn user CA")
	}
	if strings.Contains(bundle, "CERT-BOB") {
		t.Error("bundle must not include CA of a user without openvpn service")
	}
}

func TestBuildUserAuthInfoL2TP(t *testing.T) {
	user := domain.User{Username: "alice", Password: "secret", Enabled: true, AllowedServices: []string{"l2tp"}}
	items := buildUserAuthInfo(user, "vpn.example.com", 1194, 1701, 51820, "WGPUB", nil, "PSK12345678", "", domain.OpenVPNAdvanced{}, domain.WireGuardAdvanced{}, true)
	if len(items) != 1 || items[0].Protocol != "l2tp" {
		t.Fatalf("items = %+v, want single l2tp item", items)
	}
	for _, want := range []string{"vpn.example.com", "1701", "alice", "secret", "PSK12345678"} {
		if !strings.Contains(items[0].Text, want) {
			t.Errorf("l2tp auth info missing %q", want)
		}
	}
}

func TestBuildUserAuthInfoOpenVPNIKuaiOnly(t *testing.T) {
	user := domain.User{
		Username: "alice", Password: "secret", Enabled: true,
		AllowedServices: []string{"openvpn"},
		OVPNCACert:      "-----BEGIN CERTIFICATE-----\nUSER-CA-DEMO\n-----END CERTIFICATE-----",
		OVPNClientCert:  "-----BEGIN CERTIFICATE-----\nCLIENT-DEMO\n-----END CERTIFICATE-----",
		OVPNClientKey:   "-----BEGIN PRIVATE KEY-----\nKEY-DEMO\n-----END PRIVATE KEY-----",
	}
	prevCA := buildOpenVPNGlobalCA
	buildOpenVPNGlobalCA = func() string {
		return "-----BEGIN CERTIFICATE-----\nGLOBAL-CA-DEMO\n-----END CERTIFICATE-----"
	}
	t.Cleanup(func() { buildOpenVPNGlobalCA = prevCA })
	items := buildUserAuthInfo(user, "vpn.example.com", 1194, 1701, 51820, "WGPUB", nil, "PSK12345678", "", domain.OpenVPNAdvanced{TLSMode: "off"}, domain.WireGuardAdvanced{}, true)
	// 用户页「复制」弹窗只要爱快填写项（+ 逐项单值按钮）；连接信息 / .ovpn 不再作为复制项。
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1 openvpn item (ikuai guide only)", len(items))
	}
	ik := items[0]
	if !strings.Contains(ik.Label, "爱快填写项") || !strings.Contains(ik.Text, "GLOBAL-CA-DEMO") || !strings.Contains(ik.Text, "CLIENT-DEMO") || !strings.Contains(ik.Text, "KEY-DEMO") {
		t.Errorf("ikuai item missing global CA or per-field values")
	}
	if strings.Contains(ik.Text, "USER-CA-DEMO") {
		t.Errorf("ikuai CA field must not use the user personal CA")
	}
	// TLS 关闭 → 没有静态密钥按钮，剩 CA / 客户端证书 / 客户端私钥三项。
	byKey := map[string]service.AuthField{}
	for _, f := range ik.Fields {
		byKey[f.Key] = f
	}
	if len(byKey) != 3 {
		t.Fatalf("fields = %+v, want ca/cert/key (no tls_auth when tls off)", ik.Fields)
	}
	if _, ok := byKey["tls_auth"]; ok {
		t.Errorf("tls off must not offer a static key field")
	}
	if !strings.Contains(byKey["ca"].Value, "GLOBAL-CA-DEMO") || byKey["ca"].Label == "" {
		t.Errorf("ca field = %+v, want global CA", byKey["ca"])
	}
	if !strings.Contains(byKey["cert"].Value, "CLIENT-DEMO") || !strings.Contains(byKey["key"].Value, "KEY-DEMO") {
		t.Errorf("cert/key fields missing: %+v", byKey)
	}
	for _, it := range items {
		if it.Hint == "" {
			t.Errorf("item %q missing usage hint", it.Label)
		}
	}
}

func TestBuildUserAuthInfoIKuaiFieldsIncludeStaticKey(t *testing.T) {
	prevCA := buildOpenVPNGlobalCA
	buildOpenVPNGlobalCA = func() string { return "GLOBALCA" }
	t.Cleanup(func() { buildOpenVPNGlobalCA = prevCA })
	user := domain.User{Username: "ik", Password: "pw", Enabled: true, AllowedServices: []string{"openvpn"},
		OVPNCACert: "CA", OVPNClientCert: "CERT", OVPNClientKey: "KEY"}
	items := buildUserAuthInfo(user, "h", 1194, 1701, 51820, "", nil, "psk", "TA-KEY-DEMO", domain.OpenVPNAdvanced{}, domain.WireGuardAdvanced{}, true)
	if len(items) != 1 || len(items[0].Fields) != 4 {
		t.Fatalf("want ikuai item with 4 fields, got %+v", items)
	}
	keys := []string{}
	for _, f := range items[0].Fields {
		keys = append(keys, f.Key)
	}
	if strings.Join(keys, ",") != "tls_auth,ca,cert,key" {
		t.Errorf("field order = %v, want tls_auth,ca,cert,key", keys)
	}
	for _, f := range items[0].Fields {
		if f.Label == "" || f.Value == "" {
			t.Errorf("field %+v missing label or value", f)
		}
	}
}

func TestBuildUserAuthInfoIKuaiStaticKey(t *testing.T) {
	user := domain.User{Username: "ik", Password: "pw", Enabled: true, AllowedServices: []string{"openvpn"},
		OVPNCACert: "CA", OVPNClientCert: "CERT", OVPNClientKey: "KEY"}
	items := buildUserAuthInfo(user, "h", 1194, 1701, 51820, "", nil, "psk", "TA-KEY-DEMO", domain.OpenVPNAdvanced{}, domain.WireGuardAdvanced{}, true)
	var ik string
	for _, it := range items {
		if strings.Contains(it.Label, "爱快填写项") {
			ik = it.Text
		}
	}
	if !strings.Contains(ik, "TA-KEY-DEMO") || !strings.Contains(ik, "静态密钥(tls-auth)") {
		t.Fatalf("ikuai item must carry static key and tls-auth mode instruction, got %q", ik)
	}
	if strings.Contains(ik, "账号认证」：填 CA") {
		t.Errorf("tls-auth server must not instruct account-auth mode")
	}
}

func TestOpenVPNCertOnlyServerConfig(t *testing.T) {
	st := domain.State{
		Schema: 3,
		DNS:    []string{"223.5.5.5"},
		OpenVPNAdvanced: domain.OpenVPNAdvanced{
			TLSMode:          "tls-crypt",
			AuthMode:         "cert-only",
			VerifyClientCert: "require",
		},
	}
	cfg := config.OpenVPNServerConfigText(st)
	for _, want := range []string{
		"tls-crypt /etc/router-vpn/openvpn/ta.key",
		"verify-client-cert require",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("cert-only config missing %q\n%s", want, cfg)
		}
	}
	// iKuai static-key modes send no credentials: the verify script and
	// username-as-common-name must be absent or OpenVPN 2.5 rejects the empty
	// username/password even with auth-user-pass-optional.
	for _, absent := range []string{
		"auth-user-pass-verify",
		"username-as-common-name",
		"auth-user-pass-optional",
	} {
		if strings.Contains(cfg, absent) {
			t.Errorf("cert-only config must not contain %q\n%s", absent, cfg)
		}
	}
}

func TestOpenVPNCertOnlyClientConfig(t *testing.T) {
	user := domain.User{Username: "ik", Password: "pw", Enabled: true, OVPNClientCert: "CERT", OVPNClientKey: "KEY"}
	cfg := config.OpenVPNClientConfigText("h", "CA", "TA", user, 47941, domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only"})
	if strings.Contains(cfg, "auth-user-pass") {
		t.Errorf("cert-only client config must not prompt for credentials\n%s", cfg)
	}
	if !strings.Contains(cfg, "<tls-crypt>") || !strings.Contains(cfg, "<cert>") || !strings.Contains(cfg, "<key>") {
		t.Errorf("cert-only client config must carry tls-crypt and client cert/key\n%s", cfg)
	}
	up := config.OpenVPNClientConfigText("h", "CA", "TA", user, 47941, domain.OpenVPNAdvanced{TLSMode: "tls-crypt"})
	if !strings.Contains(up, "auth-user-pass") {
		t.Errorf("user-pass client config must prompt for credentials")
	}
}

func TestNormalizeOpenVPNCertOnly(t *testing.T) {
	got, err := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only"})
	if err != nil {
		t.Fatalf("cert-only should be valid: %v", err)
	}
	if got.AuthMode != "cert-only" || got.VerifyClientCert != "require" {
		t.Fatalf("cert-only must force verify require, got %+v", got)
	}
	if _, err := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{AuthMode: "cert-only", VerifyClientCert: "none"}); err == nil {
		t.Error("cert-only with verify none must be rejected")
	}
	if _, err := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{AuthMode: "bogus"}); err == nil {
		t.Error("invalid auth mode must be rejected")
	}
	def, _ := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{})
	if def.AuthMode != "user-pass" {
		t.Errorf("default auth mode must be user-pass, got %q", def.AuthMode)
	}
}

func TestBuildUserAuthInfoIKuaiCertOnly(t *testing.T) {
	user := domain.User{Username: "ik", Password: "pw", Enabled: true, AllowedServices: []string{"openvpn"},
		OVPNCACert: "USERCA", OVPNClientCert: "CERT", OVPNClientKey: "KEY"}
	prevCA := buildOpenVPNGlobalCA
	buildOpenVPNGlobalCA = func() string { return "GLOBALCA" }
	t.Cleanup(func() { buildOpenVPNGlobalCA = prevCA })
	items := buildUserAuthInfo(user, "h", 47941, 1701, 51820, "", nil, "psk", "TA", domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only"}, domain.WireGuardAdvanced{}, true)
	var ik string
	for _, it := range items {
		if strings.Contains(it.Label, "爱快填写项") {
			ik = it.Text
		}
	}
	if !strings.Contains(ik, "GLOBALCA") || strings.Contains(ik, "USERCA") {
		t.Errorf("ikuai CA must be the global CA, got %q", ik)
	}
	if !strings.Contains(ik, "静态密钥(tls-crypt)") || !strings.Contains(ik, "无需账号密码") {
		t.Errorf("cert-only ikuai must instruct static-key mode without credentials, got %q", ik)
	}
}

func TestOpenVPNAdvancedServerConfig(t *testing.T) {
	st := domain.State{
		Schema: 3,
		DNS:    []string{"223.5.5.5"},
		OpenVPNAdvanced: domain.OpenVPNAdvanced{
			Proto:              "tcp",
			Topology:           "net30",
			DataCiphers:        []string{"CHACHA20-POLY1305", "AES-128-GCM"},
			AuthDigest:         "SHA1",
			TLSVersionMin:      "1.3",
			TLSMode:            "tls-crypt",
			VerifyClientCert:   "none",
			DisableDuplicateCN: true,
			TUNMTU:             1400,
			KeepalivePing:      10,
			KeepaliveTimeout:   300,
			RenegSec:           3600,
			MaxClients:         50,
			ClientToClient:     true,
			PushDNS:            []string{"1.1.1.1"},
			PushRoutes:         []string{"192.168.10.0/24"},
		},
	}
	cfg := config.OpenVPNServerConfigText(st)
	for _, want := range []string{
		"proto tcp-server",
		"topology net30",
		"ifconfig-pool 10.8.0.2 10.8.0.253\n",
		"tls-crypt /etc/router-vpn/openvpn/ta.key",
		"verify-client-cert none",
		"tls-version-min 1.3",
		"data-ciphers CHACHA20-POLY1305:AES-128-GCM",
		"auth SHA1",
		"tun-mtu 1400",
		"keepalive 10 300",
		"reneg-sec 3600",
		`push "reneg-sec 3600"`,
		"max-clients 50",
		"client-to-client",
		`push "dhcp-option DNS 1.1.1.1"`,
		`push "route 192.168.10.0 255.255.255.0"`,
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("advanced server config missing %q\n%s", want, cfg)
		}
	}
	if strings.Contains(cfg, "duplicate-cn") {
		t.Error("duplicate-cn must be omitted when disabled")
	}
	if strings.Contains(cfg, "tls-auth") {
		t.Error("tls-auth must not appear when tls-crypt is selected")
	}
}

func TestOpenVPNAdvancedClientConfigMatchesServer(t *testing.T) {
	user := domain.User{Username: "alice", Password: "secret", Enabled: true}
	adv := domain.OpenVPNAdvanced{Proto: "tcp", TLSMode: "tls-crypt", DataCiphers: []string{"AES-128-CBC", "AES-256-GCM"}, AuthDigest: "SHA1", TLSVersionMin: "1.3", TUNMTU: 1420}
	cfg := config.OpenVPNClientConfigText("vpn.example.com", "CA", "KEY", user, 8443, adv)
	for _, want := range []string{
		"proto tcp-client",
		"remote vpn.example.com 8443",
		"cipher AES-128-CBC",
		"data-ciphers AES-128-CBC:AES-256-GCM",
		"auth SHA1",
		"tls-version-min 1.3",
		"tun-mtu 1420",
		"<tls-crypt>",
		"topology subnet",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("advanced client config missing %q\n%s", want, cfg)
		}
	}
	if strings.Contains(cfg, "tls-auth") || strings.Contains(cfg, "key-direction") {
		t.Error("tls-crypt client config must not carry tls-auth lines")
	}
	// tls-auth off: no tls block at all
	off := config.OpenVPNClientConfigText("vpn.example.com", "CA", "KEY", user, 8443, domain.OpenVPNAdvanced{TLSMode: "off"})
	if strings.Contains(off, "tls-auth") || strings.Contains(off, "tls-crypt") {
		t.Error("tls auth off config must not carry tls blocks")
	}
}

func TestNormalizeOpenVPNAdvanced(t *testing.T) {
	got, err := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{})
	if err != nil {
		t.Fatalf("zero value should be valid: %v", err)
	}
	if got.Proto != "udp" || got.Topology != "subnet" || got.AuthDigest != "SHA256" || got.TLSVersionMin != "1.2" || got.TLSMode != "tls-auth" || got.VerifyClientCert != "require" || got.KeepalivePing != 5 || got.KeepaliveTimeout != 180 {
		t.Fatalf("unexpected defaults: %+v", got)
	}
	if _, err := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{Proto: "sctp"}); err == nil {
		t.Error("invalid proto should be rejected")
	}
	if _, err := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{TUNMTU: 1200}); err == nil {
		t.Error("tun mtu below 1400 should be rejected")
	}
	if _, err := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{DataCiphers: []string{"BF-CBC"}}); err == nil {
		t.Error("legacy BF-CBC cipher should be rejected")
	}
	for _, c := range []string{"AES-192-GCM", "AES-192-CBC", "CHACHA20-POLY1305", "CAMELLIA-256-CBC", "CAMELLIA-192-CBC", "CAMELLIA-128-CBC"} {
		if _, err := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{DataCiphers: []string{c}}); err != nil {
			t.Errorf("cipher %s should be allowed: %v", c, err)
		}
	}
	if _, err := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{PushRoutes: []string{"bad-route"}}); err == nil {
		t.Error("invalid push route should be rejected")
	}
	ok, err := domain.NormalizeOpenVPNAdvanced(domain.OpenVPNAdvanced{PushRoutes: []string{"192.168.10.7/24"}, DataCiphers: []string{"aes-128-gcm", "AES-128-GCM", "AES-256-CBC"}})
	if err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}
	if len(ok.PushRoutes) != 1 || ok.PushRoutes[0] != "192.168.10.0/24" {
		t.Errorf("push route not canonicalised: %+v", ok.PushRoutes)
	}
	if len(ok.DataCiphers) != 2 || ok.DataCiphers[0] != "AES-128-GCM" {
		t.Errorf("ciphers not normalised: %+v", ok.DataCiphers)
	}
}

func TestNATScriptTCPProtocol(t *testing.T) {
	script := config.NATScriptText(domain.State{OpenVPNPort: 46209, OpenVPNAdvanced: domain.OpenVPNAdvanced{Proto: "tcp"}})
	if !strings.Contains(script, "46209/tcp") || strings.Contains(script, "46209/udp") {
		t.Errorf("tcp proto should open tcp port only:\n%s", script)
	}
}

func TestL2TPAdvancedConfigs(t *testing.T) {
	st := domain.State{PublicHost: "vpn.example.com", DNS: []string{"1.1.1.1"}}
	st.L2TPAdvanced = domain.L2TPAdvanced{
		MTU: 1360, MRU: 1380, DNS: []string{"9.9.9.9"},
		LocalID: "router.example.com", RemoteID: "client.example.com",
		IKESuites: "aes256-sha256-modp3072!", ESPSuites: "aes256-sha256!",
		DisableCHAP: true, LCPEchoInterval: 20, LCPEchoFailure: 3,
	}
	ppp := config.L2TPPPPOptionsText(st)
	for _, want := range []string{
		"mtu 1360", "mru 1380",
		"ms-dns 9.9.9.9",
		"require-mschap-v2", "refuse-chap",
		"lcp-echo-interval 20", "lcp-echo-failure 3",
	} {
		if !strings.Contains(ppp, want) {
			t.Errorf("advanced ppp options missing %q\n%s", want, ppp)
		}
	}
	if strings.Contains(ppp, "require-chap") {
		t.Error("chap must be refused when disabled")
	}
	if strings.Contains(ppp, "ms-dns 1.1.1.1") {
		t.Error("custom L2TP DNS should override global DNS")
	}
	ipsec := config.L2TPIPSecConfigText(st)
	for _, want := range []string{
		"leftid=router.example.com", "rightid=client.example.com",
		"ike=aes256-sha256-modp3072!", "esp=aes256-sha256!",
	} {
		if !strings.Contains(ipsec, want) {
			t.Errorf("advanced ipsec config missing %q\n%s", want, ipsec)
		}
	}
	// defaults keep the legacy strings
	def := config.L2TPIPSecConfigText(domain.State{PublicHost: "vpn.example.com"})
	if !strings.Contains(def, domain.DefaultL2TPIKESuites) || !strings.Contains(def, domain.DefaultL2TPESPSuites) {
		t.Error("default ipsec proposals must stay unchanged")
	}
	defPPP := config.L2TPPPPOptionsText(domain.State{DNS: []string{"8.8.8.8"}})
	if !strings.Contains(defPPP, "require-mschap-v2\nrequire-chap\n") || strings.Contains(defPPP, "leftid") {
		t.Error("default pppd auth lines must stay unchanged")
	}
}

func TestNormalizeL2TPAdvanced(t *testing.T) {
	got, err := domain.NormalizeL2TPAdvanced(domain.L2TPAdvanced{})
	if err != nil {
		t.Fatalf("zero value should be valid: %v", err)
	}
	if got.MTU != 1400 || got.MRU != 1400 || got.LCPEchoInterval != 10 || got.IKESuites != domain.DefaultL2TPIKESuites {
		t.Fatalf("unexpected defaults: %+v", got)
	}
	if _, err := domain.NormalizeL2TPAdvanced(domain.L2TPAdvanced{MTU: 900}); err == nil {
		t.Error("mtu below 1000 should be rejected")
	}
	if _, err := domain.NormalizeL2TPAdvanced(domain.L2TPAdvanced{DisableCHAP: true, DisableMSCHAPv2: true}); err == nil {
		t.Error("disabling both CHAP and MSCHAPv2 should be rejected")
	}
	if _, err := domain.NormalizeL2TPAdvanced(domain.L2TPAdvanced{LocalID: "bad id"}); err == nil {
		t.Error("id with space should be rejected")
	}
	if _, err := domain.NormalizeL2TPAdvanced(domain.L2TPAdvanced{IKESuites: "aes256; rm -rf"}); err == nil {
		t.Error("suite with injected chars should be rejected")
	}
	if _, err := domain.NormalizeL2TPAdvanced(domain.L2TPAdvanced{DNS: []string{"1.1.1.1", "8.8.8.8", "9.9.9.9"}}); err == nil {
		t.Error("more than 2 DNS should be rejected")
	}
}

func TestWireGuardAdvancedConfig(t *testing.T) {
	st := domain.State{WGServerPrivateKey: "SERVERPRIVATE", Users: []domain.User{{Username: "alice", Enabled: true, WGPublicKey: "ALICEPUB", WGPreSharedKey: "ALICEPSK", WGAddress: "10.66.0.2", WGPrivateKey: "ALICEPRIV"}}}
	st.WireGuardAdvanced = domain.WireGuardAdvanced{MTU: 1380, Keepalive: 25, AllowedIPsMode: "tunnel", DisablePSK: true}
	srv := config.WireGuardConfigText(st)
	if !strings.Contains(srv, "MTU = 1380") || strings.Contains(srv, "PresharedKey") {
		t.Errorf("server config should set MTU and omit PSK:\n%s", srv)
	}
	cli := wireGuardClientConfig("vpn.example.com", 51820, "PUB", st.Users[0], nil, st.WireGuardAdvanced)
	for _, want := range []string{"MTU = 1380", "AllowedIPs = 10.66.0.0/24", "PersistentKeepalive = 25"} {
		if !strings.Contains(cli, want) {
			t.Errorf("client config missing %q\n%s", want, cli)
		}
	}
	if strings.Contains(cli, "PresharedKey") {
		t.Error("client config must omit PSK when disabled")
	}
	// default: keepalive 10, MTU 1420, full tunnel, PSK on
	defSrv := config.WireGuardConfigText(domain.State{WGServerPrivateKey: "P", Users: st.Users})
	if !strings.Contains(defSrv, "MTU = 1420") || !strings.Contains(defSrv, "PresharedKey = ALICEPSK") {
		t.Errorf("default server config unexpected:\n%s", defSrv)
	}
	defCli := wireGuardClientConfig("vpn.example.com", 51820, "PUB", st.Users[0], nil, domain.WireGuardAdvanced{})
	for _, want := range []string{"MTU = 1420", "AllowedIPs = 0.0.0.0/0", "PersistentKeepalive = 10", "PresharedKey = ALICEPSK"} {
		if !strings.Contains(defCli, want) {
			t.Errorf("default client config missing %q\n%s", want, defCli)
		}
	}
	// keepalive -1 => off
	off := wireGuardClientConfig("vpn.example.com", 51820, "PUB", st.Users[0], nil, domain.WireGuardAdvanced{Keepalive: -1})
	if strings.Contains(off, "PersistentKeepalive") {
		t.Error("keepalive -1 should omit PersistentKeepalive")
	}
}

func TestNormalizeWireGuardAdvanced(t *testing.T) {
	got, err := domain.NormalizeWireGuardAdvanced(domain.WireGuardAdvanced{})
	if err != nil || got.MTU != 1420 || got.Keepalive != 10 || got.AllowedIPsMode != "all" {
		t.Fatalf("unexpected defaults: %+v err=%v", got, err)
	}
	if _, err := domain.NormalizeWireGuardAdvanced(domain.WireGuardAdvanced{MTU: 1000}); err == nil {
		t.Error("mtu below 1280 should be rejected")
	}
	if _, err := domain.NormalizeWireGuardAdvanced(domain.WireGuardAdvanced{AllowedIPsMode: "custom"}); err == nil {
		t.Error("custom mode without CIDRs should be rejected")
	}
	if _, err := domain.NormalizeWireGuardAdvanced(domain.WireGuardAdvanced{AllowedIPsMode: "custom", AllowedIPs: []string{"bad"}}); err == nil {
		t.Error("invalid CIDR should be rejected")
	}
	ok, err := domain.NormalizeWireGuardAdvanced(domain.WireGuardAdvanced{AllowedIPsMode: "custom", AllowedIPs: []string{"192.168.10.0/24", "192.168.10.0/24", "10.0.0.5/8"}})
	if err != nil || len(ok.AllowedIPs) != 2 || ok.AllowedIPs[1] != "10.0.0.0/8" {
		t.Fatalf("custom mode not normalized: %+v err=%v", ok, err)
	}
	if ok2, _ := domain.NormalizeWireGuardAdvanced(domain.WireGuardAdvanced{AllowedIPsMode: "tunnel", AllowedIPs: []string{"192.168.1.0/24"}}); len(ok2.AllowedIPs) != 0 {
		t.Error("non-custom mode should clear AllowedIPs list")
	}
}

func TestNormalizeExtraConfigWhitelist(t *testing.T) {
	// openvpn: whitelisted directive allowed, dangerous rejected
	got, err := domain.NormalizeExtraConfig("openvpn", "tcp-queue-limit 64\n# comment\n\nsocket-flags TCP_NODELAY")
	if err != nil || got != "tcp-queue-limit 64\nsocket-flags TCP_NODELAY" {
		t.Fatalf("openvpn whitelist failed: %q %v", got, err)
	}
	for _, bad := range []string{"plugin /tmp/x.so", "script-security 4", "push route 1.2.3.0 255.255.255.0", "up /tmp/x.sh", "port 1195"} {
		if _, err := domain.NormalizeExtraConfig("openvpn", bad); err == nil {
			t.Errorf("openvpn extra config should reject %q", bad)
		}
	}
	if _, err := domain.NormalizeExtraConfig("openvpn", "tcp-queue-limit 64; rm -rf /"); err == nil {
		t.Error("semicolon injection should be rejected")
	}
	// l2tp
	if _, err := domain.NormalizeExtraConfig("l2tp", "asyncmap 0"); err != nil {
		t.Errorf("l2tp whitelist rejected valid line: %v", err)
	}
	if _, err := domain.NormalizeExtraConfig("l2tp", "plugin radius.so"); err == nil {
		t.Error("l2tp should reject plugin")
	}
	// wireguard
	if out, err := domain.NormalizeExtraConfig("wireguard", "FwMark = 0x1234"); err != nil || out != "FwMark = 0x1234" {
		t.Errorf("wireguard whitelist failed: %q %v", out, err)
	}
	if _, err := domain.NormalizeExtraConfig("wireguard", "PostUp = /tmp/x.sh"); err == nil {
		t.Error("wireguard should reject PostUp")
	}
	if _, err := domain.NormalizeExtraConfig("wireguard", "FwMark"); err == nil {
		t.Error("wireguard should require Key = Value")
	}
	// 33 lines rejected
	var many []string
	for i := 0; i < 33; i++ {
		many = append(many, "asyncmap 0")
	}
	if _, err := domain.NormalizeExtraConfig("l2tp", strings.Join(many, "\n")); err == nil {
		t.Error("more than 32 lines should be rejected")
	}
}

func TestExtraConfigRenderedInConfigs(t *testing.T) {
	st := domain.State{PublicHost: "vpn.example.com", DNS: []string{"1.1.1.1"}, WGServerPrivateKey: "P"}
	st.OpenVPNAdvanced = domain.OpenVPNAdvanced{ExtraConfig: "tcp-queue-limit 64"}
	st.L2TPAdvanced = domain.L2TPAdvanced{ExtraConfig: "asyncmap 0"}
	st.WireGuardAdvanced = domain.WireGuardAdvanced{ExtraConfig: "FwMark = 0x1234"}
	if cfg := config.OpenVPNServerConfigText(st); !strings.Contains(cfg, "tcp-queue-limit 64\n") {
		t.Errorf("openvpn server config missing extra line:\n%s", cfg)
	}
	if ppp := config.L2TPPPPOptionsText(st); !strings.Contains(ppp, "asyncmap 0\n") {
		t.Errorf("l2tp ppp options missing extra line:\n%s", ppp)
	}
	if wg := config.WireGuardConfigText(st); !strings.Contains(wg, "FwMark = 0x1234\n") {
		t.Errorf("wireguard config missing extra line:\n%s", wg)
	}
}

func TestDiffLabels(t *testing.T) {
	a := domain.OpenVPNAdvanced{Proto: "udp", TLSMode: "tls-auth"}
	b := domain.OpenVPNAdvanced{Proto: "tcp", TLSMode: "tls-auth"}
	diff := service.DiffLabels(a, b)
	if len(diff) != 1 || diff[0] != "proto" {
		t.Fatalf("DiffLabels = %v, want [proto]", diff)
	}
	if d := service.DiffLabels(a, a); len(d) != 0 {
		t.Fatalf("identical structs should have no diff: %v", d)
	}
}

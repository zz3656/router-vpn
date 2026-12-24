package main

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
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
		if got := validPassword(c.in); got != c.want {
			t.Errorf("validPassword(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestUsernamePattern(t *testing.T) {
	for _, name := range []string{"ab", "alice", "a.b-c_d", "User_01"} {
		if !usernameRE.MatchString(name) {
			t.Errorf("username %q should be valid", name)
		}
	}
	for _, name := range []string{"a", "", "has space", "中文", "a/b", strings.Repeat("a", 33)} {
		if usernameRE.MatchString(name) {
			t.Errorf("username %q should be invalid", name)
		}
	}
}

func TestValidPublicHost(t *testing.T) {
	for _, host := range []string{"172.16.0.2", "vpn.example.com", "a", "my-host.internal"} {
		if !validPublicHost(host) {
			t.Errorf("host %q should be valid", host)
		}
	}
	for _, host := range []string{"", " ", "172.16.0.2:8080", "host:1194", "-bad.example", "bad-.example", "::1", "host/path", strings.Repeat("a", 254)} {
		if validPublicHost(host) {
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
	st := State{Schema: 1, Users: []User{{Username: "old", Enabled: false}}}
	if !normalizeState(&st) {
		t.Fatal("expected state to change")
	}
	if st.Schema != 9 {
		t.Errorf("schema = %d, want 9", st.Schema)
	}
	if st.OpenVPNPoolStart != "10.8.0.2" || st.OpenVPNPoolEnd != "10.8.0.253" || st.L2TPPoolStart != "10.77.0.2" || st.WGPoolStart != "10.66.0.2" {
		t.Errorf("default pools not migrated: %+v", st)
	}
	if len(st.BillingRules) != 4 {
		t.Fatalf("default billing rules = %d, want 4", len(st.BillingRules))
	}
	if st.BillingRules[0].CycleMode != "none" || st.BillingRules[1].QuotaBytes != 500*bytesPerGiB || st.BillingRules[2].DownloadKbps != 4096 || st.BillingRules[3].CycleMode != "quarter" {
		t.Errorf("unexpected default rules: %+v", st.BillingRules)
	}
	if !st.Users[0].Enabled {
		t.Error("legacy users should be enabled during migration")
	}
	if len(st.DNS) != len(defaultDNS) || st.DNS[0] != defaultDNS[0] {
		t.Errorf("dns = %v", st.DNS)
	}
	if normalizeState(&st) {
		t.Error("normalized state should be stable")
	}
}

func TestNormalizeStateKeepsConfiguredDNS(t *testing.T) {
	st := State{Schema: 9, DNS: []string{"1.1.1.1"}, OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820,
		OpenVPNPoolStart: "10.8.0.2", OpenVPNPoolEnd: "10.8.0.253", L2TPPoolStart: "10.77.0.2", L2TPPoolEnd: "10.77.0.254", WGPoolStart: "10.66.0.2", WGPoolEnd: "10.66.0.254"}
	if normalizeState(&st) {
		t.Error("no changes expected")
	}
	if len(st.DNS) != 1 || st.DNS[0] != "1.1.1.1" {
		t.Errorf("dns = %v", st.DNS)
	}
}

func TestNormalizeStateDefaultsOpenVPNPort(t *testing.T) {
	st := State{Schema: 8, DNS: []string{"1.1.1.1"}}
	if !normalizeState(&st) {
		t.Error("expected state with missing openvpn_port to be migrated")
	}
	if st.OpenVPNPort != 1194 || st.L2TPPort != 1701 || st.WireGuardPort != 51820 {
		t.Errorf("openvpn port = %d, want 1194; l2tp=%d want 1701; wireguard=%d want 51820", st.OpenVPNPort, st.L2TPPort, st.WireGuardPort)
	}
	st2 := State{Schema: 8, DNS: []string{"1.1.1.1"}, OpenVPNPort: 70000, L2TPPort: -1, WireGuardPort: 70001}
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
	a := &App{State: State{Schema: 8, DNS: []string{"1.1.1.1"}, OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820}, skipApplyFiles: true}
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
	st := State{DNS: []string{"1.1.1.1"}, L2TPPort: 1702, WireGuardPort: 51821}
	if xl2tp := xl2tpdConfText(st); !strings.Contains(xl2tp, "port = 1702\n") || strings.Contains(xl2tp, "port = 1701\n") {
		t.Errorf("xl2tpd config missing custom port:\n%s", xl2tp)
	}
	if ipsec := l2tpIPSecConfigText(st); !strings.Contains(ipsec, "leftprotoport=17/1702\n") {
		t.Errorf("ipsec config missing custom l2tp port:\n%s", ipsec)
	}
	if wg := wireGuardConfigText(st); !strings.Contains(wg, "ListenPort = 51821\n") || strings.Contains(wg, "ListenPort = 51820\n") {
		t.Errorf("wireguard server config missing custom port:\n%s", wg)
	}
	user := User{Username: "alice", WGPrivateKey: "priv", WGAddress: "10.66.0.2"}
	if client := wireGuardClientConfig("vpn.example.com", 51821, "pub", user, nil); !strings.Contains(client, "Endpoint = vpn.example.com:51821\n") {
		t.Errorf("wireguard client config missing custom port:\n%s", client)
	}
}

func TestOpenVPNServerConfigUsesCustomPort(t *testing.T) {
	cfg := openVPNServerConfigText(State{Schema: 8, DNS: []string{"223.5.5.5"}, OpenVPNPort: 8443})
	if !strings.Contains(cfg, "port 8443\n") || strings.Contains(cfg, "port 1194\n") {
		t.Errorf("server config did not use custom port:\n%s", cfg)
	}
}

func TestOpenVPNServerConfigText(t *testing.T) {
	st := State{
		Schema: 3,
		DNS:    []string{"223.5.5.5", "119.29.29.29"},
		Users:  []User{{Username: "alice", Password: "secret", Enabled: true}},
	}
	cfg := openVPNServerConfigText(st)
	for _, want := range []string{
		"port 1194",
		"server 10.8.0.0 255.255.255.0 nopool",
		"ifconfig-pool 10.8.0.2 10.8.0.253 255.255.255.0",
		"status /var/lib/router-vpn/openvpn-status.txt 2",
		"status-version 3",
		"data-ciphers AES-256-GCM:AES-128-GCM:AES-256-CBC:AES-128-CBC",
		"reneg-sec 0",
		`push "reneg-sec 0"`,
		"compress migrate",
		"topology subnet",
		"management /var/run/router-vpn-openvpn.sock unix",
		`push "dhcp-option DNS 223.5.5.5"`,
		`push "dhcp-option DNS 119.29.29.29"`,
		"auth-user-pass-verify /opt/router-vpn/openvpn-auth.sh via-file",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("server config missing %q", want)
		}
	}
	if strings.Contains(cfg, "\nping 10\n") || strings.Contains(cfg, "keepalive ") || strings.Contains(cfg, "ping-restart ") {
		t.Error("server config must not send pings or push ping-restart: iKuai OpenVPN 2.4.7 data channel stalls when server keepalive is enabled")
	}

	if strings.Contains(cfg, "tls-crypt") || strings.Contains(cfg, "tls-auth") {
		t.Error("server config must stay compatible with iKuai (no tls-crypt/tls-auth)")
	}
}

func TestOpenVPNServerConfigLZOSwitch(t *testing.T) {
	off := false
	cfg := openVPNServerConfigText(State{Schema: 8, DNS: []string{"223.5.5.5"}, OpenVPNLZO: &off})
	if !strings.Contains(cfg, "allow-compression no") || strings.Contains(cfg, "compress migrate") {
		t.Errorf("LZO off config should disallow compression:\n%s", cfg)
	}
	on := true
	cfg = openVPNServerConfigText(State{Schema: 8, DNS: []string{"223.5.5.5"}, OpenVPNLZO: &on})
	if !strings.Contains(cfg, "compress migrate") || strings.Contains(cfg, "allow-compression no") {
		t.Errorf("LZO on config should enable compression migration:\n%s", cfg)
	}
}

func TestOpenVPNClientConfigText(t *testing.T) {
	user := User{Username: "alice", Password: "secret", Enabled: true}
	cfg := openVPNClientConfigText("vpn.example.com", "-----BEGIN CERTIFICATE-----\nABC\n-----END CERTIFICATE-----\n", user, 1194)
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
	if strings.Contains(cfg, "tls-crypt") || strings.Contains(cfg, "tls-auth") {
		t.Error("client config must not require tls-crypt/tls-auth")
	}
	custom := openVPNClientConfigText("vpn.example.com", "CA", user, 8443)
	if !strings.Contains(custom, "remote vpn.example.com 8443") {
		t.Errorf("client config did not use custom port:\n%s", custom)
	}
}

func TestL2TPConfigTexts(t *testing.T) {
	st := State{PublicHost: "vpn.example.com", DNS: []string{"1.1.1.1", "8.8.8.8"}}
	ppp := l2tpPPPOptionsText(st)
	for _, want := range []string{
		"name router-vpn",
		"10.77.0.1:",
		"ms-dns 1.1.1.1",
		"ms-dns 8.8.8.8",
		"mtu 1400",
		"lcp-echo-interval 0",
		"lcp-echo-failure 0",
	} {
		if !strings.Contains(ppp, want) {
			t.Errorf("ppp options missing %q", want)
		}
	}
	if strings.Contains(ppp, "lcp-echo-interval 30") || strings.Contains(ppp, "lcp-echo-failure 4") {
		t.Error("ppp options still enable LCP echo failure that iKuai clients fail")
	}
	xl2tpd := xl2tpdConfText(st)
	for _, want := range []string{"force userspace = yes", "require chap = yes", "assign ip = yes", "ip range = 10.77.0.2-10.77.0.254", "pppoptfile = /etc/ppp/options.xl2tpd"} {
		if !strings.Contains(xl2tpd, want) {
			t.Errorf("xl2tpd config missing %q", want)
		}
	}
	ipsec := l2tpIPSecConfigText(st)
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
	hook := pppUpHookText()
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
	st := State{
		WGServerPrivateKey: "SERVERPRIVATE",
		Users: []User{
			{Username: "alice", Enabled: true, WGPublicKey: "ALICEPUB", WGPreSharedKey: "ALICEPSK", WGAddress: "10.66.0.2"},
			{Username: "bob", Enabled: false, WGPublicKey: "BOBPUB", WGPreSharedKey: "BOBPSK", WGAddress: "10.66.0.3"},
		},
	}
	cfg := wireGuardConfigText(st)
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
	st := State{Users: []User{
		{Username: "alice", Password: "pw1", Enabled: true, L2TPAddress: "10.77.0.2"},
		{Username: "bob", Password: "pw2", Enabled: false, L2TPAddress: "10.77.0.3"},
	}}
	text := l2tpChapSecretsText(st)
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
	handler := withSecurityHeaders(next)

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
	if isHTTPSRequest(req) {
		t.Error("plain HTTP should not be HTTPS")
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	if !isHTTPSRequest(req) {
		t.Error("X-Forwarded-Proto: https should be detected")
	}
	req2 := httptest.NewRequest(http.MethodGet, "https://example/", nil)
	req2.TLS = &tls.ConnectionState{}
	if !isHTTPSRequest(req2) {
		t.Error("TLS connection should be detected")
	}
}

func TestLoginCookieSecureFlag(t *testing.T) {
	newApp := func() *App {
		return &App{
			State:    State{Schema: 3, AdminUser: "admin", AdminPassword: "pass"},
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
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload.CSRF == "" {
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
		State:    State{AdminUser: "admin", AdminPassword: "pass"},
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
	a := &App{State: State{Schema: 8, PublicHost: "vpn.example.com", DNS: []string{"1.1.1.1"}, OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820}, skipApplyFiles: true}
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
	script := natScriptText(State{})
	for _, want := range []string{
		"net.ipv4.ip_forward=1",
		"10.8.0.0/24", "10.66.0.0/24", "10.77.0.0/24",
		"ip rule add from 10.8.0.0/24 lookup main pref 8000",
		"ip rule add from 10.66.0.0/24 lookup main pref 8001",
		"ip rule add from 10.77.0.0/24 lookup main pref 8002",
		"ufw status", "8080/tcp", "1194/udp", "1701/udp", "500/udp", "4500/udp", "51820/udp",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("nat.sh missing %q", want)
		}
	}
	custom := natScriptText(State{OpenVPNPort: 8443})
	if !strings.Contains(custom, "8443/udp") || strings.Contains(custom, "1194/udp") {
		t.Errorf("nat.sh did not use custom OpenVPN port:\n%s", custom)
	}
}

func TestPanelPortSetting(t *testing.T) {
	if got := panelPortOf(State{}); got != 8080 {
		t.Fatalf("default panel port = %d, want 8080", got)
	}
	if got := panelPortOf(State{PanelPort: 28472}); got != 28472 {
		t.Fatalf("custom panel port = %d, want 28472", got)
	}
	nat := natScriptText(State{PanelPort: 28472})
	if !strings.Contains(nat, "for rule in 28472/tcp ") {
		t.Fatalf("NAT script should open custom panel port:\n%s", nat)
	}
	if strings.Contains(nat, "for rule in 8080/tcp ") {
		t.Fatalf("NAT script should not hardcode 8080 when panel port is custom")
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
	for _, bad := range []string{"80", "500", "4500", "1194", "1701", "51820", "70000", "abc"} {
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
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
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

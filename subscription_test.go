package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
)

func newSubTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	oldState, oldEvents, oldLock := statePath, eventsPath, loginLockPath
	statePath = filepath.Join(dir, "state.json")
	eventsPath = filepath.Join(dir, "events.json")
	loginLockPath = filepath.Join(dir, "login-lock.json")
	t.Cleanup(func() { statePath, eventsPath, loginLockPath = oldState, oldEvents, oldLock })
	return &App{
		State: domain.State{
			Schema: 11, PublicHost: "vpn.example.com", SetupDone: true,
			OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820, PanelPort: 8080,
			L2TPPSK: "global-psk-1234", WGServerPublicKey: "SERVERPUB",
			DNS: []string{"1.1.1.1"},
			Users: []domain.User{
				{Username: "alice", Password: "alice-pw-123", Enabled: true, AllowedServices: []string{"l2tp", "wireguard"},
					L2TPPSK: "alice-psk-123", WGPrivateKey: "ALICE-WG-PRIV", WGPublicKey: "ALICE-WG-PUB",
					WGPreSharedKey: "ALICE-WG-PSK", WGAddress: "10.66.0.2"},
				{Username: "bob", Password: "bob-pw-1234", Enabled: true, AllowedServices: []string{"openvpn"}},
				{Username: "off", Password: "off-pw-1234", Enabled: false, DisabledReason: "quota", AllowedServices: []string{"l2tp"}},
			},
		},
		sessions: map[string]*adminSession{},
	}
}

func rotateSubToken(t *testing.T, a *App, name string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	a.handleUserSubscription(rec, httptest.NewRequest(http.MethodPost, "/api/users/"+name+"/subscription", nil), name)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate %s: status=%d body=%s", name, rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			SubToken string `json:"sub_token"`
			SubPath  string `json:"sub_path"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("rotate response: %v", err)
	}
	if !subTokenRE.MatchString(env.Data.SubToken) || env.Data.SubPath != "/s/"+env.Data.SubToken {
		t.Fatalf("unexpected subscription payload: %+v", env.Data)
	}
	return env.Data.SubToken
}

func getSub(a *App, path, remote string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if remote != "" {
		req.RemoteAddr = remote
	}
	a.handleSubscriptionPublic(rec, req)
	return rec
}

func TestSubscriptionServeConfigsByToken(t *testing.T) {
	a := newSubTestApp(t)
	token := rotateSubToken(t, a, "alice")

	dto, _ := json.Marshal(api.ToUserDTO(a.State.Users[0]))
	if strings.Contains(string(dto), token) {
		t.Fatal("api.UserDTO must not leak the subscription token")
	}
	if !strings.Contains(string(dto), `"has_subscription":true`) {
		t.Fatalf("DTO should flag has_subscription: %s", dto)
	}

	rec := getSub(a, "/s/"+token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("subscription fetch: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("subscription must not be cached: %q", rec.Header().Get("Cache-Control"))
	}
	var payload subscriptionPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Username != "alice" || payload.L2TP == nil {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if payload.L2TP.PSK != "alice-psk-123" || payload.L2TP.Port != 1701 || payload.L2TP.Server != "vpn.example.com" ||
		payload.L2TP.Username != "alice" || payload.L2TP.Password != "alice-pw-123" {
		t.Fatalf("l2tp block wrong: %+v", payload.L2TP)
	}
	for _, want := range []string{"ALICE-WG-PRIV", "SERVERPUB", "10.66.0.2", "ALICE-WG-PSK"} {
		if !strings.Contains(payload.WireGuard, want) {
			t.Errorf("wireguard config missing %q:\n%s", want, payload.WireGuard)
		}
	}
	if payload.OpenVPN != "" || payload.L2TP == nil {
		t.Errorf("alice should not get an openvpn config: %+v", payload)
	}

	// bob 只开通 OpenVPN：沙箱里没有 /etc/router-vpn/openvpn 的证书，配置渲染失败
	// 要在 errors 里说明，而不是把请求整个打 500。
	bobTok := rotateSubToken(t, a, "bob")
	rec = getSub(a, "/s/"+bobTok, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("bob fetch status=%d", rec.Code)
	}
	var bob subscriptionPayload
	json.Unmarshal(rec.Body.Bytes(), &bob)
	if bob.OpenVPN != "" || bob.Errors["openvpn"] == "" || bob.L2TP != nil || bob.WireGuard != "" {
		t.Fatalf("unexpected bob payload: %+v", bob)
	}
}

func TestSubscriptionRevokeAndRotate(t *testing.T) {
	a := newSubTestApp(t)
	token := rotateSubToken(t, a, "alice")
	if rec := getSub(a, "/s/"+token, ""); rec.Code != http.StatusOK {
		t.Fatalf("fetch before revoke: %d", rec.Code)
	}
	// 轮换：旧令牌立刻失效，新令牌可用。
	newToken := rotateSubToken(t, a, "alice")
	if newToken == token {
		t.Fatal("rotate must issue a new token")
	}
	if rec := getSub(a, "/s/"+token, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("old token after rotate: status=%d want 404", rec.Code)
	}
	if rec := getSub(a, "/s/"+newToken, ""); rec.Code != http.StatusOK {
		t.Fatalf("new token: status=%d", rec.Code)
	}
	// 吊销。
	rec := httptest.NewRecorder()
	a.handleUserSubscription(rec, httptest.NewRequest(http.MethodDelete, "/api/users/alice/subscription", nil), "alice")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke status=%d", rec.Code)
	}
	if rec := getSub(a, "/s/"+newToken, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("revoked token: status=%d want 404", rec.Code)
	}
	// 未生成过令牌的用户：任意令牌 404；吊销不存在用户 404。
	if rec := getSub(a, "/s/"+strings.Repeat("a", 32), ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown token: status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	a.handleUserSubscription(rec, httptest.NewRequest(http.MethodDelete, "/api/users/nobody/subscription", nil), "nobody")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("revoke unknown user: status=%d want 404", rec.Code)
	}
}

func TestSubscriptionDisabledUserAndBadTokenRateLimit(t *testing.T) {
	a := newSubTestApp(t)
	// 停用账号：即使持有有效令牌也 404。
	offTok := rotateSubToken(t, a, "off")
	if rec := getSub(a, "/s/"+offTok, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("disabled user subscription: status=%d want 404", rec.Code)
	}
	// 无效令牌按 IP 限速：连续猜错到阈值后，同一 IP 连有效令牌也 404，其他 IP 正常。
	aliceTok := rotateSubToken(t, a, "alice")
	bad := "/s/" + strings.Repeat("z", 32)
	for i := 0; i < subBadTokenLimit; i++ {
		if rec := getSub(a, bad, "198.51.100.7:40000"); rec.Code != http.StatusNotFound {
			t.Fatalf("bad token %d: status=%d", i+1, rec.Code)
		}
	}
	if rec := getSub(a, "/s/"+aliceTok, "198.51.100.7:40001"); rec.Code != http.StatusNotFound {
		t.Fatalf("throttled IP with valid token: status=%d want 404", rec.Code)
	}
	if rec := getSub(a, "/s/"+aliceTok, "203.0.113.9:40000"); rec.Code != http.StatusOK {
		t.Fatalf("other IP with valid token: status=%d want 200", rec.Code)
	}
	// 形状不对的令牌不计费也不匹配。
	if rec := getSub(a, "/s/short", "203.0.113.10:40000"); rec.Code != http.StatusNotFound {
		t.Fatalf("malformed token: status=%d want 404", rec.Code)
	}
}

// TestSubscriptionBypassesEntryGate：订阅链接自带私密令牌，开了安全入口也能直接访问。
func TestSubscriptionBypassesEntryGate(t *testing.T) {
	a := newSubTestApp(t)
	a.State.EntryEnabled = true
	a.State.EntryPath = "abc12345"
	tok := rotateSubToken(t, a, "alice")
	gate := a.withEntryGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.handleSubscriptionPublic(w, r)
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/s/"+tok, nil)
	req.RemoteAddr = "203.0.113.20:40000"
	gate.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("subscription through entry gate: status=%d want 200", rec.Code)
	}
	// 入口门禁对其它路径照旧生效。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/users", nil)
	req.RemoteAddr = "203.0.113.20:40001"
	gate.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("entry gate should still block other paths: status=%d", rec.Code)
	}
}

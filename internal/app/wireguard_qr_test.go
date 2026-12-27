package app

import (
	"net/http"
	"strings"
	"testing"

	"router-vpn/internal/domain"
)

func newWireGuardQRApp(t *testing.T) (*App, domain.User) {
	t.Helper()
	a := newContractApp(t)
	a.State.WGServerPublicKey = "Kq8v2mN4xP9cR7tL1wZ6yB3dF5hJ0sA2uE4gI6oM8nQ="
	user := domain.User{
		Username:        "wguser",
		Password:        "pass1234",
		Enabled:         true,
		AllowedServices: []string{"wireguard"},
		WGPrivateKey:    "aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789+/AbCdEfG=",
		WGPublicKey:     "PUBLICKEYPUBLICKEYPUBLICKEYPUBLICKEYPUBLICKEY=",
		WGPreSharedKey:  "ZyXwVuTsRqPoNmLkJiHgFeDcBa9876543210+/ZzYxWvU=",
		WGAddress:       "10.66.0.7",
	}
	a.State.Users = append(a.State.Users, user)
	return a, user
}

func TestUserWireGuardQRSVG(t *testing.T) {
	a, user := newWireGuardQRApp(t)
	rec := call(t, a.handleUserSub, http.MethodGet, "/api/users/wguser/wireguard-qr.svg", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/svg+xml; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	body := rec.Body.String()
	if !strings.HasPrefix(body, `<svg xmlns="http://www.w3.org/2000/svg"`) {
		t.Fatalf("响应不是 SVG：%.120s", body)
	}
	if !strings.Contains(body, `shape-rendering="crispEdges"`) || !strings.Contains(body, `<path fill="#000"`) {
		t.Error("SVG 缺少二维码路径或 crispEdges")
	}
	for _, secret := range []string{user.WGPrivateKey, user.WGPreSharedKey} {
		if strings.Contains(body, secret) {
			t.Errorf("SVG 响应不应包含明文密钥 %q", secret)
		}
	}
	events := auditEvents(a)
	if len(events) != 1 {
		t.Fatalf("审计事件数 = %d, want 1", len(events))
	}
	e := events[0]
	if !strings.Contains(e.Message, "WireGuard 配置二维码") || !strings.Contains(e.Details, "user=wguser") {
		t.Errorf("审计事件不符合预期：%+v", e)
	}
}

func TestUserWireGuardQRErrors(t *testing.T) {
	a, _ := newWireGuardQRApp(t)
	assertErr(t, call(t, a.handleUserSub, http.MethodGet, "/api/users/solo/wireguard-qr.svg", ""), http.StatusForbidden, "user.service_disabled")
	assertErr(t, call(t, a.handleUserSub, http.MethodGet, "/api/users/ghost/wireguard-qr.svg", ""), http.StatusNotFound, "user.not_found")
	assertErr(t, call(t, a.handleUserSub, http.MethodPost, "/api/users/wguser/wireguard-qr.svg", ""), http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestUserWireGuardQRAuditIsSecretFree(t *testing.T) {
	a, user := newWireGuardQRApp(t)
	rec := call(t, a.handleUserSub, http.MethodGet, "/api/users/wguser/wireguard-qr.svg", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	for _, e := range auditEvents(a) {
		text := e.Message + " " + e.Details
		if strings.Contains(text, user.WGPrivateKey) || strings.Contains(text, user.WGPreSharedKey) {
			t.Fatalf("审计事件泄露密钥：%s", text)
		}
	}
}

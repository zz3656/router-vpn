package app

import (
	"net/http"
	"testing"
	"time"

	"router-vpn/internal/domain"
	"router-vpn/internal/session"
)

func TestComputePoolWatermarkByProtocol(t *testing.T) {
	users := []domain.User{
		{Username: "a", WGAddress: "10.66.0.40"},
		{Username: "b", WGAddress: "10.66.0.42"},
		{Username: "dup", WGAddress: "10.66.0.42"},
		{Username: "out", WGAddress: "10.66.0.10"},
		{Username: "other", WGAddress: "10.8.0.40"},
		{Username: "empty"},
	}
	sessions := []session.VPNSession{
		{Protocol: "openvpn", TunnelIP: "10.8.0.10", Online: true},
		{Protocol: "openvpn", TunnelIP: "10.8.0.11", Online: true},
		{Protocol: "openvpn", TunnelIP: "10.8.0.11", Online: true},
		{Protocol: "openvpn", TunnelIP: "10.8.0.12", Online: false},
		{Protocol: "openvpn", TunnelIP: "10.77.0.20", Online: true},
		{Protocol: "l2tp", TunnelIP: "10.77.0.20", Online: true},
	}
	cases := []struct {
		protocol, start, end string
		want                 poolWatermark
	}{
		{"openvpn", "10.8.0.10", "10.8.0.14", poolWatermark{Total: 5, Used: 2, Free: 3, Percent: 40, Scope: "online"}},
		{"l2tp", "10.77.0.20", "10.77.0.21", poolWatermark{Total: 2, Used: 1, Free: 1, Percent: 50, Scope: "online"}},
		{"wireguard", "10.66.0.40", "10.66.0.44", poolWatermark{Total: 5, Used: 2, Free: 3, Percent: 40, Scope: "allocated"}},
		{"openvpn", "10.8.0.10", "10.8.0.12", poolWatermark{Total: 3, Used: 2, Free: 1, Percent: 66.7, Scope: "online"}},
	}
	for _, c := range cases {
		got := computePoolWatermark(c.protocol, c.start, c.end, users, sessions)
		if got != c.want {
			t.Errorf("%s %s-%s = %+v, want %+v", c.protocol, c.start, c.end, got, c.want)
		}
	}
	if got := computePoolWatermark("openvpn", "bad", "10.8.0.2", users, sessions); got != (poolWatermark{}) {
		t.Errorf("invalid range should return zero watermark, got %+v", got)
	}
}

func TestPoolWatermarksForDefaults(t *testing.T) {
	pools := poolWatermarksFor(domain.State{}, nil)
	want := map[string]int{"openvpn": 252, "l2tp": 253, "wireguard": 253}
	for protocol, total := range want {
		got := pools[protocol]
		if got.Total != total || got.Used != 0 || got.Free != total || got.Percent != 0 {
			t.Errorf("%s default watermark = %+v, want empty pool of %d", protocol, got, total)
		}
	}
	if pools["wireguard"].Scope != "allocated" || pools["openvpn"].Scope != "online" || pools["l2tp"].Scope != "online" {
		t.Errorf("unexpected scopes: %+v", pools)
	}
}

func TestStatusServicesExposePoolWatermarks(t *testing.T) {
	a := newContractApp(t)
	a.State.Users = []domain.User{
		{Username: "u1", WGAddress: "10.66.0.2"},
		{Username: "u2", WGAddress: "10.66.0.3"},
	}
	a.sessionCache = []session.VPNSession{
		{Protocol: "openvpn", TunnelIP: "10.8.0.2", Online: true},
		{Protocol: "l2tp", TunnelIP: "10.77.0.2", Online: true},
	}
	a.sessionCacheAt = time.Now()
	rec := call(t, a.handleStatus, http.MethodGet, "/api/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Services map[string]serviceView `json:"services"`
	}
	decodeData(t, rec, &payload)
	wg := payload.Services["wireguard"]
	if wg.PoolTotal != 253 || wg.PoolUsed != 2 || wg.PoolFree != 251 || wg.PoolPercent != 0.8 || wg.PoolScope != "allocated" {
		t.Errorf("wireguard pool = %+v", wg)
	}
	if ovpn := payload.Services["openvpn"]; ovpn.PoolTotal != 252 || ovpn.PoolUsed != 1 || ovpn.PoolScope != "online" || ovpn.PoolEnd != "10.8.0.253" {
		t.Errorf("openvpn pool = %+v", ovpn)
	}
	if l2tp := payload.Services["l2tp"]; l2tp.PoolTotal != 253 || l2tp.PoolUsed != 1 || l2tp.PoolScope != "online" || l2tp.PoolEnd != "10.77.0.254" {
		t.Errorf("l2tp pool = %+v", l2tp)
	}
}

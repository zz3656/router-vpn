package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"router-vpn/internal/session"
	"strings"
	"testing"

	"router-vpn/internal/config"
	"router-vpn/internal/domain"
	"router-vpn/internal/throttle"
)

func TestValidateAllowedServicesAndLegacyDefault(t *testing.T) {
	got, err := domain.ValidateAllowedServices([]string{"WireGuard", " l2tp ", "wireguard"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "l2tp,wireguard" {
		t.Fatalf("canonical services = %v", got)
	}
	for _, bad := range [][]string{nil, {}, {"sstp"}} {
		if _, err := domain.ValidateAllowedServices(bad); err == nil {
			t.Errorf("ValidateAllowedServices(%v) should fail", bad)
		}
	}
	legacy := domain.User{}
	for _, svc := range domain.VPNServices {
		if !legacy.AllowsService(svc) {
			t.Errorf("legacy user should allow %s", svc)
		}
	}
	onlyL2TP := domain.User{AllowedServices: []string{"l2tp"}}
	if onlyL2TP.AllowsService("openvpn") || onlyL2TP.AllowsService("wireguard") || !onlyL2TP.AllowsService("l2tp") {
		t.Errorf("service restriction not enforced: %+v", onlyL2TP.EffectiveServices())
	}
}

func TestProvisioningRespectsAllowedServices(t *testing.T) {
	st := domain.State{Users: []domain.User{
		{Username: "ov", Password: "pw1", Enabled: true, AllowedServices: []string{"openvpn"}, L2TPAddress: "10.77.0.2", WGPublicKey: "OVPUB", WGAddress: "10.66.0.2"},
		{Username: "l2", Password: "pw2", Enabled: true, AllowedServices: []string{"l2tp"}, L2TPAddress: "10.77.0.3", WGPublicKey: "L2PUB", WGAddress: "10.66.0.3"},
		{Username: "wg", Password: "pw3", Enabled: true, AllowedServices: []string{"wireguard"}, L2TPAddress: "10.77.0.4", WGPublicKey: "WGPUB", WGAddress: "10.66.0.4"},
		{Username: "all", Password: "pw4", Enabled: true, L2TPAddress: "10.77.0.5", WGPublicKey: "ALLPUB", WGAddress: "10.66.0.5"},
	}}
	chap := config.L2TPChapSecretsText(st)
	if !strings.Contains(chap, `l2 * "pw2"`) || !strings.Contains(chap, `all * "pw4"`) {
		t.Fatalf("missing l2tp-authorized users: %q", chap)
	}
	if strings.Contains(chap, "10.77.0.") {
		t.Fatalf("chap-secrets must not contain static L2TP addresses: %q", chap)
	}
	if strings.Contains(chap, "ov *") || strings.Contains(chap, "wg *") {
		t.Fatalf("non-l2tp users leaked into chap-secrets: %q", chap)
	}
	wg := config.WireGuardConfigText(st)
	if !strings.Contains(wg, "WGPUB") || !strings.Contains(wg, "ALLPUB") {
		t.Fatalf("missing wireguard-authorized peers: %q", wg)
	}
	if strings.Contains(wg, "OVPUB") || strings.Contains(wg, "L2PUB") {
		t.Fatalf("non-wireguard users leaked into wg0.conf: %q", wg)
	}
}

func TestAuthFileRespectsAllowedServices(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldThrottle := statePath, authThrottle
	statePath = filepath.Join(tmp, "state.json")
	authThrottle = throttle.NewAuthThrottle(filepath.Join(tmp, "throttle.json"))
	defer func() { statePath, authThrottle = oldState, oldThrottle }()
	st := domain.State{Schema: 8, Users: []domain.User{
		{Username: "ov", Password: "ovpw", Enabled: true, AllowedServices: []string{"openvpn"}},
		{Username: "l2", Password: "l2pw", Enabled: true, AllowedServices: []string{"l2tp"}},
		{Username: "legacy", Password: "legacypw", Enabled: true},
	}}
	data, _ := json.Marshal(st)
	if err := os.WriteFile(statePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	authFileFor := func(user, pass string) bool {
		p := filepath.Join(tmp, "auth-"+user)
		if err := os.WriteFile(p, []byte(user+"\n"+pass+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return authFile(p)
	}
	if !authFileFor("ov", "ovpw") {
		t.Error("OpenVPN-allowed user should authenticate")
	}
	if authFileFor("l2", "l2pw") {
		t.Error("L2TP-only user must not authenticate to OpenVPN")
	}
	if !authFileFor("legacy", "legacypw") {
		t.Error("legacy user without allowed_services should keep OpenVPN access")
	}
	if authFileFor("ov", "wrong") {
		t.Error("wrong password must fail")
	}
}

func TestUpdateUserServicePolicyValidation(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	a := &App{State: domain.State{Schema: 8, Users: []domain.User{
		{Username: "alice", Password: "pass1234", Enabled: true, L2TPAddress: "10.77.0.2"},
	}}, skipApplyFiles: true}
	services := []string{"l2tp"}
	max := 2
	u, err := a.updateUser("alice", userUpdate{AllowedServices: &services, MaxSessions: &max})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(u.AllowedServices, ",") != "l2tp" || u.MaxSessions != 2 {
		t.Fatalf("updated user = %+v", u)
	}
	badServices := []string{"sstp"}
	if _, err := a.updateUser("alice", userUpdate{AllowedServices: &badServices}); err == nil {
		t.Error("unknown service should fail")
	}
	empty := []string{}
	if _, err := a.updateUser("alice", userUpdate{AllowedServices: &empty}); err == nil {
		t.Error("empty service list should fail")
	}
	negative := -1
	if _, err := a.updateUser("alice", userUpdate{MaxSessions: &negative}); err == nil {
		t.Error("negative max sessions should fail")
	}
	if a.State.Users[0].MaxSessions != 2 || strings.Join(a.State.Users[0].AllowedServices, ",") != "l2tp" {
		t.Fatalf("failed update mutated state: %+v", a.State.Users[0])
	}
}

func TestPickSessionsOverLimit(t *testing.T) {
	aliceOld := session.VPNSession{Protocol: "openvpn", ClientID: "1", Username: "alice", TunnelIP: "10.8.0.2", Since: "2026-12-22T10:00:00Z", Online: true}
	aliceMid := session.VPNSession{Protocol: "l2tp", Username: "alice", TunnelIP: "10.77.0.2", Interface: "ppp0", Since: "2026-12-22T10:01:00Z", Online: true}
	aliceNew := session.VPNSession{Protocol: "openvpn", ClientID: "2", Username: "alice", TunnelIP: "10.8.0.3", Since: "2026-12-22T10:02:00Z", Online: true}
	wg := session.VPNSession{Protocol: "wireguard", Username: "alice", TunnelIP: "10.66.0.2", Since: "2026-12-22T09:00:00Z", Online: true}
	other := session.VPNSession{Protocol: "openvpn", ClientID: "3", Username: "bob", TunnelIP: "10.8.0.4", Since: "2026-12-22T09:00:00Z", Online: true}
	sessions := []session.VPNSession{aliceNew, aliceOld, aliceMid, wg, other}

	got := session.PickSessionsOverLimit(sessions, map[string]int{"alice": 2})
	if len(got) != 1 || got[0].ClientID != "1" {
		t.Fatalf("limit 2 should kill oldest alice session only, got %+v", got)
	}
	got = session.PickSessionsOverLimit(sessions, map[string]int{"alice": 1})
	if len(got) != 2 {
		t.Fatalf("limit 1 should kill 2 oldest, got %+v", got)
	}
	seenOld, seenMid := false, false
	for _, s := range got {
		if s.Protocol == "openvpn" && s.ClientID == "1" {
			seenOld = true
		}
		if s.Protocol == "l2tp" && s.Interface == "ppp0" {
			seenMid = true
		}
		if s.Protocol == "wireguard" {
			t.Error("wireguard peer must not be selected as an excess dial session")
		}
	}
	if !seenOld || !seenMid {
		t.Fatalf("limit 1 picked wrong sessions: %+v", got)
	}
	if got := session.PickSessionsOverLimit(sessions, map[string]int{"alice": 0}); len(got) != 0 {
		t.Fatalf("zero limit means legacy/unlimited, got %+v", got)
	}
	if got := session.PickSessionsOverLimit(sessions, nil); len(got) != 0 {
		t.Fatalf("no limits should pick nothing, got %+v", got)
	}
}

// 数据面认证限速（Phase 4e）：同一用户名连续失败到阈值后锁定，正确密码也先被拒；
// 成功认证清零计数；限速按用户名隔离。
func TestAuthFileThrottlesFailedDataPlaneAuth(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldThrottle := statePath, authThrottle
	statePath = filepath.Join(tmp, "state.json")
	authThrottle = throttle.NewAuthThrottle(filepath.Join(tmp, "throttle.json"))
	defer func() { statePath, authThrottle = oldState, oldThrottle }()

	st := domain.State{Schema: 11, Users: []domain.User{
		{Username: "alice", Password: "alicepw", Enabled: true, AllowedServices: []string{"openvpn"}},
		{Username: "bob", Password: "bobpw1234", Enabled: true, AllowedServices: []string{"openvpn"}},
	}}
	data, _ := json.Marshal(st)
	if err := os.WriteFile(statePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	auth := func(user, pass string) bool {
		p := filepath.Join(tmp, "auth-"+user+"-"+pass)
		if err := os.WriteFile(p, []byte(user+"\n"+pass+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return authFile(p)
	}
	if !auth("alice", "alicepw") {
		t.Fatal("valid data-plane auth should pass")
	}
	for i := 0; i < throttle.AuthThrottleLimit-1; i++ {
		if auth("alice", "wrong") {
			t.Fatal("wrong password must fail")
		}
	}
	if !auth("alice", "alicepw") {
		t.Fatal("a success below the limit must clear the failure counter")
	}
	for i := 0; i < throttle.AuthThrottleLimit; i++ {
		auth("alice", "wrong")
	}
	if auth("alice", "alicepw") {
		t.Fatal("throttled username must be refused even with the right password")
	}
	if !auth("bob", "bobpw1234") {
		t.Fatal("throttle must be per username")
	}
}

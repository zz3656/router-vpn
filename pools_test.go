package main

import (
	"strings"
	"testing"

	"router-vpn/internal/config"
	"router-vpn/internal/domain"
)

func TestParsePoolRangeDefaultsAndValidation(t *testing.T) {
	r, err := domain.ParsePoolRange("openvpn", "10.8.0.10", "10.8.0.200")
	if err != nil || r.StartHost != 10 || r.EndHost != 200 {
		t.Fatalf("valid pool rejected: %+v, %v", r, err)
	}
	for _, c := range []struct{ service, start, end string }{
		{"l2tp", "10.77.0.1", "10.77.0.20"},
		{"l2tp", "10.77.0.20", "10.77.0.10"},
		{"l2tp", "10.77.0.10", "10.77.1.10"},
		{"wireguard", "10.66.0.0", "10.66.0.10"},
		{"wireguard", "10.66.0.10", "10.66.0.255"},
		{"openvpn", "", "10.8.0.20"},
	} {
		if _, err := domain.ParsePoolRange(c.service, c.start, c.end); err == nil {
			t.Errorf("invalid pool %+v should fail", c)
		}
	}
}

func TestNormalizePoolsFillsLegacyDefaults(t *testing.T) {
	st := domain.State{}
	if !domain.NormalizePools(&st) {
		t.Fatal("legacy state should be changed")
	}
	if st.OpenVPNPoolStart != "10.8.0.2" || st.OpenVPNPoolEnd != "10.8.0.253" {
		t.Fatalf("openvpn pool = %s-%s", st.OpenVPNPoolStart, st.OpenVPNPoolEnd)
	}
	if st.L2TPPoolStart != "10.77.0.2" || st.L2TPPoolEnd != "10.77.0.254" {
		t.Fatalf("l2tp pool = %s-%s", st.L2TPPoolStart, st.L2TPPoolEnd)
	}
	if st.WGPoolStart != "10.66.0.2" || st.WGPoolEnd != "10.66.0.254" {
		t.Fatalf("wg pool = %s-%s", st.WGPoolStart, st.WGPoolEnd)
	}
}

func TestCustomPoolReflectedInProtocolConfigs(t *testing.T) {
	st := domain.State{
		DNS:              []string{"1.1.1.1"},
		OpenVPNPoolStart: "10.8.0.20", OpenVPNPoolEnd: "10.8.0.80",
		L2TPPoolStart: "10.77.0.30", L2TPPoolEnd: "10.77.0.90",
		WGPoolStart: "10.66.0.40", WGPoolEnd: "10.66.0.100",
		Users: []domain.User{{Username: "alice", Password: "pw12345", Enabled: true, L2TPAddress: "10.77.0.30", WGAddress: "10.66.0.40"}},
	}
	ovpn := config.OpenVPNServerConfigText(st)
	if !strings.Contains(ovpn, "ifconfig-pool 10.8.0.20 10.8.0.80 255.255.255.0") {
		t.Errorf("openvpn config missing custom pool:\n%s", ovpn)
	}
	l2tp := config.XL2TPDConfText(st)
	if !strings.Contains(l2tp, "ip range = 10.77.0.30-10.77.0.90") || !strings.Contains(l2tp, "assign ip = yes") {
		t.Errorf("l2tp config missing custom pool:\n%s", l2tp)
	}
	if strings.Contains(config.L2TPChapSecretsText(st), "10.77.0.30") {
		t.Error("chap-secrets should not pin the user to an address")
	}
}

func TestSetServicePoolValidatesAndPersists(t *testing.T) {
	tmp := t.TempDir()
	oldState := statePath
	statePath = tmp + "/state.json"
	defer func() { statePath = oldState }()
	a := &App{State: domain.State{Schema: 9}, skipApplyFiles: true}
	if err := a.setServicePool("openvpn", "10.8.0.10", "10.8.0.20"); err != nil {
		t.Fatal(err)
	}
	if a.State.OpenVPNPoolStart != "10.8.0.10" || a.State.OpenVPNPoolEnd != "10.8.0.20" {
		t.Fatalf("state pool = %+v", a.State)
	}
	if err := a.setServicePool("l2tp", "10.77.0.1", "10.77.0.20"); err == nil {
		t.Fatal("server address .1 must be rejected")
	}
	if err := a.setServicePool("wireguard", "10.66.0.30", "10.66.0.20"); err == nil {
		t.Fatal("reversed range must be rejected")
	}
	if a.State.L2TPPoolStart != "" || a.State.WGPoolStart != "" {
		t.Fatalf("failed validation mutated state: %+v", a.State)
	}
}

func TestNextFreeHostInRangeRespectsCustomBounds(t *testing.T) {
	users := []domain.User{{WGAddress: "10.66.0.40"}, {WGAddress: "10.66.0.42"}}
	got, ok := domain.NextFreeHostInRange(users, domain.WGPoolPrefix, 40, 42, func(u domain.User) string { return u.WGAddress })
	if !ok || got != "10.66.0.41" {
		t.Fatalf("got %q %v, want 10.66.0.41", got, ok)
	}
	users = []domain.User{{WGAddress: "10.66.0.40"}, {WGAddress: "10.66.0.41"}, {WGAddress: "10.66.0.42"}}
	if got, ok := domain.NextFreeHostInRange(users, domain.WGPoolPrefix, 40, 42, func(u domain.User) string { return u.WGAddress }); ok || got != "" {
		t.Fatalf("full custom range should return empty, got %q %v", got, ok)
	}
}

func TestPPPHookRecordsL2TPUsernameMapping(t *testing.T) {
	hook := config.PPPUpHookText()
	for _, want := range []string{"MAPDIR=/run/router-vpn-l2tp", "PEERNAME", "$MAPDIR/$IFACE"} {
		if !strings.Contains(hook, want) {
			t.Errorf("ppp-up hook missing %q", want)
		}
	}
	if !strings.Contains(config.PPPDownHookText(), "rm -f") {
		t.Error("ppp-down hook should clean up interface mapping")
	}
}

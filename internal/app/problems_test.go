package app

import (
	"router-vpn/internal/session"
	"strings"
	"testing"
)

func healthyProblemInput() problemInput {
	return problemInput{
		Services: map[string]serviceView{
			"openvpn":   {Active: true, Enabled: true, State: "running", Unit: "router-vpn-openvpn.service"},
			"l2tp":      {Active: true, Enabled: true, State: "running", Unit: "strongswan-starter.service + xl2tpd.service"},
			"wireguard": {Active: true, Enabled: true, State: "running", Unit: "wg-quick@wg0.service"},
		},
		WANFound:    true,
		WANName:     "enp2s0",
		WANUp:       true,
		DiskPercent: 12,
		DiskUsed:    12 << 30,
		DiskTotal:   100 << 30,
		MemPercent:  20,
		WGUsed:      2,
		L2TPUsed:    2,
	}
}

func TestBuildProblemsHealthy(t *testing.T) {
	if got := buildProblems(healthyProblemInput()); len(got) != 0 {
		t.Fatalf("expected no problems, got %+v", got)
	}
}

func TestBuildProblemsServiceStates(t *testing.T) {
	in := healthyProblemInput()
	svc := in.Services["openvpn"]
	svc.Active = false
	svc.State = "stopped"
	in.Services["openvpn"] = svc
	svc = in.Services["l2tp"]
	svc.Failed = true
	svc.Active = false
	svc.State = "failed"
	in.Services["l2tp"] = svc

	items := buildProblems(in)
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	if items[0].Code != "service.stopped" || items[0].Level != "warn" || !strings.Contains(items[0].Title, "OpenVPN") {
		t.Errorf("first = %+v", items[0])
	}
	if items[1].Code != "service.failed" || items[1].Level != "error" || !strings.Contains(items[1].Title, "L2TP") {
		t.Errorf("second = %+v", items[1])
	}
	if items[0].Action != "#/services" || items[0].ActionLabel == "" {
		t.Errorf("service problem should link to services: %+v", items[0])
	}
}

func TestBuildProblemsNetworkAndResources(t *testing.T) {
	in := healthyProblemInput()
	in.WANUp = false
	in.DiskPercent = 93
	in.DiskUsed = 93 << 30
	in.DiskTotal = 100 << 30
	in.MemPercent = 95
	items := buildProblems(in)
	codes := map[string]Problem{}
	for _, p := range items {
		codes[p.Code] = p
	}
	if p, ok := codes["wan.down"]; !ok || p.Level != "error" || !strings.Contains(p.Title, "enp2s0") {
		t.Errorf("wan.down = %+v", p)
	}
	if p, ok := codes["disk.high"]; !ok || p.Level != "error" || !strings.Contains(p.Detail, "93.0 GB") {
		t.Errorf("disk.high = %+v", p)
	}
	if p, ok := codes["mem.high"]; !ok || p.Level != "warn" {
		t.Errorf("mem.high = %+v", p)
	}

	missing := healthyProblemInput()
	missing.WANFound = false
	if got := buildProblems(missing); len(got) != 1 || got[0].Code != "wan.missing" {
		t.Errorf("missing WAN = %+v", got)
	}
}

func TestBuildProblemsDuplicateL2TP(t *testing.T) {
	in := healthyProblemInput()
	in.Sessions = []session.VPNSession{
		{Protocol: "l2tp", Username: "alice", Interface: "ppp3", Online: true},
		{Protocol: "l2tp", Username: "alice", Interface: "ppp1", Online: true},
		{Protocol: "l2tp", Username: "bob", Interface: "ppp2", Online: true},
		{Protocol: "openvpn", Username: "alice", Online: true},
	}
	items := buildProblems(in)
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	p := items[0]
	if p.Code != "l2tp.duplicate" || !strings.Contains(p.Title, "alice") || !strings.Contains(p.Title, "2") {
		t.Errorf("duplicate problem = %+v", p)
	}
	if !strings.Contains(p.Detail, "ppp1") || !strings.Contains(p.Detail, "ppp3") || !strings.Contains(p.Detail, "爱快") {
		t.Errorf("detail = %q", p.Detail)
	}
	if p.Action != "#/connections" {
		t.Errorf("action = %q", p.Action)
	}

	in.Sessions = in.Sessions[:1]
	if got := buildProblems(in); len(got) != 0 {
		t.Errorf("single session should be fine, got %+v", got)
	}
}

func TestBuildProblemsPoolThreshold(t *testing.T) {
	in := healthyProblemInput()
	in.WGUsed = poolWarnThreshold
	in.L2TPUsed = poolWarnThreshold + 10
	items := buildProblems(in)
	if len(items) != 2 || items[0].Code != "pool.wireguard" || items[1].Code != "pool.l2tp" {
		t.Fatalf("items = %+v", items)
	}
	if !strings.Contains(items[0].Title, "253") {
		t.Errorf("title = %q", items[0].Title)
	}
	in.WGUsed = poolWarnThreshold - 1
	in.L2TPUsed = poolWarnThreshold - 1
	if got := buildProblems(in); len(got) != 0 {
		t.Errorf("under threshold should be fine, got %+v", got)
	}
}

func TestBuildProblemsActionsStayInternal(t *testing.T) {
	in := healthyProblemInput()
	in.LedgerUntrusted = true
	in.LedgerReason = "账本损坏"
	svc := in.Services["openvpn"]
	svc.Active = false
	svc.Failed = true
	svc.State = "failed"
	in.Services["openvpn"] = svc
	in.Sessions = []session.VPNSession{
		{Protocol: "l2tp", Username: "alice", Interface: "ppp3", Online: true},
		{Protocol: "l2tp", Username: "alice", Interface: "ppp1", Online: true},
	}
	in.WGUsed = poolWarnThreshold
	in.L2TPUsed = poolWarnThreshold
	seen := map[string]bool{}
	for _, p := range buildProblems(in) {
		if p.Action == "" {
			continue
		}
		seen[p.Code] = true
		if !strings.HasPrefix(p.Action, "#/") {
			t.Errorf("problem %s action must be an internal hash route, got %q", p.Code, p.Action)
		}
	}
	for _, code := range []string{"ledger.untrusted", "service.failed", "l2tp.duplicate", "pool.wireguard", "pool.l2tp"} {
		if !seen[code] {
			t.Errorf("scenario missing action for %s", code)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	cases := map[int64]string{
		512:     "512 B",
		2048:    "2.0 KB",
		5 << 20: "5.0 MB",
		3 << 30: "3.0 GB",
	}
	for in, want := range cases {
		if got := formatBytes(in); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

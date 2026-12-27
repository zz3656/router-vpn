package metrics

import (
	"strings"
	"testing"
)

func TestRenderBaseFamilies(t *testing.T) {
	body := Render(Input{
		Version:           "v1.2.3",
		EnabledUsers:      2,
		DisabledUsers:     1,
		OpenVPNSessions:   3,
		L2TPSessions:      4,
		WireGuardSessions: 5,
		LedgerTrusted:     true,
	})
	for _, want := range []string{
		"# HELP routervpn_up Always 1 while the panel is serving.\n",
		"# TYPE routervpn_up gauge\n",
		"routervpn_up 1\n",
		`routervpn_version_info{version="v1.2.3"} 1`,
		`routervpn_users{state="enabled"} 2`,
		`routervpn_users{state="disabled"} 1`,
		`routervpn_sessions{protocol="openvpn"} 3`,
		`routervpn_sessions{protocol="l2tp"} 4`,
		`routervpn_sessions{protocol="wireguard"} 5`,
		"routervpn_ledger_trusted 1",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "routervpn_system_cpu_percent") {
		t.Errorf("system families must be omitted without a snapshot:\n%s", body)
	}
}

func TestRenderSystemFamilies(t *testing.T) {
	body := Render(Input{
		Version:       "dev",
		HasSystem:     true,
		LedgerTrusted: false,
		System: System{
			CPUPercent:         12.34,
			MemUsed:            1024,
			MemTotal:           4096,
			DiskPercent:        56.78,
			Load1:              0.5,
			PanelUptimeSeconds: 90,
			Goroutines:         42,
			PanelMemoryBytes:   8192,
		},
	})
	for _, want := range []string{
		"routervpn_ledger_trusted 0",
		"routervpn_system_cpu_percent 12.3",
		`routervpn_system_memory_bytes{state="used"} 1024`,
		`routervpn_system_memory_bytes{state="total"} 4096`,
		"routervpn_system_disk_percent 56.8",
		"routervpn_system_load1 0.50",
		"routervpn_panel_uptime_seconds 90",
		"routervpn_panel_goroutines 42",
		"routervpn_panel_memory_bytes 8192",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}
}

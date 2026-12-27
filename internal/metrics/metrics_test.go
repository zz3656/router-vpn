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
		"routervpn_session_rx_rate_bytes_per_second",
		"routervpn_session_tx_rate_bytes_per_second",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "routervpn_system_cpu_percent") {
		t.Errorf("system families must be omitted without a snapshot:\n%s", body)
	}
	if strings.Contains(body, "routervpn_interface_rx_bytes") {
		t.Errorf("interface families must be omitted without interfaces:\n%s", body)
	}
}

func TestRenderThroughputFamilies(t *testing.T) {
	body := Render(Input{
		Version:         "dev",
		OpenVPNRxRate:   100.5,
		OpenVPNTxRate:   200.5,
		L2TPRxRate:      12,
		L2TPTxRate:      34.5,
		WireGuardRxRate: 7.25,
		WireGuardTxRate: 8.75,
		Interfaces: []Interface{
			{Name: "wg0", Role: "WireGuard", RxBytes: 4096, TxBytes: 8192, RxRateBps: 64.5, TxRateBps: 128.5},
			{Name: "eth0", Role: "WAN", RxBytes: 1000, TxBytes: 2000, RxRateBps: 12, TxRateBps: 24.25},
		},
	})
	for _, want := range []string{
		`routervpn_session_rx_rate_bytes_per_second{protocol="openvpn"} 100.5`,
		`routervpn_session_tx_rate_bytes_per_second{protocol="openvpn"} 200.5`,
		`routervpn_session_rx_rate_bytes_per_second{protocol="l2tp"} 12.0`,
		`routervpn_session_tx_rate_bytes_per_second{protocol="l2tp"} 34.5`,
		`routervpn_session_rx_rate_bytes_per_second{protocol="wireguard"} 7.2`,
		`routervpn_session_tx_rate_bytes_per_second{protocol="wireguard"} 8.8`,
		`# TYPE routervpn_interface_rx_bytes counter`,
		`routervpn_interface_rx_bytes{interface="eth0",role="WAN"} 1000`,
		`routervpn_interface_tx_bytes{interface="eth0",role="WAN"} 2000`,
		`routervpn_interface_rx_rate_bytes_per_second{interface="eth0",role="WAN"} 12.0`,
		`routervpn_interface_tx_rate_bytes_per_second{interface="eth0",role="WAN"} 24.2`,
		`routervpn_interface_rx_bytes{interface="wg0",role="WireGuard"} 4096`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}
	// 接口指标按名称排序，输出保持稳定。
	if strings.Index(body, `{interface="eth0"`) > strings.Index(body, `{interface="wg0"`) {
		t.Errorf("interface series should be sorted by name:\n%s", body)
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

// Package metrics 渲染 Prometheus 文本格式（v0.0.4）的面板指标。它只接收已经
// 采集好的数值快照，不读文件、不执行命令、不访问网络。
package metrics

import (
	"fmt"
	"sort"
	"strings"
)

// System 是主机与面板运行时的指标快照。
type System struct {
	CPUPercent         float64
	MemUsed            int64
	MemTotal           int64
	DiskPercent        float64
	Load1              float64
	PanelUptimeSeconds int64
	Goroutines         int
	PanelMemoryBytes   uint64
}

// Interface 是单个网络接口的累计字节与实时吞吐（字节/秒）。
type Interface struct {
	Name      string
	Role      string
	RxBytes   int64
	TxBytes   int64
	RxRateBps float64
	TxRateBps float64
}

// Input 是一次渲染所需的全部输入。
type Input struct {
	Version           string
	EnabledUsers      int
	DisabledUsers     int
	OpenVPNSessions   int
	L2TPSessions      int
	WireGuardSessions int
	LedgerTrusted     bool
	HasSystem         bool
	System            System
	Interfaces        []Interface

	OpenVPNRxRate   float64
	OpenVPNTxRate   float64
	L2TPRxRate      float64
	L2TPTxRate      float64
	WireGuardRxRate float64
	WireGuardTxRate float64
}

// Render 生成 Prometheus 文本指标。
func Render(in Input) string {
	var b strings.Builder
	family := func(name, typ, help string, lines ...string) {
		b.WriteString("# HELP " + name + " " + help + "\n")
		b.WriteString("# TYPE " + name + " " + typ + "\n")
		for _, line := range lines {
			b.WriteString(line + "\n")
		}
	}

	family("routervpn_up", "gauge", "Always 1 while the panel is serving.", "routervpn_up 1")
	family("routervpn_version_info", "gauge", "Panel version label.", fmt.Sprintf("routervpn_version_info{version=%q} 1", in.Version))

	family("routervpn_users", "gauge", "Accounts by enabled state.",
		fmt.Sprintf("routervpn_users{state=%q} %d", "enabled", in.EnabledUsers),
		fmt.Sprintf("routervpn_users{state=%q} %d", "disabled", in.DisabledUsers))

	family("routervpn_sessions", "gauge", "Active VPN sessions by protocol.",
		fmt.Sprintf("routervpn_sessions{protocol=%q} %d", "openvpn", in.OpenVPNSessions),
		fmt.Sprintf("routervpn_sessions{protocol=%q} %d", "l2tp", in.L2TPSessions),
		fmt.Sprintf("routervpn_sessions{protocol=%q} %d", "wireguard", in.WireGuardSessions))

	family("routervpn_session_rx_rate_bytes_per_second", "gauge", "Current receive throughput summed over active sessions by protocol.",
		fmt.Sprintf("routervpn_session_rx_rate_bytes_per_second{protocol=%q} %.1f", "openvpn", in.OpenVPNRxRate),
		fmt.Sprintf("routervpn_session_rx_rate_bytes_per_second{protocol=%q} %.1f", "l2tp", in.L2TPRxRate),
		fmt.Sprintf("routervpn_session_rx_rate_bytes_per_second{protocol=%q} %.1f", "wireguard", in.WireGuardRxRate))
	family("routervpn_session_tx_rate_bytes_per_second", "gauge", "Current transmit throughput summed over active sessions by protocol.",
		fmt.Sprintf("routervpn_session_tx_rate_bytes_per_second{protocol=%q} %.1f", "openvpn", in.OpenVPNTxRate),
		fmt.Sprintf("routervpn_session_tx_rate_bytes_per_second{protocol=%q} %.1f", "l2tp", in.L2TPTxRate),
		fmt.Sprintf("routervpn_session_tx_rate_bytes_per_second{protocol=%q} %.1f", "wireguard", in.WireGuardTxRate))

	ledgerTrusted := 0
	if in.LedgerTrusted {
		ledgerTrusted = 1
	}
	family("routervpn_ledger_trusted", "gauge", "1 when the usage ledger is trusted (billing active).",
		fmt.Sprintf("routervpn_ledger_trusted %d", ledgerTrusted))

	if in.HasSystem {
		snap := in.System
		family("routervpn_system_cpu_percent", "gauge", "Host CPU busy percentage.",
			fmt.Sprintf("routervpn_system_cpu_percent %.1f", snap.CPUPercent))
		family("routervpn_system_memory_bytes", "gauge", "Host memory usage.",
			fmt.Sprintf("routervpn_system_memory_bytes{state=%q} %d", "used", snap.MemUsed),
			fmt.Sprintf("routervpn_system_memory_bytes{state=%q} %d", "total", snap.MemTotal))
		family("routervpn_system_disk_percent", "gauge", "Root filesystem usage percentage.",
			fmt.Sprintf("routervpn_system_disk_percent %.1f", snap.DiskPercent))
		family("routervpn_system_load1", "gauge", "1-minute load average.",
			fmt.Sprintf("routervpn_system_load1 %.2f", snap.Load1))
		family("routervpn_panel_uptime_seconds", "gauge", "Panel process uptime in seconds.",
			fmt.Sprintf("routervpn_panel_uptime_seconds %d", snap.PanelUptimeSeconds))
		family("routervpn_panel_goroutines", "gauge", "Panel goroutine count.",
			fmt.Sprintf("routervpn_panel_goroutines %d", snap.Goroutines))
		family("routervpn_panel_memory_bytes", "gauge", "Panel runtime memory (runtime.MemStats.Sys).",
			fmt.Sprintf("routervpn_panel_memory_bytes %d", snap.PanelMemoryBytes))
	}

	if len(in.Interfaces) > 0 {
		ifaces := append([]Interface(nil), in.Interfaces...)
		sort.SliceStable(ifaces, func(i, j int) bool {
			if ifaces[i].Name != ifaces[j].Name {
				return ifaces[i].Name < ifaces[j].Name
			}
			return ifaces[i].Role < ifaces[j].Role
		})
		rxBytes := make([]string, 0, len(ifaces))
		txBytes := make([]string, 0, len(ifaces))
		rxRates := make([]string, 0, len(ifaces))
		txRates := make([]string, 0, len(ifaces))
		for _, iface := range ifaces {
			labels := fmt.Sprintf(`{interface=%q,role=%q}`, iface.Name, iface.Role)
			rxBytes = append(rxBytes, fmt.Sprintf("routervpn_interface_rx_bytes%s %d", labels, iface.RxBytes))
			txBytes = append(txBytes, fmt.Sprintf("routervpn_interface_tx_bytes%s %d", labels, iface.TxBytes))
			rxRates = append(rxRates, fmt.Sprintf("routervpn_interface_rx_rate_bytes_per_second%s %.1f", labels, iface.RxRateBps))
			txRates = append(txRates, fmt.Sprintf("routervpn_interface_tx_rate_bytes_per_second%s %.1f", labels, iface.TxRateBps))
		}
		family("routervpn_interface_rx_bytes", "counter", "Cumulative bytes received on a monitored network interface.",
			rxBytes...)
		family("routervpn_interface_tx_bytes", "counter", "Cumulative bytes transmitted on a monitored network interface.",
			txBytes...)
		family("routervpn_interface_rx_rate_bytes_per_second", "gauge", "Current receive throughput on a monitored network interface.",
			rxRates...)
		family("routervpn_interface_tx_rate_bytes_per_second", "gauge", "Current transmit throughput on a monitored network interface.",
			txRates...)
	}
	return b.String()
}

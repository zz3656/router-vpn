// Package metrics 渲染 Prometheus 文本格式（v0.0.4）的面板指标。它只接收已经
// 采集好的数值快照，不读文件、不执行命令、不访问网络。
package metrics

import (
	"fmt"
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
	return b.String()
}

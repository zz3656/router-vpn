package main

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"os"
	"strings"

	"router-vpn/internal/api"
)

// Prometheus 指标端点（Phase 5b）：GET /metrics，只读。令牌由环境变量
// ROUTER_VPN_METRICS_TOKEN 提供（Authorization: Bearer <token>）；未设置时端点
// 关闭（404），避免默认把面板内部状态暴露出去。
var metricsToken = strings.TrimSpace(os.Getenv("ROUTER_VPN_METRICS_TOKEN"))

func metricsAuthorized(r *http.Request) bool {
	if metricsToken == "" {
		return false
	}
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(h[len(prefix):])), []byte(metricsToken)) == 1
}

func (a *App) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if metricsToken == "" {
		api.WriteAPIError(w, http.StatusNotFound, "metrics.disabled", "指标端点未启用（需设置 ROUTER_VPN_METRICS_TOKEN）")
		return
	}
	if !metricsAuthorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="router-vpn-metrics"`)
		api.WriteAPIError(w, http.StatusUnauthorized, "metrics.unauthorized", "缺少或错误的指标令牌")
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(a.metricsText()))
}

// metricsText 渲染 Prometheus 文本格式（v0.0.4）。数值都由内存快照/现有探测得出，
// 不写任何文件。
func (a *App) metricsText() string {
	st := a.snapshot()
	var b strings.Builder
	family := func(name, typ, help string, lines ...string) {
		b.WriteString("# HELP " + name + " " + help + "\n")
		b.WriteString("# TYPE " + name + " " + typ + "\n")
		for _, line := range lines {
			b.WriteString(line + "\n")
		}
	}

	family("routervpn_up", "gauge", "Always 1 while the panel is serving.", "routervpn_up 1")
	family("routervpn_version_info", "gauge", "Panel version label.", fmt.Sprintf("routervpn_version_info{version=%q} 1", version))

	enabled, disabled := 0, 0
	for _, u := range st.Users {
		if u.Enabled {
			enabled++
		} else {
			disabled++
		}
	}
	family("routervpn_users", "gauge", "Accounts by enabled state.",
		fmt.Sprintf("routervpn_users{state=%q} %d", "enabled", enabled),
		fmt.Sprintf("routervpn_users{state=%q} %d", "disabled", disabled))

	counts := map[string]int{"openvpn": 0, "l2tp": 0, "wireguard": 0}
	for _, s := range a.collectSessionsCached() {
		counts[s.Protocol]++
	}
	family("routervpn_sessions", "gauge", "Active VPN sessions by protocol.",
		fmt.Sprintf("routervpn_sessions{protocol=%q} %d", "openvpn", counts["openvpn"]),
		fmt.Sprintf("routervpn_sessions{protocol=%q} %d", "l2tp", counts["l2tp"]),
		fmt.Sprintf("routervpn_sessions{protocol=%q} %d", "wireguard", counts["wireguard"]))

	ledgerTrusted := 0
	if a.usage != nil {
		if trusted, _ := a.usage.isTrusted(); trusted {
			ledgerTrusted = 1
		}
	}
	family("routervpn_ledger_trusted", "gauge", "1 when the usage ledger is trusted (billing active).",
		fmt.Sprintf("routervpn_ledger_trusted %d", ledgerTrusted))

	if a.system != nil {
		snap := a.system.snapshot()
		family("routervpn_system_cpu_percent", "gauge", "Host CPU busy percentage.",
			fmt.Sprintf("routervpn_system_cpu_percent %.1f", snap.CPUPercent))
		family("routervpn_system_memory_bytes", "gauge", "Host memory usage.",
			fmt.Sprintf("routervpn_system_memory_bytes{state=%q} %d", "used", snap.MemUsed),
			fmt.Sprintf("routervpn_system_memory_bytes{state=%q} %d", "total", snap.MemTotal))
		family("routervpn_system_disk_percent", "gauge", "Root filesystem usage percentage.",
			fmt.Sprintf("routervpn_system_disk_percent %.1f", snap.DiskPercent))
		load1 := 0.0
		if len(snap.Load) > 0 {
			load1 = snap.Load[0]
		}
		family("routervpn_system_load1", "gauge", "1-minute load average.",
			fmt.Sprintf("routervpn_system_load1 %.2f", load1))
		family("routervpn_panel_uptime_seconds", "gauge", "Panel process uptime in seconds.",
			fmt.Sprintf("routervpn_panel_uptime_seconds %d", snap.PanelUptimeSeconds))
		family("routervpn_panel_goroutines", "gauge", "Panel goroutine count.",
			fmt.Sprintf("routervpn_panel_goroutines %d", snap.Goroutines))
		family("routervpn_panel_memory_bytes", "gauge", "Panel runtime memory (runtime.MemStats.Sys).",
			fmt.Sprintf("routervpn_panel_memory_bytes %d", snap.PanelMemoryBytes))
	}
	return b.String()
}

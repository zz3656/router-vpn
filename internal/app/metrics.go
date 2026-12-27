package app

import (
	"crypto/subtle"
	"net/http"
	"os"
	"strings"

	"router-vpn/internal/api"
	"router-vpn/internal/metrics"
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

// metricsText 采集当前内存快照与探测数据后交给 internal/metrics 渲染
// Prometheus 文本格式（v0.0.4）；不写任何文件。
func (a *App) metricsText() string {
	return metrics.Render(a.metricsInput())
}

func (a *App) metricsInput() metrics.Input {
	st := a.snapshot()
	in := metrics.Input{Version: version}
	for _, u := range st.Users {
		if u.Enabled {
			in.EnabledUsers++
		} else {
			in.DisabledUsers++
		}
	}

	counts := map[string]int{"openvpn": 0, "l2tp": 0, "wireguard": 0}
	rates := map[string]*[2]float64{
		"openvpn":   new([2]float64),
		"l2tp":      new([2]float64),
		"wireguard": new([2]float64),
	}
	for _, s := range a.collectSessionsCached() {
		counts[s.Protocol]++
		if r, ok := rates[s.Protocol]; ok && s.Online {
			if s.RxRate > 0 {
				r[0] += s.RxRate
			}
			if s.TxRate > 0 {
				r[1] += s.TxRate
			}
		}
	}
	in.OpenVPNSessions = counts["openvpn"]
	in.L2TPSessions = counts["l2tp"]
	in.WireGuardSessions = counts["wireguard"]
	in.OpenVPNRxRate, in.OpenVPNTxRate = rates["openvpn"][0], rates["openvpn"][1]
	in.L2TPRxRate, in.L2TPTxRate = rates["l2tp"][0], rates["l2tp"][1]
	in.WireGuardRxRate, in.WireGuardTxRate = rates["wireguard"][0], rates["wireguard"][1]

	if a.usage != nil {
		if trusted, _ := a.usage.Trusted(); trusted {
			in.LedgerTrusted = true
		}
	}
	if a.system != nil {
		snap := a.system.Snapshot()
		in.HasSystem = true
		in.System = metrics.System{
			CPUPercent:         snap.CPUPercent,
			MemUsed:            snap.MemUsed,
			MemTotal:           snap.MemTotal,
			DiskPercent:        snap.DiskPercent,
			PanelUptimeSeconds: snap.PanelUptimeSeconds,
			Goroutines:         snap.Goroutines,
			PanelMemoryBytes:   snap.PanelMemoryBytes,
		}
		if len(snap.Load) > 0 {
			in.System.Load1 = snap.Load[0]
		}
		if len(snap.Interfaces) > 0 {
			in.Interfaces = make([]metrics.Interface, 0, len(snap.Interfaces))
			for _, iface := range snap.Interfaces {
				in.Interfaces = append(in.Interfaces, metrics.Interface{
					Name:      iface.Name,
					Role:      iface.Role,
					RxBytes:   iface.RxBytes,
					TxBytes:   iface.TxBytes,
					RxRateBps: iface.RxBps,
					TxRateBps: iface.TxBps,
				})
			}
		}
	}
	return in
}

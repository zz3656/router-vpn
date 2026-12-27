package app

// handlers_status.go：状态总览 handler（版本、状态、服务视图缓存、CA 下载）。

import (
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/service"
)

type serviceView struct {
	Active      bool    `json:"active"`
	Enabled     bool    `json:"enabled"`
	Failed      bool    `json:"failed"`
	State       string  `json:"state"`
	Port        int     `json:"port"`
	Protocol    string  `json:"protocol"`
	Unit        string  `json:"unit"`
	PoolStart   string  `json:"pool_start,omitempty"`
	PoolEnd     string  `json:"pool_end,omitempty"`
	PoolTotal   int     `json:"pool_total"`
	PoolUsed    int     `json:"pool_used"`
	PoolFree    int     `json:"pool_free"`
	PoolPercent float64 `json:"pool_percent"`
	PoolScope   string  `json:"pool_scope,omitempty"`
	UserEnabled bool    `json:"user_enabled"`
}

func (a *App) handleVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	api.WriteData(w, http.StatusOK, map[string]string{"version": version})
}
func (a *App) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	a.mu.Lock()
	publicHost := a.State.PublicHost
	dns := append([]string(nil), a.State.DNS...)
	wgPub := a.State.WGServerPublicKey
	userCount := len(a.State.Users)
	ovpnPort := domain.OpenVPNPortOf(a.State)
	l2tpPort := domain.L2TPPortOf(a.State)
	wgPort := domain.WireGuardPortOf(a.State)
	ovpnLZO := domain.OpenVPNLZOOf(a.State)
	ovpnAdv := a.State.OpenVPNAdvanced.Effective()
	panelPort := domain.PanelPortOf(a.State)
	entryEnabled := a.State.EntryEnabled
	entryPath := a.State.EntryPath
	enabledSvcs := effectiveEnabledServices(a.State.EnabledServices)
	totpEnabled := a.State.AdminTOTPSecret != ""
	a.mu.Unlock()
	status := map[string]interface{}{
		"version":              version,
		"public_host":          publicHost,
		"openvpn_port":         ovpnPort,
		"openvpn_lzo":          ovpnLZO,
		"openvpn_advanced":     ovpnAdv,
		"l2tp_port":            l2tpPort,
		"wireguard_port":       wgPort,
		"panel_port":           panelPort,
		"dns":                  dns,
		"wg_server_public_key": wgPub,
		"openvpn_ca":           openVPNCA(),
		"user_count":           userCount,
		"services":             a.serviceViews(),
		"entry_enabled":        entryEnabled,
		"entry_path":           entryPath,
		"enabled_services":     enabledSvcs,
		"totp_enabled":         totpEnabled,
	}
	api.WriteData(w, http.StatusOK, status)
}
func copyServiceViews(in map[string]serviceView) map[string]serviceView {
	out := make(map[string]serviceView, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// serviceViews reports systemd health for the three VPN protocols. Results are
// cached for one second so /api/status and /api/problems polls don't each spawn
// `systemctl show`; mutations bump the generation for an immediate refresh.
func (a *App) serviceViews() map[string]serviceView {
	gen := atomic.LoadUint64(&a.serviceCacheGen)
	a.serviceCacheMu.Lock()
	if a.serviceCacheViews != nil && a.serviceCacheSeen == gen && time.Since(a.serviceCacheAt) < time.Second {
		out := copyServiceViews(a.serviceCacheViews)
		a.serviceCacheMu.Unlock()
		return out
	}
	a.serviceCacheMu.Unlock()
	views := a.computeServiceViews()
	a.serviceCacheMu.Lock()
	a.serviceCacheViews = views
	a.serviceCacheAt = time.Now()
	a.serviceCacheSeen = gen
	a.serviceCacheMu.Unlock()
	return copyServiceViews(views)
}
func (a *App) computeServiceViews() map[string]serviceView {
	a.mu.Lock()
	ovpnPort := domain.OpenVPNPortOf(a.State)
	l2tpPort := domain.L2TPPortOf(a.State)
	wgPort := domain.WireGuardPortOf(a.State)
	ovpnProto := domain.OpenVPNProtoOf(a.State)
	ovpnPoolStart, ovpnPoolEnd := domain.PoolForService(a.State, "openvpn")
	l2tpPoolStart, l2tpPoolEnd := domain.PoolForService(a.State, "l2tp")
	wgPoolStart, wgPoolEnd := domain.PoolForService(a.State, "wireguard")
	users := append([]domain.User(nil), a.State.Users...)
	en := effectiveEnabledServices(a.State.EnabledServices)
	a.mu.Unlock()
	// 地址池水位与会话快照一起算；会话缓存 1 秒，和 /api/sessions、/api/problems 共享。
	// 不在 a.mu 内调用 collectSessionsCached，避免持锁做 I/O。
	sessions := a.collectSessionsCached()
	pools := poolWatermarksFor(domain.State{
		Users:            users,
		OpenVPNPoolStart: ovpnPoolStart, OpenVPNPoolEnd: ovpnPoolEnd,
		L2TPPoolStart: l2tpPoolStart, L2TPPoolEnd: l2tpPoolEnd,
		WGPoolStart: wgPoolStart, WGPoolEnd: wgPoolEnd,
	}, sessions)
	withPool := func(v serviceView, key string) serviceView {
		p := pools[key]
		v.PoolTotal, v.PoolUsed, v.PoolFree, v.PoolPercent, v.PoolScope = p.Total, p.Used, p.Free, p.Percent, p.Scope
		return v
	}
	// 四个 unit 一次 systemctl show 取齐，再按协议分组推导（原先是三次调用）。
	states := systemdUnitStates([]string{
		"router-vpn-openvpn.service",
		"strongswan-starter.service",
		"xl2tpd.service",
		"wg-quick@wg0.service",
	})
	openActive, openEnabled, openFailed := service.HealthFrom(states, "router-vpn-openvpn.service")
	l2tpActive, l2tpEnabled, l2tpFailed := service.HealthFrom(states, "strongswan-starter.service", "xl2tpd.service")
	wgActive, wgEnabled, wgFailed := service.HealthFrom(states, "wg-quick@wg0.service")
	return map[string]serviceView{
		"openvpn":   withPool(serviceView{Active: openActive, Enabled: openEnabled, Failed: openFailed, State: service.StateLabel(openActive, openFailed), Port: ovpnPort, Protocol: ovpnProto, Unit: "router-vpn-openvpn.service", PoolStart: ovpnPoolStart, PoolEnd: ovpnPoolEnd, UserEnabled: en["openvpn"]}, "openvpn"),
		"l2tp":      withPool(serviceView{Active: l2tpActive, Enabled: l2tpEnabled, Failed: l2tpFailed, State: service.StateLabel(l2tpActive, l2tpFailed), Port: l2tpPort, Protocol: "udp", Unit: "strongswan-starter.service + xl2tpd.service", PoolStart: l2tpPoolStart, PoolEnd: l2tpPoolEnd, UserEnabled: en["l2tp"]}, "l2tp"),
		"wireguard": withPool(serviceView{Active: wgActive, Enabled: wgEnabled, Failed: wgFailed, State: service.StateLabel(wgActive, wgFailed), Port: wgPort, Protocol: "udp", Unit: "wg-quick@wg0.service", PoolStart: wgPoolStart, PoolEnd: wgPoolEnd, UserEnabled: en["wireguard"]}, "wireguard"),
	}
}

// caCertPath 单独成变量，便于单测指向临时证书；生产固定为 etc 目录下的 ca.crt。
var caCertPath = filepath.Join(etcDir, "openvpn", "ca.crt")

func (a *App) handleCA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	data, err := os.ReadFile(caCertPath)
	if err != nil {
		api.WriteAPIError(w, http.StatusInternalServerError, "ca.missing", "CA 证书文件不存在")
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="router-vpn-ca.crt"`)
	_, _ = w.Write(data)
}

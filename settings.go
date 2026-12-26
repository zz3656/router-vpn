package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
)

func (a *App) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.mu.Lock()
		result := map[string]interface{}{
			"public_host":          a.State.PublicHost,
			"openvpn_port":         openVPNPortOf(a.State),
			"l2tp_port":            l2tpPortOf(a.State),
			"wireguard_port":       wireGuardPortOf(a.State),
			"panel_port":           panelPortOf(a.State),
			"dns":                  append([]string(nil), a.State.DNS...),
			"l2tp_psk":             a.State.L2TPPSK,
			"wg_server_public_key": a.State.WGServerPublicKey,
			"openvpn_ca":           openVPNCA(),
		}
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, result)
	case http.MethodPut:
		var req struct {
			PublicHost    string   `json:"public_host"`
			OpenVPNPort   *int     `json:"openvpn_port"`
			L2TPPort      *int     `json:"l2tp_port"`
			WireGuardPort *int     `json:"wireguard_port"`
			PanelPort     *int     `json:"panel_port"`
			DNS           []string `json:"dns"`
		}
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeErr(w, err)
			return
		}
		host := strings.TrimSpace(req.PublicHost)
		if !validPublicHost(host) {
			writeErr(w, errBadRequest("settings.invalid_host", "公网地址需为 IPv4 或合法主机名，且不能包含端口"))
			return
		}
		port := openVPNPortOf(a.State)
		if req.OpenVPNPort != nil {
			port = *req.OpenVPNPort
		}
		l2tpPort := l2tpPortOf(a.State)
		if req.L2TPPort != nil {
			l2tpPort = *req.L2TPPort
		}
		wgPort := wireGuardPortOf(a.State)
		if req.WireGuardPort != nil {
			wgPort = *req.WireGuardPort
		}
		panelPort := panelPortOf(a.State)
		if req.PanelPort != nil {
			panelPort = *req.PanelPort
		}
		for name, p := range map[string]int{"OpenVPN": port, "L2TP": l2tpPort, "WireGuard": wgPort} {
			if p < 1 || p > 65535 {
				writeErr(w, errBadRequest("settings.invalid_port", name+" 端口需为 1-65535 之间的整数"))
				return
			}
			if p == panelPort || p == 500 || p == 4500 {
				writeErr(w, errBadRequest("settings.invalid_port", fmt.Sprintf("端口 %d 已被面板或 IPsec 固定端口占用", p)))
				return
			}
		}
		if port == l2tpPort || port == wgPort || l2tpPort == wgPort {
			writeErr(w, errBadRequest("settings.invalid_port", "OpenVPN、L2TP、WireGuard 不能使用相同端口"))
			return
		}
		if panelPort < 1024 || panelPort > 65535 {
			writeErr(w, errBadRequest("settings.invalid_port", "面板端口需为 1024-65535 之间的整数"))
			return
		}
		if panelPort == 500 || panelPort == 4500 || panelPort == port || panelPort == l2tpPort || panelPort == wgPort {
			writeErr(w, errBadRequest("settings.invalid_port", "面板端口不能与 IPsec 固定端口或 VPN 服务端口相同"))
			return
		}
		dns, err := normalizeDNS(req.DNS)
		if err != nil {
			writeErr(w, err)
			return
		}
		panelChanged, err := a.saveSettings(host, dns, port, l2tpPort, wgPort, panelPort)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "panel_port": panelPort, "restarting": panelChanged})
		if panelChanged {
			schedulePanelRestart()
		}
	default:
		writeMethodNotAllowed(w, http.MethodGet, http.MethodPut)
	}
}

func validPublicHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.To4() != nil
	}
	// Hostname: DNS labels of 1-63 chars, alphanumeric with inner hyphens.
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

func normalizeDNS(input []string) ([]string, error) {
	var out []string
	seen := make(map[string]bool)
	for _, raw := range input {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		ip := net.ParseIP(value)
		if ip == nil || ip.To4() == nil {
			return nil, errBadRequest("settings.dns", "DNS 服务器格式不正确："+value)
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	if len(out) == 0 {
		return nil, errBadRequest("settings.dns", "至少需要一个 DNS 服务器")
	}
	if len(out) > 4 {
		return nil, errBadRequest("settings.dns", "最多设置 4 个 DNS 服务器")
	}
	return out, nil
}

func schedulePanelRestart() {
	if os.Getenv("ROUTER_VPN_PREVIEW") == "1" || os.Geteuid() != 0 {
		return
	}
	// The HTTP response has already been written by the caller. Queue the
	// restart without blocking so systemd can stop this process once the
	// response is flushed; the panel comes back on the new port.
	if err := exec.Command("systemctl", "--no-block", "restart", "router-vpn.service").Run(); err != nil {
		log.Printf("schedule panel restart warning: %v", err)
	}
}

func (a *App) setServicePort(name string, port int) error {
	if port < 1 || port > 65535 {
		return errBadRequest("service.port", "端口需为 1-65535 之间的整数")
	}
	if port == 500 || port == 4500 {
		return errBadRequest("service.port", fmt.Sprintf("端口 %d 已被 IPsec 固定端口占用", port))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if port == panelPortOf(a.State) {
		return errBadRequest("service.port", fmt.Sprintf("端口 %d 已被面板占用", port))
	}
	ovpnPort := openVPNPortOf(a.State)
	l2tpPort := l2tpPortOf(a.State)
	wgPort := wireGuardPortOf(a.State)
	switch name {
	case "openvpn":
		if port == l2tpPort || port == wgPort {
			return errBadRequest("service.port", "OpenVPN 不能与 L2TP 或 WireGuard 使用相同端口")
		}
		if port == ovpnPort {
			return nil
		}
	case "l2tp":
		if port == ovpnPort || port == wgPort {
			return errBadRequest("service.port", "L2TP 不能与 OpenVPN 或 WireGuard 使用相同端口")
		}
		if port == l2tpPort {
			return nil
		}
	case "wireguard":
		if port == ovpnPort || port == l2tpPort {
			return errBadRequest("service.port", "WireGuard 不能与 OpenVPN 或 L2TP 使用相同端口")
		}
		if port == wgPort {
			return nil
		}
	default:
		return errBadRequest("service.invalid", "未知服务")
	}
	oldState := a.State
	switch name {
	case "openvpn":
		a.State.OpenVPNPort = port
	case "l2tp":
		a.State.L2TPPort = port
	case "wireguard":
		a.State.WireGuardPort = port
	}
	if err := a.saveLocked(); err != nil {
		a.State = oldState
		return asInternal("service.save", err)
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
	}
	switch name {
	case "openvpn":
		if err := writeOpenVPNServerConfig(a.State); err != nil {
			return asInternal("service.config", err)
		}
	case "l2tp":
		if err := writeL2TPConfigs(a.State); err != nil {
			return asInternal("service.config", err)
		}
	case "wireguard":
		if err := writeWireGuardConfig(a.State); err != nil {
			return asInternal("service.config", err)
		}
	}
	if err := writeNATScript(a.State); err != nil {
		return asInternal("service.config", err)
	}
	_ = runSystemctl("restart", "router-vpn-nat.service")
	switch name {
	case "openvpn":
		if isActive("router-vpn-openvpn.service") {
			return asInternal("service.restart", restartUnit("router-vpn-openvpn.service"))
		}
	case "l2tp":
		if isActive("strongswan-starter.service") && isActive("xl2tpd.service") {
			if err := restartUnit("strongswan-starter.service"); err != nil {
				return asInternal("service.restart", err)
			}
			return asInternal("service.restart", restartUnit("xl2tpd.service"))
		}
	case "wireguard":
		if isActive("wg-quick@wg0.service") {
			return asInternal("service.restart", restartUnit("wg-quick@wg0.service"))
		}
	}
	return nil
}

func (a *App) setServicePool(name, start, end string) error {
	r, err := parsePoolRange(name, start, end)
	if err != nil {
		return asBadRequest("service.pool", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	curStart, curEnd := poolForService(a.State, name)
	if curStart == r.Start && curEnd == r.End {
		return nil
	}
	oldState := a.State
	switch name {
	case "openvpn":
		a.State.OpenVPNPoolStart, a.State.OpenVPNPoolEnd = r.Start, r.End
	case "l2tp":
		a.State.L2TPPoolStart, a.State.L2TPPoolEnd = r.Start, r.End
	case "wireguard":
		a.State.WGPoolStart, a.State.WGPoolEnd = r.Start, r.End
	default:
		return errBadRequest("service.invalid", fmt.Sprintf("未知服务：%s", name))
	}
	if err := a.saveLocked(); err != nil {
		a.State = oldState
		return asInternal("service.save", err)
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
	}
	switch name {
	case "openvpn":
		if err := writeOpenVPNServerConfig(a.State); err != nil {
			return asInternal("service.config", err)
		}
		if isActive("router-vpn-openvpn.service") {
			return asInternal("service.restart", restartUnit("router-vpn-openvpn.service"))
		}
	case "l2tp":
		if err := writeL2TPConfigs(a.State); err != nil {
			return asInternal("service.config", err)
		}
		if isActive("xl2tpd.service") {
			return asInternal("service.restart", restartUnit("xl2tpd.service"))
		}
	case "wireguard":
		// WireGuard has no DHCP: a pool change only affects future user
		// creation, so no daemon restart is needed.
	}
	return nil
}

func (a *App) saveSettings(host string, dns []string, ovpnPort, l2tpPort, wgPort, panelPort int) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	hostChanged := host != a.State.PublicHost
	dnsChanged := !sameStrings(dns, a.State.DNS)
	ovpnChanged := ovpnPort != openVPNPortOf(a.State)
	l2tpChanged := l2tpPort != l2tpPortOf(a.State)
	wgChanged := wgPort != wireGuardPortOf(a.State)
	panelChanged := panelPort != panelPortOf(a.State)
	portChanged := ovpnChanged || l2tpChanged || wgChanged
	if hostChanged || dnsChanged || portChanged || panelChanged {
		oldHost := a.State.PublicHost
		oldDNS := append([]string(nil), a.State.DNS...)
		oldOvpn := a.State.OpenVPNPort
		oldL2TP := a.State.L2TPPort
		oldWG := a.State.WireGuardPort
		oldPanel := a.State.PanelPort
		a.State.PublicHost = host
		a.State.DNS = append([]string(nil), dns...)
		a.State.OpenVPNPort = ovpnPort
		a.State.L2TPPort = l2tpPort
		a.State.WireGuardPort = wgPort
		a.State.PanelPort = panelPort
		if err := a.saveLocked(); err != nil {
			a.State.PublicHost = oldHost
			a.State.DNS = oldDNS
			a.State.OpenVPNPort = oldOvpn
			a.State.L2TPPort = oldL2TP
			a.State.WireGuardPort = oldWG
			a.State.PanelPort = oldPanel
			return false, asInternal("settings.save", err)
		}
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return panelChanged, nil
	}
	// Rewrite managed config files every time, even when values did not
	// change: this repairs configs after a previous partially failed save and
	// is idempotent when nothing drifted.
	if err := writeOpenVPNServerConfig(a.State); err != nil {
		return panelChanged, asInternal("settings.config", err)
	}
	if err := writeL2TPConfigs(a.State); err != nil {
		return panelChanged, asInternal("settings.config", err)
	}
	if err := writeWireGuardConfig(a.State); err != nil {
		return panelChanged, asInternal("settings.config", err)
	}
	if err := writeNATScript(a.State); err != nil {
		return panelChanged, asInternal("settings.config", err)
	}
	if (dnsChanged || ovpnChanged) && isActive("router-vpn-openvpn.service") {
		if err := restartUnit("router-vpn-openvpn.service"); err != nil {
			return panelChanged, asInternal("settings.restart", err)
		}
	}
	if portChanged || panelChanged {
		_ = runSystemctl("restart", "router-vpn-nat.service")
	}
	if (hostChanged || l2tpChanged) && isActive("strongswan-starter.service") && isActive("xl2tpd.service") {
		if err := restartUnit("strongswan-starter.service"); err != nil {
			return panelChanged, asInternal("settings.restart", err)
		}
		if err := restartUnit("xl2tpd.service"); err != nil {
			return panelChanged, asInternal("settings.restart", err)
		}
	}
	if wgChanged && isActive("wg-quick@wg0.service") {
		if err := restartUnit("wg-quick@wg0.service"); err != nil {
			return panelChanged, asInternal("settings.restart", err)
		}
	}
	if hostChanged || dnsChanged || portChanged || panelChanged {
		a.appendEventLockedC("info", "settings", fmt.Sprintf("更新全局设置：公网地址=%s，OpenVPN 端口=%d，L2TP 端口=%d，WireGuard 端口=%d，面板端口=%d，DNS=%s", host, ovpnPort, l2tpPort, wgPort, panelPort, strings.Join(dns, ", ")), fmt.Sprintf("public_host=%s openvpn_port=%d l2tp_port=%d wireguard_port=%d panel_port=%d dns=%s", host, ovpnPort, l2tpPort, wgPort, panelPort, strings.Join(dns, ", ")))
	}
	return panelChanged, nil
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

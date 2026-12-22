package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
)

func (a *App) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.mu.Lock()
		result := map[string]interface{}{
			"public_host":          a.State.PublicHost,
			"openvpn_port":         openVPNPortOf(a.State),
			"dns":                  append([]string(nil), a.State.DNS...),
			"l2tp_psk":             a.State.L2TPPSK,
			"wg_server_public_key": a.State.WGServerPublicKey,
			"openvpn_ca":           openVPNCA(),
		}
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, result)
	case http.MethodPut:
		var req struct {
			PublicHost  string   `json:"public_host"`
			OpenVPNPort int      `json:"openvpn_port"`
			DNS         []string `json:"dns"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
			return
		}
		host := strings.TrimSpace(req.PublicHost)
		if !validPublicHost(host) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "公网地址需为 IPv4 或合法主机名，且不能包含端口"})
			return
		}
		port := req.OpenVPNPort
		if port == 0 {
			port = defaultOpenVPNPort
		}
		if port < 1 || port > 65535 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "OpenVPN 端口需为 1-65535 之间的整数"})
			return
		}
		switch port {
		case 8080, 1701, 500, 4500, 51820:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("端口 %d 已被面板或其它 VPN 服务占用", port)})
			return
		}
		dns, err := normalizeDNS(req.DNS)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := a.saveSettings(host, dns, port); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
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
			return nil, &settingsError{"DNS 服务器格式不正确：" + value}
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	if len(out) == 0 {
		return nil, &settingsError{"至少需要一个 DNS 服务器"}
	}
	if len(out) > 4 {
		return nil, &settingsError{"最多设置 4 个 DNS 服务器"}
	}
	return out, nil
}

type settingsError struct{ message string }

func (e *settingsError) Error() string { return e.message }

func (a *App) saveSettings(host string, dns []string, port int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	hostChanged := host != a.State.PublicHost
	dnsChanged := !sameStrings(dns, a.State.DNS)
	portChanged := port != openVPNPortOf(a.State)
	if hostChanged || dnsChanged || portChanged {
		oldHost := a.State.PublicHost
		oldDNS := append([]string(nil), a.State.DNS...)
		oldPort := a.State.OpenVPNPort
		a.State.PublicHost = host
		a.State.DNS = append([]string(nil), dns...)
		a.State.OpenVPNPort = port
		if err := a.saveLocked(); err != nil {
			a.State.PublicHost = oldHost
			a.State.DNS = oldDNS
			a.State.OpenVPNPort = oldPort
			return err
		}
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
	}
	// Rewrite managed config files every time, even when values did not
	// change: this repairs configs after a previous partially failed save and
	// is idempotent when nothing drifted.
	if err := writeOpenVPNServerConfig(a.State); err != nil {
		return err
	}
	if err := writeL2TPConfigs(a.State); err != nil {
		return err
	}
	if err := writeWireGuardConfig(a.State); err != nil {
		return err
	}
	if err := writeNATScript(a.State); err != nil {
		return err
	}
	if (dnsChanged || portChanged) && isActive("router-vpn-openvpn.service") {
		if err := restartUnit("router-vpn-openvpn.service"); err != nil {
			return err
		}
	}
	if portChanged {
		_ = runSystemctl("restart", "router-vpn-nat.service")
	}
	if hostChanged && isActive("strongswan-starter.service") && isActive("xl2tpd.service") {
		if err := restartUnit("strongswan-starter.service"); err != nil {
			return err
		}
		if err := restartUnit("xl2tpd.service"); err != nil {
			return err
		}
	}
	if hostChanged || dnsChanged || portChanged {
		a.appendEventLockedC("info", "settings", "更新全局设置：公网地址="+host+fmt.Sprintf("，OpenVPN 端口=%d", port)+"，DNS="+strings.Join(dns, ","), fmt.Sprintf("public_host=%s openvpn_port=%d dns=%s", host, port, strings.Join(dns, ",")))
	}
	return nil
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

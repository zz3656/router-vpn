package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// Extra config whitelists: only directives that cannot escalate privileges
// (no script/plugin/up/down hooks, no auth/port/cipher overrides) are allowed.
var openVPNExtraWhitelist = map[string]bool{
	"tcp-queue-limit": true, "mtu-disc": true, "mssfix": true, "fragment": true,
	"sndbuf": true, "rcvbuf": true, "txqueuelen": true, "link-mtu": true,
	"socket-flags": true, "replay-window": true,
}

var l2tpExtraWhitelist = map[string]bool{
	"asyncmap": true, "ipcp-accept-local": true, "ipcp-accept-remote": true,
	"usepeerdns": true, "lcp-restart": true, "lcp-max-terminate": true,
	"lcp-max-configure": true, "lcp-max-failure": true,
}

var wireGuardExtraWhitelist = map[string]bool{
	"FwMark": true, "SaveConfig": true, "Table": true,
}

func extraConfigValueOK(s string) bool {
	if len(s) > 200 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == ' ' || r == '-' || r == '.' || r == ':' || r == '/' || r == '@' || r == '+' || r == '=' || r == ',' || r == '_':
		default:
			return false
		}
	}
	return true
}

// normalizeExtraConfig validates and canonicalises additional config lines.
// kind is "openvpn", "l2tp" or "wireguard".
func normalizeExtraConfig(kind, raw string) (string, error) {
	raw = strings.ReplaceAll(raw, "\r", "\n")
	lines := strings.Split(raw, "\n")
	out := make([]string, 0, len(lines))
	total := 0
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		total++
		if total > 32 {
			return "", fmt.Errorf("附加配置最多 32 行")
		}
		if len(ln) > 256 {
			return "", fmt.Errorf("附加配置单行过长（最多 256 字符）：%s", ln)
		}
		if !extraConfigValueOK(ln) {
			return "", fmt.Errorf("附加配置含非法字符（仅允许字母数字与空格 -._:/@+=,_）：%s", ln)
		}
		fields := strings.Fields(ln)
		if len(fields) == 0 {
			continue
		}
		switch kind {
		case "openvpn":
			if !openVPNExtraWhitelist[fields[0]] {
				return "", fmt.Errorf("附加配置不允许的指令：%s（白名单：tcp-queue-limit、mtu-disc、mssfix、fragment、sndbuf、rcvbuf、txqueuelen、link-mtu、socket-flags、replay-window）", fields[0])
			}
			out = append(out, ln)
		case "l2tp":
			if !l2tpExtraWhitelist[fields[0]] {
				return "", fmt.Errorf("附加配置不允许的选项：%s（白名单：asyncmap、ipcp-accept-local、ipcp-accept-remote、usepeerdns、lcp-restart、lcp-max-terminate、lcp-max-configure、lcp-max-failure）", fields[0])
			}
			out = append(out, ln)
		case "wireguard":
			if !strings.Contains(ln, "=") {
				return "", fmt.Errorf("WireGuard 附加配置需要 Key = Value 格式：%s", ln)
			}
			key := strings.TrimSpace(strings.SplitN(ln, "=", 2)[0])
			if !wireGuardExtraWhitelist[key] {
				return "", fmt.Errorf("附加配置不允许的键：%s（白名单：FwMark、SaveConfig、Table）", key)
			}
			out = append(out, ln)
		}
	}
	joined := strings.Join(out, "\n")
	if len(joined) > 2048 {
		return "", fmt.Errorf("附加配置总长度过长（最多 2048 字符）")
	}
	return joined, nil
}

type serviceAdvancedRequest struct {
	Port      int             `json:"port"`
	PoolStart string          `json:"pool_start"`
	PoolEnd   string          `json:"pool_end"`
	Autostart *bool           `json:"autostart"`
	LZO       *bool           `json:"lzo"`
	Advanced  json.RawMessage `json:"advanced"`
}

// validateServicePortFor mirrors setServicePort's conflict checks without
// mutating state.
func validateServicePortFor(st State, name string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("端口需为 1-65535 之间的整数")
	}
	if port == 500 || port == 4500 {
		return fmt.Errorf("端口 %d 已被 IPsec 固定端口占用", port)
	}
	if port == panelPortOf(st) {
		return fmt.Errorf("端口 %d 已被面板占用", port)
	}
	ovpnPort := openVPNPortOf(st)
	l2tpPort := l2tpPortOf(st)
	wgPort := wireGuardPortOf(st)
	switch name {
	case "openvpn":
		if port == l2tpPort || port == wgPort {
			return fmt.Errorf("OpenVPN 不能与 L2TP 或 WireGuard 使用相同端口")
		}
	case "l2tp":
		if port == ovpnPort || port == wgPort {
			return fmt.Errorf("L2TP 不能与 OpenVPN 或 WireGuard 使用相同端口")
		}
	case "wireguard":
		if port == ovpnPort || port == l2tpPort {
			return fmt.Errorf("WireGuard 不能与 OpenVPN 或 L2TP 使用相同端口")
		}
	default:
		return fmt.Errorf("未知服务")
	}
	return nil
}

// diffLabels returns the sorted JSON keys whose values differ between two
// advanced-config structs (used for audit events; never includes secrets).
func diffLabels(before, after interface{}) []string {
	b, _ := json.Marshal(before)
	a, _ := json.Marshal(after)
	var m1, m2 map[string]interface{}
	_ = json.Unmarshal(b, &m1)
	_ = json.Unmarshal(a, &m2)
	keys := map[string]bool{}
	for k := range m1 {
		keys[k] = true
	}
	for k := range m2 {
		keys[k] = true
	}
	out := make([]string, 0, len(keys))
	for k := range keys {
		if fmt.Sprintf("%v", m1[k]) != fmt.Sprintf("%v", m2[k]) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func serviceUnits(name string) []string {
	switch name {
	case "openvpn":
		return []string{"router-vpn-openvpn.service"}
	case "l2tp":
		return []string{"strongswan-starter.service", "xl2tpd.service"}
	case "wireguard":
		return []string{"wg-quick@wg0.service"}
	}
	return nil
}

// waitUnitsActive polls the given systemd units until they are all active or
// the deadline expires, so a broken config can be detected and rolled back.
func waitUnitsActive(units []string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		ok := true
		for _, u := range units {
			if !isActive(u) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// applyServiceAdvanced atomically saves the whole per-service configuration
// (port, pool, autostart, LZO, protocol advanced options), rewrites configs and
// restarts the affected service once.
func (a *App) applyServiceAdvanced(name string, req serviceAdvancedRequest) ([]string, error) {
	if name != "openvpn" && name != "l2tp" && name != "wireguard" {
		return nil, errBadRequest("service.invalid", "未知服务")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	oldState := a.State
	var changed []string

	if req.Port != 0 {
		cur := map[string]int{"openvpn": openVPNPortOf(a.State), "l2tp": l2tpPortOf(a.State), "wireguard": wireGuardPortOf(a.State)}[name]
		if req.Port != cur {
			if err := validateServicePortFor(a.State, name, req.Port); err != nil {
				return nil, asBadRequest("service.port", err)
			}
			switch name {
			case "openvpn":
				a.State.OpenVPNPort = req.Port
			case "l2tp":
				a.State.L2TPPort = req.Port
			case "wireguard":
				a.State.WireGuardPort = req.Port
			}
			changed = append(changed, "port")
		}
	}
	if strings.TrimSpace(req.PoolStart) != "" || strings.TrimSpace(req.PoolEnd) != "" {
		r, err := parsePoolRange(name, strings.TrimSpace(req.PoolStart), strings.TrimSpace(req.PoolEnd))
		if err != nil {
			a.State = oldState
			return nil, asBadRequest("service.pool", err)
		}
		curStart, curEnd := poolForService(a.State, name)
		if curStart != r.Start || curEnd != r.End {
			switch name {
			case "openvpn":
				a.State.OpenVPNPoolStart, a.State.OpenVPNPoolEnd = r.Start, r.End
			case "l2tp":
				a.State.L2TPPoolStart, a.State.L2TPPoolEnd = r.Start, r.End
			case "wireguard":
				a.State.WGPoolStart, a.State.WGPoolEnd = r.Start, r.End
			}
			changed = append(changed, "pool")
		}
	}
	if name == "openvpn" && req.LZO != nil {
		if openVPNLZOOf(a.State) != *req.LZO {
			v := *req.LZO
			a.State.OpenVPNLZO = &v
			changed = append(changed, "lzo")
		}
	}
	if len(req.Advanced) > 0 && string(req.Advanced) != "null" {
		switch name {
		case "openvpn":
			var in OpenVPNAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				a.State = oldState
				return nil, errBadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err))
			}
			norm, err := normalizeOpenVPNAdvanced(in)
			if err != nil {
				a.State = oldState
				return nil, asBadRequest("service.advanced", err)
			}
			before := a.State.OpenVPNAdvanced.effective()
			if diff := diffLabels(before, norm); len(diff) > 0 {
				a.State.OpenVPNAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		case "l2tp":
			var in L2TPAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				a.State = oldState
				return nil, errBadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err))
			}
			norm, err := normalizeL2TPAdvanced(in)
			if err != nil {
				a.State = oldState
				return nil, asBadRequest("service.advanced", err)
			}
			before := a.State.L2TPAdvanced.effective()
			if diff := diffLabels(before, norm); len(diff) > 0 {
				a.State.L2TPAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		case "wireguard":
			var in WireGuardAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				a.State = oldState
				return nil, errBadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err))
			}
			norm, err := normalizeWireGuardAdvanced(in)
			if err != nil {
				a.State = oldState
				return nil, asBadRequest("service.advanced", err)
			}
			before := a.State.WireGuardAdvanced.effective()
			if diff := diffLabels(before, norm); len(diff) > 0 {
				a.State.WireGuardAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		}
	}
	if len(changed) == 0 && (req.Autostart == nil) {
		return nil, nil
	}
	oldAutostart := isActiveUnitEnabled(name)
	if err := a.saveLocked(); err != nil {
		a.State = oldState
		return nil, asInternal("service.save", err)
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		if req.Autostart != nil && *req.Autostart != oldAutostart {
			if err := a.setServiceAutostart(name, *req.Autostart); err != nil {
				return nil, asInternal("service.autostart", err)
			}
			changed = append(changed, "autostart")
		}
		return changed, nil
	}
	restart := false
	wasActive := make([]string, 0, 2)
	for _, u := range serviceUnits(name) {
		if isActive(u) {
			wasActive = append(wasActive, u)
		}
	}
	switch name {
	case "openvpn":
		if err := writeOpenVPNServerConfig(a.State); err != nil {
			a.State = oldState
			_ = a.saveLocked()
			return nil, asInternal("service.config", err)
		}
		restart = len(changed) > 0
	case "l2tp":
		if err := writeL2TPConfigs(a.State); err != nil {
			a.State = oldState
			_ = a.saveLocked()
			return nil, asInternal("service.config", err)
		}
		restart = containsString(changed, "port") || hasAdvancedChange(changed)
		if containsString(changed, "pool") {
			restart = true
		}
	case "wireguard":
		if err := writeWireGuardConfig(a.State); err != nil {
			a.State = oldState
			_ = a.saveLocked()
			return nil, asInternal("service.config", err)
		}
		restart = containsString(changed, "port") || hasAdvancedChange(changed)
	}
	if err := writeNATScript(a.State); err != nil {
		return changed, asInternal("service.config", err)
	}
	_ = runSystemctl("restart", "router-vpn-nat.service")
	if restart {
		switch name {
		case "openvpn":
			if isActive("router-vpn-openvpn.service") {
				if err := restartUnit("router-vpn-openvpn.service"); err != nil {
					return changed, asInternal("service.restart", err)
				}
			}
		case "l2tp":
			if isActive("strongswan-starter.service") {
				if err := restartUnit("strongswan-starter.service"); err != nil {
					return changed, asInternal("service.restart", err)
				}
			}
			if isActive("xl2tpd.service") {
				if err := restartUnit("xl2tpd.service"); err != nil {
					return changed, asInternal("service.restart", err)
				}
			}
		case "wireguard":
			if isActive("wg-quick@wg0.service") {
				if err := restartUnit("wg-quick@wg0.service"); err != nil {
					return changed, asInternal("service.restart", err)
				}
			}
		}
	}
	if restart && len(wasActive) > 0 {
		// strongswan-starter / xl2tpd can take several seconds to report active
		// after a restart; too short a grace falsely rolls back a good save.
		if !waitUnitsActive(wasActive, 10*time.Second) {
			// Config broke the service: roll back state, rewrite old configs and
			// restart the previous configuration so the panel never leaves a VPN down.
			a.State = oldState
			_ = a.saveLocked()
			switch name {
			case "openvpn":
				_ = writeOpenVPNServerConfig(oldState)
			case "l2tp":
				_ = writeL2TPConfigs(oldState)
			case "wireguard":
				_ = writeWireGuardConfig(oldState)
			}
			_ = writeNATScript(oldState)
			_ = runSystemctl("restart", "router-vpn-nat.service")
			for _, u := range serviceUnits(name) {
				_ = restartUnit(u)
			}
			waitUnitsActive(wasActive, 3*time.Second)
			return nil, errConflict("service.rollback", "保存后服务未能正常启动，已自动回滚到原配置（请检查各字段组合是否兼容）")
		}
	}
	if req.Autostart != nil && *req.Autostart != oldAutostart {
		if err := a.setServiceAutostart(name, *req.Autostart); err != nil {
			return changed, asInternal("service.autostart", err)
		}
		changed = append(changed, "autostart")
	}
	return changed, nil
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// hasAdvancedChange reports whether any changed label is an advanced-config
// diff. Labels are recorded as "advanced(field,...)", so an exact match on
// "advanced" would never fire and advanced-only saves would skip the restart.
func hasAdvancedChange(list []string) bool {
	for _, v := range list {
		if strings.HasPrefix(v, "advanced") {
			return true
		}
	}
	return false
}

// isActiveUnitEnabled reports whether systemd has the service's unit(s) enabled.
func isActiveUnitEnabled(name string) bool {
	var units []string
	switch name {
	case "openvpn":
		units = []string{"router-vpn-openvpn.service"}
	case "l2tp":
		units = []string{"strongswan-starter.service", "xl2tpd.service"}
	case "wireguard":
		units = []string{"wg-quick@wg0.service"}
	}
	for _, u := range units {
		if err := runSystemctl("is-enabled", u); err != nil {
			return false
		}
	}
	return len(units) > 0
}

func (a *App) handleServiceAdvanced(w http.ResponseWriter, r *http.Request, name string) {
	if name != "openvpn" && name != "l2tp" && name != "wireguard" {
		writeErr(w, errNotFound("service.not_found", "未知服务"))
		return
	}
	switch r.Method {
	case http.MethodGet:
		a.mu.Lock()
		st := a.State
		a.mu.Unlock()
		resp := map[string]interface{}{"service": name}
		switch name {
		case "openvpn":
			resp["values"] = st.OpenVPNAdvanced.effective()
			resp["defaults"] = OpenVPNAdvanced{}.effective()
		case "l2tp":
			resp["values"] = st.L2TPAdvanced.effective()
			resp["defaults"] = L2TPAdvanced{}.effective()
		case "wireguard":
			resp["values"] = st.WireGuardAdvanced.effective()
			resp["defaults"] = WireGuardAdvanced{}.effective()
		default:
			resp["values"] = nil
			resp["defaults"] = nil
		}
		writeJSON(w, http.StatusOK, resp)
	case http.MethodPut:
		var req serviceAdvancedRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeErr(w, err)
			return
		}
		changed, err := a.applyServiceAdvanced(name, req)
		if err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 高级配置保存失败: %v", serviceLabel(name), err), fmt.Sprintf("service=%s remote=%s", name, clientIP(r)))
			writeErr(w, err)
			return
		}
		if len(changed) > 0 {
			a.appendEventC("info", "service", fmt.Sprintf("服务 %s 高级配置已保存（%s）", serviceLabel(name), strings.Join(changed, ", ")), fmt.Sprintf("service=%s changed=%s remote=%s", name, strings.Join(changed, ","), clientIP(r)))
		}
		a.mu.Lock()
		resp := map[string]interface{}{"ok": true, "changed": changed}
		switch name {
		case "openvpn":
			resp["values"] = a.State.OpenVPNAdvanced.effective()
		case "l2tp":
			resp["values"] = a.State.L2TPAdvanced.effective()
		case "wireguard":
			resp["values"] = a.State.WireGuardAdvanced.effective()
		}
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, resp)
	default:
		writeMethodNotAllowed(w, http.MethodGet, http.MethodPut)
	}
}

// rotateWireGuardServerKey generates a new server key pair (all WireGuard
// clients must re-download their config afterwards) and restarts wg0.
func (a *App) handleWireGuardRotateKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	a.mu.Lock()
	priv, err := wgGenKey()
	if err != nil {
		a.mu.Unlock()
		writeErr(w, asInternal("service.wg_key", err))
		return
	}
	pub, err := wgPubKey(priv)
	if err != nil {
		a.mu.Unlock()
		writeErr(w, asInternal("service.wg_key", err))
		return
	}
	oldState := a.State
	a.State.WGServerPrivateKey = priv
	a.State.WGServerPublicKey = pub
	if err := a.saveLocked(); err != nil {
		a.State = oldState
		a.mu.Unlock()
		writeErr(w, asInternal("service.save", err))
		return
	}
	if !a.skipApplyFiles && os.Getenv("ROUTER_VPN_PREVIEW") != "1" {
		if err := writeWireGuardConfig(a.State); err != nil {
			a.State = oldState
			_ = a.saveLocked()
			a.mu.Unlock()
			writeErr(w, asInternal("service.config", err))
			return
		}
	}
	restartErr := error(nil)
	if !a.skipApplyFiles && os.Getenv("ROUTER_VPN_PREVIEW") != "1" && isActive("wg-quick@wg0.service") {
		restartErr = restartUnit("wg-quick@wg0.service")
	}
	a.mu.Unlock()
	a.appendEventC("warn", "service", "WireGuard 服务端密钥已重新生成（所有客户端需重新下载配置）", fmt.Sprintf("remote=%s", clientIP(r)))
	if restartErr != nil {
		writeErr(w, asInternal("service.restart", restartErr))
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "wg_server_public_key": pub})
}

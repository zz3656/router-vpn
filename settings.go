package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"

	"router-vpn/internal/sysops"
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
			"wg_server_public_key": a.State.WGServerPublicKey,
			"openvpn_ca":           openVPNCA(),
		}
		a.mu.Unlock()
		writeData(w, http.StatusOK, result)
	case http.MethodPut:
		var req struct {
			PublicHost    string   `json:"public_host"`
			OpenVPNPort   *int     `json:"openvpn_port"`
			L2TPPort      *int     `json:"l2tp_port"`
			WireGuardPort *int     `json:"wireguard_port"`
			PanelPort     *int     `json:"panel_port"`
			DNS           []string `json:"dns"`
			DryRun        bool     `json:"dry_run"`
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
		// 未指定的端口沿用当前值；当前值必须在锁内读——后台采样与其它请求随时会
		// 改 state，这里无锁读会和写方竞争（Phase 3 审计里记的那处「无锁读」）。
		a.mu.Lock()
		cur := a.State
		a.mu.Unlock()
		port := openVPNPortOf(cur)
		if req.OpenVPNPort != nil {
			port = *req.OpenVPNPort
		}
		l2tpPort := l2tpPortOf(cur)
		if req.L2TPPort != nil {
			l2tpPort = *req.L2TPPort
		}
		wgPort := wireGuardPortOf(cur)
		if req.WireGuardPort != nil {
			wgPort = *req.WireGuardPort
		}
		panelPort := panelPortOf(cur)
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
		panelChanged, plan, err := a.saveSettings(host, dns, port, l2tpPort, wgPort, panelPort, req.DryRun)
		if err != nil {
			writeErr(w, err)
			return
		}
		if req.DryRun {
			writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": plan})
			return
		}
		writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "panel_port": panelPort, "restarting": panelChanged, "plan": plan})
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
	if name != "openvpn" && name != "l2tp" && name != "wireguard" {
		return errBadRequest("service.invalid", "未知服务")
	}
	a.mu.Lock()
	curState := a.State
	cur := map[string]int{"openvpn": openVPNPortOf(curState), "l2tp": l2tpPortOf(curState), "wireguard": wireGuardPortOf(curState)}[name]
	validateErr := validateServicePortFor(curState, name, port)
	a.mu.Unlock()
	if validateErr != nil {
		return asBadRequest("service.port", validateErr)
	}
	if port == cur {
		return nil
	}
	plan := planForServiceChange(name, []string{"port"}, a.probeActive(serviceUnits(name)))
	var prev int
	mutate := func(st *State) error {
		// 等待 applyMu 期间端口可能被别人改过，这里按最新 state 再校验一次。
		if err := validateServicePortFor(*st, name, port); err != nil {
			return asBadRequest("service.port", err)
		}
		prev = map[string]int{"openvpn": openVPNPortOf(*st), "l2tp": l2tpPortOf(*st), "wireguard": wireGuardPortOf(*st)}[name]
		switch name {
		case "openvpn":
			st.OpenVPNPort = port
		case "l2tp":
			st.L2TPPort = port
		case "wireguard":
			st.WireGuardPort = port
		}
		return nil
	}
	revert := func(st *State) {
		switch name {
		case "openvpn":
			st.OpenVPNPort = prev
		case "l2tp":
			st.L2TPPort = prev
		case "wireguard":
			st.WireGuardPort = prev
		}
	}
	return a.commitServicePlan(plan, []string{name, "nat"}, mutate, revert)
}

func (a *App) setServicePool(name, start, end string) error {
	r, err := parsePoolRange(name, start, end)
	if err != nil {
		return asBadRequest("service.pool", err)
	}
	a.mu.Lock()
	curStart, curEnd := poolForService(a.State, name)
	a.mu.Unlock()
	if curStart == r.Start && curEnd == r.End {
		return nil
	}
	plan := planForServiceChange(name, []string{"pool"}, a.probeActive(serviceUnits(name)))
	var prevStart, prevEnd string
	mutate := func(st *State) error {
		switch name {
		case "openvpn":
			prevStart, prevEnd = st.OpenVPNPoolStart, st.OpenVPNPoolEnd
			st.OpenVPNPoolStart, st.OpenVPNPoolEnd = r.Start, r.End
		case "l2tp":
			prevStart, prevEnd = st.L2TPPoolStart, st.L2TPPoolEnd
			st.L2TPPoolStart, st.L2TPPoolEnd = r.Start, r.End
		case "wireguard":
			prevStart, prevEnd = st.WGPoolStart, st.WGPoolEnd
			st.WGPoolStart, st.WGPoolEnd = r.Start, r.End
		}
		return nil
	}
	revert := func(st *State) {
		switch name {
		case "openvpn":
			st.OpenVPNPoolStart, st.OpenVPNPoolEnd = prevStart, prevEnd
		case "l2tp":
			st.L2TPPoolStart, st.L2TPPoolEnd = prevStart, prevEnd
		case "wireguard":
			st.WGPoolStart, st.WGPoolEnd = prevStart, prevEnd
		}
	}
	return a.commitServicePlan(plan, []string{name, "nat"}, mutate, revert)
}

// planForSettingsChange 算出全局设置保存会重写哪些文件、重启哪些守护进程。
// 端口变了才需要重载 NAT（nat.sh 里写着端口）；公网地址/DNS 变化分别只影响
// L2TP（left=公网地址）与 OpenVPN（推送 DNS）。面板端口变化不在计划里执行
// （由调用方在响应写完后异步重启面板），只作为影响说明。
func planForSettingsChange(changed []string, active map[string]bool, panelPort int) sysops.Plan {
	plan := sysops.NewPlan()
	plan.Files = managedFilesAll()
	has := func(label string) bool { return containsString(changed, label) }
	if has("openvpn_port") || has("l2tp_port") || has("wireguard_port") || has("panel_port") {
		plan.Steps = append(plan.Steps, sysops.Step{
			Unit:       natUnit,
			Action:     sysops.ActionRestart,
			BestEffort: true,
			Note:       "重载 NAT 与防火墙规则",
		})
	}
	if has("openvpn_port") || has("dns") {
		for _, u := range serviceUnits("openvpn") {
			if active[u] {
				plan.Steps = append(plan.Steps, sysops.Step{Unit: u, Action: sysops.ActionRestart, DropsSessions: true, Note: "OpenVPN 客户端会断开并自动重连"})
			}
		}
	}
	if has("l2tp_port") || has("public_host") {
		for _, u := range serviceUnits("l2tp") {
			if active[u] {
				plan.Steps = append(plan.Steps, sysops.Step{Unit: u, Action: sysops.ActionRestart, DropsSessions: true, Note: "L2TP 客户端会断开并自动重连"})
			}
		}
	}
	if has("wireguard_port") {
		for _, u := range serviceUnits("wireguard") {
			if active[u] {
				plan.Steps = append(plan.Steps, sysops.Step{Unit: u, Action: sysops.ActionRestart, DropsSessions: true, Note: "WireGuard 客户端会断开并自动重连"})
			}
		}
	}
	if has("panel_port") {
		plan.Notes = append(plan.Notes, fmt.Sprintf("面板将在新端口 %d 上重启，当前页面会断开", panelPort))
	}
	return plan
}

// settingsError 把通用提交错误换成 settings.* 机器码：全局设置接口一直用这套码，
// 前端与 docs/api-contract.md 都按它分支。
func settingsError(err error) error {
	var ae *apiError
	if !errors.As(err, &ae) {
		return err
	}
	mapped := map[string]string{
		"service.save":     "settings.save",
		"service.config":   "settings.config",
		"service.restart":  "settings.restart",
		"service.rollback": "settings.rollback",
	}
	code, ok := mapped[ae.Code]
	if !ok {
		return err
	}
	return &apiError{Status: ae.Status, Code: code, Message: ae.Message, Cause: ae.Cause}
}

// saveSettings 保存全局设置。dryRun 为真时只返回影响面（计划），不落盘、不写
// 配置、不重启；真正执行时任何一步失败都会把这次改过的字段与配置一起退回原值。
func (a *App) saveSettings(host string, dns []string, ovpnPort, l2tpPort, wgPort, panelPort int, dryRun bool) (bool, sysops.Plan, error) {
	cur := a.snapshot()
	var changed []string
	if host != cur.PublicHost {
		changed = append(changed, "public_host")
	}
	if !sameStrings(dns, cur.DNS) {
		changed = append(changed, "dns")
	}
	if ovpnPort != openVPNPortOf(cur) {
		changed = append(changed, "openvpn_port")
	}
	if l2tpPort != l2tpPortOf(cur) {
		changed = append(changed, "l2tp_port")
	}
	if wgPort != wireGuardPortOf(cur) {
		changed = append(changed, "wireguard_port")
	}
	panelChanged := panelPort != panelPortOf(cur)
	if panelChanged {
		changed = append(changed, "panel_port")
	}
	plan := planForSettingsChange(changed, a.probeActive(allServiceUnits()), panelPort)
	if dryRun {
		return panelChanged, plan, nil
	}
	kinds := []string{"openvpn", "l2tp", "wireguard", "nat"}
	if len(changed) == 0 {
		// 值没变也重写一遍配置：修复上一次部分失败留下的漂移。幂等，不重启服务。
		if err := a.rewriteManagedFiles(kinds); err != nil {
			return false, plan, asInternal("settings.config", err)
		}
		return false, plan, nil
	}
	var prev State
	mutate := func(st *State) error {
		prev = State{
			PublicHost: st.PublicHost, DNS: st.DNS,
			OpenVPNPort: st.OpenVPNPort, L2TPPort: st.L2TPPort,
			WireGuardPort: st.WireGuardPort, PanelPort: st.PanelPort,
		}
		st.PublicHost = host
		st.DNS = append([]string(nil), dns...)
		st.OpenVPNPort = ovpnPort
		st.L2TPPort = l2tpPort
		st.WireGuardPort = wgPort
		st.PanelPort = panelPort
		return nil
	}
	revert := func(st *State) {
		st.PublicHost = prev.PublicHost
		st.DNS = prev.DNS
		st.OpenVPNPort = prev.OpenVPNPort
		st.L2TPPort = prev.L2TPPort
		st.WireGuardPort = prev.WireGuardPort
		st.PanelPort = prev.PanelPort
	}
	if err := a.commitServicePlan(plan, kinds, mutate, revert); err != nil {
		return false, plan, settingsError(err)
	}
	a.appendEventC("info", "settings", fmt.Sprintf("更新全局设置：公网地址=%s，OpenVPN 端口=%d，L2TP 端口=%d，WireGuard 端口=%d，面板端口=%d，DNS=%s", host, ovpnPort, l2tpPort, wgPort, panelPort, strings.Join(dns, ", ")), fmt.Sprintf("public_host=%s openvpn_port=%d l2tp_port=%d wireguard_port=%d panel_port=%d dns=%s", host, ovpnPort, l2tpPort, wgPort, panelPort, strings.Join(dns, ", ")))
	return panelChanged, plan, nil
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

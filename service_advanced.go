package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"router-vpn/internal/sysops"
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
	// DryRun 只算变更与影响面（计划），不落盘、不写配置、不重启任何服务。
	DryRun bool `json:"dry_run"`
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

// planForServiceChange 算出一次保存会重写哪些文件、要不要重启守护进程。
// 纯函数：单元活跃状态由调用方探测后传入，dry-run 预览与真正执行共用同一份
// 计划，所以「预览说会断线」和「实际会不会断线」不会各说各话。
func planForServiceChange(name string, changed []string, active map[string]bool) sysops.Plan {
	plan := sysops.NewPlan()
	plan.Files = managedFiles(name)
	plan.Steps = append(plan.Steps, sysops.Step{
		Unit:       natUnit,
		Action:     sysops.ActionRestart,
		BestEffort: true,
		Note:       "重载 NAT 与防火墙规则",
	})
	// WireGuard 的地址池只影响以后新建用户的地址分配，wg0.conf 里根本没有池
	// 信息，所以只改池不需要碰运行中的接口；端口与高级参数则必须重启。
	needRestart := len(changed) > 0
	if name == "wireguard" {
		needRestart = containsString(changed, "port") || hasAdvancedChange(changed)
	}
	if needRestart {
		for _, u := range serviceUnits(name) {
			if !active[u] {
				continue
			}
			plan.Steps = append(plan.Steps, sysops.Step{
				Unit:          u,
				Action:        sysops.ActionRestart,
				DropsSessions: true,
				Note:          serviceLabel(name) + " 客户端会断开并自动重连",
			})
		}
	}
	return plan
}

// withAutostartSteps 把开机自启开关补进计划：它只影响开机自启，不影响当前连接。
func withAutostartSteps(plan sysops.Plan, name string, autostart *bool, oldAutostart bool) sysops.Plan {
	if autostart == nil || *autostart == oldAutostart {
		return plan
	}
	action := sysops.ActionDisable
	if *autostart {
		action = sysops.ActionEnable
	}
	for _, u := range serviceUnits(name) {
		plan.Steps = append(plan.Steps, sysops.Step{Unit: u, Action: action, Note: "只影响开机自启"})
	}
	return plan
}

// serviceActionPlan 描述 start / stop / restart 会做什么（只读，用于预览）。
// 真正的执行仍在 setService 里：它还要处理首次启用时的密钥与证书生成。
func serviceActionPlan(name, action string, provisioned bool) sysops.Plan {
	plan := sysops.NewPlan()
	if provisioned {
		plan.Files = managedFiles(name)
	}
	plan.Steps = append(plan.Steps, sysops.Step{
		Unit:       natUnit,
		Action:     sysops.ActionRestart,
		BestEffort: true,
		Note:       "重载 NAT 与防火墙规则",
	})
	for _, u := range serviceUnits(name) {
		switch action {
		case "start":
			plan.Steps = append(plan.Steps, sysops.Step{Unit: u, Action: sysops.ActionStart})
		case "stop":
			plan.Steps = append(plan.Steps, sysops.Step{
				Unit:          u,
				Action:        sysops.ActionStop,
				DropsSessions: true,
				Note:          "在线客户端会被断开，直到重新启动",
			})
		case "restart":
			plan.Steps = append(plan.Steps, sysops.Step{
				Unit:          u,
				Action:        sysops.ActionRestart,
				DropsSessions: true,
				Note:          "在线客户端会断开并自动重连",
			})
		}
	}
	return plan
}

// mutateServiceAdvanced 把请求里的端口/地址池/LZO/高级参数落到 st（只改内存），
// 返回变更标签。任何一步校验失败都会把 st 还原，调用方不会拿到改了一半的状态。
// 纯函数式：既可以先在快照上试算（dry-run），也可以在 a.mu 里改真 state。
func mutateServiceAdvanced(st *State, name string, req serviceAdvancedRequest) ([]string, error) {
	old := *st
	fail := func(err error) ([]string, error) {
		*st = old
		return nil, err
	}
	var changed []string

	if req.Port != 0 {
		cur := map[string]int{"openvpn": openVPNPortOf(*st), "l2tp": l2tpPortOf(*st), "wireguard": wireGuardPortOf(*st)}[name]
		if req.Port != cur {
			if err := validateServicePortFor(*st, name, req.Port); err != nil {
				return fail(asBadRequest("service.port", err))
			}
			switch name {
			case "openvpn":
				st.OpenVPNPort = req.Port
			case "l2tp":
				st.L2TPPort = req.Port
			case "wireguard":
				st.WireGuardPort = req.Port
			}
			changed = append(changed, "port")
		}
	}
	if strings.TrimSpace(req.PoolStart) != "" || strings.TrimSpace(req.PoolEnd) != "" {
		r, err := parsePoolRange(name, strings.TrimSpace(req.PoolStart), strings.TrimSpace(req.PoolEnd))
		if err != nil {
			return fail(asBadRequest("service.pool", err))
		}
		curStart, curEnd := poolForService(*st, name)
		if curStart != r.Start || curEnd != r.End {
			switch name {
			case "openvpn":
				st.OpenVPNPoolStart, st.OpenVPNPoolEnd = r.Start, r.End
			case "l2tp":
				st.L2TPPoolStart, st.L2TPPoolEnd = r.Start, r.End
			case "wireguard":
				st.WGPoolStart, st.WGPoolEnd = r.Start, r.End
			}
			changed = append(changed, "pool")
		}
	}
	if name == "openvpn" && req.LZO != nil {
		if openVPNLZOOf(*st) != *req.LZO {
			v := *req.LZO
			st.OpenVPNLZO = &v
			changed = append(changed, "lzo")
		}
	}
	if len(req.Advanced) > 0 && string(req.Advanced) != "null" {
		switch name {
		case "openvpn":
			var in OpenVPNAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				return fail(errBadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err)))
			}
			norm, err := normalizeOpenVPNAdvanced(in)
			if err != nil {
				return fail(asBadRequest("service.advanced", err))
			}
			before := st.OpenVPNAdvanced.effective()
			if diff := diffLabels(before, norm); len(diff) > 0 {
				st.OpenVPNAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		case "l2tp":
			var in L2TPAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				return fail(errBadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err)))
			}
			norm, err := normalizeL2TPAdvanced(in)
			if err != nil {
				return fail(asBadRequest("service.advanced", err))
			}
			before := st.L2TPAdvanced.effective()
			if diff := diffLabels(before, norm); len(diff) > 0 {
				st.L2TPAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		case "wireguard":
			var in WireGuardAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				return fail(errBadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err)))
			}
			norm, err := normalizeWireGuardAdvanced(in)
			if err != nil {
				return fail(asBadRequest("service.advanced", err))
			}
			before := st.WireGuardAdvanced.effective()
			if diff := diffLabels(before, norm); len(diff) > 0 {
				st.WireGuardAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		}
	}
	return changed, nil
}

// applyServiceAdvanced 保存某个协议的全部配置（端口、地址池、开机自启、LZO、
// 高级参数）：先在快照上试算出变更，再生成计划；dry_run 只返回计划，不落盘、
// 不写配置、不重启任何服务——试算用的是深拷贝快照，真 state 一个字节都没动，
// 所以不会有「预览值被下一次保存落盘」的问题。
//
// 真正执行时任何一步失败（写配置、重启、重启后起不来）都会把这次改过的字段与
// 受管配置一起退回原值，运维不会留下「state 说新端口、配置还是旧端口」或者
// 「配置已改、服务起不来」的现场。
func (a *App) applyServiceAdvanced(name string, req serviceAdvancedRequest) ([]string, sysops.Plan, error) {
	if name != "openvpn" && name != "l2tp" && name != "wireguard" {
		return nil, sysops.Plan{}, errBadRequest("service.invalid", "未知服务")
	}
	trial := a.snapshot()
	changed, err := mutateServiceAdvanced(&trial, name, req)
	if err != nil {
		return nil, sysops.Plan{}, err
	}
	if len(changed) == 0 && req.Autostart == nil {
		return nil, sysops.Plan{}, nil
	}
	oldAutostart := a.probeAutostart(name)
	plan := withAutostartSteps(planForServiceChange(name, changed, a.probeActive(serviceUnits(name))), name, req.Autostart, oldAutostart)
	if req.DryRun {
		return changed, plan, nil
	}
	var before State
	mutate := func(st *State) error {
		before = *st
		if _, err := mutateServiceAdvanced(st, name, req); err != nil {
			*st = before
			return err
		}
		return nil
	}
	revert := func(st *State) { restoreServiceAdvanced(st, name, before) }
	if err := a.commitServicePlan(plan, []string{name, "nat"}, mutate, revert); err != nil {
		return nil, plan, err
	}
	if req.Autostart != nil && *req.Autostart != oldAutostart {
		changed = append(changed, "autostart")
	}
	return changed, plan, nil
}

// restoreServiceAdvanced 只把这次请求可能改过的字段退回 before 的值：回滚不能
// 整份覆盖旧快照（等待期间别的请求可能改了无关字段，比如加了用户）。
func restoreServiceAdvanced(st *State, name string, before State) {
	switch name {
	case "openvpn":
		st.OpenVPNPort = before.OpenVPNPort
		st.OpenVPNPoolStart, st.OpenVPNPoolEnd = before.OpenVPNPoolStart, before.OpenVPNPoolEnd
		st.OpenVPNLZO = before.OpenVPNLZO
		st.OpenVPNAdvanced = before.OpenVPNAdvanced
	case "l2tp":
		st.L2TPPort = before.L2TPPort
		st.L2TPPoolStart, st.L2TPPoolEnd = before.L2TPPoolStart, before.L2TPPoolEnd
		st.L2TPAdvanced = before.L2TPAdvanced
	case "wireguard":
		st.WireGuardPort = before.WireGuardPort
		st.WGPoolStart, st.WGPoolEnd = before.WGPoolStart, before.WGPoolEnd
		st.WireGuardAdvanced = before.WireGuardAdvanced
	}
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
	units := serviceUnits(name)
	for _, u := range units {
		if !sysops.UnitEnabled(u) {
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
		writeData(w, http.StatusOK, resp)
	case http.MethodPut:
		var req serviceAdvancedRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeErr(w, err)
			return
		}
		changed, plan, err := a.applyServiceAdvanced(name, req)
		if err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 高级配置保存失败: %v", serviceLabel(name), err), fmt.Sprintf("service=%s remote=%s", name, clientIP(r)))
			writeErr(w, err)
			return
		}
		if req.DryRun {
			// 预览不落盘、不重启，所以也不写「已保存」事件。
			writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "changed": changed, "plan": plan})
			return
		}
		if len(changed) > 0 {
			a.appendEventC("info", "service", fmt.Sprintf("服务 %s 高级配置已保存（%s）", serviceLabel(name), strings.Join(changed, ", ")), fmt.Sprintf("service=%s changed=%s remote=%s", name, strings.Join(changed, ","), clientIP(r)))
		}
		a.mu.Lock()
		resp := map[string]interface{}{"ok": true, "changed": changed, "plan": plan}
		switch name {
		case "openvpn":
			resp["values"] = a.State.OpenVPNAdvanced.effective()
		case "l2tp":
			resp["values"] = a.State.L2TPAdvanced.effective()
		case "wireguard":
			resp["values"] = a.State.WireGuardAdvanced.effective()
		}
		a.mu.Unlock()
		writeData(w, http.StatusOK, resp)
	default:
		writeMethodNotAllowed(w, http.MethodGet, http.MethodPut)
	}
}

// rotateWireGuardServerKey generates a new server key pair (all WireGuard
// clients must re-download their config afterwards) and restarts wg0. If the
// new key leaves wg0 down, the old key is restored so clients keep working.
// 密钥生成（exec wg）、写配置、重启与等待都在 a.mu 之外，由 applyMu 串行化。
func (a *App) handleWireGuardRotateKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	a.applyMu.Lock()
	priv, err := wgGenKey()
	if err != nil {
		a.applyMu.Unlock()
		writeErr(w, asInternal("service.wg_key", err))
		return
	}
	pub, err := wgPubKey(priv)
	if err != nil {
		a.applyMu.Unlock()
		writeErr(w, asInternal("service.wg_key", err))
		return
	}
	var prevPriv, prevPub string
	mutate := func(st *State) error {
		prevPriv, prevPub = st.WGServerPrivateKey, st.WGServerPublicKey
		st.WGServerPrivateKey = priv
		st.WGServerPublicKey = pub
		return nil
	}
	revert := func(st *State) {
		st.WGServerPrivateKey = prevPriv
		st.WGServerPublicKey = prevPub
	}
	a.mu.Lock()
	mutate(&a.State)
	if err := a.saveLocked(); err != nil {
		revert(&a.State)
		a.mu.Unlock()
		a.applyMu.Unlock()
		writeErr(w, asInternal("service.save", err))
		return
	}
	st := a.State.clone()
	a.mu.Unlock()

	apply := !a.skipApplyFiles && os.Getenv("ROUTER_VPN_PREVIEW") != "1"
	wgUnit := "wg-quick@wg0.service"
	if apply {
		if err := a.writeManagedFile("wireguard", st); err != nil {
			a.rollbackService([]string{"wireguard"}, revert, nil)
			a.applyMu.Unlock()
			writeErr(w, asInternal("service.config", err))
			return
		}
		if isActive(wgUnit) {
			restartErr := restartUnit(wgUnit)
			if restartErr == nil && !sysops.WaitActive([]string{wgUnit}, 10*time.Second) {
				restartErr = fmt.Errorf("重启后 wg0 未能正常启动")
			}
			if restartErr != nil {
				a.rollbackService([]string{"wireguard"}, revert, []string{wgUnit})
				a.applyMu.Unlock()
				a.appendEventC("error", "service", "WireGuard 服务端密钥轮换失败，已回滚到原密钥", fmt.Sprintf("remote=%s", clientIP(r)))
				writeErr(w, errConflict("service.rollback", "新密钥未能让 WireGuard 正常启动，已回滚到原密钥（客户端配置无需更换）"))
				return
			}
		}
	}
	a.applyMu.Unlock()
	a.appendEventC("warn", "service", "WireGuard 服务端密钥已重新生成（所有客户端需重新下载配置）", fmt.Sprintf("remote=%s", clientIP(r)))
	writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "wg_server_public_key": pub})
}

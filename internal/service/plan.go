package service

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"router-vpn/internal/config"
	"router-vpn/internal/domain"
	"router-vpn/internal/sysops"
)

// NatUnit 是面板自己管的 NAT/转发 oneshot 单元：重启它只是重跑 nat.sh（幂等地
// 补 iptables/ufw 规则），不影响任何现有隧道，所以计划里把它标成尽力而为。
const NatUnit = "router-vpn-nat.service"

// AllServiceKeys 是面板管理的三个 VPN 协议键，顺序固定。
var AllServiceKeys = []string{"openvpn", "l2tp", "wireguard"}

// Units 返回某个协议对应的 systemd 单元。
func Units(name string) []string {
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

// ManagedFiles 返回一次保存里某个协议会被重写的受管配置（含 NAT 脚本）。预览
// （dry-run）用它告诉运维「会动哪些文件」。
func ManagedFiles(name string) []string {
	files := []string{filepath.Join(config.BaseDir, "nat.sh")}
	switch name {
	case "openvpn":
		files = append(files, filepath.Join(config.OpenVPNDir, "ca-bundle.crt"), config.OpenVPNServer)
	case "l2tp":
		files = append(files, config.IPSecConf, config.IPSecSecrets, config.L2TPSecrets, config.XL2TPDConf, config.PPPOptions, config.PPPChapSecrets, config.PPPUpHook, config.PPPDownHook)
	case "wireguard":
		files = append(files, config.WireGuardConf)
	}
	return files
}

// AllUnits 返回三个协议的全部 systemd 单元。
func AllUnits() []string {
	out := []string{}
	for _, name := range AllServiceKeys {
		out = append(out, Units(name)...)
	}
	return out
}

// AllManagedFiles 返回全局设置保存会重写的全部受管配置（去重）。
func AllManagedFiles() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, name := range AllServiceKeys {
		for _, f := range ManagedFiles(name) {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	return out
}

// PlanForServiceChange 算出一次保存会重写哪些文件、要不要重启守护进程。
// 纯函数：单元活跃状态由调用方探测后传入，dry-run 预览与真正执行共用同一份
// 计划，所以「预览说会断线」和「实际会不会断线」不会各说各话。
func PlanForServiceChange(name string, changed []string, active map[string]bool) sysops.Plan {
	plan := sysops.NewPlan()
	plan.Files = ManagedFiles(name)
	plan.Steps = append(plan.Steps, sysops.Step{
		Unit:       NatUnit,
		Action:     sysops.ActionRestart,
		BestEffort: true,
		Note:       "重载 NAT 与防火墙规则",
	})
	// WireGuard 的地址池只影响以后新建用户的地址分配，wg0.conf 里根本没有池
	// 信息，所以只改池不需要碰运行中的接口；端口与高级参数则必须重启。
	needRestart := len(changed) > 0
	if name == "wireguard" {
		needRestart = domain.ContainsString(changed, "port") || HasAdvancedChange(changed)
	}
	if needRestart {
		for _, u := range Units(name) {
			if !active[u] {
				continue
			}
			plan.Steps = append(plan.Steps, sysops.Step{
				Unit:          u,
				Action:        sysops.ActionRestart,
				DropsSessions: true,
				Note:          Label(name) + " 客户端会断开并自动重连",
			})
		}
	}
	return plan
}

// WithAutostartSteps 把开机自启开关补进计划：它只影响开机自启，不影响当前连接。
func WithAutostartSteps(plan sysops.Plan, name string, autostart *bool, oldAutostart bool) sysops.Plan {
	if autostart == nil || *autostart == oldAutostart {
		return plan
	}
	action := sysops.ActionDisable
	if *autostart {
		action = sysops.ActionEnable
	}
	for _, u := range Units(name) {
		plan.Steps = append(plan.Steps, sysops.Step{Unit: u, Action: action, Note: "只影响开机自启"})
	}
	return plan
}

// ServiceActionPlan 描述 start / stop / restart 会做什么（只读，用于预览）。
// 真正的执行仍在 setService 里：它还要处理首次启用时的密钥与证书生成。
func ServiceActionPlan(name, action string, provisioned bool) sysops.Plan {
	plan := sysops.NewPlan()
	if provisioned {
		plan.Files = ManagedFiles(name)
	}
	plan.Steps = append(plan.Steps, sysops.Step{
		Unit:       NatUnit,
		Action:     sysops.ActionRestart,
		BestEffort: true,
		Note:       "重载 NAT 与防火墙规则",
	})
	for _, u := range Units(name) {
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

// PlanForSettingsChange 算出全局设置保存会重写哪些文件、重启哪些守护进程。
// 端口变了才需要重载 NAT（nat.sh 里写着端口）；DNS 变化影响 OpenVPN 推送，
// 公网地址变化影响 OpenVPN 服务端证书 SAN 与 L2TP（left=公网地址），两者都
// 需要重启运行中的 OpenVPN；面板端口变化不在计划里执行（由调用方在响应写完后
// 异步重启面板），只作为影响说明。
func PlanForSettingsChange(changed []string, active map[string]bool, panelPort int) sysops.Plan {
	plan := sysops.NewPlan()
	plan.Files = AllManagedFiles()
	has := func(label string) bool { return domain.ContainsString(changed, label) }
	if has("openvpn_port") || has("l2tp_port") || has("wireguard_port") || has("panel_port") {
		plan.Steps = append(plan.Steps, sysops.Step{
			Unit:       NatUnit,
			Action:     sysops.ActionRestart,
			BestEffort: true,
			Note:       "重载 NAT 与防火墙规则",
		})
	}
	if has("openvpn_port") || has("dns") || has("public_host") {
		for _, u := range Units("openvpn") {
			if active[u] {
				plan.Steps = append(plan.Steps, sysops.Step{Unit: u, Action: sysops.ActionRestart, DropsSessions: true, Note: "OpenVPN 客户端会断开并自动重连"})
			}
		}
	}
	if has("l2tp_port") || has("public_host") {
		for _, u := range Units("l2tp") {
			if active[u] {
				plan.Steps = append(plan.Steps, sysops.Step{Unit: u, Action: sysops.ActionRestart, DropsSessions: true, Note: "L2TP 客户端会断开并自动重连"})
			}
		}
	}
	if has("wireguard_port") {
		for _, u := range Units("wireguard") {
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

// DiffLabels 返回两个高级配置结构里值不同的 JSON 键（排序后），用于审计事件，
// 不含秘密值。
func DiffLabels(before, after interface{}) []string {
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

// HasAdvancedChange reports whether any changed label is an advanced-config
// diff. Labels are recorded as "advanced(field,...)", so an exact match on
// "advanced" would never fire and advanced-only saves would skip the restart.
func HasAdvancedChange(list []string) bool {
	for _, v := range list {
		if strings.HasPrefix(v, "advanced") {
			return true
		}
	}
	return false
}

// RestoreServiceAdvanced 只把一次高级配置请求可能改过的字段退回 before 的值：
// 回滚不能整份覆盖旧快照（等待期间别的请求可能改了无关字段，比如加了用户）。
func RestoreServiceAdvanced(st *domain.State, name string, before domain.State) {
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

// IsActiveUnitEnabled reports whether systemd has the service's unit(s) enabled.
func IsActiveUnitEnabled(name string) bool {
	units := Units(name)
	for _, u := range units {
		if !sysops.UnitEnabled(u) {
			return false
		}
	}
	return len(units) > 0
}

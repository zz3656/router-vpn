package service

import (
	"strings"
	"testing"

	"router-vpn/internal/domain"
	"router-vpn/internal/sysops"
)

func planStep(plan sysops.Plan, unit string) (sysops.Step, bool) {
	for _, s := range plan.Steps {
		if s.Unit == unit {
			return s, true
		}
	}
	return sysops.Step{}, false
}

func TestPlanForServiceChangeRestartsOnlyActiveUnits(t *testing.T) {
	active := map[string]bool{
		"router-vpn-openvpn.service": true,
		"strongswan-starter.service": true,
		"xl2tpd.service":             true,
		"wg-quick@wg0.service":       true,
	}
	plan := PlanForServiceChange("openvpn", []string{"port"}, active)
	if len(plan.Files) != len(ManagedFiles("openvpn")) {
		t.Fatalf("files = %v, want %v", plan.Files, ManagedFiles("openvpn"))
	}
	nat, ok := planStep(plan, NatUnit)
	if !ok || !nat.BestEffort || nat.DropsSessions {
		t.Fatalf("NAT 步骤应为尽力而为且不断线：%+v", nat)
	}
	ovpn, ok := planStep(plan, "router-vpn-openvpn.service")
	if !ok || ovpn.Action != sysops.ActionRestart || !ovpn.DropsSessions {
		t.Fatalf("OpenVPN 步骤应重启并断线：%+v", ovpn)
	}
	if !plan.DropsSessions() {
		t.Error("计划应标记会断开现有会话")
	}
	if got := plan.RestartedUnits(); len(got) != 1 || got[0] != "router-vpn-openvpn.service" {
		t.Fatalf("RestartedUnits = %v（尽力而为的 NAT 不应计入）", got)
	}

	// L2TP 两个单元都在跑：改池要同时重启 strongswan 与 xl2tpd。
	if got := PlanForServiceChange("l2tp", []string{"pool"}, active).RestartedUnits(); len(got) != 2 {
		t.Fatalf("L2TP 池变更应重启两个单元，got %v", got)
	}

	// WireGuard 只改地址池：wg0.conf 里没有池信息，不该碰运行中的接口。
	wgPool := PlanForServiceChange("wireguard", []string{"pool"}, active)
	if got := wgPool.RestartedUnits(); len(got) != 0 {
		t.Fatalf("WireGuard 只改池不应重启守护进程，got %v", got)
	}
	if wgPool.DropsSessions() {
		t.Error("WireGuard 只改池不应报断线")
	}
	for _, changed := range [][]string{{"port"}, {"advanced(mtu)"}} {
		if got := PlanForServiceChange("wireguard", changed, active).RestartedUnits(); len(got) != 1 {
			t.Fatalf("WireGuard %v 应重启 wg0，got %v", changed, got)
		}
	}

	// 停着的单元不进计划：保存不该顺手把服务拉起来。
	idle := PlanForServiceChange("l2tp", []string{"port"}, map[string]bool{})
	if got := idle.RestartedUnits(); len(got) != 0 {
		t.Fatalf("未运行的单元不应进计划，got %v", got)
	}
	if idle.DropsSessions() {
		t.Error("没有重启步骤时不应报断线")
	}
}

func TestWithAutostartSteps(t *testing.T) {
	on, off := true, false
	enable := WithAutostartSteps(sysops.NewPlan(), "l2tp", &on, false)
	if len(enable.Steps) != 2 {
		t.Fatalf("L2TP 开机自启应产生两个 enable 步骤，got %+v", enable.Steps)
	}
	for _, s := range enable.Steps {
		if s.Action != sysops.ActionEnable || s.DropsSessions {
			t.Fatalf("开机自启步骤不应断线：%+v", s)
		}
	}
	if len(WithAutostartSteps(sysops.NewPlan(), "openvpn", &off, true).Steps) != 1 {
		t.Error("取消开机自启应产生一个 disable 步骤")
	}
	if len(WithAutostartSteps(sysops.NewPlan(), "l2tp", &on, true).Steps) != 0 {
		t.Error("自启状态没变时不应产生步骤")
	}
	if len(WithAutostartSteps(sysops.NewPlan(), "l2tp", nil, false).Steps) != 0 {
		t.Error("未指定自启时不应产生步骤")
	}
}

func TestServiceActionPlan(t *testing.T) {
	start := ServiceActionPlan("openvpn", "start", true)
	if len(start.Files) != len(ManagedFiles("openvpn")) {
		t.Errorf("已初始化的服务启动前要重写配置，files = %v", start.Files)
	}
	if s, ok := planStep(start, "router-vpn-openvpn.service"); !ok || s.Action != sysops.ActionStart || s.DropsSessions {
		t.Errorf("start 步骤不对：%+v", s)
	}

	stop := ServiceActionPlan("openvpn", "stop", false)
	if len(stop.Files) != 0 {
		t.Errorf("未初始化的服务不该写配置，files = %v", stop.Files)
	}
	if s, ok := planStep(stop, "router-vpn-openvpn.service"); !ok || s.Action != sysops.ActionStop || !s.DropsSessions {
		t.Errorf("stop 步骤应断线：%+v", s)
	}

	restart := ServiceActionPlan("wireguard", "restart", true)
	if s, ok := planStep(restart, "wg-quick@wg0.service"); !ok || s.Action != sysops.ActionRestart || !s.DropsSessions {
		t.Errorf("restart 步骤应断线：%+v", s)
	}
	if _, ok := planStep(restart, NatUnit); !ok {
		t.Error("每个动作计划都应包含 NAT 重载步骤")
	}
}

func TestPlanForSettingsChange(t *testing.T) {
	active := map[string]bool{"router-vpn-openvpn.service": true, "xl2tpd.service": true}

	plan := PlanForSettingsChange([]string{"openvpn_port", "panel_port"}, active, 28472)
	if _, ok := planStep(plan, NatUnit); !ok {
		t.Error("端口变更应重载 NAT")
	}
	if got := plan.RestartedUnits(); len(got) != 1 || got[0] != "router-vpn-openvpn.service" {
		t.Fatalf("OpenVPN 端口变更应只重启 openvpn，got %v", got)
	}
	if joined := strings.Join(plan.Notes, "；"); !strings.Contains(joined, "28472") {
		t.Errorf("面板端口变更应写进影响说明，notes = %v", plan.Notes)
	}

	// 只有 DNS 变化：不重载 NAT（nat.sh 里没有 DNS），但 OpenVPN 要重启（推送 DNS）。
	dns := PlanForSettingsChange([]string{"dns"}, active, 8080)
	if _, ok := planStep(dns, NatUnit); ok {
		t.Error("DNS 变更不应重载 NAT")
	}
	if got := dns.RestartedUnits(); len(got) != 1 || got[0] != "router-vpn-openvpn.service" {
		t.Fatalf("DNS 变更应重启 openvpn，got %v", got)
	}

	// 公网地址既写进 ipsec.conf（left=）也决定 OpenVPN 服务端证书 SAN：要重启
	// 运行中的 OpenVPN 与 L2TP 单元，不碰没跑的 strongswan。
	host := PlanForSettingsChange([]string{"public_host"}, active, 8080)
	gotHost := host.RestartedUnits()
	if len(gotHost) != 2 || gotHost[0] != "router-vpn-openvpn.service" || gotHost[1] != "xl2tpd.service" {
		t.Fatalf("公网地址变更应重启运行中的 OpenVPN 与 L2TP 单元，got %v", gotHost)
	}

	none := PlanForSettingsChange(nil, active, 8080)
	if len(none.Steps) != 0 || len(none.Notes) != 0 {
		t.Errorf("无变更时不应重启任何服务：steps=%v notes=%v", none.Steps, none.Notes)
	}
	if len(none.Files) == 0 {
		t.Error("即使无变更也会幂等重写受管配置")
	}
}

func TestHasAdvancedChange(t *testing.T) {
	cases := []struct {
		list []string
		want bool
	}{
		{nil, false},
		{[]string{"port"}, false},
		{[]string{"port", "pool"}, false},
		{[]string{"advanced(mtu)"}, true},
		{[]string{"port", "advanced(mtu,keepalive)"}, true},
	}
	for _, c := range cases {
		if got := HasAdvancedChange(c.list); got != c.want {
			t.Fatalf("HasAdvancedChange(%v) = %v, want %v", c.list, got, c.want)
		}
	}
}

func TestDiffLabels(t *testing.T) {
	a := domain.OpenVPNAdvanced{Proto: "udp", TLSMode: "tls-auth"}
	b := domain.OpenVPNAdvanced{Proto: "tcp", TLSMode: "tls-auth"}
	diff := DiffLabels(a, b)
	if len(diff) != 1 || diff[0] != "proto" {
		t.Fatalf("DiffLabels = %v, want [proto]", diff)
	}
	if d := DiffLabels(a, a); len(d) != 0 {
		t.Fatalf("identical structs should have no diff: %v", d)
	}
}

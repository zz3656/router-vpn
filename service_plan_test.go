package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/sysops"
)

// 变更计划（Phase 3a）单测：预览（dry-run）必须和真正执行共用同一份计划，
// 写配置失败必须把 state 与配置一起退回原值。

func planStep(plan sysops.Plan, unit string) (sysops.Step, bool) {
	for _, s := range plan.Steps {
		if s.Unit == unit {
			return s, true
		}
	}
	return sysops.Step{}, false
}

func newPlanTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath, eventsPath = dir+"/state.json", dir+"/events.json"
	t.Cleanup(func() { statePath, eventsPath = oldState, oldEvents })
	return &App{
		State: domain.State{
			Schema: 11, PublicHost: "vpn.example.com", DNS: []string{"1.1.1.1"},
			OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820, PanelPort: 8080,
		},
		skipApplyFiles: true,
	}
}

func TestPlanForServiceChangeRestartsOnlyActiveUnits(t *testing.T) {
	active := map[string]bool{
		"router-vpn-openvpn.service": true,
		"strongswan-starter.service": true,
		"xl2tpd.service":             true,
		"wg-quick@wg0.service":       true,
	}
	plan := planForServiceChange("openvpn", []string{"port"}, active)
	if len(plan.Files) != len(managedFiles("openvpn")) {
		t.Fatalf("files = %v, want %v", plan.Files, managedFiles("openvpn"))
	}
	nat, ok := planStep(plan, natUnit)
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
	if got := planForServiceChange("l2tp", []string{"pool"}, active).RestartedUnits(); len(got) != 2 {
		t.Fatalf("L2TP 池变更应重启两个单元，got %v", got)
	}

	// WireGuard 只改地址池：wg0.conf 里没有池信息，不该碰运行中的接口。
	wgPool := planForServiceChange("wireguard", []string{"pool"}, active)
	if got := wgPool.RestartedUnits(); len(got) != 0 {
		t.Fatalf("WireGuard 只改池不应重启守护进程，got %v", got)
	}
	if wgPool.DropsSessions() {
		t.Error("WireGuard 只改池不应报断线")
	}
	for _, changed := range [][]string{{"port"}, {"advanced(mtu)"}} {
		if got := planForServiceChange("wireguard", changed, active).RestartedUnits(); len(got) != 1 {
			t.Fatalf("WireGuard %v 应重启 wg0，got %v", changed, got)
		}
	}

	// 停着的单元不进计划：保存不该顺手把服务拉起来。
	idle := planForServiceChange("l2tp", []string{"port"}, map[string]bool{})
	if got := idle.RestartedUnits(); len(got) != 0 {
		t.Fatalf("未运行的单元不应进计划，got %v", got)
	}
	if idle.DropsSessions() {
		t.Error("没有重启步骤时不应报断线")
	}
}

func TestWithAutostartSteps(t *testing.T) {
	on, off := true, false
	enable := withAutostartSteps(sysops.NewPlan(), "l2tp", &on, false)
	if len(enable.Steps) != 2 {
		t.Fatalf("L2TP 开机自启应产生两个 enable 步骤，got %+v", enable.Steps)
	}
	for _, s := range enable.Steps {
		if s.Action != sysops.ActionEnable || s.DropsSessions {
			t.Fatalf("开机自启步骤不应断线：%+v", s)
		}
	}
	if len(withAutostartSteps(sysops.NewPlan(), "openvpn", &off, true).Steps) != 1 {
		t.Error("取消开机自启应产生一个 disable 步骤")
	}
	if len(withAutostartSteps(sysops.NewPlan(), "l2tp", &on, true).Steps) != 0 {
		t.Error("自启状态没变时不应产生步骤")
	}
	if len(withAutostartSteps(sysops.NewPlan(), "l2tp", nil, false).Steps) != 0 {
		t.Error("未指定自启时不应产生步骤")
	}
}

func TestServiceActionPlan(t *testing.T) {
	start := serviceActionPlan("openvpn", "start", true)
	if len(start.Files) != len(managedFiles("openvpn")) {
		t.Errorf("已初始化的服务启动前要重写配置，files = %v", start.Files)
	}
	if s, ok := planStep(start, "router-vpn-openvpn.service"); !ok || s.Action != sysops.ActionStart || s.DropsSessions {
		t.Errorf("start 步骤不对：%+v", s)
	}

	stop := serviceActionPlan("openvpn", "stop", false)
	if len(stop.Files) != 0 {
		t.Errorf("未初始化的服务不该写配置，files = %v", stop.Files)
	}
	if s, ok := planStep(stop, "router-vpn-openvpn.service"); !ok || s.Action != sysops.ActionStop || !s.DropsSessions {
		t.Errorf("stop 步骤应断线：%+v", s)
	}

	restart := serviceActionPlan("wireguard", "restart", true)
	if s, ok := planStep(restart, "wg-quick@wg0.service"); !ok || s.Action != sysops.ActionRestart || !s.DropsSessions {
		t.Errorf("restart 步骤应断线：%+v", s)
	}
	if _, ok := planStep(restart, natUnit); !ok {
		t.Error("每个动作计划都应包含 NAT 重载步骤")
	}
}

func TestPlanForSettingsChange(t *testing.T) {
	active := map[string]bool{"router-vpn-openvpn.service": true, "xl2tpd.service": true}

	plan := planForSettingsChange([]string{"openvpn_port", "panel_port"}, active, 28472)
	if _, ok := planStep(plan, natUnit); !ok {
		t.Error("端口变更应重载 NAT")
	}
	if got := plan.RestartedUnits(); len(got) != 1 || got[0] != "router-vpn-openvpn.service" {
		t.Fatalf("OpenVPN 端口变更应只重启 openvpn，got %v", got)
	}
	if joined := strings.Join(plan.Notes, "；"); !strings.Contains(joined, "28472") {
		t.Errorf("面板端口变更应写进影响说明，notes = %v", plan.Notes)
	}

	// 只有 DNS 变化：不重载 NAT（nat.sh 里没有 DNS），但 OpenVPN 要重启（推送 DNS）。
	dns := planForSettingsChange([]string{"dns"}, active, 8080)
	if _, ok := planStep(dns, natUnit); ok {
		t.Error("DNS 变更不应重载 NAT")
	}
	if got := dns.RestartedUnits(); len(got) != 1 || got[0] != "router-vpn-openvpn.service" {
		t.Fatalf("DNS 变更应重启 openvpn，got %v", got)
	}

	// 公网地址只写进 ipsec.conf（left=）：只重启在跑的 xl2tpd，不碰没跑的 strongswan。
	host := planForSettingsChange([]string{"public_host"}, active, 8080)
	if got := host.RestartedUnits(); len(got) != 1 || got[0] != "xl2tpd.service" {
		t.Fatalf("公网地址变更应只重启在跑的 L2TP 单元，got %v", got)
	}

	none := planForSettingsChange(nil, active, 8080)
	if len(none.Steps) != 0 || len(none.Notes) != 0 {
		t.Errorf("无变更时不应重启任何服务：steps=%v notes=%v", none.Steps, none.Notes)
	}
	if len(none.Files) == 0 {
		t.Error("即使无变更也会幂等重写受管配置")
	}
}

func TestAdvancedDryRunPreviewsWithoutTouchingState(t *testing.T) {
	a := newPlanTestApp(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/services/openvpn/advanced", strings.NewReader(`{"port":8443,"dry_run":true}`))
	a.handleServiceAdvanced(rec, req, "openvpn")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		OK      bool        `json:"ok"`
		DryRun  bool        `json:"dry_run"`
		Changed []string    `json:"changed"`
		Plan    sysops.Plan `json:"plan"`
	}
	decodeData(t, rec, &payload)
	if !payload.OK || !payload.DryRun {
		t.Fatalf("预览响应应标记 dry_run：%s", rec.Body.String())
	}
	if len(payload.Changed) != 1 || payload.Changed[0] != "port" {
		t.Fatalf("changed = %v, want [port]", payload.Changed)
	}
	if len(payload.Plan.Files) == 0 || len(payload.Plan.Steps) == 0 {
		t.Fatalf("预览应返回计划：%+v", payload.Plan)
	}
	if a.State.OpenVPNPort != 1194 {
		t.Fatalf("预览改掉了内存里的 state：%d", a.State.OpenVPNPort)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("预览不应落盘 state.json（err=%v）", err)
	}
	if len(a.events) != 0 {
		t.Fatalf("预览不应写事件：%+v", a.events)
	}

	// 对照：真正保存才会改 state 并落盘。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/services/openvpn/advanced", strings.NewReader(`{"port":8443}`))
	a.handleServiceAdvanced(rec, req, "openvpn")
	if rec.Code != http.StatusOK {
		t.Fatalf("保存 status = %d body=%s", rec.Code, rec.Body.String())
	}
	if a.State.OpenVPNPort != 8443 {
		t.Fatalf("真保存应改端口，got %d", a.State.OpenVPNPort)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("真保存应落盘 state.json：%v", err)
	}
}

func TestSettingsDryRunPreviewsWithoutTouchingState(t *testing.T) {
	a := newPlanTestApp(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"public_host":"vpn.example.com","openvpn_port":8443,"dns":["1.1.1.1"],"dry_run":true}`))
	a.handleSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		OK     bool        `json:"ok"`
		DryRun bool        `json:"dry_run"`
		Plan   sysops.Plan `json:"plan"`
	}
	decodeData(t, rec, &payload)
	if !payload.OK || !payload.DryRun || len(payload.Plan.Files) == 0 {
		t.Fatalf("设置预览响应不对：%s", rec.Body.String())
	}
	if a.State.OpenVPNPort != 1194 {
		t.Fatalf("预览改掉了 state：%d", a.State.OpenVPNPort)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("预览不应落盘 state.json（err=%v）", err)
	}
	if len(a.events) != 0 {
		t.Fatalf("预览不应写事件：%+v", a.events)
	}
}

func TestServiceActionDryRunNeverTouchesState(t *testing.T) {
	a := newPlanTestApp(t)
	call := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/services/openvpn", strings.NewReader(body))
		a.handleServices(rec, req)
		return rec
	}
	for _, body := range []string{
		`{"action":"port","port":8443,"dry_run":true}`,
		`{"action":"pool","pool_start":"10.8.0.10","pool_end":"10.8.0.20","dry_run":true}`,
		`{"action":"lzo","enabled":false,"dry_run":true}`,
		`{"action":"autostart","enabled":true,"dry_run":true}`,
		`{"action":"restart","dry_run":true}`,
	} {
		rec := call(body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", body, rec.Code, rec.Body.String())
		}
		var payload struct {
			DryRun bool        `json:"dry_run"`
			Plan   sysops.Plan `json:"plan"`
		}
		decodeData(t, rec, &payload)
		if !payload.DryRun {
			t.Fatalf("%s 应返回 dry_run：%s", body, rec.Body.String())
		}
	}
	if a.State.OpenVPNPort != 1194 || a.State.OpenVPNPoolStart != "" || a.State.OpenVPNLZO != nil {
		t.Fatalf("预览改掉了 state：port=%d pool=%s lzo=%v", a.State.OpenVPNPort, a.State.OpenVPNPoolStart, a.State.OpenVPNLZO)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("预览不应落盘 state.json（err=%v）", err)
	}
	if len(a.events) != 0 {
		t.Fatalf("预览不应写事件：%+v", a.events)
	}

	// 预览也要先校验：非法端口/地址池仍然 400，且不改 state。
	for _, body := range []string{
		`{"action":"port","port":500,"dry_run":true}`,
		`{"action":"pool","pool_start":"10.8.0.20","pool_end":"10.8.0.10","dry_run":true}`,
	} {
		if rec := call(body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d，want 400（body=%s）", body, rec.Code, rec.Body.String())
		}
	}
	if a.State.OpenVPNPort != 1194 {
		t.Fatalf("校验失败不应改 state：%d", a.State.OpenVPNPort)
	}
}

func TestCommitServicePlanRollsBackWhenConfigWriteFails(t *testing.T) {
	dir := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath, eventsPath = dir+"/state.json", dir+"/events.json"
	defer func() { statePath, eventsPath = oldState, oldEvents }()

	a := &App{State: domain.State{
		Schema: 11, PublicHost: "vpn.example.com", DNS: []string{"1.1.1.1"},
		OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820, PanelPort: 8080,
	}}
	type write struct {
		kind string
		port int
	}
	var writes []write
	a.applyFilesHook = func(kind string, st domain.State) error {
		writes = append(writes, write{kind, domain.L2TPPortOf(st)})
		if kind == "l2tp" {
			return errors.New("模拟写配置失败")
		}
		return nil
	}

	err := a.setServicePort("l2tp", 1702)
	if err == nil {
		t.Fatal("写配置失败应返回错误")
	}
	var ae *api.Error
	if !errors.As(err, &ae) || ae.Code != "service.config" {
		t.Fatalf("错误应为 service.config，got %v", err)
	}
	if a.State.L2TPPort != 1701 {
		t.Fatalf("内存 state 未回滚：%d", a.State.L2TPPort)
	}
	raw, rerr := decodeStateFile()
	if rerr != nil {
		t.Fatalf("读取 state.json：%v", rerr)
	}
	var onDisk domain.State
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("state.json 不是合法 JSON：%v", err)
	}
	if domain.L2TPPortOf(onDisk) != 1701 {
		t.Fatalf("落盘 state 未回滚：%d", domain.L2TPPortOf(onDisk))
	}
	if len(writes) < 2 || writes[0].kind != "l2tp" || writes[0].port != 1702 {
		t.Fatalf("应先按新值写一次 l2tp 配置：%+v", writes)
	}
	rolledBack := false
	for _, w := range writes[1:] {
		if w.kind == "l2tp" && w.port == 1701 {
			rolledBack = true
		}
	}
	if !rolledBack {
		t.Fatalf("回滚未按旧端口重写 l2tp 配置：%+v", writes)
	}
}

func TestSettingsErrorMapsServiceCodes(t *testing.T) {
	for in, want := range map[string]string{
		"service.save":     "settings.save",
		"service.config":   "settings.config",
		"service.restart":  "settings.restart",
		"service.rollback": "settings.rollback",
	} {
		err := settingsError(&api.Error{Status: http.StatusInternalServerError, Code: in, Message: "x"})
		var ae *api.Error
		if !errors.As(err, &ae) || ae.Code != want {
			t.Errorf("settingsError(%s) = %v, want %s", in, err, want)
		}
	}
	var ae *api.Error
	if err := settingsError(&api.Error{Status: http.StatusBadRequest, Code: "service.port", Message: "x"}); !errors.As(err, &ae) || ae.Code != "service.port" {
		t.Errorf("未映射的机器码应原样返回，got %v", err)
	}
	plain := errors.New("boom")
	if got := settingsError(plain); got != plain {
		t.Errorf("非 api.Error 应原样返回，got %v", got)
	}
}

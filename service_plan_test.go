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

func TestOpenVPNFixCertOnlyEndpoint(t *testing.T) {
	a := newPlanTestApp(t)
	a.State.OpenVPNAdvanced = domain.OpenVPNAdvanced{
		TLSMode: "tls-crypt", AuthMode: "user-pass",
		DataCiphers: []string{"AES-128-GCM"}, PushRoutes: []string{"192.168.10.0/24"}, TUNMTU: 1400,
	}
	// 只允许 POST；错误方法不改 state。
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/services/openvpn/fix-cert-only", nil)
	a.handleServices(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d body=%s", rec.Code, rec.Body.String())
	}
	if a.State.OpenVPNAdvanced.AuthMode == "cert-only" {
		t.Fatal("GET must not change state")
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/services/openvpn/fix-cert-only", nil)
	a.handleServices(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST status = %d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		OK      bool                   `json:"ok"`
		Changed []string               `json:"changed"`
		Values  domain.OpenVPNAdvanced `json:"values"`
	}
	decodeData(t, rec, &payload)
	if !payload.OK || len(payload.Changed) == 0 {
		t.Fatalf("fix response = %s", rec.Body.String())
	}
	if payload.Values.AuthMode != "cert-only" || payload.Values.VerifyClientCert != "require" {
		t.Fatalf("values = %+v", payload.Values)
	}
	if payload.Values.TLSMode != "tls-crypt" || payload.Values.TUNMTU != 1400 ||
		len(payload.Values.DataCiphers) != 1 || payload.Values.DataCiphers[0] != "AES-128-GCM" ||
		len(payload.Values.PushRoutes) != 1 || payload.Values.PushRoutes[0] != "192.168.10.0/24" {
		t.Fatalf("fix 改掉了无关高级参数：%+v", payload.Values)
	}
	if a.State.OpenVPNAdvanced.AuthMode != "cert-only" || a.State.OpenVPNAdvanced.VerifyClientCert != "require" {
		t.Fatalf("state = %+v", a.State.OpenVPNAdvanced)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("fix 应落盘 state.json：%v", err)
	}

	// 已是目标配置时再次调用应为幂等成功（无变更）。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/services/openvpn/fix-cert-only", nil)
	a.handleServices(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("second POST status = %d body=%s", rec.Code, rec.Body.String())
	}
	var second struct {
		OK      bool     `json:"ok"`
		Changed []string `json:"changed"`
	}
	decodeData(t, rec, &second)
	if !second.OK || len(second.Changed) != 0 {
		t.Fatalf("second response = %s", rec.Body.String())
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

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/service"
)

// enabledServicesSnapshot returns the effective user-enabled map: legacy
// states without the map treat every protocol as enabled.
func (a *App) enabledServicesSnapshot() map[string]bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return effectiveEnabledServices(a.State.EnabledServices)
}

func effectiveEnabledServices(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(service.AllServiceKeys))
	for _, k := range service.AllServiceKeys {
		if len(m) == 0 {
			out[k] = true
			continue
		}
		v, ok := m[k]
		out[k] = !ok || v
	}
	return out
}

// serviceEnabledIn mirrors effectiveEnabledServices for a single protocol; it
// is used by buildProblems (pure function) and the status view.
func serviceEnabledIn(m map[string]bool, name string) bool {
	if len(m) == 0 {
		return true
	}
	v, ok := m[name]
	return !ok || v
}

func (a *App) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	a.mu.Lock()
	host, port := a.State.PublicHost, domain.PanelPortOf(a.State)
	resp := map[string]interface{}{
		"setup_completed":  a.State.SetupDone || a.State.Schema < 10,
		"initial_password": a.State.InitialPassword,
		"entry_enabled":    a.State.EntryEnabled,
		"entry_path":       a.State.EntryPath,
		"enabled_services": effectiveEnabledServices(a.State.EnabledServices),
		"rules_count":      len(a.State.BillingRules),
		"users_count":      len(a.State.Users),
		// 端口也必须在锁内读：后台采样与其它请求随时会改 state。
		"openvpn_port":   domain.OpenVPNPortOf(a.State),
		"l2tp_port":      domain.L2TPPortOf(a.State),
		"wireguard_port": domain.WireGuardPortOf(a.State),
	}
	a.mu.Unlock()
	resp["host"] = host
	resp["panel_port"] = port
	if entry, _ := resp["entry_path"].(string); entry != "" {
		resp["entry_url"] = fmt.Sprintf("http://%s:%d/%s", host, port, entry)
	}
	api.WriteData(w, http.StatusOK, resp)
}

// handleSetupPassword sets the admin password from the wizard. The new
// password must differ from the generated initial password.
func (a *App) handleSetupPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	if !a.setupPending() {
		api.WriteAPIError(w, http.StatusConflict, "setup.done", "初始设置已完成，请使用「修改密码」功能")
		return
	}
	var req struct {
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		api.WriteAPIError(w, http.StatusBadRequest, "setup.bad_json", "请求格式错误")
		return
	}
	if !domain.ValidPassword(req.NewPassword) {
		api.WriteAPIError(w, http.StatusBadRequest, "setup.password", "新密码长度 4-64，且不能含空白、引号或反斜杠")
		return
	}
	a.mu.Lock()
	if adminPasswordMatches(a.State, req.NewPassword) {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "setup.password", "新密码不能与初始随机密码相同")
		return
	}
	prevHash, prevPlain, prevInitial := a.State.AdminPasswordHash, a.State.AdminPassword, a.State.InitialPassword
	setAdminPassword(&a.State, req.NewPassword)
	a.State.InitialPassword = false
	if err := a.saveLocked(); err != nil {
		a.State.AdminPasswordHash, a.State.AdminPassword, a.State.InitialPassword = prevHash, prevPlain, prevInitial
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusInternalServerError, "setup.save", "保存失败")
		return
	}
	a.appendEventLockedC("info", "auth", "管理员修改密码（初始设置）", "user="+a.State.AdminUser+" remote="+api.ClientIP(r))
	a.mu.Unlock()
	api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true})
}

// handleSetupServices applies the chosen protocols: selected ones are started
// and enabled at boot, unselected ones are stopped and disabled.
func (a *App) handleSetupServices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	if !a.setupPending() {
		api.WriteAPIError(w, http.StatusConflict, "setup.done", "初始设置已完成，请在「服务」页管理服务")
		return
	}
	var req struct {
		Services map[string]bool `json:"services"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		api.WriteAPIError(w, http.StatusBadRequest, "setup.bad_json", "请求格式错误")
		return
	}
	want := map[string]bool{}
	selected := 0
	for _, k := range service.AllServiceKeys {
		v := req.Services[k]
		want[k] = v
		if v {
			selected++
		}
	}
	if selected == 0 {
		api.WriteAPIError(w, http.StatusBadRequest, "setup.services", "至少启用一个服务")
		return
	}
	var firstErr error
	for _, k := range service.AllServiceKeys {
		v := want[k]
		if err := a.setServiceAutostart(k, v); err != nil && firstErr == nil {
			firstErr = err
		}
		if err := a.setService(k, v); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	a.mu.Lock()
	if a.State.EnabledServices == nil {
		a.State.EnabledServices = map[string]bool{}
	}
	for _, k := range service.AllServiceKeys {
		a.State.EnabledServices[k] = want[k]
	}
	if err := a.saveLocked(); err != nil && firstErr == nil {
		firstErr = err
	}
	a.mu.Unlock()
	if firstErr != nil {
		a.appendEventC("error", "service", fmt.Sprintf("初始设置启用服务失败: %v", firstErr), "remote="+api.ClientIP(r))
		api.WriteAPIError(w, http.StatusInternalServerError, "setup.apply", firstErr.Error())
		return
	}
	on := make([]string, 0, 3)
	off := make([]string, 0, 3)
	for _, k := range service.AllServiceKeys {
		if want[k] {
			on = append(on, k)
		} else {
			off = append(off, k)
		}
	}
	a.appendEventC("info", "service", fmt.Sprintf("初始设置：启用服务 %s", strings.Join(on, ",")), fmt.Sprintf("enabled=%s disabled=%s remote=%s", strings.Join(on, ","), strings.Join(off, ","), api.ClientIP(r)))
	api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "enabled_services": want})
}

func (a *App) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	if !a.setupPending() {
		api.WriteAPIError(w, http.StatusConflict, "setup.done", "初始设置已完成")
		return
	}
	a.mu.Lock()
	if a.State.InitialPassword {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "setup.step_password", "请先完成第 1 步：修改管理员密码")
		return
	}
	enabled := effectiveEnabledServices(a.State.EnabledServices)
	count := 0
	for _, v := range enabled {
		if v {
			count++
		}
	}
	if count == 0 {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusBadRequest, "setup.step_services", "请先完成第 2 步：至少启用一个服务")
		return
	}
	a.State.SetupDone = true
	if err := a.saveLocked(); err != nil {
		a.mu.Unlock()
		api.WriteAPIError(w, http.StatusInternalServerError, "setup.save", "保存失败")
		return
	}
	a.appendEventLockedC("info", "auth", "首次设置向导已完成", fmt.Sprintf("user=%s enabled=%v rules=%d users=%d remote=%s", a.State.AdminUser, enabled, len(a.State.BillingRules), len(a.State.Users), api.ClientIP(r)))
	a.mu.Unlock()
	api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true})
}

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

var allServiceKeys = []string{"openvpn", "l2tp", "wireguard"}

// enabledServicesSnapshot returns the effective user-enabled map: legacy
// states without the map treat every protocol as enabled.
func (a *App) enabledServicesSnapshot() map[string]bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return effectiveEnabledServices(a.State.EnabledServices)
}

func effectiveEnabledServices(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(allServiceKeys))
	for _, k := range allServiceKeys {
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
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	a.mu.Lock()
	host, port := a.State.PublicHost, panelPortOf(a.State)
	resp := map[string]interface{}{
		"setup_completed":  a.State.SetupDone || a.State.Schema < 10,
		"initial_password": a.State.InitialPassword,
		"entry_enabled":    a.State.EntryEnabled,
		"entry_path":       a.State.EntryPath,
		"enabled_services": effectiveEnabledServices(a.State.EnabledServices),
		"rules_count":      len(a.State.BillingRules),
		"users_count":      len(a.State.Users),
	}
	a.mu.Unlock()
	resp["host"] = host
	resp["panel_port"] = port
	resp["openvpn_port"] = openVPNPortOf(a.State)
	resp["l2tp_port"] = l2tpPortOf(a.State)
	resp["wireguard_port"] = wireGuardPortOf(a.State)
	if entry, _ := resp["entry_path"].(string); entry != "" {
		resp["entry_url"] = fmt.Sprintf("http://%s:%d/%s", host, port, entry)
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleSetupPassword sets the admin password from the wizard. The new
// password must differ from the generated initial password.
func (a *App) handleSetupPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if !a.setupPending() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "初始设置已完成，请使用「修改密码」功能"})
		return
	}
	var req struct {
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	if !validPassword(req.NewPassword) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "新密码长度 4-64，且不能含空白、引号或反斜杠"})
		return
	}
	a.mu.Lock()
	if adminPasswordMatches(a.State, req.NewPassword) {
		a.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "新密码不能与初始随机密码相同"})
		return
	}
	prevHash, prevPlain, prevInitial := a.State.AdminPasswordHash, a.State.AdminPassword, a.State.InitialPassword
	setAdminPassword(&a.State, req.NewPassword)
	a.State.InitialPassword = false
	if err := a.saveLocked(); err != nil {
		a.State.AdminPasswordHash, a.State.AdminPassword, a.State.InitialPassword = prevHash, prevPlain, prevInitial
		a.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存失败"})
		return
	}
	a.appendEventLockedC("info", "auth", "管理员修改密码（初始设置）", "user="+a.State.AdminUser+" remote="+clientIP(r))
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

// handleSetupServices applies the chosen protocols: selected ones are started
// and enabled at boot, unselected ones are stopped and disabled.
func (a *App) handleSetupServices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if !a.setupPending() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "初始设置已完成，请在「服务」页管理服务"})
		return
	}
	var req struct {
		Services map[string]bool `json:"services"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	want := map[string]bool{}
	selected := 0
	for _, k := range allServiceKeys {
		v := req.Services[k]
		want[k] = v
		if v {
			selected++
		}
	}
	if selected == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "至少启用一个服务"})
		return
	}
	var firstErr error
	for _, k := range allServiceKeys {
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
	for _, k := range allServiceKeys {
		a.State.EnabledServices[k] = want[k]
	}
	if err := a.saveLocked(); err != nil && firstErr == nil {
		firstErr = err
	}
	a.mu.Unlock()
	if firstErr != nil {
		a.appendEventC("error", "service", fmt.Sprintf("初始设置启用服务失败: %v", firstErr), "remote="+clientIP(r))
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": firstErr.Error()})
		return
	}
	on := make([]string, 0, 3)
	off := make([]string, 0, 3)
	for _, k := range allServiceKeys {
		if want[k] {
			on = append(on, k)
		} else {
			off = append(off, k)
		}
	}
	a.appendEventC("info", "service", fmt.Sprintf("初始设置：启用服务 %s", strings.Join(on, ",")), fmt.Sprintf("enabled=%s disabled=%s remote=%s", strings.Join(on, ","), strings.Join(off, ","), clientIP(r)))
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "enabled_services": want})
}

func (a *App) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if !a.setupPending() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "初始设置已完成"})
		return
	}
	a.mu.Lock()
	if a.State.InitialPassword {
		a.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请先完成第 1 步：修改管理员密码"})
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
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请先完成第 2 步：至少启用一个服务"})
		return
	}
	a.State.SetupDone = true
	if err := a.saveLocked(); err != nil {
		a.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存失败"})
		return
	}
	a.appendEventLockedC("info", "auth", "首次设置向导已完成", fmt.Sprintf("user=%s enabled=%v rules=%d users=%d remote=%s", a.State.AdminUser, enabled, len(a.State.BillingRules), len(a.State.Users), clientIP(r)))
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

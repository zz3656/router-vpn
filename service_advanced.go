package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/service"
	"router-vpn/internal/sysops"
)

// Extra config whitelists: only directives that cannot escalate privileges
// (no script/plugin/up/down hooks, no auth/port/cipher overrides) are allowed.

// normalizeExtraConfig validates and canonicalises additional config lines.
// kind is "openvpn", "l2tp" or "wireguard".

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

// mutateServiceAdvanced 把请求里的端口/地址池/LZO/高级参数落到 st（只改内存），
// 返回变更标签。任何一步校验失败都会把 st 还原，调用方不会拿到改了一半的状态。
// 纯函数式：既可以先在快照上试算（dry-run），也可以在 a.mu 里改真 state。
func mutateServiceAdvanced(st *domain.State, name string, req serviceAdvancedRequest) ([]string, error) {
	old := *st
	fail := func(err error) ([]string, error) {
		*st = old
		return nil, err
	}
	var changed []string

	if req.Port != 0 {
		cur := map[string]int{"openvpn": domain.OpenVPNPortOf(*st), "l2tp": domain.L2TPPortOf(*st), "wireguard": domain.WireGuardPortOf(*st)}[name]
		if req.Port != cur {
			if err := domain.ValidateServicePortFor(*st, name, req.Port); err != nil {
				return fail(api.AsBadRequest("service.port", err))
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
		r, err := domain.ParsePoolRange(name, strings.TrimSpace(req.PoolStart), strings.TrimSpace(req.PoolEnd))
		if err != nil {
			return fail(api.AsBadRequest("service.pool", err))
		}
		curStart, curEnd := domain.PoolForService(*st, name)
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
		if domain.OpenVPNLZOOf(*st) != *req.LZO {
			v := *req.LZO
			st.OpenVPNLZO = &v
			changed = append(changed, "lzo")
		}
	}
	if len(req.Advanced) > 0 && string(req.Advanced) != "null" {
		switch name {
		case "openvpn":
			var in domain.OpenVPNAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				return fail(api.BadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err)))
			}
			norm, err := domain.NormalizeOpenVPNAdvanced(in)
			if err != nil {
				return fail(api.AsBadRequest("service.advanced", err))
			}
			before := st.OpenVPNAdvanced.Effective()
			if diff := service.DiffLabels(before, norm); len(diff) > 0 {
				st.OpenVPNAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		case "l2tp":
			var in domain.L2TPAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				return fail(api.BadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err)))
			}
			norm, err := domain.NormalizeL2TPAdvanced(in)
			if err != nil {
				return fail(api.AsBadRequest("service.advanced", err))
			}
			before := st.L2TPAdvanced.Effective()
			if diff := service.DiffLabels(before, norm); len(diff) > 0 {
				st.L2TPAdvanced = norm
				changed = append(changed, "advanced("+strings.Join(diff, ",")+")")
			}
		case "wireguard":
			var in domain.WireGuardAdvanced
			if err := json.Unmarshal(req.Advanced, &in); err != nil {
				return fail(api.BadRequest("service.advanced", fmt.Sprintf("高级参数格式错误：%v", err)))
			}
			norm, err := domain.NormalizeWireGuardAdvanced(in)
			if err != nil {
				return fail(api.AsBadRequest("service.advanced", err))
			}
			before := st.WireGuardAdvanced.Effective()
			if diff := service.DiffLabels(before, norm); len(diff) > 0 {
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
		return nil, sysops.Plan{}, api.BadRequest("service.invalid", "未知服务")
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
	plan := service.WithAutostartSteps(service.PlanForServiceChange(name, changed, a.probeActive(service.Units(name))), name, req.Autostart, oldAutostart)
	if req.DryRun {
		return changed, plan, nil
	}
	var before domain.State
	mutate := func(st *domain.State) error {
		before = *st
		if _, err := mutateServiceAdvanced(st, name, req); err != nil {
			*st = before
			return err
		}
		return nil
	}
	revert := func(st *domain.State) { service.RestoreServiceAdvanced(st, name, before) }
	if err := a.commitServicePlan(plan, []string{name, "nat"}, mutate, revert); err != nil {
		return nil, plan, err
	}
	if req.Autostart != nil && *req.Autostart != oldAutostart {
		changed = append(changed, "autostart")
	}
	return changed, plan, nil
}

func (a *App) handleServiceAdvanced(w http.ResponseWriter, r *http.Request, name string) {
	if name != "openvpn" && name != "l2tp" && name != "wireguard" {
		api.WriteErr(w, api.NotFound("service.not_found", "未知服务"))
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
			resp["values"] = st.OpenVPNAdvanced.Effective()
			resp["defaults"] = domain.OpenVPNAdvanced{}.Effective()
		case "l2tp":
			resp["values"] = st.L2TPAdvanced.Effective()
			resp["defaults"] = domain.L2TPAdvanced{}.Effective()
		case "wireguard":
			resp["values"] = st.WireGuardAdvanced.Effective()
			resp["defaults"] = domain.WireGuardAdvanced{}.Effective()
		default:
			resp["values"] = nil
			resp["defaults"] = nil
		}
		api.WriteData(w, http.StatusOK, resp)
	case http.MethodPut:
		var req serviceAdvancedRequest
		if err := api.DecodeJSONBody(w, r, &req); err != nil {
			api.WriteErr(w, err)
			return
		}
		changed, plan, err := a.applyServiceAdvanced(name, req)
		if err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 高级配置保存失败: %v", service.Label(name), err), fmt.Sprintf("service=%s remote=%s", name, api.ClientIP(r)))
			api.WriteErr(w, err)
			return
		}
		if req.DryRun {
			// 预览不落盘、不重启，所以也不写「已保存」事件。
			api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "changed": changed, "plan": plan})
			return
		}
		if len(changed) > 0 {
			a.appendEventC("info", "service", fmt.Sprintf("服务 %s 高级配置已保存（%s）", service.Label(name), strings.Join(changed, ", ")), fmt.Sprintf("service=%s changed=%s remote=%s", name, strings.Join(changed, ","), api.ClientIP(r)))
		}
		a.mu.Lock()
		resp := map[string]interface{}{"ok": true, "changed": changed, "plan": plan}
		switch name {
		case "openvpn":
			resp["values"] = a.State.OpenVPNAdvanced.Effective()
		case "l2tp":
			resp["values"] = a.State.L2TPAdvanced.Effective()
		case "wireguard":
			resp["values"] = a.State.WireGuardAdvanced.Effective()
		}
		a.mu.Unlock()
		api.WriteData(w, http.StatusOK, resp)
	default:
		api.WriteMethodNotAllowed(w, http.MethodGet, http.MethodPut)
	}
}

// handleOpenVPNFixCertOnly 是爱快向导「一键改为仅客户端证书」的固定端点。
// 写操作由服务端按当前高级配置计算，不接受也不返回任意 path/method/body，
// 避免前端按响应内容拼写越权写请求。
func (a *App) handleOpenVPNFixCertOnly(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	a.mu.Lock()
	adv := a.State.OpenVPNAdvanced.Effective()
	a.mu.Unlock()
	raw, err := json.Marshal(service.IKuaiCertOnlyAdvanced(adv))
	if err != nil {
		api.WriteErr(w, api.AsInternal("service.advanced", err))
		return
	}
	changed, plan, err := a.applyServiceAdvanced("openvpn", serviceAdvancedRequest{Advanced: raw})
	if err != nil {
		a.appendEventC("error", "service", fmt.Sprintf("服务 OpenVPN 一键改为仅客户端证书失败: %v", err), fmt.Sprintf("service=openvpn remote=%s", api.ClientIP(r)))
		api.WriteErr(w, err)
		return
	}
	if len(changed) > 0 {
		a.appendEventC("info", "service", "服务 OpenVPN 已通过爱快向导改为仅客户端证书", fmt.Sprintf("service=openvpn remote=%s", api.ClientIP(r)))
	}
	a.mu.Lock()
	values := a.State.OpenVPNAdvanced.Effective()
	a.mu.Unlock()
	api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "changed": changed, "plan": plan, "values": values})
}

// rotateWireGuardServerKey generates a new server key pair (all WireGuard
// clients must re-download their config afterwards) and restarts wg0. If the
// new key leaves wg0 down, the old key is restored so clients keep working.
// 密钥生成（exec wg）、写配置、重启与等待都在 a.mu 之外，由 applyMu 串行化。
func (a *App) handleWireGuardRotateKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	a.applyMu.Lock()
	priv, err := wgGenKey()
	if err != nil {
		a.applyMu.Unlock()
		api.WriteErr(w, api.AsInternal("service.wg_key", err))
		return
	}
	pub, err := wgPubKey(priv)
	if err != nil {
		a.applyMu.Unlock()
		api.WriteErr(w, api.AsInternal("service.wg_key", err))
		return
	}
	var prevPriv, prevPub string
	mutate := func(st *domain.State) error {
		prevPriv, prevPub = st.WGServerPrivateKey, st.WGServerPublicKey
		st.WGServerPrivateKey = priv
		st.WGServerPublicKey = pub
		return nil
	}
	revert := func(st *domain.State) {
		st.WGServerPrivateKey = prevPriv
		st.WGServerPublicKey = prevPub
	}
	a.mu.Lock()
	mutate(&a.State)
	if err := a.saveLocked(); err != nil {
		revert(&a.State)
		a.mu.Unlock()
		a.applyMu.Unlock()
		api.WriteErr(w, api.AsInternal("service.save", err))
		return
	}
	st := a.State.Clone()
	a.mu.Unlock()

	apply := !a.skipApplyFiles && os.Getenv("ROUTER_VPN_PREVIEW") != "1"
	wgUnit := "wg-quick@wg0.service"
	if apply {
		if err := a.writeManagedFile("wireguard", st); err != nil {
			a.rollbackService([]string{"wireguard"}, revert, nil)
			a.applyMu.Unlock()
			api.WriteErr(w, api.AsInternal("service.config", err))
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
				a.appendEventC("error", "service", "WireGuard 服务端密钥轮换失败，已回滚到原密钥", fmt.Sprintf("remote=%s", api.ClientIP(r)))
				api.WriteErr(w, api.Conflict("service.rollback", "新密钥未能让 WireGuard 正常启动，已回滚到原密钥（客户端配置无需更换）"))
				return
			}
		}
	}
	a.applyMu.Unlock()
	a.appendEventC("warn", "service", "WireGuard 服务端密钥已重新生成（所有客户端需重新下载配置）", fmt.Sprintf("remote=%s", api.ClientIP(r)))
	api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "wg_server_public_key": pub})
}

package main

// handlers_services.go：/api/services/{name} 的启动/停止/端口/地址池/LZO/开机自启 handler。

import (
	"fmt"
	"net/http"
	"strings"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/service"
	"router-vpn/internal/sysops"
)

// serviceActionRequest 是 POST /api/services/{name} 的请求体。每个 action 都支持
// dry_run：只返回影响面（计划），不落盘、不写配置、不动任何服务。
type serviceActionRequest struct {
	Action    string `json:"action"`
	Enabled   *bool  `json:"enabled"`
	Port      int    `json:"port"`
	PoolStart string `json:"pool_start"`
	PoolEnd   string `json:"pool_end"`
	DryRun    bool   `json:"dry_run"`
}

func (a *App) handleServices(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/services/")
	if name == "wireguard/rotate-key" {
		a.handleWireGuardRotateKey(w, r)
		return
	}
	if name == "openvpn/fix-cert-only" {
		a.handleOpenVPNFixCertOnly(w, r)
		return
	}
	if strings.HasSuffix(name, "/advanced") {
		a.handleServiceAdvanced(w, r, strings.TrimSuffix(name, "/advanced"))
		return
	}
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	if name != "openvpn" && name != "l2tp" && name != "wireguard" {
		api.WriteErr(w, api.NotFound("service.not_found", "未知服务"))
		return
	}
	var req serviceActionRequest
	if err := api.DecodeJSONBody(w, r, &req); err != nil {
		api.WriteErr(w, err)
		return
	}
	if req.Action == "pool" {
		if req.DryRun {
			// 预览只校验并返回计划：dry_run 在任何 action 下都不许真的动系统。
			if _, err := domain.ParsePoolRange(name, req.PoolStart, req.PoolEnd); err != nil {
				api.WriteErr(w, api.AsBadRequest("service.pool", err))
				return
			}
			api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": service.PlanForServiceChange(name, []string{"pool"}, a.probeActive(service.Units(name)))})
			return
		}
		if err := a.setServicePool(name, req.PoolStart, req.PoolEnd); err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 地址池更新失败: %v", service.Label(name), err), fmt.Sprintf("service=%s start=%s end=%s remote=%s", name, req.PoolStart, req.PoolEnd, api.ClientIP(r)))
			api.WriteErr(w, err)
			return
		}
		a.mu.Lock()
		start, end := domain.PoolForService(a.State, name)
		a.mu.Unlock()
		a.appendEventC("info", "service", fmt.Sprintf("服务 %s 地址池更新为 %s - %s", service.Label(name), start, end), fmt.Sprintf("service=%s pool_start=%s pool_end=%s remote=%s", name, start, end, api.ClientIP(r)))
		api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "pool_start": start, "pool_end": end})
		return
	}
	if req.Action == "port" {
		if req.DryRun {
			// 预览只校验并返回计划：dry_run 在任何 action 下都不许真的动系统。
			// 校验要读当前端口，必须在锁内做（不能拿浅拷贝到锁外读共享字段）。
			a.mu.Lock()
			err := domain.ValidateServicePortFor(a.State, name, req.Port)
			a.mu.Unlock()
			if err != nil {
				api.WriteErr(w, api.AsBadRequest("service.port", err))
				return
			}
			api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": service.PlanForServiceChange(name, []string{"port"}, a.probeActive(service.Units(name)))})
			return
		}
		if err := a.setServicePort(name, req.Port); err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 端口更新失败: %v", service.Label(name), err), fmt.Sprintf("service=%s port=%d remote=%s", name, req.Port, api.ClientIP(r)))
			api.WriteErr(w, err)
			return
		}
		a.appendEventC("info", "service", fmt.Sprintf("服务 %s 端口更新为 %d", service.Label(name), req.Port), fmt.Sprintf("service=%s port=%d remote=%s", name, req.Port, api.ClientIP(r)))
		api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "port": req.Port})
		return
	}
	if req.Action == "lzo" {
		if req.Enabled == nil {
			api.WriteErr(w, api.BadRequest("service.missing_enabled", "缺少 enabled"))
			return
		}
		if name != "openvpn" {
			api.WriteErr(w, api.BadRequest("service.lzo_unsupported", "只有 OpenVPN 支持 LZO 压缩开关"))
			return
		}
		if req.DryRun {
			api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": service.PlanForServiceChange("openvpn", []string{"lzo"}, a.probeActive(service.Units("openvpn")))})
			return
		}
		if err := a.setOpenVPNLZO(*req.Enabled); err != nil {
			api.WriteErr(w, api.AsInternal("service.apply", err))
			return
		}
		a.appendEventC("info", "service", fmt.Sprintf("OpenVPN LZO 压缩%s", map[bool]string{true: "已启用", false: "已关闭"}[*req.Enabled]), fmt.Sprintf("enabled=%t remote=%s", *req.Enabled, api.ClientIP(r)))
		api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "enabled": *req.Enabled})
		return
	}
	if req.Action == "autostart" {
		if req.Enabled == nil {
			api.WriteErr(w, api.BadRequest("service.missing_enabled", "缺少 enabled"))
			return
		}
		if req.DryRun {
			api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": service.WithAutostartSteps(sysops.NewPlan(), name, req.Enabled, a.probeAutostart(name))})
			return
		}
		if err := a.setServiceAutostart(name, *req.Enabled); err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 开机启动设置失败: %v", service.Label(name), err), fmt.Sprintf("service=%s enabled=%t remote=%s", name, *req.Enabled, api.ClientIP(r)))
			api.WriteErr(w, api.AsInternal("service.autostart", err))
			return
		}
		a.appendEventC("info", "service", fmt.Sprintf("服务 %s 开机启动%s", service.Label(name), map[bool]string{true: "已启用", false: "已关闭"}[*req.Enabled]), fmt.Sprintf("service=%s enabled=%t remote=%s", name, *req.Enabled, api.ClientIP(r)))
		api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "enabled": *req.Enabled})
		return
	}
	if req.Action == "" {
		if req.Enabled == nil {
			api.WriteErr(w, api.BadRequest("service.missing_action", "缺少 action 或 enabled"))
			return
		}
		if *req.Enabled {
			req.Action = "start"
		} else {
			req.Action = "stop"
		}
	}
	if req.Action != "start" && req.Action != "stop" && req.Action != "restart" {
		api.WriteErr(w, api.BadRequest("service.invalid_action", "action 只能是 start/stop/restart"))
		return
	}
	// serviceProvisioned 要 stat /etc 下的文件：拿深拷贝快照到锁外做，别把文件
	// I/O 留在 a.mu 临界区里。
	provisioned := serviceProvisioned(a.snapshot(), name)
	plan := service.ServiceActionPlan(name, req.Action, provisioned)
	if req.DryRun {
		api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": plan})
		return
	}
	if err := a.setService(name, req.Action != "stop"); err != nil {
		a.appendEventC("error", "service", fmt.Sprintf("服务 %s %s 失败: %v", service.Label(name), req.Action, err), "service="+name+" action="+req.Action+" remote="+api.ClientIP(r))
		api.WriteErr(w, api.AsInternal("service.apply", err))
		return
	}
	a.setUserEnabledFlag(name, req.Action != "stop")
	a.appendEventC("info", "service", fmt.Sprintf("服务 %s %s", service.Label(name), req.Action), "service="+name+" action="+req.Action+" remote="+api.ClientIP(r))
	api.WriteData(w, http.StatusOK, map[string]interface{}{"ok": true, "plan": plan})
}

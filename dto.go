package main

import (
	"net/http"

	"router-vpn/internal/api"
)

// handleSettingsPSK 按需返回全局 L2TP 兼容 PSK（没有个人 PSK 的老账号用它拨号）。
// 之所以单独开一个端点：/api/status 与 /api/settings 每 2 秒被轮询一次，秘密
// 不该跟着轮询走。每次读取写一条 audit 事件。
func (a *App) handleSettingsPSK(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	a.mu.Lock()
	psk := a.State.L2TPPSK
	a.mu.Unlock()
	a.appendEventC("info", "audit", "导出凭据：全局 L2TP 兼容 PSK", "kind=l2tp_psk ip="+api.ClientIP(r))
	api.WriteData(w, http.StatusOK, map[string]interface{}{"l2tp_psk": psk})
}

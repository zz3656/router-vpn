package app

import (
	"net/http"

	"router-vpn/internal/api"
)

func (a *App) handleSystemHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	if a.system == nil {
		api.WriteAPIError(w, http.StatusServiceUnavailable, "history.unavailable", "系统统计尚未就绪")
		return
	}
	api.WriteData(w, http.StatusOK, a.system.HistoryResponse(r.URL.Query().Get("range")))
}

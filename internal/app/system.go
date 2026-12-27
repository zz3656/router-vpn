package app

import (
	"net/http"

	"router-vpn/internal/api"
)

func (a *App) handleSystem(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	if a.system == nil {
		api.WriteAPIError(w, http.StatusServiceUnavailable, "system.unavailable", "系统统计尚未就绪")
		return
	}
	api.WriteData(w, http.StatusOK, a.system.Snapshot())
}

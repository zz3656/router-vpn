package app

import (
	"net/http"
	"sync/atomic"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/problems"
)

func (a *App) handleProblems(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	items := a.collectProblemsCached()
	if items == nil {
		items = []problems.Problem{}
	}
	api.WriteData(w, http.StatusOK, map[string]interface{}{"items": items})
}

func (a *App) collectProblems() []problems.Problem {
	a.mu.Lock()
	users := append([]domain.User(nil), a.State.Users...)
	a.mu.Unlock()
	wgUsed, l2tpUsed := 0, 0
	for _, u := range users {
		if u.WGAddress != "" {
			wgUsed++
		}
		if u.L2TPAddress != "" {
			l2tpUsed++
		}
	}
	views := a.serviceViews()
	services := make(map[string]problems.ServiceState, len(views))
	for key, v := range views {
		services[key] = problems.ServiceState{Active: v.Active, Failed: v.Failed, Unit: v.Unit}
	}
	in := problems.Input{
		Services:        services,
		WGUsed:          wgUsed,
		L2TPUsed:        l2tpUsed,
		EnabledServices: a.enabledServicesSnapshot(),
	}
	if trusted, reason := a.usage.isTrusted(); !trusted {
		in.LedgerUntrusted = true
		in.LedgerReason = reason
	}
	if a.system != nil {
		snap := a.system.Snapshot()
		in.DiskPercent = snap.DiskPercent
		in.DiskUsed = snap.DiskUsed
		in.DiskTotal = snap.DiskTotal
		in.MemPercent = snap.MemPercent
		for _, iface := range snap.Interfaces {
			if iface.Role == "WAN" {
				in.WANFound = true
				in.WANName = iface.Name
				in.WANUp = iface.Up
				break
			}
		}
	}
	if missing, checked := checkNATRulesCached(); checked {
		in.NATMissing = missing
	}
	in.Sessions = a.collectSessionsCached()
	return problems.Build(in)
}

const problemsCacheTTL = 3 * time.Second

// collectProblemsCached caches the expensive problem scan (service views,
// iptables probes, session collection) for a few seconds; service mutations
// bump the generation so changes are reflected immediately.
func (a *App) collectProblemsCached() []problems.Problem {
	gen := atomic.LoadUint64(&a.problemsCacheGen)
	a.problemsCacheMu.Lock()
	if a.problemsCache != nil && a.problemsCacheSeen == gen && time.Since(a.problemsCacheAt) < problemsCacheTTL {
		out := append([]problems.Problem(nil), a.problemsCache...)
		a.problemsCacheMu.Unlock()
		return out
	}
	a.problemsCacheMu.Unlock()
	items := a.collectProblems()
	if items == nil {
		items = []problems.Problem{}
	}
	a.problemsCacheMu.Lock()
	a.problemsCache = items
	a.problemsCacheAt = time.Now()
	a.problemsCacheSeen = gen
	a.problemsCacheMu.Unlock()
	return append([]problems.Problem(nil), items...)
}

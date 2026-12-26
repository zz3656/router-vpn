package main

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
)

func defaultBillingRules() []domain.BillingRule {
	now := time.Now().Format(time.RFC3339)
	return []domain.BillingRule{
		{
			ID: "r_100g", Name: "100G 流量包", Description: "100 GB 流量，不限使用时间，用完自动停用",
			QuotaBytes: 100 * domain.BytesPerGiB, CycleMode: "none", CreatedAt: now, UpdatedAt: now,
		},
		{
			ID: "r_500g", Name: "500G 流量包", Description: "500 GB 流量，不限使用时间，用完自动停用",
			QuotaBytes: 500 * domain.BytesPerGiB, CycleMode: "none", CreatedAt: now, UpdatedAt: now,
		},
		{
			ID: "r_unlimited_month", Name: "包月不限量（限速）", Description: "自然月不限流量，按带宽上限限速，可按需调整带宽",
			CycleMode: "month", UploadKbps: 1024, DownloadKbps: 4096, CreatedAt: now, UpdatedAt: now,
		},
		{
			ID: "r_unlimited_quarter", Name: "包季不限量（限速）", Description: "自然季度不限流量，按带宽上限限速，可按需调整带宽",
			CycleMode: "quarter", UploadKbps: 1024, DownloadKbps: 4096, CreatedAt: now, UpdatedAt: now,
		},
	}
}

func findBillingRule(rules []domain.BillingRule, id string) *domain.BillingRule {
	for i := range rules {
		if rules[i].ID == id {
			return &rules[i]
		}
	}
	return nil
}

// applyBillingRuleToUser copies a rule into the user's effective billing
// fields. resetAnchor starts a new custom-cycle calendar period (used when a
// rule is first assigned or the user switches rules); propagating a rule edit
// keeps the existing anchor so the current period does not restart.

func (a *App) addBillingRule(in domain.BillingRuleInput) (domain.BillingRule, error) {
	in, err := domain.ValidateBillingRule(in)
	if err != nil {
		return domain.BillingRule{}, api.AsBadRequest("billing_rule.invalid", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.State.BillingRules {
		if strings.EqualFold(r.Name, in.Name) {
			return domain.BillingRule{}, api.Conflict("billing_rule.exists", "规则名称已存在")
		}
	}
	id := ""
	for i := 0; i < 5; i++ {
		token, err := randomToken(6)
		if err != nil {
			return domain.BillingRule{}, api.AsInternal("billing_rule.id", err)
		}
		id = "r_" + token
		if findBillingRule(a.State.BillingRules, id) == nil {
			break
		}
	}
	now := time.Now().Format(time.RFC3339)
	rule := domain.BillingRule{
		ID: id, Name: in.Name, Description: in.Description,
		QuotaBytes: in.QuotaBytes, CycleMode: in.CycleMode, CycleDays: in.CycleDays,
		UploadKbps: in.UploadKbps, DownloadKbps: in.DownloadKbps,
		PricePerGBCents: in.PricePerGBCents, CreatedAt: now, UpdatedAt: now,
	}
	snap := a.snapshotLocked()
	a.State.BillingRules = append(a.State.BillingRules, rule)
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return domain.BillingRule{}, api.AsInternal("billing_rule.save", err)
	}
	a.appendEventLocked("info", "创建计费规则："+rule.Name)
	return rule, nil
}

func (a *App) updateBillingRule(id string, in domain.BillingRuleInput) (domain.BillingRule, int, error) {
	in, err := domain.ValidateBillingRule(in)
	if err != nil {
		return domain.BillingRule{}, 0, api.AsBadRequest("billing_rule.invalid", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := -1
	for i := range a.State.BillingRules {
		if a.State.BillingRules[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return domain.BillingRule{}, 0, api.NotFound("billing_rule.not_found", "计费规则不存在")
	}
	for i, r := range a.State.BillingRules {
		if i != idx && strings.EqualFold(r.Name, in.Name) {
			return domain.BillingRule{}, 0, api.Conflict("billing_rule.exists", "规则名称已存在")
		}
	}
	snap := a.snapshotLocked()
	rule := &a.State.BillingRules[idx]
	rule.Name = in.Name
	rule.Description = in.Description
	rule.QuotaBytes = in.QuotaBytes
	rule.CycleMode = in.CycleMode
	rule.CycleDays = in.CycleDays
	rule.UploadKbps = in.UploadKbps
	rule.DownloadKbps = in.DownloadKbps
	rule.PricePerGBCents = in.PricePerGBCents
	rule.UpdatedAt = time.Now().Format(time.RFC3339)
	updated := 0
	for i := range a.State.Users {
		u := &a.State.Users[i]
		if u.BillingRuleID == id {
			domain.ApplyBillingRuleToUser(u, *rule, false)
			updated++
		}
	}
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return domain.BillingRule{}, 0, api.AsInternal("billing_rule.save", err)
	}
	msg := fmt.Sprintf("更新计费规则：%s", rule.Name)
	if updated > 0 {
		msg += fmt.Sprintf("（已同步 %d 个用户）", updated)
	}
	a.appendEventLocked("info", msg)
	return *rule, updated, nil
}

func (a *App) deleteBillingRule(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := -1
	for i := range a.State.BillingRules {
		if a.State.BillingRules[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return api.NotFound("billing_rule.not_found", "计费规则不存在")
	}
	used := 0
	for _, u := range a.State.Users {
		if u.BillingRuleID == id {
			used++
		}
	}
	if used > 0 {
		return api.Conflict("billing_rule.in_use", fmt.Sprintf("仍有 %d 个用户使用该规则，请先改派或取消套用", used))
	}
	name := a.State.BillingRules[idx].Name
	snap := a.snapshotLocked()
	a.State.BillingRules = append(a.State.BillingRules[:idx], a.State.BillingRules[idx+1:]...)
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return api.AsInternal("billing_rule.save", err)
	}
	a.appendEventLocked("info", "删除计费规则："+name)
	return nil
}

// handleBillingRules serves /api/billing/rules (GET list, POST create) and
// /api/billing/rules/<id> (GET detail, PUT/PATCH update, DELETE).
func (a *App) handleBillingRules(w http.ResponseWriter, r *http.Request) {
	sub := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/billing/rules"), "/")
	if sub == "" {
		switch r.Method {
		case http.MethodGet:
			a.mu.Lock()
			rules := append([]domain.BillingRule(nil), a.State.BillingRules...)
			a.mu.Unlock()
			if rules == nil {
				rules = []domain.BillingRule{}
			}
			counts := make(map[string]int)
			a.mu.Lock()
			for _, u := range a.State.Users {
				if u.BillingRuleID != "" {
					counts[u.BillingRuleID]++
				}
			}
			a.mu.Unlock()
			type ruleView struct {
				domain.BillingRule
				AssignedCount int `json:"assigned_count"`
			}
			views := make([]ruleView, 0, len(rules))
			for _, rule := range rules {
				views = append(views, ruleView{BillingRule: rule, AssignedCount: counts[rule.ID]})
			}
			api.WriteData(w, http.StatusOK, map[string]interface{}{"rules": views})
		case http.MethodPost:
			var in domain.BillingRuleInput
			if err := api.DecodeJSONBody(w, r, &in); err != nil {
				api.WriteErr(w, err)
				return
			}
			rule, err := a.addBillingRule(in)
			if err != nil {
				api.WriteErr(w, err)
				return
			}
			api.WriteData(w, http.StatusOK, map[string]interface{}{"rule": rule})
		default:
			api.WriteMethodNotAllowed(w, http.MethodGet, http.MethodPost)
		}
		return
	}
	if strings.Contains(sub, "/") {
		api.WriteNotFound(w, "未知的计费规则子路径")
		return
	}
	if r.Method == http.MethodGet {
		a.mu.Lock()
		rule := findBillingRule(a.State.BillingRules, sub)
		if rule == nil {
			a.mu.Unlock()
			api.WriteAPIError(w, http.StatusNotFound, "billing_rule.not_found", "计费规则不存在")
			return
		}
		copied := *rule
		count := 0
		for _, u := range a.State.Users {
			if u.BillingRuleID == sub {
				count++
			}
		}
		a.mu.Unlock()
		api.WriteData(w, http.StatusOK, map[string]interface{}{"rule": copied, "assigned_count": count})
		return
	}
	if r.Method == http.MethodPut || r.Method == http.MethodPatch {
		var in domain.BillingRuleInput
		if err := api.DecodeJSONBody(w, r, &in); err != nil {
			api.WriteErr(w, err)
			return
		}
		rule, updated, err := a.updateBillingRule(sub, in)
		if err != nil {
			api.WriteErr(w, err)
			return
		}
		// Apply quota/balance changes to affected users immediately instead
		// of waiting for the next 2-second session watcher tick.
		a.enforceBilling(time.Now())
		api.WriteData(w, http.StatusOK, map[string]interface{}{"rule": rule, "updated_users": updated})
		return
	}
	if r.Method == http.MethodDelete {
		err := a.deleteBillingRule(sub)
		if err != nil {
			api.WriteErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	api.WriteMethodNotAllowed(w, http.MethodGet, http.MethodPut, http.MethodPatch, http.MethodDelete)
}

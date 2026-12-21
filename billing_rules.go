package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

type billingRuleInput struct {
	Name            string `json:"name"`
	Description     string `json:"description"`
	QuotaBytes      int64  `json:"quota_bytes"`
	CycleMode       string `json:"cycle_mode"`
	CycleDays       int    `json:"cycle_days"`
	UploadKbps      int    `json:"upload_kbps"`
	DownloadKbps    int    `json:"download_kbps"`
	PricePerGBCents int64  `json:"price_per_gb_cents"`
}

func defaultBillingRules() []BillingRule {
	now := time.Now().Format(time.RFC3339)
	return []BillingRule{
		{
			ID: "r_100g", Name: "100G 流量包", Description: "100 GB 流量，不限使用时间，用完自动停用",
			QuotaBytes: 100 * bytesPerGiB, CycleMode: "none", CreatedAt: now, UpdatedAt: now,
		},
		{
			ID: "r_500g", Name: "500G 流量包", Description: "500 GB 流量，不限使用时间，用完自动停用",
			QuotaBytes: 500 * bytesPerGiB, CycleMode: "none", CreatedAt: now, UpdatedAt: now,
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

func findBillingRule(rules []BillingRule, id string) *BillingRule {
	for i := range rules {
		if rules[i].ID == id {
			return &rules[i]
		}
	}
	return nil
}

func validateBillingRule(in billingRuleInput) (billingRuleInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 40 {
		return in, errors.New("规则名称格式错误：需要 1 到 40 个字符")
	}
	in.Description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(in.Description) > 200 {
		return in, errors.New("规则备注不能超过 200 个字符")
	}
	if in.QuotaBytes < 0 || in.QuotaBytes > maxQuotaBytes {
		return in, errors.New("流量配额格式错误：需要 0 到 1024 TB 之间的字节数")
	}
	mode := strings.ToLower(strings.TrimSpace(in.CycleMode))
	if mode == "" {
		mode = "month"
	}
	if mode != "month" && mode != "custom" && mode != "none" && mode != "package" && mode != "week" && mode != "quarter" && mode != "year" {
		return in, errors.New("套餐周期格式错误：流量套餐用 none，周期套餐可用 week/quarter/month/year 或 custom")
	}
	mode = normalizeCycleMode(mode)
	in.CycleMode = mode
	if mode == "custom" {
		if in.CycleDays < 1 || in.CycleDays > 366 {
			return in, errors.New("自定义周期必须设置 1 到 366 天")
		}
	} else {
		in.CycleDays = 0
	}
	if in.UploadKbps < 0 || in.UploadKbps > maxBandwidthKbps {
		return in, errors.New("上行带宽限制格式错误：需要 0 到 10000000 kbit/s")
	}
	if in.DownloadKbps < 0 || in.DownloadKbps > maxBandwidthKbps {
		return in, errors.New("下行带宽限制格式错误：需要 0 到 10000000 kbit/s")
	}
	if in.PricePerGBCents < 0 || in.PricePerGBCents > maxPricePerGBCents {
		return in, errors.New("流量单价格式错误：需要 0 到 10000000 元/GB")
	}
	return in, nil
}

// applyBillingRuleToUser copies a rule into the user's effective billing
// fields. resetAnchor starts a new custom-cycle calendar period (used when a
// rule is first assigned or the user switches rules); propagating a rule edit
// keeps the existing anchor so the current period does not restart.
func applyBillingRuleToUser(u *User, rule BillingRule, resetAnchor bool) {
	u.BillingRuleID = rule.ID
	u.QuotaBytes = rule.QuotaBytes
	u.UploadKbps = rule.UploadKbps
	u.DownloadKbps = rule.DownloadKbps
	u.PricePerGBCents = rule.PricePerGBCents
	switch normalizeCycleMode(rule.CycleMode) {
	case "custom":
		u.CycleMode = "custom"
		u.CycleDays = rule.CycleDays
		if resetAnchor || !validCycleDate(strings.TrimSpace(u.CycleAnchor)) {
			u.CycleAnchor = billingToday()
		}
	case "none":
		u.CycleMode = "none"
		u.CycleDays = 0
		u.CycleAnchor = ""
	default:
		mode := normalizeCycleMode(rule.CycleMode)
		if mode != "month" && mode != "week" && mode != "quarter" && mode != "year" {
			mode = "month"
		}
		u.CycleMode = mode
		u.CycleDays = 0
		u.CycleAnchor = ""
	}
}

func (a *App) billingRuleNameLocked(id string) string {
	if r := findBillingRule(a.State.BillingRules, id); r != nil {
		return r.Name
	}
	return ""
}

func (a *App) addBillingRule(in billingRuleInput) (BillingRule, error) {
	in, err := validateBillingRule(in)
	if err != nil {
		return BillingRule{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.State.BillingRules {
		if strings.EqualFold(r.Name, in.Name) {
			return BillingRule{}, errors.New("规则名称已存在")
		}
	}
	id := ""
	for i := 0; i < 5; i++ {
		token, err := randomToken(6)
		if err != nil {
			return BillingRule{}, err
		}
		id = "r_" + token
		if findBillingRule(a.State.BillingRules, id) == nil {
			break
		}
	}
	now := time.Now().Format(time.RFC3339)
	rule := BillingRule{
		ID: id, Name: in.Name, Description: in.Description,
		QuotaBytes: in.QuotaBytes, CycleMode: in.CycleMode, CycleDays: in.CycleDays,
		UploadKbps: in.UploadKbps, DownloadKbps: in.DownloadKbps,
		PricePerGBCents: in.PricePerGBCents, CreatedAt: now, UpdatedAt: now,
	}
	snap := a.snapshotLocked()
	a.State.BillingRules = append(a.State.BillingRules, rule)
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return BillingRule{}, err
	}
	a.appendEventLocked("info", "创建计费规则："+rule.Name)
	return rule, nil
}

func (a *App) updateBillingRule(id string, in billingRuleInput) (BillingRule, int, error) {
	in, err := validateBillingRule(in)
	if err != nil {
		return BillingRule{}, 0, err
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
		return BillingRule{}, 0, errors.New("计费规则不存在")
	}
	for i, r := range a.State.BillingRules {
		if i != idx && strings.EqualFold(r.Name, in.Name) {
			return BillingRule{}, 0, errors.New("规则名称已存在")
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
			applyBillingRuleToUser(u, *rule, false)
			updated++
		}
	}
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return BillingRule{}, 0, err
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
		return errors.New("计费规则不存在")
	}
	used := 0
	for _, u := range a.State.Users {
		if u.BillingRuleID == id {
			used++
		}
	}
	if used > 0 {
		return fmt.Errorf("仍有 %d 个用户使用该规则，请先改派或取消套用", used)
	}
	name := a.State.BillingRules[idx].Name
	snap := a.snapshotLocked()
	a.State.BillingRules = append(a.State.BillingRules[:idx], a.State.BillingRules[idx+1:]...)
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return err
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
			rules := append([]BillingRule(nil), a.State.BillingRules...)
			a.mu.Unlock()
			if rules == nil {
				rules = []BillingRule{}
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
				BillingRule
				AssignedCount int `json:"assigned_count"`
			}
			views := make([]ruleView, 0, len(rules))
			for _, rule := range rules {
				views = append(views, ruleView{BillingRule: rule, AssignedCount: counts[rule.ID]})
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"rules": views})
		case http.MethodPost:
			var in billingRuleInput
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
				return
			}
			rule, err := a.addBillingRule(in)
			if err != nil {
				status := http.StatusBadRequest
				if strings.Contains(err.Error(), "已存在") {
					status = http.StatusConflict
				}
				writeJSON(w, status, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"rule": rule})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		}
		return
	}
	if strings.Contains(sub, "/") {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		a.mu.Lock()
		rule := findBillingRule(a.State.BillingRules, sub)
		if rule == nil {
			a.mu.Unlock()
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "计费规则不存在"})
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
		writeJSON(w, http.StatusOK, map[string]interface{}{"rule": copied, "assigned_count": count})
		return
	}
	if r.Method == http.MethodPut || r.Method == http.MethodPatch {
		var in billingRuleInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
			return
		}
		rule, updated, err := a.updateBillingRule(sub, in)
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "不存在") {
				status = http.StatusNotFound
			} else if strings.Contains(err.Error(), "已存在") {
				status = http.StatusConflict
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		// Apply quota/balance changes to affected users immediately instead
		// of waiting for the next 2-second session watcher tick.
		a.enforceBilling(time.Now())
		writeJSON(w, http.StatusOK, map[string]interface{}{"rule": rule, "updated_users": updated})
		return
	}
	if r.Method == http.MethodDelete {
		err := a.deleteBillingRule(sub)
		if err != nil {
			status := http.StatusConflict
			if strings.Contains(err.Error(), "不存在") {
				status = http.StatusNotFound
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
}

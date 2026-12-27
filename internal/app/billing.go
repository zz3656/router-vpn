package app

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"router-vpn/internal/session"
	"sort"
	"strings"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/usage"
)

var usagePath = envOrDefault("ROUTER_VPN_USAGE", filepath.Join(filepath.Dir(statePath), "usage.json"))

func logBillingWarn(msg string) {
	// Keep billing storage failures visible in the service journal without
	// making accounting failures crash the panel.
	fmt.Fprintf(os.Stderr, "billing warning: %s\n", msg)
}

type UserUsageView struct {
	Username        string  `json:"username"`
	Enabled         bool    `json:"enabled"`
	DisabledReason  string  `json:"disabled_reason,omitempty"`
	PeriodKey       string  `json:"period_key"`
	PeriodStart     string  `json:"period_start"`
	PeriodEnd       string  `json:"period_end"`
	RxBytes         int64   `json:"rx_bytes"`
	TxBytes         int64   `json:"tx_bytes"`
	TotalBytes      int64   `json:"total_bytes"`
	QuotaBytes      int64   `json:"quota_bytes"`
	QuotaPercent    float64 `json:"quota_percent"`
	BalanceCents    int64   `json:"balance_cents"`
	PricePerGBCents int64   `json:"price_per_gb_cents"`
	CycleMode       string  `json:"cycle_mode"`
	CycleDays       int     `json:"cycle_days,omitempty"`
	CycleAnchor     string  `json:"cycle_anchor,omitempty"`
	UploadKbps      int     `json:"upload_kbps,omitempty"`
	DownloadKbps    int     `json:"download_kbps,omitempty"`
	CostCents       int64   `json:"cost_cents"`
	UpdatedAt       string  `json:"updated_at,omitempty"`
	BillingRuleID   string  `json:"billing_rule_id,omitempty"`
}

func (a *App) usageView(u domain.User, now time.Time) UserUsageView {
	snap := a.usage.Snapshot(u, now)
	return UserUsageView{
		Username: u.Username, Enabled: u.Enabled, DisabledReason: u.DisabledReason,
		PeriodKey: snap.PeriodKey, PeriodStart: snap.PeriodStart, PeriodEnd: snap.PeriodEnd,
		RxBytes: snap.RxBytes, TxBytes: snap.TxBytes, TotalBytes: snap.TotalBytes,
		QuotaBytes: snap.QuotaBytes, QuotaPercent: snap.QuotaPercent,
		BalanceCents: u.BalanceCents, PricePerGBCents: u.PricePerGBCents,
		CycleMode: domain.NormalizeCycleMode(u.CycleMode), CycleDays: u.CycleDays, CycleAnchor: u.CycleAnchor,
		UploadKbps: u.UploadKbps, DownloadKbps: u.DownloadKbps, CostCents: snap.CostCents,
		BillingRuleID: u.BillingRuleID,
	}
}

func (a *App) handleUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	if a.usage == nil {
		api.WriteData(w, http.StatusOK, map[string]interface{}{
			"timezone": domain.BillingTimezoneName(), "ledger_trusted": true, "items": []UserUsageView{},
		})
		return
	}
	trusted, ledgerErr := a.usage.Trusted()
	a.mu.Lock()
	users := append([]domain.User(nil), a.State.Users...)
	a.mu.Unlock()
	now := time.Now()
	items := make([]UserUsageView, 0, len(users))
	for _, u := range users {
		items = append(items, a.usageView(u, now))
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Username < items[j].Username })
	resp := map[string]interface{}{
		"timezone": domain.BillingTimezoneName(), "now": now.In(domain.BillingLocation()).Format(time.RFC3339),
		"ledger_trusted": trusted, "items": items,
	}
	if !trusted {
		// Totals are unusable while the ledger is untrusted; say so instead of
		// showing zeros as if the accounts had no traffic.
		resp["ledger_error"] = ledgerErr
	}
	api.WriteData(w, http.StatusOK, resp)
}

// enrichSessionUsage adds the account/period cumulative counters to the live
// connection rows so the UI can show both "this session" and "this period".
func (a *App) enrichSessionUsage(sessions []session.VPNSession, now time.Time) {
	if a.usage == nil {
		return
	}
	a.mu.Lock()
	users := append([]domain.User(nil), a.State.Users...)
	a.mu.Unlock()
	byName := make(map[string]domain.User, len(users))
	for _, u := range users {
		byName[u.Username] = u
	}
	for i := range sessions {
		u, ok := byName[sessions[i].Username]
		if !ok {
			continue
		}
		snap := a.usage.Snapshot(u, now)
		sessions[i].PeriodRxBytes = snap.RxBytes
		sessions[i].PeriodTxBytes = snap.TxBytes
		sessions[i].PeriodTotalBytes = snap.TotalBytes
		sessions[i].QuotaBytes = snap.QuotaBytes
		sessions[i].PeriodKey = snap.PeriodKey
	}
}

// settleUsage advances the durable usage ledger from live protocol counters,
// then applies the resulting charges to state.json and runs quota/balance
// enforcement. The ledger write happens inside usage.Settle first; if it
// fails, nothing durable can be charged against and enforcement waits for a
// ledger that persists.
func (a *App) settleUsage(sessions []session.VPNSession, now time.Time) {
	if a.usage == nil {
		return
	}
	if trusted, reason := a.usage.Trusted(); !trusted {
		if a.usage.WarnUntrusted(now) {
			a.appendEventC("error", "billing", "流量账本不可信，已停止记账与自动封禁/解封："+reason, "usage="+usagePath)
		}
		return
	}
	a.mu.Lock()
	users := append([]domain.User(nil), a.State.Users...)
	a.mu.Unlock()
	charges, livePeriods, err := a.usage.Settle(sessions, users, now)
	if err != nil {
		// Nothing durable to charge against: applying the cost now could be
		// lost or repeated after a restart. The next tick retries from the
		// in-memory ledger, and enforcement waits for a ledger that persists.
		return
	}
	a.applyUsageCharges(charges, livePeriods)
	a.enforceBilling(now)
}

// applyUsageCharges deducts the part of each period cost that has not been
// charged yet and records the new marker in the same state.json write, so the
// balance and the marker can never disagree. Markers for periods that no
// longer exist in the ledger are dropped in the same pass.
func (a *App) applyUsageCharges(charges map[string]usage.Charge, livePeriods map[string]bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := a.snapshotLocked()
	changed := false
	for i := range a.State.Users {
		u := &a.State.Users[i]
		if ch, ok := charges[u.Username]; ok {
			if pending := ch.CostCents - u.ChargedCents[ch.PeriodKey]; pending > 0 {
				u.BalanceCents -= pending
				if u.ChargedCents == nil {
					u.ChargedCents = make(map[string]int64)
				}
				u.ChargedCents[ch.PeriodKey] = ch.CostCents
				changed = true
			}
		}
		for key := range u.ChargedCents {
			if !livePeriods[key] {
				delete(u.ChargedCents, key)
				changed = true
			}
		}
	}
	if !changed {
		return
	}
	if err := a.saveLocked(); err != nil {
		a.State = snap
		logBillingWarn("usage charge save failed: " + err.Error())
	}
}

// setBillingEnabled toggles a user for quota/balance accounting. It uses the
// same config rewrite/session teardown path as a manual user change.
func (a *App) setBillingEnabled(username string, enable bool, reason, message string) {
	a.applyMu.Lock()
	defer a.applyMu.Unlock()

	a.mu.Lock()
	idx := -1
	for i := range a.State.Users {
		if a.State.Users[i].Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		a.mu.Unlock()
		return
	}
	u := &a.State.Users[idx]
	prevEnabled, prevReason := u.Enabled, u.DisabledReason
	if enable {
		if u.Enabled || (u.DisabledReason != "quota" && u.DisabledReason != "balance") {
			a.mu.Unlock()
			return
		}
		u.Enabled, u.DisabledReason = true, ""
	} else {
		if !u.Enabled {
			a.mu.Unlock()
			return
		}
		u.Enabled, u.DisabledReason = false, reason
	}
	if err := a.saveLocked(); err != nil {
		u.Enabled, u.DisabledReason = prevEnabled, prevReason
		a.mu.Unlock()
		return
	}
	st := a.State.Clone()
	l2tpAddr := u.L2TPAddress
	a.mu.Unlock()

	if err := a.applyUserFiles(st); err != nil {
		a.revertUserChange(func(s *domain.State) {
			for i := range s.Users {
				if s.Users[i].Username == username {
					s.Users[i].Enabled, s.Users[i].DisabledReason = prevEnabled, prevReason
					break
				}
			}
		})
		return
	}
	if enable {
		a.appendEvent("info", message)
		return
	}
	if err := terminateOpenVPNSessionsForUser(username); err == nil {
		a.appendEvent("info", "断开用户 "+username+" 的 OpenVPN 会话")
	}
	if n := terminateL2TPSessionsForAccount(username, l2tpAddr); n > 0 {
		a.appendEvent("info", fmt.Sprintf("断开用户 %s 的 %d 个 L2TP 会话", username, n))
	}
	a.appendEvent("warn", message)
}
func (a *App) enforceBilling(now time.Time) {
	if a.usage == nil {
		return
	}
	if trusted, _ := a.usage.Trusted(); !trusted {
		// An untrusted ledger shows every total as zero, which would lift
		// existing bans and invent none. Leave accounts exactly as they are.
		return
	}
	a.mu.Lock()
	users := append([]domain.User(nil), a.State.Users...)
	a.mu.Unlock()
	for _, u := range users {
		snap := a.usage.Snapshot(u, now)
		total := snap.TotalBytes
		reason := ""
		if u.QuotaBytes > 0 && total >= u.QuotaBytes {
			reason = "quota"
		}
		if reason == "" && u.PricePerGBCents > 0 && u.BalanceCents <= 0 && (total > 0 || u.DisabledReason == "balance") {
			reason = "balance"
		}
		if u.QuotaBytes > 0 {
			pct := float64(total) * 100 / float64(u.QuotaBytes)
			if pct >= 80 && total < u.QuotaBytes && !snap.Alerted80 {
				if a.usage.MarkAlert(snap.PeriodKey, u.Username, 80) {
					a.appendEvent("warn", fmt.Sprintf("用户 %s 流量已达配额 80%%：%s / %s", u.Username, domain.HumanBytes(total), domain.HumanBytes(u.QuotaBytes)))
				}
			}
			if total >= u.QuotaBytes && !snap.Alerted100 {
				if a.usage.MarkAlert(snap.PeriodKey, u.Username, 100) {
					a.appendEvent("warn", fmt.Sprintf("用户 %s 流量已用尽配额：%s / %s", u.Username, domain.HumanBytes(total), domain.HumanBytes(u.QuotaBytes)))
				}
			}
		}
		if reason != "" {
			if u.Enabled {
				msg := fmt.Sprintf("用户 %s 流量配额已用尽，自动停用", u.Username)
				if reason == "balance" {
					msg = fmt.Sprintf("用户 %s 预付费余额不足，自动停用", u.Username)
				}
				a.setBillingEnabled(u.Username, false, reason, msg)
			}
			continue
		}
		if !u.Enabled && (u.DisabledReason == "quota" || u.DisabledReason == "balance") {
			msg := fmt.Sprintf("用户 %s 新计费周期自动恢复", u.Username)
			if u.DisabledReason == "balance" {
				msg = fmt.Sprintf("用户 %s 余额恢复，自动重新启用", u.Username)
			}
			a.setBillingEnabled(u.Username, true, "", msg)
		}
	}
}

func (a *App) rechargeUser(username string, amountCents int64, note string) (domain.User, error) {
	if amountCents == 0 {
		return domain.User{}, api.BadRequest("billing.amount", "充值金额不能为 0")
	}
	if amountCents < -domain.MaxRechargeAbsCents || amountCents > domain.MaxRechargeAbsCents {
		return domain.User{}, api.BadRequest("billing.amount", "充值金额超出允许范围")
	}
	note = strings.TrimSpace(note)
	if len(note) > 200 {
		return domain.User{}, api.BadRequest("billing.note", "备注不能超过 200 字节")
	}
	if amountCents < 0 && note == "" {
		return domain.User{}, api.BadRequest("billing.note", "扣减余额需要填写备注")
	}

	a.applyMu.Lock()
	defer a.applyMu.Unlock()

	a.mu.Lock()
	idx := -1
	for i := range a.State.Users {
		if a.State.Users[i].Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		a.mu.Unlock()
		return domain.User{}, api.NotFound("user.not_found", "用户不存在")
	}
	u := &a.State.Users[idx]
	if u.BalanceCents+amountCents < 0 {
		a.mu.Unlock()
		return domain.User{}, api.Conflict("billing.insufficient_balance", "余额不足：不能扣减超过当前余额的金额")
	}
	prevEnabled, prevReason := u.Enabled, u.DisabledReason
	u.BalanceCents += amountCents
	reEnabled := false
	if amountCents > 0 && !u.Enabled && u.DisabledReason == "balance" {
		u.Enabled = true
		u.DisabledReason = ""
		reEnabled = true
	}
	if err := a.saveLocked(); err != nil {
		u.BalanceCents -= amountCents
		u.Enabled, u.DisabledReason = prevEnabled, prevReason
		a.mu.Unlock()
		return domain.User{}, api.AsInternal("billing.save", err)
	}
	st := a.State.Clone()
	out := u.Clone()
	a.mu.Unlock()

	if reEnabled {
		if err := a.applyUserFiles(st); err != nil {
			// 余额已经入账并落盘：只回滚「重新启用」，不退回充值金额——否则会和并发
			// 结算的扣费互相覆盖。下一次 enforceBilling 会再试着启用。
			a.revertUserChange(func(s *domain.State) {
				for i := range s.Users {
					if s.Users[i].Username == username {
						s.Users[i].Enabled, s.Users[i].DisabledReason = prevEnabled, prevReason
						break
					}
				}
			})
			return domain.User{}, api.Conflict("user.apply_files", "余额已入账（请勿重复充值），但重新启用用户时配置写入失败；修好配置后会自动重试启用")
		}
	}
	msg := fmt.Sprintf("管理员充值用户 %s：%+.2f 元", username, float64(amountCents)/100)
	if amountCents < 0 {
		msg = fmt.Sprintf("管理员扣减用户 %s：%+.2f 元", username, float64(amountCents)/100)
	}
	if note != "" {
		msg += "，备注：" + note
	}
	if reEnabled {
		msg += "，用户已重新启用"
	}
	a.appendEventC("info", "billing", msg, fmt.Sprintf("user=%s amount_cents=%d balance_cents=%d", username, amountCents, out.BalanceCents))
	return out, nil
}

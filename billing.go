package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	bytesPerGiB          = int64(1 << 30)
	maxQuotaBytes        = int64(1 << 50) // 1024 TiB
	maxBandwidthKbps     = 10_000_000
	maxPricePerGBCents   = int64(1_000_000_000) // 10,000,000 CNY per GiB
	maxRechargeAbsCents  = int64(100_000_000_000)
	usageCursorStaleSec  = int64(300)
	defaultBillingTZName = "Asia/Shanghai"
)

var usagePath = envOrDefault("ROUTER_VPN_USAGE", filepath.Join(filepath.Dir(statePath), "usage.json"))

func billingLocation() *time.Location {
	name := strings.TrimSpace(os.Getenv("ROUTER_VPN_BILLING_TZ"))
	if name == "" {
		name = defaultBillingTZName
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.Local
}

func billingTimezoneName() string {
	if loc := billingLocation(); loc != nil {
		return loc.String()
	}
	return defaultBillingTZName
}

func normalizeCycleMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "custom":
		return "custom"
	case "none", "package", "total", "forever":
		return "none"
	case "week", "weekly":
		return "week"
	case "quarter", "quarterly":
		return "quarter"
	case "year", "yearly", "annual":
		return "year"
	default:
		return "month"
	}
}

func validCycleDate(value string) bool {
	if len(value) != len("2006-01-02") {
		return false
	}
	_, err := time.ParseInLocation("2006-01-02", value, billingLocation())
	return err == nil
}

func billingToday() string {
	return time.Now().In(billingLocation()).Format("2006-01-02")
}

// billingPeriod returns the accounting bucket key and its [start, end) local
// interval. Natural periods use year:YYYY, quarter:YYYY-Qn, month:YYYY-MM,
// week:YYYY-Www (Monday-start ISO week) and custom:<start-date>; a one-off
// traffic package (cycle_mode=none) uses the permanent "total" bucket with no
// period boundary.
func billingPeriod(u User, now time.Time) (key string, start, end time.Time) {
	mode := normalizeCycleMode(u.CycleMode)
	if mode == "none" {
		return "total", time.Time{}, time.Time{}
	}
	loc := billingLocation()
	now = now.In(loc)
	if mode == "custom" && u.CycleDays > 0 {
		anchor, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(u.CycleAnchor), loc)
		if err == nil {
			if now.Before(anchor) {
				anchor = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
			}
			elapsedDays := int64(now.Sub(anchor).Hours() / 24)
			if elapsedDays < 0 {
				elapsedDays = 0
			}
			days := int64(u.CycleDays)
			idx := elapsedDays / days
			start = anchor.AddDate(0, 0, int(idx*days))
			end = start.AddDate(0, 0, u.CycleDays)
			return "custom:" + start.Format("2006-01-02"), start, end
		}
	}
	if mode == "year" {
		start = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, loc)
		end = start.AddDate(1, 0, 0)
		return fmt.Sprintf("year:%04d", now.Year()), start, end
	}
	if mode == "quarter" {
		q := (int(now.Month()) - 1) / 3 // 0..3, calendar quarter
		start = time.Date(now.Year(), time.Month(q*3+1), 1, 0, 0, 0, 0, loc)
		end = start.AddDate(0, 3, 0)
		return fmt.Sprintf("quarter:%04d-Q%d", now.Year(), q+1), start, end
	}
	if mode == "week" {
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		offset := (int(day.Weekday()) + 6) % 7 // Monday = 0
		start = day.AddDate(0, 0, -offset)
		end = start.AddDate(0, 0, 7)
		isoYear, isoWeek := start.ISOWeek()
		return fmt.Sprintf("week:%04d-W%02d", isoYear, isoWeek), start, end
	}
	start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	end = start.AddDate(0, 1, 0)
	return "month:" + start.Format("2006-01"), start, end
}

func usageCostCents(totalBytes, pricePerGBCents int64) int64 {
	if totalBytes <= 0 || pricePerGBCents <= 0 {
		return 0
	}
	q := totalBytes / bytesPerGiB
	r := totalBytes % bytesPerGiB
	cost := q * pricePerGBCents
	if r > 0 {
		cost += (r*pricePerGBCents + bytesPerGiB - 1) / bytesPerGiB
	}
	return cost
}

func humanBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GiB", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

type usageCursor struct {
	Rx       int64 `json:"rx"`
	Tx       int64 `json:"tx"`
	LastSeen int64 `json:"last_seen,omitempty"`
}

type usageRecord struct {
	RxBytes    int64  `json:"rx_bytes"`
	TxBytes    int64  `json:"tx_bytes"`
	CostCents  int64  `json:"cost_cents,omitempty"`
	Alerted80  bool   `json:"alerted_80,omitempty"`
	Alerted100 bool   `json:"alerted_100,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

type usageStore struct {
	Version int                                `json:"version"`
	Periods map[string]map[string]*usageRecord `json:"periods"`
	Cursors map[string]usageCursor             `json:"cursors"`
}

type UsageManager struct {
	mu    sync.Mutex
	path  string
	store usageStore
}

func loadUsageManager(path string) *UsageManager {
	m := &UsageManager{path: path}
	m.store = usageStore{
		Version: 1,
		Periods: make(map[string]map[string]*usageRecord),
		Cursors: make(map[string]usageCursor),
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return m
	}
	var st usageStore
	if err := json.Unmarshal(data, &st); err != nil {
		logBillingWarn("usage file read failed: " + err.Error())
		return m
	}
	if st.Periods == nil {
		st.Periods = make(map[string]map[string]*usageRecord)
	}
	if st.Cursors == nil {
		st.Cursors = make(map[string]usageCursor)
	}
	if st.Version == 0 {
		st.Version = 1
	}
	m.store = st
	return m
}

func logBillingWarn(msg string) {
	// Keep billing storage failures visible in the service journal without
	// making accounting failures crash the panel.
	fmt.Fprintf(os.Stderr, "billing warning: %s\n", msg)
}

func (m *UsageManager) saveLocked() error {
	if m.path == "" {
		return nil
	}
	data, err := json.Marshal(m.store)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0700); err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	_ = f.Sync()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(tmp, 0600)
	if err := os.Rename(tmp, m.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func usageCursorKey(s VPNSession) string {
	if s.Protocol == "wireguard" {
		// A WireGuard peer counter survives endpoint roaming; do not key it
		// by the remote socket so a handshake from a new port does not reset
		// the baseline.
		return strings.Join([]string{"wireguard", s.Username, s.TunnelIP}, "|")
	}
	return sessionKey(s)
}

func ensureUsageRecord(st *usageStore, periodKey, username string) *usageRecord {
	bucket := st.Periods[periodKey]
	if bucket == nil {
		bucket = make(map[string]*usageRecord)
		st.Periods[periodKey] = bucket
	}
	rec := bucket[username]
	if rec == nil {
		rec = &usageRecord{}
		bucket[username] = rec
	}
	return rec
}

type UsageSnapshot struct {
	PeriodKey    string  `json:"period_key"`
	PeriodStart  string  `json:"period_start"`
	PeriodEnd    string  `json:"period_end"`
	RxBytes      int64   `json:"rx_bytes"`
	TxBytes      int64   `json:"tx_bytes"`
	TotalBytes   int64   `json:"total_bytes"`
	CostCents    int64   `json:"cost_cents"`
	QuotaBytes   int64   `json:"quota_bytes"`
	QuotaPercent float64 `json:"quota_percent"`
	Alerted80    bool    `json:"alerted_80"`
	Alerted100   bool    `json:"alerted_100"`
}

func (m *UsageManager) snapshot(u User, now time.Time) UsageSnapshot {
	key, start, end := billingPeriod(u, now)
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.store.Periods[key][u.Username]
	s := UsageSnapshot{
		PeriodKey:  key,
		QuotaBytes: u.QuotaBytes,
	}
	if !start.IsZero() {
		s.PeriodStart = start.Format(time.RFC3339)
	}
	if !end.IsZero() {
		s.PeriodEnd = end.Format(time.RFC3339)
	}
	if rec != nil {
		s.RxBytes, s.TxBytes = rec.RxBytes, rec.TxBytes
		s.TotalBytes = rec.RxBytes + rec.TxBytes
		s.CostCents = rec.CostCents
		s.Alerted80, s.Alerted100 = rec.Alerted80, rec.Alerted100
	}
	if s.QuotaBytes > 0 {
		s.QuotaPercent = math.Min(100, float64(s.TotalBytes)*100/float64(s.QuotaBytes))
	}
	return s
}

func (m *UsageManager) markAlert(periodKey, username string, percent int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := ensureUsageRecord(&m.store, periodKey, username)
	changed := false
	if percent <= 80 && !rec.Alerted80 {
		rec.Alerted80 = true
		changed = true
	}
	if percent >= 100 && !rec.Alerted100 {
		rec.Alerted100 = true
		changed = true
	}
	if changed {
		_ = m.saveLocked()
	}
	return changed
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

func (a *App) usageView(u User, now time.Time) UserUsageView {
	snap := a.usage.snapshot(u, now)
	return UserUsageView{
		Username: u.Username, Enabled: u.Enabled, DisabledReason: u.DisabledReason,
		PeriodKey: snap.PeriodKey, PeriodStart: snap.PeriodStart, PeriodEnd: snap.PeriodEnd,
		RxBytes: snap.RxBytes, TxBytes: snap.TxBytes, TotalBytes: snap.TotalBytes,
		QuotaBytes: snap.QuotaBytes, QuotaPercent: snap.QuotaPercent,
		BalanceCents: u.BalanceCents, PricePerGBCents: u.PricePerGBCents,
		CycleMode: normalizeCycleMode(u.CycleMode), CycleDays: u.CycleDays, CycleAnchor: u.CycleAnchor,
		UploadKbps: u.UploadKbps, DownloadKbps: u.DownloadKbps, CostCents: snap.CostCents,
		BillingRuleID: u.BillingRuleID,
	}
}

func (a *App) handleUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if a.usage == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"timezone": billingTimezoneName(), "items": []UserUsageView{}})
		return
	}
	a.mu.Lock()
	users := append([]User(nil), a.State.Users...)
	a.mu.Unlock()
	now := time.Now()
	items := make([]UserUsageView, 0, len(users))
	for _, u := range users {
		items = append(items, a.usageView(u, now))
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Username < items[j].Username })
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"timezone": billingTimezoneName(), "now": now.In(billingLocation()).Format(time.RFC3339), "items": items,
	})
}

// enrichSessionUsage adds the account/period cumulative counters to the live
// connection rows so the UI can show both "this session" and "this period".
func (a *App) enrichSessionUsage(sessions []VPNSession, now time.Time) {
	if a.usage == nil {
		return
	}
	a.mu.Lock()
	users := append([]User(nil), a.State.Users...)
	a.mu.Unlock()
	byName := make(map[string]User, len(users))
	for _, u := range users {
		byName[u.Username] = u
	}
	for i := range sessions {
		u, ok := byName[sessions[i].Username]
		if !ok {
			continue
		}
		snap := a.usage.snapshot(u, now)
		sessions[i].PeriodRxBytes = snap.RxBytes
		sessions[i].PeriodTxBytes = snap.TxBytes
		sessions[i].PeriodTotalBytes = snap.TotalBytes
		sessions[i].QuotaBytes = snap.QuotaBytes
		sessions[i].PeriodKey = snap.PeriodKey
	}
}

// settleUsage advances the durable usage ledger from live protocol counters.
// It is called by the 2-second session watcher; deltas are non-negative and
// counter resets/new sessions simply rebaseline their cursor.
func (a *App) settleUsage(sessions []VPNSession, now time.Time) {
	if a.usage == nil {
		return
	}
	a.mu.Lock()
	users := append([]User(nil), a.State.Users...)
	a.mu.Unlock()
	byName := make(map[string]User, len(users))
	for _, u := range users {
		byName[u.Username] = u
	}
	balanceDeltas := make(map[string]int64)
	a.usage.mu.Lock()
	if a.usage.store.Periods == nil {
		a.usage.store.Periods = make(map[string]map[string]*usageRecord)
	}
	if a.usage.store.Cursors == nil {
		a.usage.store.Cursors = make(map[string]usageCursor)
	}
	seen := make(map[string]bool, len(sessions))
	dirty := false
	for i := range sessions {
		s := sessions[i]
		if !s.Online || s.Username == "" {
			continue
		}
		u, ok := byName[s.Username]
		if !ok {
			continue
		}
		key := usageCursorKey(s)
		seen[key] = true
		cur := usageCursor{Rx: s.BytesRx, Tx: s.BytesTx, LastSeen: now.Unix()}
		periodKey, _, _ := billingPeriod(u, now)
		rec := ensureUsageRecord(&a.usage.store, periodKey, u.Username)
		addBytes := func(dx, dy int64) {
			if dx <= 0 && dy <= 0 {
				return
			}
			if dx > 0 {
				rec.RxBytes += dx
			}
			if dy > 0 {
				rec.TxBytes += dy
			}
			rec.UpdatedAt = now.UTC().Format(time.RFC3339)
			if u.PricePerGBCents > 0 {
				total := rec.RxBytes + rec.TxBytes
				cost := usageCostCents(total, u.PricePerGBCents)
				if cost > rec.CostCents {
					delta := cost - rec.CostCents
					rec.CostCents = cost
					balanceDeltas[u.Username] += delta
				}
			}
			dirty = true
		}
		prev, exists := a.usage.store.Cursors[key]
		if !exists {
			// First sight of a live session: count everything it has already
			// transferred so the account period total can never be smaller
			// than the current connection's cumulative bytes — even when the
			// session predates the panel (or usage.json).
			a.usage.store.Cursors[key] = cur
			addBytes(cur.Rx, cur.Tx)
			dirty = true
		} else if cur.Rx < prev.Rx || cur.Tx < prev.Tx {
			// Counter reset/reconnect: rebaseline instead of negative usage.
			prev.Rx, prev.Tx, prev.LastSeen = cur.Rx, cur.Tx, now.Unix()
			a.usage.store.Cursors[key] = prev
			dirty = true
		} else {
			dx := cur.Rx - prev.Rx
			dy := cur.Tx - prev.Tx
			prev.LastSeen = now.Unix()
			if dx > 0 || dy > 0 {
				addBytes(dx, dy)
				prev.Rx, prev.Tx = cur.Rx, cur.Tx
				a.usage.store.Cursors[key] = prev
			} else {
				// Update LastSeen only in memory; avoid writing usage.json every
				// tick when there is no traffic.
				a.usage.store.Cursors[key] = prev
			}
		}
		// Heal ledgers written by older builds that only established a cursor
		// baseline on first sight: a period total must include the live
		// session, so top up any shortfall once (subsequent ticks are deltas).
		if rec.RxBytes < cur.Rx {
			addBytes(cur.Rx-rec.RxBytes, 0)
		}
		if rec.TxBytes < cur.Tx {
			addBytes(0, cur.Tx-rec.TxBytes)
		}
	}
	cutoff := now.Unix() - usageCursorStaleSec
	for key, c := range a.usage.store.Cursors {
		if !seen[key] && c.LastSeen > 0 && c.LastSeen < cutoff {
			delete(a.usage.store.Cursors, key)
			dirty = true
		}
	}
	if dirty {
		if err := a.usage.saveLocked(); err != nil {
			logBillingWarn("usage save failed: " + err.Error())
		}
	}
	a.usage.mu.Unlock()

	for username, cost := range balanceDeltas {
		if cost > 0 {
			a.addBalance(username, -cost)
		}
	}
	a.enforceBilling(now)
}

func (a *App) addBalance(username string, deltaCents int64) {
	if deltaCents == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := -1
	for i := range a.State.Users {
		if a.State.Users[i].Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	snap := a.snapshotLocked()
	a.State.Users[idx].BalanceCents += deltaCents
	if err := a.saveLocked(); err != nil {
		a.State = snap
	}
}

// setBillingEnabled toggles a user for quota/balance accounting. It uses the
// same config rewrite/session teardown path as a manual user change.
func (a *App) setBillingEnabled(username string, enable bool, reason, message string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := -1
	for i := range a.State.Users {
		if a.State.Users[i].Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	u := &a.State.Users[idx]
	if enable {
		if !u.Enabled && (u.DisabledReason == "quota" || u.DisabledReason == "balance") {
			snap := a.snapshotLocked()
			u.Enabled = true
			u.DisabledReason = ""
			if err := a.saveLocked(); err != nil {
				a.State = snap
				return
			}
			if err := a.applyUserFilesLocked(); err != nil {
				a.State = snap
				_ = a.saveLocked()
				return
			}
			a.appendEventLocked("info", message)
		}
		return
	}
	if !u.Enabled {
		return
	}
	snap := a.snapshotLocked()
	u.Enabled = false
	u.DisabledReason = reason
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return
	}
	if err := a.applyUserFilesLocked(); err != nil {
		a.State = snap
		_ = a.saveLocked()
		return
	}
	if err := terminateOpenVPNSessionsForUser(username); err == nil {
		a.appendEventLocked("info", "断开用户 "+username+" 的 OpenVPN 会话")
	}
	if u.L2TPAddress != "" {
		if n := terminateL2TPSessionsForPeer(u.L2TPAddress); n > 0 {
			a.appendEventLocked("info", fmt.Sprintf("断开用户 %s 的 %d 个 L2TP 会话", username, n))
		}
	}
	a.appendEventLocked("warn", message)
}

func (a *App) enforceBilling(now time.Time) {
	if a.usage == nil {
		return
	}
	a.mu.Lock()
	users := append([]User(nil), a.State.Users...)
	a.mu.Unlock()
	for _, u := range users {
		snap := a.usage.snapshot(u, now)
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
				if a.usage.markAlert(snap.PeriodKey, u.Username, 80) {
					a.appendEvent("warn", fmt.Sprintf("用户 %s 流量已达配额 80%%：%s / %s", u.Username, humanBytes(total), humanBytes(u.QuotaBytes)))
				}
			}
			if total >= u.QuotaBytes && !snap.Alerted100 {
				if a.usage.markAlert(snap.PeriodKey, u.Username, 100) {
					a.appendEvent("warn", fmt.Sprintf("用户 %s 流量已用尽配额：%s / %s", u.Username, humanBytes(total), humanBytes(u.QuotaBytes)))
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

func (a *App) rechargeUser(username string, amountCents int64, note string) (User, error) {
	if amountCents == 0 {
		return User{}, errors.New("充值金额不能为 0")
	}
	if amountCents < -maxRechargeAbsCents || amountCents > maxRechargeAbsCents {
		return User{}, errors.New("充值金额超出允许范围")
	}
	note = strings.TrimSpace(note)
	if len(note) > 200 {
		return User{}, errors.New("备注不能超过 200 字节")
	}
	if amountCents < 0 && note == "" {
		return User{}, errors.New("扣减余额需要填写备注")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := -1
	for i := range a.State.Users {
		if a.State.Users[i].Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		return User{}, errors.New("用户不存在")
	}
	snap := a.snapshotLocked()
	u := &a.State.Users[idx]
	if u.BalanceCents+amountCents < 0 {
		return User{}, errors.New("余额不足：不能扣减超过当前余额的金额")
	}
	u.BalanceCents += amountCents
	reEnabled := false
	if amountCents > 0 && !u.Enabled && u.DisabledReason == "balance" {
		u.Enabled = true
		u.DisabledReason = ""
		reEnabled = true
	}
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return User{}, err
	}
	if reEnabled {
		if err := a.applyUserFilesLocked(); err != nil {
			a.State = snap
			_ = a.saveLocked()
			return User{}, err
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
	a.appendEventLockedC("info", "billing", msg, fmt.Sprintf("user=%s amount_cents=%d balance_cents=%d", username, amountCents, u.BalanceCents))
	return *u, nil
}

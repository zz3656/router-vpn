package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"router-vpn/internal/store"
)

const (
	bytesPerGiB          = int64(1 << 30)
	maxQuotaBytes        = int64(1 << 50) // 1024 TiB
	maxBandwidthKbps     = 10_000_000
	maxPricePerGBCents   = int64(1_000_000_000) // 10,000,000 CNY per GiB
	maxRechargeAbsCents  = int64(100_000_000_000)
	usageCursorStaleSec  = int64(300)
	defaultBillingTZName = "Asia/Shanghai"

	// defaultUsageRetentionDays keeps about 18 months of closed periods, so a
	// yearly cycle still has its previous year available.
	defaultUsageRetentionDays = 550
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

// archivedUsage keeps the ledger rows of a deleted account. Without it a new
// account reusing the name would inherit the old traffic and could be banned
// the moment it connects.
type archivedUsage struct {
	Username  string      `json:"username"`
	DeletedAt string      `json:"deleted_at"`
	Record    usageRecord `json:"record"`
}

type usageStore struct {
	Version  int                                `json:"version"`
	Periods  map[string]map[string]*usageRecord `json:"periods"`
	Cursors  map[string]usageCursor             `json:"cursors"`
	Archived map[string][]archivedUsage         `json:"archived,omitempty"`
}

// usageSchemaVersion is the ledger format this build writes and understands.
// A ledger from a newer build is never reinterpreted — it is treated as
// untrusted instead.
const usageSchemaVersion = 2

// errLedgerUntrusted is returned by every write path while the ledger is in
// the safe state, so no code can accidentally publish an empty ledger over a
// broken one.
var errLedgerUntrusted = errors.New("流量账本不可信，已停止写入")

type UsageManager struct {
	mu    sync.Mutex
	path  string
	store usageStore

	untrusted       bool
	untrustedReason string
	lastWarnAt      time.Time
}

func newUsageStore() usageStore {
	return usageStore{
		Version:  usageSchemaVersion,
		Periods:  make(map[string]map[string]*usageRecord),
		Cursors:  make(map[string]usageCursor),
		Archived: make(map[string][]archivedUsage),
	}
}

// migrateUsageStore upgrades an on-disk ledger one version at a time and
// refuses versions it does not know.
func migrateUsageStore(st *usageStore) error {
	if st.Version == 0 {
		st.Version = 1 // written before the field existed
	}
	if st.Version > usageSchemaVersion {
		return fmt.Errorf("账本版本 %d 高于本程序支持的 %d", st.Version, usageSchemaVersion)
	}
	for st.Version < usageSchemaVersion {
		switch st.Version {
		case 1:
			// v2 adds the archived-records bucket for deleted accounts.
			if st.Archived == nil {
				st.Archived = make(map[string][]archivedUsage)
			}
			st.Version = 2
		default:
			return fmt.Errorf("缺少从账本版本 %d 升级的步骤", st.Version)
		}
	}
	return nil
}

// usageMarkerPath is the file that keeps the "ledger untrusted" state across
// restarts. Without it a corrupt ledger would look like a fresh install the
// next time the panel starts, and every quota ban would be lifted silently.
func usageMarkerPath(path string) string { return path + ".untrusted" }

type usageMarker struct {
	Reason     string `json:"reason"`
	DetectedAt string `json:"detected_at"`
}

func writeUsageMarker(path, reason string) {
	if path == "" {
		return
	}
	mk := usageMarker{Reason: reason, DetectedAt: time.Now().Format(time.RFC3339)}
	if err := store.WriteJSON(usageMarkerPath(path), mk, store.FilePerm); err != nil {
		logBillingWarn("usage marker write failed: " + err.Error())
	}
}

func removeUsageMarker(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(usageMarkerPath(path)); err != nil && !os.IsNotExist(err) {
		logBillingWarn("usage marker remove failed: " + err.Error())
	}
}

func (m *UsageManager) markUntrusted(reason string) {
	m.untrusted = true
	m.untrustedReason = reason
	logBillingWarn("usage ledger untrusted: " + reason)
}

// isTrusted reports whether the ledger may be used for accounting, plus the
// reason when it may not. An untrusted ledger stops settling, charging and
// enforcement: existing bans stay, no new ban is invented, and nothing is
// written over the broken file.
func (m *UsageManager) isTrusted() (bool, string) {
	if m == nil {
		return true, ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.untrusted, m.untrustedReason
}

// warnUntrusted throttles the "ledger untrusted" event to once an hour; the
// session watcher calls this every couple of seconds.
func (m *UsageManager) warnUntrusted(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.untrusted || now.Sub(m.lastWarnAt) < time.Hour {
		return false
	}
	m.lastWarnAt = now
	return true
}

func loadUsageManager(path string) *UsageManager {
	m := &UsageManager{path: path, store: newUsageStore()}
	if path == "" {
		return m
	}
	if _, err := os.Stat(usageMarkerPath(path)); err == nil {
		var mk usageMarker
		reason := ""
		if err := store.ReadJSON(usageMarkerPath(path), &mk); err == nil {
			reason = strings.TrimSpace(mk.Reason)
		}
		if reason == "" {
			reason = "存在未处理的账本不可信标记"
		}
		m.markUntrusted(reason)
		return m
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return m // first run: an empty ledger is the correct state
		}
		// Unreadable is not the same as absent. Starting from empty here would
		// lift every quota ban, so the ledger becomes untrusted instead.
		m.markUntrusted("读取账本失败：" + err.Error())
		writeUsageMarker(path, m.untrustedReason)
		return m
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		m.markUntrusted("账本文件不是 JSON 对象（可能被截断）")
		writeUsageMarker(path, m.untrustedReason)
		return m
	}
	var st usageStore
	if err := json.Unmarshal(trimmed, &st); err != nil {
		m.markUntrusted("账本文件解析失败：" + err.Error())
		writeUsageMarker(path, m.untrustedReason)
		return m
	}
	if err := migrateUsageStore(&st); err != nil {
		m.markUntrusted(err.Error())
		writeUsageMarker(path, m.untrustedReason)
		return m
	}
	if st.Periods == nil {
		st.Periods = make(map[string]map[string]*usageRecord)
	}
	if st.Cursors == nil {
		st.Cursors = make(map[string]usageCursor)
	}
	if st.Archived == nil {
		st.Archived = make(map[string][]archivedUsage)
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
	if m.untrusted {
		return errLedgerUntrusted
	}
	return store.WriteJSON(m.path, m.store, store.FilePerm)
}

// periodEndTime returns when a period key stops covering traffic. Keys whose
// length is not encoded (the "total" package bucket and custom cycles) and
// unparsable keys return false, so retention keeps them.
func periodEndTime(key string, loc *time.Location) (time.Time, bool) {
	switch {
	case key == "total":
		return time.Time{}, false
	case strings.HasPrefix(key, "month:"):
		start, err := time.ParseInLocation("2006-01", strings.TrimPrefix(key, "month:"), loc)
		if err != nil {
			return time.Time{}, false
		}
		return start.AddDate(0, 1, 0), true
	case strings.HasPrefix(key, "quarter:"):
		year, quarter, ok := parseTwoInts(strings.TrimPrefix(key, "quarter:"), "-Q")
		if !ok || quarter < 1 || quarter > 4 {
			return time.Time{}, false
		}
		start := time.Date(year, time.Month((quarter-1)*3+1), 1, 0, 0, 0, 0, loc)
		return start.AddDate(0, 3, 0), true
	case strings.HasPrefix(key, "year:"):
		year, err := strconv.Atoi(strings.TrimPrefix(key, "year:"))
		if err != nil {
			return time.Time{}, false
		}
		return time.Date(year+1, 1, 1, 0, 0, 0, 0, loc), true
	case strings.HasPrefix(key, "week:"):
		year, week, ok := parseTwoInts(strings.TrimPrefix(key, "week:"), "-W")
		if !ok || week < 1 || week > 53 {
			return time.Time{}, false
		}
		// January 4th is always in ISO week 1; walk back to its Monday.
		jan4 := time.Date(year, 1, 4, 0, 0, 0, 0, loc)
		monday := jan4.AddDate(0, 0, -((int(jan4.Weekday()) + 6) % 7))
		return monday.AddDate(0, 0, (week-1)*7+7), true
	default:
		// custom:<start-date> does not carry its cycle length.
		return time.Time{}, false
	}
}

func parseTwoInts(s, sep string) (int, int, bool) {
	left, right, ok := strings.Cut(s, sep)
	if !ok {
		return 0, 0, false
	}
	a, err1 := strconv.Atoi(left)
	b, err2 := strconv.Atoi(right)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return a, b, true
}

// usageRetentionDays is how long closed periods stay in the ledger. Zero or
// negative keeps everything.
func usageRetentionDays() int {
	if raw := strings.TrimSpace(os.Getenv("ROUTER_VPN_USAGE_RETENTION_DAYS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			return n
		}
	}
	return defaultUsageRetentionDays
}

// prunePeriodsLocked drops closed periods that are older than the retention
// window. It never touches the current period, the "total" package bucket or
// keys it cannot date, and returns how many buckets it removed.
func (m *UsageManager) prunePeriodsLocked(now time.Time) int {
	days := usageRetentionDays()
	if days <= 0 {
		return 0
	}
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	loc := billingLocation()
	removed := 0
	for key := range m.store.Periods {
		if end, ok := periodEndTime(key, loc); ok && end.Before(cutoff) {
			delete(m.store.Periods, key)
			removed++
		}
	}
	for key := range m.store.Archived {
		if end, ok := periodEndTime(key, loc); ok && end.Before(cutoff) {
			delete(m.store.Archived, key)
			removed++
		}
	}
	return removed
}

// livePeriodKeysLocked lists the period buckets still present in the ledger.
func (m *UsageManager) livePeriodKeysLocked() map[string]bool {
	keys := make(map[string]bool, len(m.store.Periods))
	for key := range m.store.Periods {
		keys[key] = true
	}
	return keys
}

// cursorBelongsTo matches a cursor key against a username. The key layout
// comes from sessionKey/usageCursorKey and must not change, or existing
// cursors would be treated as brand-new sessions and their whole counters
// counted again.
func cursorBelongsTo(key, username string) bool {
	parts := strings.Split(key, "|")
	if len(parts) < 2 {
		return false
	}
	switch parts[0] {
	case "openvpn", "l2tp":
		return len(parts) > 2 && parts[2] == username
	default:
		return parts[1] == username
	}
}

// archiveUser moves a deleted account's ledger rows into the archive and drops
// its cursors, so a new account with the same name starts from zero.
func (m *UsageManager) archiveUser(username string, at time.Time) {
	if m == nil || username == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.untrusted {
		return
	}
	changed := false
	stamp := at.UTC().Format(time.RFC3339)
	for period, bucket := range m.store.Periods {
		rec, ok := bucket[username]
		if !ok {
			continue
		}
		delete(bucket, username)
		if len(bucket) == 0 {
			delete(m.store.Periods, period)
		}
		m.store.Archived[period] = append(m.store.Archived[period], archivedUsage{
			Username: username, DeletedAt: stamp, Record: *rec,
		})
		changed = true
	}
	for key := range m.store.Cursors {
		if cursorBelongsTo(key, username) {
			delete(m.store.Cursors, key)
			changed = true
		}
	}
	if !changed {
		return
	}
	if err := m.saveLocked(); err != nil {
		logBillingWarn("usage archive save failed: " + err.Error())
	}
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
	if m.untrusted {
		return false
	}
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
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	if a.usage == nil {
		writeData(w, http.StatusOK, map[string]interface{}{
			"timezone": billingTimezoneName(), "ledger_trusted": true, "items": []UserUsageView{},
		})
		return
	}
	trusted, ledgerErr := a.usage.isTrusted()
	a.mu.Lock()
	users := append([]User(nil), a.State.Users...)
	a.mu.Unlock()
	now := time.Now()
	items := make([]UserUsageView, 0, len(users))
	for _, u := range users {
		items = append(items, a.usageView(u, now))
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Username < items[j].Username })
	resp := map[string]interface{}{
		"timezone": billingTimezoneName(), "now": now.In(billingLocation()).Format(time.RFC3339),
		"ledger_trusted": trusted, "items": items,
	}
	if !trusted {
		// Totals are unusable while the ledger is untrusted; say so instead of
		// showing zeros as if the accounts had no traffic.
		resp["ledger_error"] = ledgerErr
	}
	writeData(w, http.StatusOK, resp)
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

// usageCharge is the cost a period has accrued so far. usage.json records what
// is owed; state.json records what has been deducted (User.ChargedCents), so
// the difference is what still has to be applied.
type usageCharge struct {
	PeriodKey string
	CostCents int64
}

// settleUsage advances the durable usage ledger from live protocol counters.
// It is called by the 2-second session watcher; deltas are non-negative and
// counter resets/new sessions simply rebaseline their cursor.
//
// Ordering matters: the ledger is written first, then the charge is applied to
// state.json together with its "already charged" marker. A crash in between
// leaves the difference pending, and the next tick applies it exactly once.
func (a *App) settleUsage(sessions []VPNSession, now time.Time) {
	if a.usage == nil {
		return
	}
	if trusted, reason := a.usage.isTrusted(); !trusted {
		if a.usage.warnUntrusted(now) {
			a.appendEventC("error", "billing", "流量账本不可信，已停止记账与自动封禁/解封："+reason, "usage="+usagePath)
		}
		return
	}
	a.mu.Lock()
	users := append([]User(nil), a.State.Users...)
	a.mu.Unlock()
	byName := make(map[string]User, len(users))
	for _, u := range users {
		byName[u.Username] = u
	}
	charges := make(map[string]usageCharge)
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
				// The period cost only ever grows, so a price cut mid-period
				// never refunds an already applied charge.
				if cost := usageCostCents(rec.RxBytes+rec.TxBytes, u.PricePerGBCents); cost > rec.CostCents {
					rec.CostCents = cost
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
		if u.PricePerGBCents > 0 {
			charges[u.Username] = usageCharge{PeriodKey: periodKey, CostCents: rec.CostCents}
		}
	}
	cutoff := now.Unix() - usageCursorStaleSec
	for key, c := range a.usage.store.Cursors {
		if !seen[key] && c.LastSeen > 0 && c.LastSeen < cutoff {
			delete(a.usage.store.Cursors, key)
			dirty = true
		}
	}
	if a.usage.prunePeriodsLocked(now) > 0 {
		dirty = true
	}
	saveErr := error(nil)
	if dirty {
		saveErr = a.usage.saveLocked()
		if saveErr != nil {
			logBillingWarn("usage save failed: " + saveErr.Error())
		}
	}
	livePeriods := a.usage.livePeriodKeysLocked()
	a.usage.mu.Unlock()

	if saveErr != nil {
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
func (a *App) applyUsageCharges(charges map[string]usageCharge, livePeriods map[string]bool) {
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
	st := a.State.clone()
	l2tpAddr := u.L2TPAddress
	a.mu.Unlock()

	if err := a.applyUserFiles(st); err != nil {
		a.revertUserChange(func(s *State) {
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
	if trusted, _ := a.usage.isTrusted(); !trusted {
		// An untrusted ledger shows every total as zero, which would lift
		// existing bans and invent none. Leave accounts exactly as they are.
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
		return User{}, errBadRequest("billing.amount", "充值金额不能为 0")
	}
	if amountCents < -maxRechargeAbsCents || amountCents > maxRechargeAbsCents {
		return User{}, errBadRequest("billing.amount", "充值金额超出允许范围")
	}
	note = strings.TrimSpace(note)
	if len(note) > 200 {
		return User{}, errBadRequest("billing.note", "备注不能超过 200 字节")
	}
	if amountCents < 0 && note == "" {
		return User{}, errBadRequest("billing.note", "扣减余额需要填写备注")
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
		return User{}, errNotFound("user.not_found", "用户不存在")
	}
	u := &a.State.Users[idx]
	if u.BalanceCents+amountCents < 0 {
		a.mu.Unlock()
		return User{}, errConflict("billing.insufficient_balance", "余额不足：不能扣减超过当前余额的金额")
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
		return User{}, asInternal("billing.save", err)
	}
	st := a.State.clone()
	out := u.clone()
	a.mu.Unlock()

	if reEnabled {
		if err := a.applyUserFiles(st); err != nil {
			// 余额已经入账并落盘：只回滚「重新启用」，不退回充值金额——否则会和并发
			// 结算的扣费互相覆盖。下一次 enforceBilling 会再试着启用。
			a.revertUserChange(func(s *State) {
				for i := range s.Users {
					if s.Users[i].Username == username {
						s.Users[i].Enabled, s.Users[i].DisabledReason = prevEnabled, prevReason
						break
					}
				}
			})
			return User{}, errConflict("user.apply_files", "余额已入账（请勿重复充值），但重新启用用户时配置写入失败；修好配置后会自动重试启用")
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

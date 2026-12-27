// Package usage 负责流量账本的持久化与结算：按计费周期记录每个用户的收发
// 字节与费用，维护会话字节游标（跨重启不重复计数）、不可信账本的标记与恢复、
// 过期周期裁剪、删除账号归档，以及把在线会话计数推进成账本增量。
// 账本文件是 JSON（当前版本 2），写入采用原子替换；扣费与自动封禁/解封仍由
// app 层根据本包产出的费用与快照完成。
package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"router-vpn/internal/domain"
	"router-vpn/internal/session"
	"router-vpn/internal/store"
)

const (
	usageCursorStaleSec = int64(300)

	// defaultUsageRetentionDays keeps about 18 months of closed periods, so a
	// yearly cycle still has its previous year available.
	defaultUsageRetentionDays = 550
)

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

// SchemaVersion is the ledger format this build writes and understands.
// A ledger from a newer build is never reinterpreted — it is treated as
// untrusted instead.
const SchemaVersion = 2

// errLedgerUntrusted is returned by every write path while the ledger is in
// the safe state, so no code can accidentally publish an empty ledger over a
// broken one.
var errLedgerUntrusted = errors.New("流量账本不可信，已停止写入")

// Manager owns one usage ledger file and serializes all access to it.
type Manager struct {
	mu    sync.Mutex
	path  string
	store usageStore

	untrusted       bool
	untrustedReason string
	lastWarnAt      time.Time

	// frozen stops all writes to usage.json (set after importing a backup so
	// the restored ledger survives until the panel restarts).
	frozen bool
}

func newUsageStore() usageStore {
	return usageStore{
		Version:  SchemaVersion,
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
	if st.Version > SchemaVersion {
		return fmt.Errorf("账本版本 %d 高于本程序支持的 %d", st.Version, SchemaVersion)
	}
	for st.Version < SchemaVersion {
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

// MarkerPath returns the path of the file that persists the untrusted state.
func MarkerPath(path string) string { return usageMarkerPath(path) }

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

// RemoveMarker clears the untrusted marker after a successful restore/reset.
func RemoveMarker(path string) { removeUsageMarker(path) }

func (m *Manager) markUntrusted(reason string) {
	m.untrusted = true
	m.untrustedReason = reason
	logBillingWarn("usage ledger untrusted: " + reason)
}

// Trusted reports whether the ledger may be used for accounting, plus the
// reason when it may not. An untrusted ledger stops settling, charging and
// enforcement: existing bans stay, no new ban is invented, and nothing is
// written over the broken file.
func (m *Manager) Trusted() (bool, string) {
	if m == nil {
		return true, ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.untrusted, m.untrustedReason
}

// WarnUntrusted throttles the "ledger untrusted" event to once an hour; the
// session watcher calls this every couple of seconds.
func (m *Manager) WarnUntrusted(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.untrusted || now.Sub(m.lastWarnAt) < time.Hour {
		return false
	}
	m.lastWarnAt = now
	return true
}

// New returns an empty, trusted manager bound to path. It does not touch disk;
// call Save to write the empty ledger.
func New(path string) *Manager {
	return &Manager{path: path, store: newUsageStore()}
}

// Load reads and migrates the ledger at path. A missing file is a fresh
// ledger; anything unreadable, malformed, or from a newer build becomes
// untrusted and leaves a marker file so a restart cannot silently reset it.
func Load(path string) *Manager {
	m := New(path)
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

func (m *Manager) saveLocked() error {
	if m.path == "" || m.frozen {
		return nil
	}
	if m.untrusted {
		return errLedgerUntrusted
	}
	return store.WriteJSON(m.path, m.store, store.FilePerm)
}

// Freeze stops all further ledger writes; used after a backup import.
func (m *Manager) Freeze() {
	m.mu.Lock()
	m.frozen = true
	m.mu.Unlock()
}

// Unfreeze re-enables ledger writes (rollback after a failed import).
func (m *Manager) Unfreeze() {
	m.mu.Lock()
	m.frozen = false
	m.mu.Unlock()
}

// Save writes the current in-memory ledger to disk under the manager lock.
func (m *Manager) Save() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveLocked()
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
func (m *Manager) prunePeriodsLocked(now time.Time) int {
	days := usageRetentionDays()
	if days <= 0 {
		return 0
	}
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	loc := domain.BillingLocation()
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
func (m *Manager) livePeriodKeysLocked() map[string]bool {
	keys := make(map[string]bool, len(m.store.Periods))
	for key := range m.store.Periods {
		keys[key] = true
	}
	return keys
}

// cursorBelongsTo matches a cursor key against a username. The key layout
// comes from session.Key/usageCursorKey and must not change, or existing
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

// ArchiveUser moves a deleted account's ledger rows into the archive and drops
// its cursors, so a new account with the same name starts from zero.
func (m *Manager) ArchiveUser(username string, at time.Time) {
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

func usageCursorKey(s session.VPNSession) string {
	if s.Protocol == "wireguard" {
		// A WireGuard peer counter survives endpoint roaming; do not key it
		// by the remote socket so a handshake from a new port does not reset
		// the baseline.
		return strings.Join([]string{"wireguard", s.Username, s.TunnelIP}, "|")
	}
	return session.Key(s)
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

// Snapshot is a user's usage view for the current billing period.
type Snapshot struct {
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

// Snapshot returns the ledger totals for the user's current billing period.
func (m *Manager) Snapshot(u domain.User, now time.Time) Snapshot {
	key, start, end := domain.BillingPeriod(u, now)
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.store.Periods[key][u.Username]
	s := Snapshot{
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

// MarkAlert records that a quota alert has been emitted for the period so the
// same threshold is not announced again.
func (m *Manager) MarkAlert(periodKey, username string, percent int) bool {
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

// Charge is the cost a period has accrued so far. usage.json records what is
// owed; state.json records what has been deducted (User.ChargedCents), so the
// difference is what still has to be applied.
type Charge struct {
	PeriodKey string
	CostCents int64
}

// Settle advances the durable usage ledger from live protocol counters.
// It is called by the 2-second session watcher; deltas are non-negative and
// counter resets/new sessions simply rebaseline their cursor.
//
// Ordering matters: the ledger is written first, then the caller applies the
// returned charge to state.json together with its "already charged" marker.
// A crash in between leaves the difference pending, and the next tick applies
// it exactly once. When the ledger cannot be saved, the error is returned and
// the caller must not charge against it.
func (m *Manager) Settle(sessions []session.VPNSession, users []domain.User, now time.Time) (map[string]Charge, map[string]bool, error) {
	byName := make(map[string]domain.User, len(users))
	for _, u := range users {
		byName[u.Username] = u
	}
	charges := make(map[string]Charge)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.untrusted {
		return nil, nil, errLedgerUntrusted
	}
	if m.store.Periods == nil {
		m.store.Periods = make(map[string]map[string]*usageRecord)
	}
	if m.store.Cursors == nil {
		m.store.Cursors = make(map[string]usageCursor)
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
		periodKey, _, _ := domain.BillingPeriod(u, now)
		rec := ensureUsageRecord(&m.store, periodKey, u.Username)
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
				if cost := domain.UsageCostCents(rec.RxBytes+rec.TxBytes, u.PricePerGBCents); cost > rec.CostCents {
					rec.CostCents = cost
				}
			}
			dirty = true
		}
		prev, exists := m.store.Cursors[key]
		if !exists {
			// First sight of a live session: count everything it has already
			// transferred so the account period total can never be smaller
			// than the current connection's cumulative bytes — even when the
			// session predates the panel (or usage.json).
			m.store.Cursors[key] = cur
			addBytes(cur.Rx, cur.Tx)
			dirty = true
		} else if cur.Rx < prev.Rx || cur.Tx < prev.Tx {
			// Counter reset/reconnect: rebaseline instead of negative usage.
			prev.Rx, prev.Tx, prev.LastSeen = cur.Rx, cur.Tx, now.Unix()
			m.store.Cursors[key] = prev
			dirty = true
		} else {
			dx := cur.Rx - prev.Rx
			dy := cur.Tx - prev.Tx
			prev.LastSeen = now.Unix()
			if dx > 0 || dy > 0 {
				addBytes(dx, dy)
				prev.Rx, prev.Tx = cur.Rx, cur.Tx
				m.store.Cursors[key] = prev
			} else {
				// Update LastSeen only in memory; avoid writing usage.json every
				// tick when there is no traffic.
				m.store.Cursors[key] = prev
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
			charges[u.Username] = Charge{PeriodKey: periodKey, CostCents: rec.CostCents}
		}
	}
	cutoff := now.Unix() - usageCursorStaleSec
	for key, c := range m.store.Cursors {
		if !seen[key] && c.LastSeen > 0 && c.LastSeen < cutoff {
			delete(m.store.Cursors, key)
			dirty = true
		}
	}
	if m.prunePeriodsLocked(now) > 0 {
		dirty = true
	}
	saveErr := error(nil)
	if dirty {
		saveErr = m.saveLocked()
		if saveErr != nil {
			logBillingWarn("usage save failed: " + saveErr.Error())
		}
	}
	livePeriods := m.livePeriodKeysLocked()
	if saveErr != nil {
		return charges, livePeriods, saveErr
	}
	return charges, livePeriods, nil
}

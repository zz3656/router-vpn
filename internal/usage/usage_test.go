package usage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/domain"
	"router-vpn/internal/session"
)

func TestUnreadableAndNewerLedgersAreUntrusted(t *testing.T) {
	dir := t.TempDir()
	// A directory in place of the ledger is unreadable, which must not be
	// mistaken for "no ledger yet".
	unreadable := filepath.Join(dir, "usage-dir")
	if err := os.Mkdir(unreadable, 0700); err != nil {
		t.Fatal(err)
	}
	if m := Load(unreadable); func() bool { ok, _ := m.Trusted(); return ok }() {
		t.Fatal("an unreadable ledger must be untrusted")
	}

	newer := filepath.Join(dir, "usage.json")
	body := `{"version":99,"periods":{},"cursors":{}}`
	if err := os.WriteFile(newer, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	m := Load(newer)
	if ok, reason := m.Trusted(); ok {
		t.Fatal("a ledger from a newer build must be untrusted")
	} else if !strings.Contains(reason, "99") {
		t.Fatalf("reason should name the version: %q", reason)
	}
	if got, err := os.ReadFile(newer); err != nil || string(got) != body {
		t.Fatalf("newer ledger was modified: %q %v", got, err)
	}

	// The marker keeps the state across restarts even after the broken file is
	// gone, so a restart cannot silently start from an empty ledger.
	if err := os.Remove(newer); err != nil {
		t.Fatal(err)
	}
	if ok, _ := Load(newer).Trusted(); ok {
		t.Fatal("an unhandled marker must keep the ledger untrusted")
	}
}

func TestLedgerV1MigratesToV2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	legacy := `{"version":1,"periods":{"month:2026-12":{"u":{"rx_bytes":10,"tx_bytes":20}}},"cursors":{}}`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	m := Load(path)
	if ok, reason := m.Trusted(); !ok {
		t.Fatalf("a v1 ledger must migrate, got %q", reason)
	}
	if m.store.Version != SchemaVersion {
		t.Fatalf("version = %d, want %d", m.store.Version, SchemaVersion)
	}
	if m.store.Archived == nil {
		t.Fatal("v2 must initialise the archive bucket")
	}
	rec := m.store.Periods["month:2026-12"]["u"]
	if rec == nil || rec.RxBytes != 10 || rec.TxBytes != 20 {
		t.Fatalf("migration lost data: %+v", rec)
	}
}

func TestPeriodEndTimeAndRetention(t *testing.T) {
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	loc, _ := time.LoadLocation("Asia/Shanghai")
	cases := []struct {
		key  string
		want time.Time
		ok   bool
	}{
		{"month:2026-12", time.Date(2027, 1, 1, 0, 0, 0, 0, loc), true},
		{"quarter:2026-Q4", time.Date(2027, 1, 1, 0, 0, 0, 0, loc), true},
		{"year:2026", time.Date(2027, 1, 1, 0, 0, 0, 0, loc), true},
		{"week:2026-W52", time.Date(2026, 12, 28, 0, 0, 0, 0, loc), true},
		{"total", time.Time{}, false},
		{"custom:2020-01-01", time.Time{}, false},
		{"month:garbage", time.Time{}, false},
	}
	for _, c := range cases {
		got, ok := periodEndTime(c.key, loc)
		if ok != c.ok || (ok && !got.Equal(c.want)) {
			t.Errorf("periodEndTime(%q) = %v %v, want %v %v", c.key, got, ok, c.want, c.ok)
		}
	}

	m := &Manager{path: filepath.Join(t.TempDir(), "usage.json"), store: newUsageStore()}
	row := map[string]*usageRecord{"u": {RxBytes: 1}}
	m.store.Periods["month:2020-01"] = row
	m.store.Periods["month:2026-12"] = row
	m.store.Periods["total"] = row
	m.store.Periods["custom:2020-01-01"] = row
	m.store.Archived["month:2019-01"] = []archivedUsage{{Username: "u"}}
	m.store.Archived["month:2026-12"] = []archivedUsage{{Username: "u"}}

	if removed := m.prunePeriodsLocked(time.Date(2026, 12, 26, 0, 0, 0, 0, loc)); removed != 2 {
		t.Fatalf("pruned %d buckets, want 2", removed)
	}
	if _, ok := m.store.Periods["month:2020-01"]; ok {
		t.Error("closed period older than the retention window survived")
	}
	for _, keep := range []string{"month:2026-12", "total", "custom:2020-01-01"} {
		if _, ok := m.store.Periods[keep]; !ok {
			t.Errorf("period %q must be kept", keep)
		}
	}
	if _, ok := m.store.Archived["month:2019-01"]; ok {
		t.Error("old archive bucket survived")
	}
	if _, ok := m.store.Archived["month:2026-12"]; !ok {
		t.Error("current archive bucket was pruned")
	}

	// Retention can be switched off entirely.
	t.Setenv("ROUTER_VPN_USAGE_RETENTION_DAYS", "0")
	m.store.Periods["month:2020-01"] = row
	if removed := m.prunePeriodsLocked(time.Date(2026, 12, 26, 0, 0, 0, 0, loc)); removed != 0 {
		t.Fatalf("retention 0 pruned %d buckets", removed)
	}
}

func TestCursorOwnershipMatchesSessionKeyLayout(t *testing.T) {
	cases := []struct {
		key, user string
		want      bool
	}{
		{"openvpn|c1|alice|10.8.0.2|1.2.3.4:1194|2026-12-26 10:00:00", "alice", true},
		{"openvpn|c1|alice|10.8.0.2|1.2.3.4:1194|2026-12-26 10:00:00", "bob", false},
		{"l2tp|ppp0|alice|10.77.0.2|2026-12-26 10:00:00", "alice", true},
		{"wireguard|alice|10.66.0.2", "alice", true},
		{"wireguard|bob|10.66.0.3", "alice", false},
		{"garbage", "alice", false},
	}
	for _, c := range cases {
		if got := cursorBelongsTo(c.key, c.user); got != c.want {
			t.Errorf("cursorBelongsTo(%q, %q) = %v, want %v", c.key, c.user, got, c.want)
		}
	}
	// The real key builders must agree with the matcher.
	live := session.VPNSession{Protocol: "openvpn", ClientID: "c1", Username: "alice", TunnelIP: "10.8.0.2", Since: "s", Online: true}
	if !cursorBelongsTo(usageCursorKey(live), "alice") {
		t.Error("openvpn session key not recognised")
	}
	wg := session.VPNSession{Protocol: "wireguard", Username: "alice", TunnelIP: "10.66.0.2", Online: true}
	if !cursorBelongsTo(usageCursorKey(wg), "alice") {
		t.Error("wireguard session key not recognised")
	}
}

func TestArchiveUserMovesRowsAndDropsCursors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	m := New(path)
	m.mu.Lock()
	rec := ensureUsageRecord(&m.store, "month:2026-12", "gone")
	rec.RxBytes, rec.TxBytes = 700, 300
	m.store.Cursors["openvpn|c1|gone|10.8.0.2|1.2.3.4:1194|2026-12-26 10:00:00"] = usageCursor{Rx: 700, Tx: 300}
	m.store.Cursors["openvpn|c1|alice|10.8.0.2|1.2.3.4:1194|2026-12-26 10:00:00"] = usageCursor{Rx: 1, Tx: 1}
	m.mu.Unlock()

	at := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	m.ArchiveUser("gone", at)

	if _, ok := m.store.Periods["month:2026-12"]["gone"]; ok {
		t.Fatal("deleted account still has live ledger rows")
	}
	archived := m.store.Archived["month:2026-12"]
	if len(archived) != 1 || archived[0].Username != "gone" || archived[0].Record.RxBytes != 700 || archived[0].DeletedAt != at.Format(time.RFC3339) {
		t.Fatalf("archive = %+v", archived)
	}
	for key := range m.store.Cursors {
		if cursorBelongsTo(key, "gone") {
			t.Fatalf("cursor of a deleted account survived: %q", key)
		}
		if !cursorBelongsTo(key, "alice") {
			t.Fatalf("unrelated cursor was dropped: %q", key)
		}
	}
	// The archive is durable.
	reloaded := Load(path)
	if len(reloaded.store.Archived["month:2026-12"]) != 1 {
		t.Fatalf("archive not persisted: %+v", reloaded.store.Archived)
	}
}

func TestSettleHealsShortLedger(t *testing.T) {
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	path := filepath.Join(t.TempDir(), "usage.json")
	m := New(path)
	now := time.Now()
	users := []domain.User{{Username: "live", Enabled: true}}
	sess := session.VPNSession{
		Protocol: "openvpn", ClientID: "c1", Username: "live", TunnelIP: "10.8.0.2",
		Since: "2026-12-21 17:00:00", BytesRx: 123456, BytesTx: 654321, Online: true,
	}
	if _, _, err := m.Settle([]session.VPNSession{sess}, users, now); err != nil {
		t.Fatal(err)
	}
	if snap := m.Snapshot(users[0], now); snap.RxBytes != 123456 || snap.TxBytes != 654321 {
		t.Fatalf("initial session usage = %+v", snap)
	}

	// Simulate an older ledger that stored only a small baseline: the next
	// tick heals the shortfall once so the period covers the live session.
	m.mu.Lock()
	periodKey, _, _ := domain.BillingPeriod(users[0], now.Add(2*time.Second))
	rec := ensureUsageRecord(&m.store, periodKey, "live")
	rec.RxBytes, rec.TxBytes = 10, 20
	m.mu.Unlock()
	if _, _, err := m.Settle([]session.VPNSession{sess}, users, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if healed := m.Snapshot(users[0], now.Add(2*time.Second)); healed.RxBytes != 123456 || healed.TxBytes != 654321 {
		t.Fatalf("short ledger not healed: %+v", healed)
	}
}

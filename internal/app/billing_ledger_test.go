package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"router-vpn/internal/session"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/domain"
)

// newLedgerApp builds an App whose data files all live in dir.
func newLedgerApp(t *testing.T, dir string, users ...domain.User) *App {
	t.Helper()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(dir, "state.json")
	eventsPath = filepath.Join(dir, "events.json")
	t.Cleanup(func() { statePath, eventsPath = oldState, oldEvents })
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	a := &App{State: domain.State{Schema: 11, Users: users}, skipApplyFiles: true}
	a.usage = loadUsageManager(filepath.Join(dir, "usage.json"))
	return a
}

func liveSession(username string, rx, tx int64, since string) session.VPNSession {
	return session.VPNSession{
		Protocol: "openvpn", ClientID: "c1", Username: username, TunnelIP: "10.8.0.2",
		Since: since, BytesRx: rx, BytesTx: tx, Online: true,
	}
}

func TestCorruptLedgerDoesNotLiftBans(t *testing.T) {
	dir := t.TempDir()
	usageFile := filepath.Join(dir, "usage.json")
	broken := []byte(`{"version":2,"periods":{"month:2026-12":{"banned":{"rx_b`)
	if err := os.WriteFile(usageFile, broken, 0600); err != nil {
		t.Fatal(err)
	}
	a := newLedgerApp(t, dir, domain.User{
		Username: "banned", Password: "pass1234", Enabled: false,
		DisabledReason: "quota", QuotaBytes: 1000,
	})
	if trusted, _ := a.usage.isTrusted(); trusted {
		t.Fatal("a truncated ledger must not be trusted")
	}
	if _, err := os.Stat(usageMarkerPath(usageFile)); err != nil {
		t.Fatalf("untrusted marker missing: %v", err)
	}

	now := time.Now()
	a.settleUsage([]session.VPNSession{liveSession("banned", 5000, 5000, "2026-12-26 10:00:00")}, now)
	a.enforceBilling(now)

	u := a.State.Users[0]
	if u.Enabled || u.DisabledReason != "quota" {
		t.Fatalf("corrupt ledger changed the ban: enabled=%v reason=%q", u.Enabled, u.DisabledReason)
	}
	after, err := os.ReadFile(usageFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(broken) {
		t.Fatalf("untrusted ledger was overwritten: %q", after)
	}
	found := false
	for _, e := range a.events {
		if e.Level == "error" && strings.Contains(e.Message, "账本不可信") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no error event recorded for the untrusted ledger: %+v", a.events)
	}
}

func TestUnreadableAndNewerLedgersAreUntrusted(t *testing.T) {
	dir := t.TempDir()
	// A directory in place of the ledger is unreadable, which must not be
	// mistaken for "no ledger yet".
	unreadable := filepath.Join(dir, "usage-dir")
	if err := os.Mkdir(unreadable, 0700); err != nil {
		t.Fatal(err)
	}
	if m := loadUsageManager(unreadable); func() bool { ok, _ := m.isTrusted(); return ok }() {
		t.Fatal("an unreadable ledger must be untrusted")
	}

	newer := filepath.Join(dir, "usage.json")
	body := `{"version":99,"periods":{},"cursors":{}}`
	if err := os.WriteFile(newer, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	m := loadUsageManager(newer)
	if ok, reason := m.isTrusted(); ok {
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
	if ok, _ := loadUsageManager(newer).isTrusted(); ok {
		t.Fatal("an unhandled marker must keep the ledger untrusted")
	}
}

func TestLedgerV1MigratesToV2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	legacy := `{"version":1,"periods":{"month:2026-12":{"u":{"rx_bytes":10,"tx_bytes":20}}},"cursors":{}}`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	m := loadUsageManager(path)
	if ok, reason := m.isTrusted(); !ok {
		t.Fatalf("a v1 ledger must migrate, got %q", reason)
	}
	if m.store.Version != usageSchemaVersion {
		t.Fatalf("version = %d, want %d", m.store.Version, usageSchemaVersion)
	}
	if m.store.Archived == nil {
		t.Fatal("v2 must initialise the archive bucket")
	}
	rec := m.store.Periods["month:2026-12"]["u"]
	if rec == nil || rec.RxBytes != 10 || rec.TxBytes != 20 {
		t.Fatalf("migration lost data: %+v", rec)
	}
}

func TestChargeIsIdempotentWhenStateSaveFails(t *testing.T) {
	dir := t.TempDir()
	a := newLedgerApp(t, dir, domain.User{
		Username: "alice", Password: "pass1234", Enabled: true,
		PricePerGBCents: 100, BalanceCents: 1000,
	})
	now := time.Now()
	sess := liveSession("alice", 0, 0, "2026-12-26 10:00:00")

	// 1 GiB at 100 cents/GiB.
	sess.BytesRx = domain.BytesPerGiB
	a.settleUsage([]session.VPNSession{sess}, now)
	if got := a.State.Users[0].BalanceCents; got != 900 {
		t.Fatalf("balance after 1 GiB = %d, want 900", got)
	}
	periodKey, _, _ := domain.BillingPeriod(a.State.Users[0], now)
	if got := a.State.Users[0].ChargedCents[periodKey]; got != 100 {
		t.Fatalf("charged marker = %d, want 100", got)
	}

	// Make state.json unwritable: its parent directory is a regular file, so
	// the atomic write cannot create its temp file.
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	good := statePath
	statePath = filepath.Join(blocker, "state.json")

	// 2 GiB: the ledger records the higher cost, the charge cannot be applied.
	sess.BytesRx = 2 * domain.BytesPerGiB
	a.settleUsage([]session.VPNSession{sess}, now.Add(2*time.Second))
	if got := a.State.Users[0].BalanceCents; got != 900 {
		t.Fatalf("balance after a failed state save = %d, want 900", got)
	}
	if got := a.State.Users[0].ChargedCents[periodKey]; got != 100 {
		t.Fatalf("marker moved without a durable write: %d", got)
	}

	// Repair the path and settle again with unchanged counters: the pending
	// 100 cents is applied exactly once, and a further tick adds nothing.
	statePath = good
	a.settleUsage([]session.VPNSession{sess}, now.Add(4*time.Second))
	a.settleUsage([]session.VPNSession{sess}, now.Add(6*time.Second))
	if got := a.State.Users[0].BalanceCents; got != 800 {
		t.Fatalf("balance after retry = %d, want 800", got)
	}
	if got := a.State.Users[0].ChargedCents[periodKey]; got != 200 {
		t.Fatalf("marker after retry = %d, want 200", got)
	}
}

func TestChargeSurvivesRestartWithoutDoubleCharging(t *testing.T) {
	dir := t.TempDir()
	a := newLedgerApp(t, dir, domain.User{
		Username: "alice", Password: "pass1234", Enabled: true,
		PricePerGBCents: 100, BalanceCents: 1000,
	})
	now := time.Now()
	sess := liveSession("alice", domain.BytesPerGiB, 0, "2026-12-26 10:00:00")
	a.settleUsage([]session.VPNSession{sess}, now)
	if got := a.State.Users[0].BalanceCents; got != 900 {
		t.Fatalf("balance = %d, want 900", got)
	}

	// Restart: state and ledger both come back from disk.
	data, err := decodeStateFile()
	if err != nil {
		t.Fatal(err)
	}
	var st domain.State
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	b := &App{State: st, skipApplyFiles: true}
	b.usage = loadUsageManager(filepath.Join(dir, "usage.json"))
	b.settleUsage([]session.VPNSession{sess}, now.Add(2*time.Second))
	if got := b.State.Users[0].BalanceCents; got != 900 {
		t.Fatalf("restart double charged: balance = %d, want 900", got)
	}
}

func TestChargedMarkersForRemovedPeriodsArePruned(t *testing.T) {
	dir := t.TempDir()
	a := newLedgerApp(t, dir, domain.User{
		Username: "alice", Password: "pass1234", Enabled: true,
		PricePerGBCents: 100, BalanceCents: 1000,
		ChargedCents: map[string]int64{"month:2020-01": 500},
	})
	a.settleUsage(nil, time.Now())
	if len(a.State.Users[0].ChargedCents) != 0 {
		t.Fatalf("stale markers kept: %+v", a.State.Users[0].ChargedCents)
	}
	if got := a.State.Users[0].BalanceCents; got != 1000 {
		t.Fatalf("pruning markers must not move money: balance = %d", got)
	}
}

func TestDeletingUserArchivesLedgerAndFreesTheName(t *testing.T) {
	dir := t.TempDir()
	a := newLedgerApp(t, dir, domain.User{
		Username: "gone", Password: "pass1234", Enabled: true, QuotaBytes: 1 << 40,
	})
	now := time.Now()
	a.settleUsage([]session.VPNSession{liveSession("gone", 700, 300, "2026-12-26 10:00:00")}, now)
	periodKey, _, _ := domain.BillingPeriod(a.State.Users[0], now)
	if rec := a.usage.store.Periods[periodKey]["gone"]; rec == nil || rec.RxBytes != 700 {
		t.Fatalf("setup did not record usage: %+v", rec)
	}
	if err := a.removeUser("gone"); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.usage.store.Periods[periodKey]["gone"]; ok {
		t.Fatal("deleted account still has live ledger rows")
	}
	archived := a.usage.store.Archived[periodKey]
	if len(archived) != 1 || archived[0].Username != "gone" || archived[0].Record.RxBytes != 700 {
		t.Fatalf("archive = %+v", archived)
	}
	for key := range a.usage.store.Cursors {
		if cursorBelongsTo(key, "gone") {
			t.Fatalf("cursor of a deleted account survived: %q", key)
		}
	}

	// A new account with the same name starts from zero instead of inheriting
	// the old traffic (and an instant quota ban).
	a.State.Users = []domain.User{{Username: "gone", Password: "pass1234", Enabled: true, QuotaBytes: 1 << 40}}
	a.settleUsage([]session.VPNSession{liveSession("gone", 100, 0, "2026-12-26 11:00:00")}, now.Add(time.Minute))
	snap := a.usage.snapshot(a.State.Users[0], now.Add(time.Minute))
	if snap.TotalBytes != 100 {
		t.Fatalf("recreated account inherited history: %+v", snap)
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

	m := &UsageManager{path: filepath.Join(t.TempDir(), "usage.json"), store: newUsageStore()}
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
	if !cursorBelongsTo(usageCursorKey(liveSession("alice", 0, 0, "s")), "alice") {
		t.Error("openvpn session key not recognised")
	}
	wg := session.VPNSession{Protocol: "wireguard", Username: "alice", TunnelIP: "10.66.0.2", Online: true}
	if !cursorBelongsTo(usageCursorKey(wg), "alice") {
		t.Error("wireguard session key not recognised")
	}
}

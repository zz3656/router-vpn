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
	"router-vpn/internal/usage"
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
	a.usage = usage.Load(filepath.Join(dir, "usage.json"))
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
	if trusted, _ := a.usage.Trusted(); trusted {
		t.Fatal("a truncated ledger must not be trusted")
	}
	if _, err := os.Stat(usage.MarkerPath(usageFile)); err != nil {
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
	b.usage = usage.Load(filepath.Join(dir, "usage.json"))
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
	if snap := a.usage.Snapshot(a.State.Users[0], now); snap.RxBytes != 700 || snap.TxBytes != 300 {
		t.Fatalf("setup did not record usage: %+v", snap)
	}
	if err := a.removeUser("gone"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "usage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Periods  map[string]map[string]json.RawMessage `json:"periods"`
		Archived map[string][]struct {
			Username string `json:"username"`
			Record   struct {
				RxBytes int64 `json:"rx_bytes"`
			} `json:"record"`
		} `json:"archived"`
		Cursors map[string]json.RawMessage `json:"cursors"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Periods[periodKey]["gone"]; ok {
		t.Fatal("deleted account still has live ledger rows")
	}
	archived := raw.Archived[periodKey]
	if len(archived) != 1 || archived[0].Username != "gone" || archived[0].Record.RxBytes != 700 {
		t.Fatalf("archive = %+v", archived)
	}
	if len(raw.Cursors) != 0 {
		t.Fatalf("cursor of a deleted account survived: %+v", raw.Cursors)
	}

	// A new account with the same name starts from zero instead of inheriting
	// the old traffic (and an instant quota ban).
	a.State.Users = []domain.User{{Username: "gone", Password: "pass1234", Enabled: true, QuotaBytes: 1 << 40}}
	a.settleUsage([]session.VPNSession{liveSession("gone", 100, 0, "2026-12-26 11:00:00")}, now.Add(time.Minute))
	snap := a.usage.Snapshot(a.State.Users[0], now.Add(time.Minute))
	if snap.TotalBytes != 100 {
		t.Fatalf("recreated account inherited history: %+v", snap)
	}
}

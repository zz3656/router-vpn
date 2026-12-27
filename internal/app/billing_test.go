package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"router-vpn/internal/session"
	"testing"
	"time"

	"router-vpn/internal/domain"
)

func TestBillingPeriodNaturalMonth(t *testing.T) {
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, loc)
	key, start, end := domain.BillingPeriod(domain.User{Username: "a"}, now)
	if key != "month:2026-12" {
		t.Fatalf("key = %q", key)
	}
	if !start.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, loc)) || !end.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, loc)) {
		t.Fatalf("period = [%v, %v)", start, end)
	}
}

func TestBillingPeriodCustomDays(t *testing.T) {
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	loc, _ := time.LoadLocation("Asia/Shanghai")
	u := domain.User{Username: "b", CycleMode: "custom", CycleDays: 7, CycleAnchor: "2026-12-10"}
	now := time.Date(2026, 12, 22, 9, 30, 0, 0, loc)
	key, start, end := domain.BillingPeriod(u, now)
	if key != "custom:2026-12-17" {
		t.Fatalf("key = %q", key)
	}
	if !start.Equal(time.Date(2026, 12, 17, 0, 0, 0, 0, loc)) || !end.Equal(time.Date(2026, 12, 24, 0, 0, 0, 0, loc)) {
		t.Fatalf("period = [%v, %v)", start, end)
	}
	// Next boundary rolls to a new bucket.
	key2, _, _ := domain.BillingPeriod(u, time.Date(2026, 12, 24, 0, 0, 0, 0, loc))
	if key2 != "custom:2026-12-24" {
		t.Fatalf("next key = %q", key2)
	}
}

func TestBillingPeriodNaturalYearAndWeek(t *testing.T) {
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	loc, _ := time.LoadLocation("Asia/Shanghai")
	// 2026-12-22 is a Tuesday; the natural week starts Monday 2026-12-21.
	tue := time.Date(2026, 12, 22, 10, 0, 0, 0, loc)
	qkey, qstart, qend := domain.BillingPeriod(domain.User{Username: "q", CycleMode: "quarter"}, time.Date(2026, 12, 31, 23, 0, 0, 0, loc))
	if qkey != "quarter:2026-Q4" || !qstart.Equal(time.Date(2026, 10, 1, 0, 0, 0, 0, loc)) || !qend.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, loc)) {
		t.Fatalf("quarter period = %q [%v, %v)", qkey, qstart, qend)
	}
	if k, s, e := domain.BillingPeriod(domain.User{Username: "q", CycleMode: "quarter"}, time.Date(2027, 2, 1, 0, 0, 0, 0, loc)); k != "quarter:2027-Q1" || !s.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, loc)) || !e.Equal(time.Date(2027, 4, 1, 0, 0, 0, 0, loc)) {
		t.Fatalf("Q1 period = %q [%v, %v)", k, s, e)
	}
	key, start, end := domain.BillingPeriod(domain.User{Username: "y", CycleMode: "year"}, tue)
	if key != "year:2026" || !start.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, loc)) || !end.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, loc)) {
		t.Fatalf("year period = %q [%v, %v)", key, start, end)
	}
	key, start, end = domain.BillingPeriod(domain.User{Username: "w", CycleMode: "week"}, tue)
	if !start.Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, loc)) || !end.Equal(time.Date(2026, 12, 28, 0, 0, 0, 0, loc)) {
		t.Fatalf("week period = [%v, %v)", start, end)
	}
	sun := time.Date(2026, 12, 27, 23, 59, 0, 0, loc)
	keySun, startSun, _ := domain.BillingPeriod(domain.User{Username: "w", CycleMode: "week"}, sun)
	if keySun != key || !startSun.Equal(start) {
		t.Fatalf("Sunday should share the Monday-start week: %q vs %q", keySun, key)
	}
	nextMon := time.Date(2026, 12, 28, 0, 0, 0, 0, loc)
	keyNext, startNext, _ := domain.BillingPeriod(domain.User{Username: "w", CycleMode: "week"}, nextMon)
	if keyNext == key || !startNext.Equal(time.Date(2026, 12, 28, 0, 0, 0, 0, loc)) {
		t.Fatalf("next Monday should start a new week: %q start=%v", keyNext, startNext)
	}
	for _, m := range []string{"week", "quarter", "month", "year"} {
		u := domain.User{Username: "u", CycleMode: m}
		domain.ApplyBillingRuleToUser(&u, domain.BillingRule{ID: "r", CycleMode: m, QuotaBytes: 1}, true)
		if u.CycleMode != m {
			t.Errorf("applied rule mode %s -> user mode %s", m, u.CycleMode)
		}
		if u.CycleDays != 0 || u.CycleAnchor != "" {
			t.Errorf("applied rule mode %s left custom fields: %+v", m, u)
		}
	}
}

func TestBillingPeriodNoCycleTrafficPackage(t *testing.T) {
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	u := domain.User{Username: "pkg", CycleMode: "none", QuotaBytes: 100 * domain.BytesPerGiB}
	key1, start1, end1 := domain.BillingPeriod(u, time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC))
	key2, start2, end2 := domain.BillingPeriod(u, time.Date(2027, 3, 1, 10, 0, 0, 0, time.UTC))
	if key1 != "total" || key2 != "total" {
		t.Fatalf("traffic package period keys = %q/%q, want total/total", key1, key2)
	}
	if !start1.IsZero() || !end1.IsZero() || !start2.IsZero() || !end2.IsZero() {
		t.Fatalf("traffic package should have no period boundary: %v %v %v %v", start1, end1, start2, end2)
	}
}

func TestQuotaTrafficPackageDoesNotResetAndReenablesWhenRaised(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	loc, _ := time.LoadLocation("Asia/Shanghai")
	a := &App{State: domain.State{Schema: 6, Users: []domain.User{{Username: "pkg", Password: "pass1234", Enabled: true, CycleMode: "none", QuotaBytes: 1000}}}, skipApplyFiles: true}
	a.usage = loadUsageManager(filepath.Join(tmp, "usage.json"))
	sess := session.VPNSession{Protocol: "openvpn", ClientID: "c1", Username: "pkg", TunnelIP: "10.8.0.2", Since: "2026-12-20 12:00:00", BytesRx: 0, BytesTx: 0, Online: true}
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, loc)
	a.settleUsage([]session.VPNSession{sess}, t0)
	sess.BytesRx, sess.BytesTx = 1200, 0
	a.settleUsage([]session.VPNSession{sess}, t0.Add(2*time.Second))
	u := a.State.Users[0]
	if u.Enabled || u.DisabledReason != "quota" {
		t.Fatalf("quota package user = enabled:%v reason:%q", u.Enabled, u.DisabledReason)
	}
	if snap := a.usage.snapshot(u, t0.Add(2*time.Second)); snap.PeriodKey != "total" || snap.PeriodStart != "" {
		t.Fatalf("snapshot = %+v", snap)
	}
	// Months later there is still no reset; traffic package stays exhausted.
	a.settleUsage(nil, time.Date(2027, 3, 1, 12, 0, 0, 0, loc))
	u = a.State.Users[0]
	if u.Enabled || u.DisabledReason != "quota" {
		t.Fatalf("traffic package should not auto-reset in a new month: %+v", u)
	}
	// Admin raising the allowance restores the account.
	quota := int64(2000)
	u, err := a.updateUser("pkg", userUpdate{QuotaBytes: &quota})
	if err != nil {
		t.Fatal(err)
	}
	a.enforceBilling(time.Date(2027, 3, 1, 12, 0, 1, 0, loc))
	u = a.State.Users[0]
	if !u.Enabled || u.DisabledReason != "" {
		t.Fatalf("raising package quota should re-enable user: %+v", u)
	}
}

func TestUsageCostCents(t *testing.T) {
	if got := domain.UsageCostCents(0, 100); got != 0 {
		t.Fatalf("zero usage = %d", got)
	}
	if got := domain.UsageCostCents(domain.BytesPerGiB, 100); got != 100 {
		t.Fatalf("1 GiB = %d", got)
	}
	if got := domain.UsageCostCents(domain.BytesPerGiB/2, 100); got != 50 {
		t.Fatalf("0.5 GiB = %d", got)
	}
	if got := domain.UsageCostCents(1, 100); got != 1 {
		t.Fatalf("1 byte should round up to 1 cent = %d", got)
	}
	if got := domain.UsageCostCents(domain.BytesPerGiB*2+domain.BytesPerGiB/4, 101); got != 228 {
		t.Fatalf("2.25 GiB * 101 = %d, want 228", got)
	}
}

func TestSettleUsagePersistsAndDeductsBalance(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")

	a := &App{State: domain.State{
		Schema: 4, PublicHost: "vpn.example.com",
		Users: []domain.User{{
			Username: "alice", Password: "pass1234", Enabled: true,
			QuotaBytes: 1 << 40, PricePerGBCents: 100, BalanceCents: 1000,
		}},
	}}
	a.usage = loadUsageManager(filepath.Join(tmp, "usage.json"))
	now := time.Now()
	sess := session.VPNSession{Protocol: "openvpn", ClientID: "c1", Username: "alice", TunnelIP: "10.8.0.2", Since: "2026-12-22 10:00:00", BytesRx: 0, BytesTx: 0, Online: true}

	// First sight with zero counters establishes the cursor without adding bytes.
	a.settleUsage([]session.VPNSession{sess}, now)
	snap := a.usage.snapshot(a.State.Users[0], now)
	if snap.TotalBytes != 0 {
		t.Fatalf("zero baseline counted %d bytes", snap.TotalBytes)
	}

	// Growth is added once; identical counters on the next tick must not double count.
	sess.BytesRx, sess.BytesTx = 700, 500
	a.settleUsage([]session.VPNSession{sess}, now.Add(2*time.Second))
	a.settleUsage([]session.VPNSession{sess}, now.Add(4*time.Second))
	user := a.State.Users[0]
	snap = a.usage.snapshot(user, now.Add(4*time.Second))
	if snap.RxBytes != 700 || snap.TxBytes != 500 || snap.TotalBytes != 1200 {
		t.Fatalf("usage = %+v", snap)
	}
	if snap.CostCents != 1 {
		t.Fatalf("cost = %d, want 1", snap.CostCents)
	}
	if user.BalanceCents != 999 {
		t.Fatalf("balance = %d, want 999", user.BalanceCents)
	}

	// A new connection counts its own initial counter too (50+25); it is new
	// traffic, while the old session's totals stay intact.
	sess2 := sess
	sess2.Since = "2026-12-22 10:05:00"
	sess2.BytesRx, sess2.BytesTx = 50, 25
	a.settleUsage([]session.VPNSession{sess2}, now.Add(6*time.Second))
	snap = a.usage.snapshot(a.State.Users[0], now.Add(6*time.Second))
	if snap.TotalBytes != 1275 {
		t.Fatalf("new session total = %d, want 1275", snap.TotalBytes)
	}

	// Reloading the ledger from disk keeps the durable period counters.
	reloaded := loadUsageManager(filepath.Join(tmp, "usage.json"))
	if s2 := reloaded.snapshot(a.State.Users[0], now.Add(6*time.Second)); s2.TotalBytes != 1275 {
		t.Fatalf("reloaded total = %d", s2.TotalBytes)
	}
	if _, err := os.Stat(filepath.Join(tmp, "usage.json")); err != nil {
		t.Fatalf("usage.json missing: %v", err)
	}
}

func TestSettleUsageTracksWireGuardRoamingEndpoint(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	a := &App{State: domain.State{Schema: 4, Users: []domain.User{{Username: "bob", Enabled: true, QuotaBytes: 1 << 40}}}}
	a.usage = loadUsageManager(filepath.Join(tmp, "usage.json"))
	now := time.Now()
	s1 := session.VPNSession{Protocol: "wireguard", Username: "bob", TunnelIP: "10.66.0.2", Remote: "1.1.1.1:1111", Since: "2026-12-22 10:00:00", BytesRx: 0, BytesTx: 0, Online: true}
	a.settleUsage([]session.VPNSession{s1}, now)
	s2 := s1
	s2.Remote = "2.2.2.2:2222"
	s2.BytesRx, s2.BytesTx = 300, 200
	a.settleUsage([]session.VPNSession{s2}, now.Add(2*time.Second))
	s2.BytesRx, s2.BytesTx = 600, 400
	a.settleUsage([]session.VPNSession{s2}, now.Add(4*time.Second))
	snap := a.usage.snapshot(a.State.Users[0], now.Add(4*time.Second))
	if snap.RxBytes != 600 || snap.TxBytes != 400 {
		t.Fatalf("roaming usage = %+v", snap)
	}
}

func TestSettleUsageCountsInitialSessionAndHealsShortLedger(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	a := &App{State: domain.State{Schema: 7, Users: []domain.User{{Username: "live", Enabled: true}}}, skipApplyFiles: true}
	a.usage = loadUsageManager(filepath.Join(tmp, "usage.json"))
	now := time.Now()
	sess := session.VPNSession{
		Protocol: "openvpn", ClientID: "c1", Username: "live", TunnelIP: "10.8.0.2",
		Since: "2026-12-21 17:00:00", BytesRx: 123456, BytesTx: 654321, Online: true,
	}
	// A session that predates the panel must have its whole counter included
	// in the period total on first sight; otherwise 本期累计 < 本次连接.
	a.settleUsage([]session.VPNSession{sess}, now)
	snap := a.usage.snapshot(a.State.Users[0], now)
	if snap.RxBytes != 123456 || snap.TxBytes != 654321 {
		t.Fatalf("initial session usage = %+v", snap)
	}
	a.settleUsage([]session.VPNSession{sess}, now.Add(2*time.Second))
	if snap2 := a.usage.snapshot(a.State.Users[0], now.Add(2*time.Second)); snap2.RxBytes != 123456 || snap2.TxBytes != 654321 {
		t.Fatalf("unchanged tick double counted: %+v", snap2)
	}

	// Simulate an older ledger that stored only a small baseline: the next
	// tick heals the shortfall once so the period covers the live session.
	a.usage.mu.Lock()
	periodKey, _, _ := domain.BillingPeriod(a.State.Users[0], now.Add(4*time.Second))
	rec := ensureUsageRecord(&a.usage.store, periodKey, "live")
	rec.RxBytes, rec.TxBytes = 10, 20
	a.usage.mu.Unlock()
	a.settleUsage([]session.VPNSession{sess}, now.Add(4*time.Second))
	if healed := a.usage.snapshot(a.State.Users[0], now.Add(4*time.Second)); healed.RxBytes != 123456 || healed.TxBytes != 654321 {
		t.Fatalf("short ledger not healed: %+v", healed)
	}
}

func TestRechargeUserAndValidation(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	a := &App{State: domain.State{Schema: 4, Users: []domain.User{{Username: "carol", Enabled: true, BalanceCents: 100}}}}
	u, err := a.rechargeUser("carol", 500, "测试充值")
	if err != nil {
		t.Fatal(err)
	}
	if u.BalanceCents != 600 {
		t.Fatalf("balance = %d", u.BalanceCents)
	}
	if _, err := a.rechargeUser("carol", 0, ""); err == nil {
		t.Error("zero recharge should fail")
	}
	if _, err := a.rechargeUser("carol", -700, "扣减"); err == nil {
		t.Error("overdraft should fail")
	}
	if _, err := a.rechargeUser("carol", -100, ""); err == nil {
		t.Error("negative adjustment without note should fail")
	}
	if _, err := a.rechargeUser("carol", -100, "调整"); err != nil {
		t.Fatalf("negative adjustment: %v", err)
	}
	if a.State.Users[0].BalanceCents != 500 {
		t.Fatalf("balance after adjustment = %d", a.State.Users[0].BalanceCents)
	}
}

func TestQuotaAutoDisableAndNextPeriodReenable(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	loc, _ := time.LoadLocation("Asia/Shanghai")
	a := &App{State: domain.State{Schema: 4, Users: []domain.User{{Username: "dave", Password: "pass1234", Enabled: true, QuotaBytes: 1000}}}, skipApplyFiles: true}
	a.usage = loadUsageManager(filepath.Join(tmp, "usage.json"))
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, loc)
	sess := session.VPNSession{Protocol: "openvpn", ClientID: "c1", Username: "dave", TunnelIP: "10.8.0.2", Since: "2026-12-20 12:00:00", BytesRx: 0, BytesTx: 0, Online: true}
	a.settleUsage([]session.VPNSession{sess}, t0)
	sess.BytesRx, sess.BytesTx = 600, 500
	a.settleUsage([]session.VPNSession{sess}, t0.Add(2*time.Second))
	u := a.State.Users[0]
	if u.Enabled || u.DisabledReason != "quota" {
		t.Fatalf("user = enabled:%v reason:%q, want quota suspension", u.Enabled, u.DisabledReason)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("state not saved: %v", err)
	}
	// Next calendar month: zero usage in the new bucket should auto-restore.
	t1 := time.Date(2027, 1, 1, 0, 0, 0, 0, loc)
	a.settleUsage(nil, t1)
	u = a.State.Users[0]
	if !u.Enabled || u.DisabledReason != "" {
		t.Fatalf("user = enabled:%v reason:%q, want auto-restored", u.Enabled, u.DisabledReason)
	}
}

func TestBalanceAutoDisableAndRecharge(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	a := &App{State: domain.State{Schema: 4, Users: []domain.User{{Username: "erin", Password: "pass1234", Enabled: true, PricePerGBCents: 200, BalanceCents: 1}}}, skipApplyFiles: true}
	a.usage = loadUsageManager(filepath.Join(tmp, "usage.json"))
	now := time.Now()
	sess := session.VPNSession{Protocol: "openvpn", ClientID: "c2", Username: "erin", TunnelIP: "10.8.0.3", Since: "2026-12-22 10:00:00", BytesRx: 0, BytesTx: 0, Online: true}
	a.settleUsage([]session.VPNSession{sess}, now)
	sess.BytesRx, sess.BytesTx = domain.BytesPerGiB, domain.BytesPerGiB // 2 GiB => 400 cents
	a.settleUsage([]session.VPNSession{sess}, now.Add(2*time.Second))
	u := a.State.Users[0]
	if u.Enabled || u.DisabledReason != "balance" {
		t.Fatalf("user = enabled:%v reason:%q balance:%d, want balance suspension", u.Enabled, u.DisabledReason, u.BalanceCents)
	}
	if u.BalanceCents >= 0 {
		t.Fatalf("balance = %d, want negative after usage", u.BalanceCents)
	}
	u, err := a.rechargeUser("erin", 500, "补缴")
	if err != nil {
		t.Fatal(err)
	}
	if !u.Enabled || u.DisabledReason != "" || u.BalanceCents <= 0 {
		t.Fatalf("after recharge user = %+v", u)
	}
}

func TestBillingRuleCRUDSyncAndApplyToNewUser(t *testing.T) {
	if _, err := exec.LookPath("wg"); err != nil {
		t.Skip("需要 wireguard-tools（wg）才能生成 WireGuard 密钥，跳过该用例")
	}
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	t.Setenv("ROUTER_VPN_BILLING_TZ", "Asia/Shanghai")
	a := &App{State: domain.State{Schema: 5, PublicHost: "vpn.example.com"}, skipApplyFiles: true}
	a.usage = loadUsageManager(filepath.Join(tmp, "usage.json"))

	rule, err := a.addBillingRule(domain.BillingRuleInput{
		Name: "标准 100G", Description: "测试规则", QuotaBytes: 100 * domain.BytesPerGiB,
		CycleMode: "custom", CycleDays: 30, UploadKbps: 512, DownloadKbps: 2048, PricePerGBCents: 150,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rule.ID == "" || rule.CycleMode != "custom" || rule.CycleDays != 30 {
		t.Fatalf("rule = %+v", rule)
	}
	if _, err := a.addBillingRule(domain.BillingRuleInput{Name: "标准 100g"}); err == nil {
		t.Error("duplicate rule name (case-insensitive) should fail")
	}
	if _, err := a.addBillingRule(domain.BillingRuleInput{Name: "bad", CycleMode: "custom", CycleDays: 0}); err == nil {
		t.Error("custom rule without days should fail")
	}

	u, err := a.addUser("ruleuser", "pass1234", rule.ID, []string{"openvpn", "l2tp", "wireguard"}, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if u.BillingRuleID != rule.ID || u.QuotaBytes != 100*domain.BytesPerGiB || u.CycleMode != "custom" || u.CycleDays != 30 ||
		u.UploadKbps != 512 || u.DownloadKbps != 2048 || u.PricePerGBCents != 150 || !domain.ValidCycleDate(u.CycleAnchor) {
		t.Fatalf("applied user = %+v", u)
	}
	if _, err := a.addUser("badrule", "pass1234", "missing", []string{"openvpn"}, 1, "", ""); err == nil {
		t.Error("unknown billing rule should fail")
	}

	anchorBefore := u.CycleAnchor
	updated, count, err := a.updateBillingRule(rule.ID, domain.BillingRuleInput{
		Name: "标准 200G", Description: "升级", QuotaBytes: 200 * domain.BytesPerGiB,
		CycleMode: "custom", CycleDays: 30, UploadKbps: 1024, DownloadKbps: 4096, PricePerGBCents: 120,
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || updated.QuotaBytes != 200*domain.BytesPerGiB {
		t.Fatalf("updated=%+v count=%d", updated, count)
	}
	var synced domain.User
	for _, x := range a.State.Users {
		if x.Username == "ruleuser" {
			synced = x
		}
	}
	if synced.QuotaBytes != 200*domain.BytesPerGiB || synced.UploadKbps != 1024 || synced.DownloadKbps != 4096 || synced.PricePerGBCents != 120 {
		t.Fatalf("user not synced with rule edit: %+v", synced)
	}
	if synced.CycleAnchor != anchorBefore {
		t.Errorf("rule edit should preserve existing custom anchor: %q -> %q", anchorBefore, synced.CycleAnchor)
	}

	if err := a.deleteBillingRule(rule.ID); err == nil {
		t.Error("deleting assigned rule should fail")
	}
	// Detaching keeps the applied values as custom.
	empty := ""
	if _, err := a.updateUser("ruleuser", userUpdate{BillingRuleID: &empty}); err != nil {
		t.Fatal(err)
	}
	for _, x := range a.State.Users {
		if x.Username == "ruleuser" && (x.BillingRuleID != "" || x.QuotaBytes != 200*domain.BytesPerGiB) {
			t.Errorf("detached user = %+v", x)
		}
	}
	if err := a.deleteBillingRule(rule.ID); err != nil {
		t.Fatalf("delete unused rule: %v", err)
	}
	if len(a.State.BillingRules) != 0 {
		t.Errorf("rules left: %+v", a.State.BillingRules)
	}
}

func TestDirectBillingFieldEditDetachesRule(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()
	a := &App{State: domain.State{Schema: 5, Users: []domain.User{{Username: "u1", Password: "pass1234", Enabled: true, BillingRuleID: "r_x"}}}, skipApplyFiles: true}
	quota := int64(5 * domain.BytesPerGiB)
	u, err := a.updateUser("u1", userUpdate{QuotaBytes: &quota})
	if err != nil {
		t.Fatal(err)
	}
	if u.BillingRuleID != "" || u.QuotaBytes != quota {
		t.Fatalf("user = %+v", u)
	}
}

func TestBillingValidationHelpers(t *testing.T) {
	if domain.NormalizeCycleMode("") != "month" || domain.NormalizeCycleMode("CUSTOM") != "custom" || domain.NormalizeCycleMode("bad") != "month" {
		t.Error("unexpected normalizeCycleMode result")
	}
	if !domain.ValidCycleDate("2026-12-22") || domain.ValidCycleDate("2026-12-32") || domain.ValidCycleDate("2026/12/22") {
		t.Error("unexpected validCycleDate result")
	}
}

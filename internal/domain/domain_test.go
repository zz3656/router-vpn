package domain

import (
	"strings"
	"testing"
	"time"
)

func TestBillingPeriodModes(t *testing.T) {
	t.Setenv("ROUTER_VPN_BILLING_TZ", "UTC")
	now := time.Date(2026, 5, 10, 15, 30, 0, 0, time.UTC)

	check := func(name, mode string, days int, anchor string, wantKey string, wantStart, wantEnd time.Time) {
		t.Helper()
		u := User{CycleMode: mode, CycleDays: days, CycleAnchor: anchor}
		key, start, end := BillingPeriod(u, now)
		if key != wantKey {
			t.Errorf("%s: key = %q, want %q", name, key, wantKey)
		}
		if !start.Equal(wantStart) || !end.Equal(wantEnd) {
			t.Errorf("%s: period = [%v, %v), want [%v, %v)", name, start, end, wantStart, wantEnd)
		}
	}

	check("month", "month", 0, "", "month:2026-05",
		time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	check("year", "year", 0, "", "year:2026",
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	check("quarter", "quarter", 0, "", "quarter:2026-Q2",
		time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC))
	check("week", "week", 0, "", "week:2026-W19",
		time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 11, 0, 0, 0, 0, time.UTC))
	check("none", "none", 0, "", "total", time.Time{}, time.Time{})
	check("custom", "custom", 7, "2026-05-01", "custom:2026-05-08",
		time.Date(2026, 5, 8, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 15, 0, 0, 0, 0, time.UTC))
	// 锚点在未来的自定义周期从当天重新起算。
	check("custom future anchor", "custom", 7, "2026-05-20", "custom:2026-05-10",
		time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 17, 0, 0, 0, 0, time.UTC))
}

func TestUsageCostCentsAndHumanBytes(t *testing.T) {
	cases := []struct {
		bytes, price, want int64
	}{
		{0, 100, 0},
		{-1, 100, 0},
		{BytesPerGiB, 0, 0},
		{BytesPerGiB, 100, 100},
		{BytesPerGiB + 1, 100, 101},
		{1, 100, 1},
		{BytesPerGiB / 2, 100, 50},
	}
	for _, c := range cases {
		if got := UsageCostCents(c.bytes, c.price); got != c.want {
			t.Errorf("UsageCostCents(%d, %d) = %d, want %d", c.bytes, c.price, got, c.want)
		}
	}
	human := map[int64]string{
		0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1 << 20: "1.0 MiB", 1 << 30: "1.00 GiB", -5: "0 B",
	}
	for in, want := range human {
		if got := HumanBytes(in); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateBillingRule(t *testing.T) {
	got, err := ValidateBillingRule(BillingRuleInput{Name: "  基础套餐  ", CycleMode: "month", CycleDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "基础套餐" || got.CycleMode != "month" || got.CycleDays != 0 {
		t.Fatalf("normalized rule = %+v", got)
	}
	if got, err := ValidateBillingRule(BillingRuleInput{Name: "x", CycleMode: "package"}); err != nil || got.CycleMode != "none" {
		t.Fatalf("package alias should normalize to none: %+v err=%v", got, err)
	}
	if _, err := ValidateBillingRule(BillingRuleInput{Name: "x", CycleMode: "custom", CycleDays: 7}); err != nil {
		t.Fatalf("custom config should be valid: %v", err)
	}
	bad := []BillingRuleInput{
		{Name: ""},
		{Name: strings.Repeat("名", 41)},
		{Name: "x", Description: strings.Repeat("备", 201)},
		{Name: "x", QuotaBytes: -1},
		{Name: "x", CycleMode: "bogus"},
		{Name: "x", CycleMode: "custom"},
		{Name: "x", CycleMode: "custom", CycleDays: 367},
		{Name: "x", UploadKbps: -1},
		{Name: "x", DownloadKbps: MaxBandwidthKbps + 1},
		{Name: "x", PricePerGBCents: MaxPricePerGBCents + 1},
	}
	for _, in := range bad {
		if _, err := ValidateBillingRule(in); err == nil {
			t.Errorf("invalid rule %+v should be rejected", in)
		}
	}
}

func TestApplyBillingRuleToUser(t *testing.T) {
	rule := BillingRule{ID: "r1", QuotaBytes: 100, UploadKbps: 10, DownloadKbps: 20, PricePerGBCents: 5, CycleMode: "custom", CycleDays: 7}
	u := User{CycleAnchor: "2026-01-02"}
	ApplyBillingRuleToUser(&u, rule, false)
	if u.BillingRuleID != "r1" || u.CycleMode != "custom" || u.CycleDays != 7 || u.CycleAnchor != "2026-01-02" {
		t.Fatalf("existing anchor should be preserved: %+v", u)
	}
	ApplyBillingRuleToUser(&u, rule, true)
	if u.CycleAnchor != BillingToday() {
		t.Fatalf("resetAnchor should set today, got %q", u.CycleAnchor)
	}
	ApplyBillingRuleToUser(&u, BillingRule{CycleMode: "year"}, false)
	if u.CycleMode != "year" || u.CycleDays != 0 || u.CycleAnchor != "" {
		t.Fatalf("non-custom cycle should clear days/anchor: %+v", u)
	}
}

func TestPoolFunctions(t *testing.T) {
	if prefix, label := PoolPrefix("openvpn"); prefix != "10.8.0" || label != "OpenVPN" {
		t.Fatalf("PoolPrefix(openvpn) = %q, %q", prefix, label)
	}
	if prefix, label := PoolPrefix("nope"); prefix != "" || label != "" {
		t.Fatalf("PoolPrefix(unknown) = %q, %q", prefix, label)
	}
	if s, e := DefaultPool("wireguard"); s != "10.66.0.2" || e != "10.66.0.254" {
		t.Fatalf("DefaultPool(wireguard) = %q..%q", s, e)
	}
	if s, e := DefaultPool("openvpn"); s != "10.8.0.2" || e != "10.8.0.253" {
		t.Fatalf("DefaultPool(openvpn) = %q..%q", s, e)
	}
	if s, e := DefaultPool("unknown"); s != "" || e != "" {
		t.Fatalf("DefaultPool(unknown) = %q..%q", s, e)
	}

	r, err := ParsePoolRange("openvpn", "10.8.0.10", "10.8.0.50")
	if err != nil || r.StartHost != 10 || r.EndHost != 50 {
		t.Fatalf("ParsePoolRange valid = %+v err=%v", r, err)
	}
	badRanges := [][3]string{
		{"unknown", "10.0.0.2", "10.0.0.3"},
		{"openvpn", "", "10.8.0.50"},
		{"openvpn", "10.8.0.2", ""},
		{"openvpn", "10.9.0.2", "10.9.0.50"},
		{"openvpn", "10.8.0.1", "10.8.0.50"},
		{"openvpn", "10.8.0.2", "10.8.0.255"},
		{"openvpn", "10.8.0.50", "10.8.0.10"},
		{"openvpn", "10.8.0.02", "10.8.0.50"},
	}
	for _, c := range badRanges {
		if _, err := ParsePoolRange(c[0], c[1], c[2]); err == nil {
			t.Errorf("ParsePoolRange(%q, %q, %q) should fail", c[0], c[1], c[2])
		}
	}

	st := State{OpenVPNPoolStart: " 10.8.0.5 ", OpenVPNPoolEnd: "10.8.0.50"}
	if s, e := PoolForService(st, "openvpn"); s != "10.8.0.5" || e != "10.8.0.50" {
		t.Fatalf("PoolForService configured = %q..%q", s, e)
	}
	if s, e := PoolForService(st, "l2tp"); s != "10.77.0.2" || e != "10.77.0.254" {
		t.Fatalf("PoolForService fallback = %q..%q", s, e)
	}

	bad := State{}
	if !NormalizePools(&bad) {
		t.Fatal("empty pools should be normalized")
	}
	if bad.OpenVPNPoolStart != "10.8.0.2" || bad.L2TPPoolEnd != "10.77.0.254" || bad.WGPoolStart != "10.66.0.2" {
		t.Fatalf("normalized pools = %+v", bad)
	}
	if NormalizePools(&bad) {
		t.Fatal("already normalized pools must report no change")
	}

	users := []User{{WGAddress: "10.66.0.2"}, {WGAddress: "10.66.0.4"}, {WGAddress: "10.66.0.1"}}
	addr := func(u User) string { return u.WGAddress }
	if got, ok := NextFreeHostInRange(users, "10.66.0", 2, 5, addr); !ok || got != "10.66.0.3" {
		t.Fatalf("NextFreeHostInRange = %q, %v", got, ok)
	}
	if got, ok := NextFreeHostInRange(users, "10.66.0", 2, 2, addr); ok || got != "" {
		t.Fatalf("exhausted range = %q, %v", got, ok)
	}
	if HostOctet("10.66.0.7", "10.66.0") != 7 || HostOctet("10.66.0.1", "10.66.0") != 0 || HostOctet("10.66.0.255", "10.66.0") != 0 {
		t.Fatal("HostOctet out of range handling is wrong")
	}
}

func TestAllowedServicesAndValidators(t *testing.T) {
	got, err := ValidateAllowedServices([]string{" wireguard ", "OPENVPN", "wireguard", ""})
	if err != nil || len(got) != 2 || got[0] != "openvpn" || got[1] != "wireguard" {
		t.Fatalf("ValidateAllowedServices = %v, err=%v", got, err)
	}
	for _, bad := range [][]string{nil, {}, {""}, {"openvpn", "ssh"}} {
		if _, err := ValidateAllowedServices(bad); err == nil {
			t.Errorf("ValidateAllowedServices(%v) should fail", bad)
		}
	}
	legacy := User{}
	if !legacy.AllowsService("anything") || len(legacy.EffectiveServices()) != 3 {
		t.Fatal("legacy user without AllowedServices should allow all services")
	}
	u := User{AllowedServices: []string{"l2tp"}}
	if u.AllowsService("openvpn") || !u.AllowsService("l2tp") {
		t.Fatal("restricted user allows wrong services")
	}
	eff := u.EffectiveServices()
	eff[0] = "changed"
	if u.AllowedServices[0] != "l2tp" {
		t.Fatal("EffectiveServices must return a copy")
	}
	if !SameStringSet([]string{"a", "b"}, []string{"a", "b"}) || SameStringSet([]string{"a"}, []string{"a", "b"}) || SameStringSet([]string{"a", "b"}, []string{"b", "a"}) {
		t.Fatal("SameStringSet semantics changed")
	}

	if !ValidPassword("abcd") || ValidPassword("abc") || ValidPassword(strings.Repeat("a", 65)) ||
		ValidPassword("ab cd") || ValidPassword(`ab"cd`) || ValidPassword("ab\\cd") || ValidPassword("ab\ncd") {
		t.Fatal("ValidPassword rules changed")
	}
	validHosts := []string{"203.0.113.5", "vpn.example.com", "a-b.c", "localhost"}
	for _, h := range validHosts {
		if !ValidPublicHost(h) {
			t.Errorf("ValidPublicHost(%q) should be true", h)
		}
	}
	invalidHosts := []string{"", "2001:db8::1", "-bad.com", "bad-.com", "a..b", "under_score.com", strings.Repeat("a", 64) + ".com"}
	for _, h := range invalidHosts {
		if ValidPublicHost(h) {
			t.Errorf("ValidPublicHost(%q) should be false", h)
		}
	}
}

func TestExtraConfigAndServicePort(t *testing.T) {
	got, err := NormalizeExtraConfig("openvpn", "  # 注释\r\n\r\n mssfix 1400 \r\nfragment 1200")
	if err != nil || got != "mssfix 1400\nfragment 1200" {
		t.Fatalf("NormalizeExtraConfig openvpn = %q, err=%v", got, err)
	}
	if got, err := NormalizeExtraConfig("l2tp", "usepeerdns"); err != nil || got != "usepeerdns" {
		t.Fatalf("NormalizeExtraConfig l2tp = %q, err=%v", got, err)
	}
	if got, err := NormalizeExtraConfig("wireguard", "Table = off"); err != nil || got != "Table = off" {
		t.Fatalf("NormalizeExtraConfig wireguard = %q, err=%v", got, err)
	}
	if _, err := NormalizeExtraConfig("wireguard", "Table off"); err == nil {
		t.Error("wireguard option without = should fail")
	}
	if _, err := NormalizeExtraConfig("wireguard", "FwMark = 1"); err != nil {
		t.Errorf("FwMark is whitelisted: %v", err)
	}
	if _, err := NormalizeExtraConfig("openvpn", "script-security 2"); err == nil {
		t.Error("non-whitelisted directive should fail")
	}
	if _, err := NormalizeExtraConfig("openvpn", "mssfix 1400;rm"); err == nil {
		t.Error("illegal characters should fail")
	}
	var lines []string
	for i := 0; i < 33; i++ {
		lines = append(lines, "mssfix 1400")
	}
	if _, err := NormalizeExtraConfig("openvpn", strings.Join(lines, "\n")); err == nil {
		t.Error("more than 32 lines should fail")
	}
	if ExtraConfigValueOK(strings.Repeat("a", 201)) || !ExtraConfigValueOK("Table = off") {
		t.Error("ExtraConfigValueOK length/charset check wrong")
	}

	st := State{PanelPort: 8080}
	badPorts := []struct {
		svc  string
		port int
	}{
		{"openvpn", 0},
		{"openvpn", 65536},
		{"openvpn", 500},
		{"openvpn", 4500},
		{"openvpn", 8080},
		{"openvpn", L2TPPort},
		{"l2tp", OpenVPNPort},
		{"wireguard", L2TPPort},
		{"unknown", 1234},
	}
	for _, c := range badPorts {
		if err := ValidateServicePortFor(st, c.svc, c.port); err == nil {
			t.Errorf("ValidateServicePortFor(%s, %d) should fail", c.svc, c.port)
		}
	}
	for _, c := range []struct {
		svc  string
		port int
	}{{"openvpn", 1195}, {"l2tp", 1702}, {"wireguard", 51821}} {
		if err := ValidateServicePortFor(st, c.svc, c.port); err != nil {
			t.Errorf("ValidateServicePortFor(%s, %d) = %v", c.svc, c.port, err)
		}
	}
	if OpenVPNPortOf(State{}) != DefaultOpenVPNPort || L2TPPortOf(State{}) != DefaultL2TPPort ||
		WireGuardPortOf(State{}) != DefaultWireGuardPort || PanelPortOf(State{}) != 8080 {
		t.Fatal("default port getters changed")
	}
	if !OpenVPNLZOOf(State{}) {
		t.Fatal("nil OpenVPNLZO should default to true")
	}
	off := false
	if OpenVPNLZOOf(State{OpenVPNLZO: &off}) {
		t.Fatal("explicit OpenVPNLZO=false should be honored")
	}
}

package probe

import (
	"strings"
	"testing"
	"time"

	"router-vpn/internal/session"
)

// Clients that firewall server-initiated ICMP but still pass traffic must not
// be reported as 100% loss: such samples are OK with RTT 0 (unknown), and the
// RTT average must ignore them instead of diluting to 0ms.
func TestStatsAliveWithoutRTT(t *testing.T) {
	now := time.Now()
	samples := []Sample{
		{At: now.Add(-20 * time.Second), OK: true, RTTms: 0},
		{At: now.Add(-10 * time.Second), OK: true, RTTms: 0},
		{At: now.Add(-5 * time.Second), OK: true, RTTms: 0},
	}
	count, fails, loss, rtt := Stats(samples, now)
	if count != 3 || fails != 0 || loss != 0 {
		t.Fatalf("alive-without-RTT samples must not count as loss: count=%d fails=%d loss=%f", count, fails, loss)
	}
	if rtt != 0 {
		t.Fatalf("RTT must stay unknown (0) when no sample measured it, got %f", rtt)
	}
}

func TestStatsMixedRTT(t *testing.T) {
	now := time.Now()
	samples := []Sample{
		{At: now.Add(-30 * time.Second), OK: true, RTTms: 40},
		{At: now.Add(-20 * time.Second), OK: true, RTTms: 0},
		{At: now.Add(-10 * time.Second), OK: false, RTTms: 0},
		{At: now.Add(-5 * time.Second), OK: true, RTTms: 60},
	}
	count, fails, loss, rtt := Stats(samples, now)
	if count != 4 || fails != 1 {
		t.Fatalf("count/fails wrong: %d/%d", count, fails)
	}
	if loss != 25 {
		t.Fatalf("loss want 25 got %f", loss)
	}
	if rtt != 50 {
		t.Fatalf("RTT average must ignore unknown samples: want 50 got %f", rtt)
	}
}

// resetStateForTest isolates the package-level probe maps and restores them
// when the test finishes.
func resetStateForTest(t *testing.T) {
	t.Helper()
	history.mu.Lock()
	oldHist := history.hist
	history.hist = map[string][]Sample{}
	history.mu.Unlock()
	rx.mu.Lock()
	oldLast := rx.last
	rx.last = map[string]int64{}
	rx.mu.Unlock()
	t.Cleanup(func() {
		history.mu.Lock()
		history.hist = oldHist
		history.mu.Unlock()
		rx.mu.Lock()
		rx.last = oldLast
		rx.mu.Unlock()
	})
}

func TestTrailingFailures(t *testing.T) {
	resetStateForTest(t)
	now := time.Now()
	history.mu.Lock()
	history.hist["failing"] = []Sample{
		{At: now.Add(-70 * time.Second), OK: false}, // 窗口外
		{At: now.Add(-40 * time.Second), OK: true},
		{At: now.Add(-20 * time.Second), OK: false},
		{At: now.Add(-5 * time.Second), OK: false},
	}
	history.hist["recovered"] = []Sample{
		{At: now.Add(-20 * time.Second), OK: false},
		{At: now.Add(-5 * time.Second), OK: true},
	}
	history.mu.Unlock()
	if got := TrailingFailures("failing", now); got != 2 {
		t.Fatalf("trailing failures = %d, want 2", got)
	}
	if got := TrailingFailures("recovered", now); got != 0 {
		t.Fatalf("recovered trailing failures = %d, want 0", got)
	}
	if got := TrailingFailures("missing", now); got != 0 {
		t.Fatalf("missing trailing failures = %d, want 0", got)
	}
}

func TestPrune(t *testing.T) {
	resetStateForTest(t)
	history.mu.Lock()
	history.hist["keep"] = []Sample{{At: time.Now(), OK: true}}
	history.hist["drop"] = []Sample{{At: time.Now(), OK: true}}
	history.mu.Unlock()
	rx.mu.Lock()
	rx.last["keep"] = 1
	rx.last["drop"] = 2
	rx.mu.Unlock()

	Prune(map[string]bool{"keep": true})

	history.mu.Lock()
	_, keptHist := history.hist["keep"]
	_, droppedHist := history.hist["drop"]
	history.mu.Unlock()
	if !keptHist || droppedHist {
		t.Fatalf("history after prune: keep=%v drop=%v", keptHist, droppedHist)
	}
	rx.mu.Lock()
	_, keptRx := rx.last["keep"]
	_, droppedRx := rx.last["drop"]
	rx.mu.Unlock()
	if !keptRx || droppedRx {
		t.Fatalf("rx after prune: keep=%v drop=%v", keptRx, droppedRx)
	}
}

func TestL2TPAlive(t *testing.T) {
	resetStateForTest(t)
	now := time.Now()
	history.mu.Lock()
	history.hist["l2tp|ppp0|172.16.0.2"] = []Sample{{At: now.Add(-2 * time.Second), OK: true}}
	history.hist["l2tp|ppp1|172.16.0.3"] = []Sample{{At: now.Add(-30 * time.Second), OK: true}}
	history.hist["l2tp|ppp2|172.16.0.4"] = []Sample{{At: now.Add(-1 * time.Second), OK: false}}
	history.hist["l2tp|ppp3|172.16.0.5"] = nil
	history.mu.Unlock()

	if !L2TPAlive("ppp0", now) {
		t.Error("fresh successful probe should be alive")
	}
	if L2TPAlive("ppp1", now) {
		t.Error("stale probe should not be alive")
	}
	if L2TPAlive("ppp2", now) {
		t.Error("failed probe should not be alive")
	}
	if L2TPAlive("ppp3", now) {
		t.Error("empty history should not be alive")
	}
	if L2TPAlive("ppp9", now) {
		t.Error("unknown interface should not be alive")
	}
}

func TestSummary(t *testing.T) {
	resetStateForTest(t)
	if got := Summary("none"); got != "" {
		t.Fatalf("missing history summary = %q, want empty", got)
	}
	now := time.Now()
	history.mu.Lock()
	history.hist["mixed"] = []Sample{
		{At: now.Add(-20 * time.Second), OK: true, RTTms: 30},
		{At: now.Add(-10 * time.Second), OK: false},
	}
	history.hist["failed"] = []Sample{
		{At: now.Add(-5 * time.Second), OK: false},
	}
	history.mu.Unlock()

	got := Summary("mixed")
	if !strings.HasPrefix(got, "probe=1/2 ok loss=50% last_probe_ok=") || !strings.HasSuffix(got, "s_ago") {
		t.Fatalf("mixed summary = %q", got)
	}
	if got := Summary("failed"); got != "probe=0/1 ok loss=100% last_probe_ok=never" {
		t.Fatalf("failed summary = %q", got)
	}
}

func TestApply(t *testing.T) {
	resetStateForTest(t)
	now := time.Now()
	online := session.VPNSession{Protocol: "l2tp", Interface: "ppp0", Username: "alice", TunnelIP: "10.10.0.2", Online: true}
	offline := session.VPNSession{Protocol: "l2tp", Interface: "ppp1", Username: "bob", TunnelIP: "10.10.0.3", Online: false}
	history.mu.Lock()
	history.hist[session.Key(online)] = []Sample{
		{At: now.Add(-15 * time.Second), OK: true, RTTms: 40},
		{At: now.Add(-10 * time.Second), OK: false},
	}
	history.mu.Unlock()

	list := []session.VPNSession{online, offline}
	Apply(list, now)
	if list[0].ProbeSamples != 2 || list[0].ProbeFails != 1 || list[0].ProbeLossPct != 50 || list[0].ProbeRttMs != 40 {
		t.Fatalf("online probe stats = %+v", list[0])
	}
	if list[1].ProbeSamples != 0 || list[1].ProbeFails != 0 {
		t.Fatalf("offline session must not be annotated: %+v", list[1])
	}
}

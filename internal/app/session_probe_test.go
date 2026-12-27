package app

import (
	"router-vpn/internal/session"
	"strings"
	"testing"
	"time"
)

// Clients that firewall server-initiated ICMP but still pass traffic must not
// be reported as 100% loss: such samples are OK with RTT 0 (unknown), and the
// RTT average must ignore them instead of diluting to 0ms.
func TestProbeStatsAliveWithoutRTT(t *testing.T) {
	now := time.Now()
	samples := []sessionProbeSample{
		{At: now.Add(-20 * time.Second), OK: true, RTTms: 0},
		{At: now.Add(-10 * time.Second), OK: true, RTTms: 0},
		{At: now.Add(-5 * time.Second), OK: true, RTTms: 0},
	}
	count, fails, loss, rtt := probeStats(samples, now)
	if count != 3 || fails != 0 || loss != 0 {
		t.Fatalf("alive-without-RTT samples must not count as loss: count=%d fails=%d loss=%f", count, fails, loss)
	}
	if rtt != 0 {
		t.Fatalf("RTT must stay unknown (0) when no sample measured it, got %f", rtt)
	}
}

func TestProbeStatsMixedRTT(t *testing.T) {
	now := time.Now()
	samples := []sessionProbeSample{
		{At: now.Add(-30 * time.Second), OK: true, RTTms: 40},
		{At: now.Add(-20 * time.Second), OK: true, RTTms: 0},
		{At: now.Add(-10 * time.Second), OK: false, RTTms: 0},
		{At: now.Add(-5 * time.Second), OK: true, RTTms: 60},
	}
	count, fails, loss, rtt := probeStats(samples, now)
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

// resetProbeStateForTest isolates the package-level probe maps and restores
// them when the test finishes.
func resetProbeStateForTest(t *testing.T) {
	t.Helper()
	sessionProbeHistory.mu.Lock()
	oldHist := sessionProbeHistory.hist
	sessionProbeHistory.hist = map[string][]sessionProbeSample{}
	sessionProbeHistory.mu.Unlock()
	sessionProbeRx.mu.Lock()
	oldLast := sessionProbeRx.last
	sessionProbeRx.last = map[string]int64{}
	sessionProbeRx.mu.Unlock()
	t.Cleanup(func() {
		sessionProbeHistory.mu.Lock()
		sessionProbeHistory.hist = oldHist
		sessionProbeHistory.mu.Unlock()
		sessionProbeRx.mu.Lock()
		sessionProbeRx.last = oldLast
		sessionProbeRx.mu.Unlock()
	})
}

func TestTrailingProbeFailures(t *testing.T) {
	resetProbeStateForTest(t)
	now := time.Now()
	sessionProbeHistory.mu.Lock()
	sessionProbeHistory.hist["failing"] = []sessionProbeSample{
		{At: now.Add(-70 * time.Second), OK: false}, // 窗口外
		{At: now.Add(-40 * time.Second), OK: true},
		{At: now.Add(-20 * time.Second), OK: false},
		{At: now.Add(-5 * time.Second), OK: false},
	}
	sessionProbeHistory.hist["recovered"] = []sessionProbeSample{
		{At: now.Add(-20 * time.Second), OK: false},
		{At: now.Add(-5 * time.Second), OK: true},
	}
	sessionProbeHistory.mu.Unlock()
	if got := trailingProbeFailures("failing", now); got != 2 {
		t.Fatalf("trailing failures = %d, want 2", got)
	}
	if got := trailingProbeFailures("recovered", now); got != 0 {
		t.Fatalf("recovered trailing failures = %d, want 0", got)
	}
	if got := trailingProbeFailures("missing", now); got != 0 {
		t.Fatalf("missing trailing failures = %d, want 0", got)
	}
}

func TestPruneSessionProbeHistory(t *testing.T) {
	resetProbeStateForTest(t)
	sessionProbeHistory.mu.Lock()
	sessionProbeHistory.hist["keep"] = []sessionProbeSample{{At: time.Now(), OK: true}}
	sessionProbeHistory.hist["drop"] = []sessionProbeSample{{At: time.Now(), OK: true}}
	sessionProbeHistory.mu.Unlock()
	sessionProbeRx.mu.Lock()
	sessionProbeRx.last["keep"] = 1
	sessionProbeRx.last["drop"] = 2
	sessionProbeRx.mu.Unlock()

	pruneSessionProbeHistory(map[string]bool{"keep": true})

	sessionProbeHistory.mu.Lock()
	_, keptHist := sessionProbeHistory.hist["keep"]
	_, droppedHist := sessionProbeHistory.hist["drop"]
	sessionProbeHistory.mu.Unlock()
	if !keptHist || droppedHist {
		t.Fatalf("history after prune: keep=%v drop=%v", keptHist, droppedHist)
	}
	sessionProbeRx.mu.Lock()
	_, keptRx := sessionProbeRx.last["keep"]
	_, droppedRx := sessionProbeRx.last["drop"]
	sessionProbeRx.mu.Unlock()
	if !keptRx || droppedRx {
		t.Fatalf("rx after prune: keep=%v drop=%v", keptRx, droppedRx)
	}
}

func TestL2TPProbeAlive(t *testing.T) {
	resetProbeStateForTest(t)
	now := time.Now()
	sessionProbeHistory.mu.Lock()
	sessionProbeHistory.hist["l2tp|ppp0|172.16.0.2"] = []sessionProbeSample{{At: now.Add(-2 * time.Second), OK: true}}
	sessionProbeHistory.hist["l2tp|ppp1|172.16.0.3"] = []sessionProbeSample{{At: now.Add(-30 * time.Second), OK: true}}
	sessionProbeHistory.hist["l2tp|ppp2|172.16.0.4"] = []sessionProbeSample{{At: now.Add(-1 * time.Second), OK: false}}
	sessionProbeHistory.hist["l2tp|ppp3|172.16.0.5"] = nil
	sessionProbeHistory.mu.Unlock()

	if !l2tpProbeAlive("ppp0", now) {
		t.Error("fresh successful probe should be alive")
	}
	if l2tpProbeAlive("ppp1", now) {
		t.Error("stale probe should not be alive")
	}
	if l2tpProbeAlive("ppp2", now) {
		t.Error("failed probe should not be alive")
	}
	if l2tpProbeAlive("ppp3", now) {
		t.Error("empty history should not be alive")
	}
	if l2tpProbeAlive("ppp9", now) {
		t.Error("unknown interface should not be alive")
	}
}

func TestProbeHistorySummary(t *testing.T) {
	resetProbeStateForTest(t)
	if got := probeHistorySummary("none"); got != "" {
		t.Fatalf("missing history summary = %q, want empty", got)
	}
	now := time.Now()
	sessionProbeHistory.mu.Lock()
	sessionProbeHistory.hist["mixed"] = []sessionProbeSample{
		{At: now.Add(-20 * time.Second), OK: true, RTTms: 30},
		{At: now.Add(-10 * time.Second), OK: false},
	}
	sessionProbeHistory.hist["failed"] = []sessionProbeSample{
		{At: now.Add(-5 * time.Second), OK: false},
	}
	sessionProbeHistory.mu.Unlock()

	got := probeHistorySummary("mixed")
	if !strings.HasPrefix(got, "probe=1/2 ok loss=50% last_probe_ok=") || !strings.HasSuffix(got, "s_ago") {
		t.Fatalf("mixed summary = %q", got)
	}
	if got := probeHistorySummary("failed"); got != "probe=0/1 ok loss=100% last_probe_ok=never" {
		t.Fatalf("failed summary = %q", got)
	}
}

func TestApplySessionProbes(t *testing.T) {
	resetProbeStateForTest(t)
	now := time.Now()
	online := session.VPNSession{Protocol: "l2tp", Interface: "ppp0", Username: "alice", TunnelIP: "10.10.0.2", Online: true}
	offline := session.VPNSession{Protocol: "l2tp", Interface: "ppp1", Username: "bob", TunnelIP: "10.10.0.3", Online: false}
	sessionProbeHistory.mu.Lock()
	sessionProbeHistory.hist[session.Key(online)] = []sessionProbeSample{
		{At: now.Add(-15 * time.Second), OK: true, RTTms: 40},
		{At: now.Add(-10 * time.Second), OK: false},
	}
	sessionProbeHistory.mu.Unlock()

	list := []session.VPNSession{online, offline}
	applySessionProbes(list, now)
	if list[0].ProbeSamples != 2 || list[0].ProbeFails != 1 || list[0].ProbeLossPct != 50 || list[0].ProbeRttMs != 40 {
		t.Fatalf("online probe stats = %+v", list[0])
	}
	if list[1].ProbeSamples != 0 || list[1].ProbeFails != 0 {
		t.Fatalf("offline session must not be annotated: %+v", list[1])
	}
}

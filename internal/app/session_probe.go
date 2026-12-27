package app

import (
	"fmt"
	"regexp"
	"router-vpn/internal/session"
	"router-vpn/internal/sysops"
	"strconv"
	"strings"
	"sync"
	"time"
)

// sessionProbeInterval is how often the server pings each online session's
// tunnel address to measure round-trip time and packet loss. Unlike the
// protocol's own keepalive this is an active probe from the server side, so
// when a session drops the recorded history tells whether the path was
// already failing (and in which direction) rather than just "it went away".
var sessionProbeInterval = 5 * time.Second

// sessionProbeWindow is how much probe history is kept for the loss figure.
const sessionProbeWindow = 60 * time.Second

type sessionProbeSample struct {
	At    time.Time
	OK    bool
	RTTms float64
}

var sessionProbeHistory = struct {
	mu   sync.Mutex
	hist map[string][]sessionProbeSample
}{hist: map[string][]sessionProbeSample{}}

// sessionProbeRx remembers each session's last receive counter so a probe can
// tell "client is alive but does not answer ICMP" (firewall/NAT/stack policy)
// apart from "the path is actually dead". The project adapts to the client:
// an unanswered echo is only counted as loss when the tunnel also shows no
// inbound traffic; RTT stays unknown (0) in that case and the UI renders "—".
var sessionProbeRx = struct {
	mu   sync.Mutex
	last map[string]int64
}{last: map[string]int64{}}

var pingRTTRE = regexp.MustCompile(`time[=<]\s*([0-9.]+)\s*ms`)

// pingTunnelIP sends one ICMP echo through the tunnel and reports success and
// the round-trip time in milliseconds.
func pingTunnelIP(ip string) (bool, float64) {
	out, err := sysops.Output(sysops.TimeoutProbe, "ping", "-n", "-c", "1", "-W", "1", ip)
	if err != nil {
		return false, 0
	}
	if m := pingRTTRE.FindSubmatch(out); m != nil {
		if v, err := strconv.ParseFloat(string(m[1]), 64); err == nil {
			return true, v
		}
	}
	return true, 0
}

func recordSessionProbe(key string, ok bool, rtt float64, now time.Time) {
	sessionProbeHistory.mu.Lock()
	defer sessionProbeHistory.mu.Unlock()
	hist := append(sessionProbeHistory.hist[key], sessionProbeSample{At: now, OK: ok, RTTms: rtt})
	cut := now.Add(-sessionProbeWindow)
	i := 0
	for ; i < len(hist); i++ {
		if hist[i].At.After(cut) {
			break
		}
	}
	sessionProbeHistory.hist[key] = append([]sessionProbeSample(nil), hist[i:]...)
}

// probeStats summarises the samples inside the sliding window. Samples marked
// OK with RTTms==0 mean "alive but RTT not measurable" (client does not answer
// ICMP); they count against loss but not into the RTT average.
func probeStats(samples []sessionProbeSample, now time.Time) (count, fails int, lossPct, avgRtt float64) {
	cut := now.Add(-sessionProbeWindow)
	var sum float64
	rttCount := 0
	for _, s := range samples {
		if s.At.Before(cut) {
			continue
		}
		count++
		if !s.OK {
			fails++
			continue
		}
		if s.RTTms > 0 {
			sum += s.RTTms
			rttCount++
		}
	}
	if count > 0 {
		lossPct = float64(fails) * 100 / float64(count)
	}
	if rttCount > 0 {
		avgRtt = sum / float64(rttCount)
	}
	return
}

// probeSessions pings every online session's tunnel IP once. Runs in its own
// goroutine so a slow/unreachable client never blocks the session watcher.
func (a *App) probeSessions(sessions []session.VPNSession) {
	var wg sync.WaitGroup
	for _, s := range sessions {
		if !s.Online || s.TunnelIP == "" {
			continue
		}
		key, ip := session.Key(s), s.TunnelIP
		rx := s.BytesRx
		wg.Add(1)
		go func() {
			defer wg.Done()
			sessionProbeRx.mu.Lock()
			prev, had := sessionProbeRx.last[key]
			sessionProbeRx.last[key] = rx
			sessionProbeRx.mu.Unlock()
			alive := had && rx > prev
			ok, rtt := pingTunnelIP(ip)
			if !ok && alive {
				// Client passes traffic but ignores server ICMP (firewall/NAT
				// policy). Not a loss; RTT simply unknown.
				ok, rtt = true, 0
			}
			recordSessionProbe(key, ok, rtt, time.Now())
		}()
	}
	wg.Wait()
}

// applySessionProbes attaches the sliding-window probe stats to the sessions
// returned by /api/sessions.
func applySessionProbes(sessions []session.VPNSession, now time.Time) {
	sessionProbeHistory.mu.Lock()
	defer sessionProbeHistory.mu.Unlock()
	for i := range sessions {
		if !sessions[i].Online {
			continue
		}
		count, fails, loss, rtt := probeStats(sessionProbeHistory.hist[session.Key(sessions[i])], now)
		if count == 0 {
			continue
		}
		sessions[i].ProbeSamples = count
		sessions[i].ProbeFails = fails
		sessions[i].ProbeLossPct = loss
		sessions[i].ProbeRttMs = rtt
	}
}

func trailingProbeFailures(key string, now time.Time) int {
	sessionProbeHistory.mu.Lock()
	defer sessionProbeHistory.mu.Unlock()
	hist := sessionProbeHistory.hist[key]
	fails := 0
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].At.Before(now.Add(-sessionProbeWindow)) {
			break
		}
		if hist[i].OK {
			break
		}
		fails++
	}
	return fails
}

func pruneSessionProbeHistory(live map[string]bool) {
	sessionProbeHistory.mu.Lock()
	defer sessionProbeHistory.mu.Unlock()
	for k := range sessionProbeHistory.hist {
		if !live[k] {
			delete(sessionProbeHistory.hist, k)
		}
	}
	sessionProbeRx.mu.Lock()
	for k := range sessionProbeRx.last {
		if !live[k] {
			delete(sessionProbeRx.last, k)
		}
	}
	sessionProbeRx.mu.Unlock()
}

// l2tpProbeAlive reports whether the most recent session probe for an L2TP
// ppp interface succeeded. The L2TP reaper uses this to tell an orphaned ppp
// interface from a live plain-L2TP session that simply has no IPsec/IKE SA
// (iKuai keeps dialling L2TP when the IKE handshake cannot complete).
func l2tpProbeAlive(iface string, now time.Time) bool {
	sessionProbeHistory.mu.Lock()
	defer sessionProbeHistory.mu.Unlock()
	prefix := "l2tp|" + iface + "|"
	fresh := now.Add(-2 * sessionProbeInterval)
	for key, hist := range sessionProbeHistory.hist {
		if !strings.HasPrefix(key, prefix) || len(hist) == 0 {
			continue
		}
		last := hist[len(hist)-1]
		if last.OK && last.At.After(fresh) {
			return true
		}
	}
	return false
}

// probeHistorySummary renders the probe record for a session that has just
// dropped, so the "下线" event says whether the path was already failing.
func probeHistorySummary(key string) string {
	sessionProbeHistory.mu.Lock()
	hist := append([]sessionProbeSample(nil), sessionProbeHistory.hist[key]...)
	sessionProbeHistory.mu.Unlock()
	now := time.Now()
	count, fails, loss, _ := probeStats(hist, now)
	if count == 0 {
		return ""
	}
	var lastOK time.Time
	for _, s := range hist {
		if s.OK && s.At.After(lastOK) {
			lastOK = s.At
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "probe=%d/%d ok loss=%.0f%%", count-fails, count, loss)
	if lastOK.IsZero() {
		sb.WriteString(" last_probe_ok=never")
	} else {
		fmt.Fprintf(&sb, " last_probe_ok=%ds_ago", int(time.Since(lastOK).Seconds()))
	}
	return sb.String()
}

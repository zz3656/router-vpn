package main

import (
	"fmt"
	"os/exec"
	"regexp"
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

var pingRTTRE = regexp.MustCompile(`time[=<]\s*([0-9.]+)\s*ms`)

// pingTunnelIP sends one ICMP echo through the tunnel and reports success and
// the round-trip time in milliseconds.
func pingTunnelIP(ip string) (bool, float64) {
	out, err := exec.Command("ping", "-n", "-c", "1", "-W", "1", ip).Output()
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

// probeStats summarises the samples inside the sliding window.
func probeStats(samples []sessionProbeSample, now time.Time) (count, fails int, lossPct, avgRtt float64) {
	cut := now.Add(-sessionProbeWindow)
	var sum float64
	okCount := 0
	for _, s := range samples {
		if s.At.Before(cut) {
			continue
		}
		count++
		if !s.OK {
			fails++
			continue
		}
		okCount++
		sum += s.RTTms
	}
	if count > 0 {
		lossPct = float64(fails) * 100 / float64(count)
	}
	if okCount > 0 {
		avgRtt = sum / float64(okCount)
	}
	return
}

// probeSessions pings every online session's tunnel IP once. Runs in its own
// goroutine so a slow/unreachable client never blocks the session watcher.
func (a *App) probeSessions(sessions []VPNSession) {
	var wg sync.WaitGroup
	for _, s := range sessions {
		if !s.Online || s.TunnelIP == "" {
			continue
		}
		key, ip := sessionKey(s), s.TunnelIP
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, rtt := pingTunnelIP(ip)
			recordSessionProbe(key, ok, rtt, time.Now())
		}()
	}
	wg.Wait()
}

// applySessionProbes attaches the sliding-window probe stats to the sessions
// returned by /api/sessions.
func applySessionProbes(sessions []VPNSession, now time.Time) {
	sessionProbeHistory.mu.Lock()
	defer sessionProbeHistory.mu.Unlock()
	for i := range sessions {
		if !sessions[i].Online {
			continue
		}
		count, fails, loss, rtt := probeStats(sessionProbeHistory.hist[sessionKey(sessions[i])], now)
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

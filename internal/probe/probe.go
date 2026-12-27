// Package probe 负责在线会话的主动 ICMP 探测：采样历史、窗口统计、尾部失败
// 判定、L2TP 存活探针查询与探测摘要文本。探测结果只保存在内存里，不落盘。
package probe

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"router-vpn/internal/session"
	"router-vpn/internal/sysops"
)

// Interval is how often the server pings each online session's tunnel address
// to measure round-trip time and packet loss. Unlike the protocol's own
// keepalive this is an active probe from the server side, so when a session
// drops the recorded history tells whether the path was already failing (and
// in which direction) rather than just "it went away".
const Interval = 5 * time.Second

// Window is how much probe history is kept for the loss figure.
const Window = 60 * time.Second

// Sample is one probe result. OK=true with RTTms==0 means the client is alive
// but does not answer ICMP; such samples count toward loss but not the RTT
// average.
type Sample struct {
	At    time.Time
	OK    bool
	RTTms float64
}

var history = struct {
	mu   sync.Mutex
	hist map[string][]Sample
}{hist: map[string][]Sample{}}

// rx remembers each session's last receive counter so a probe can tell
// "client is alive but does not answer ICMP" (firewall/NAT/stack policy)
// apart from "the path is actually dead". The project adapts to the client:
// an unanswered echo is only counted as loss when the tunnel also shows no
// inbound traffic; RTT stays unknown (0) in that case and the UI renders "—".
var rx = struct {
	mu   sync.Mutex
	last map[string]int64
}{last: map[string]int64{}}

var pingRTTRE = regexp.MustCompile(`time[=<]\s*([0-9.]+)\s*ms`)

// Ping sends one ICMP echo through the tunnel and reports success and the
// round-trip time in milliseconds.
func Ping(ip string) (bool, float64) {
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

// Record appends a probe result to the session history and trims samples that
// fell out of the sliding window.
func Record(key string, ok bool, rtt float64, now time.Time) {
	history.mu.Lock()
	defer history.mu.Unlock()
	hist := append(history.hist[key], Sample{At: now, OK: ok, RTTms: rtt})
	cut := now.Add(-Window)
	i := 0
	for ; i < len(hist); i++ {
		if hist[i].At.After(cut) {
			break
		}
	}
	history.hist[key] = append([]Sample(nil), hist[i:]...)
}

// Stats summarises the samples inside the sliding window. Samples marked OK
// with RTTms==0 mean "alive but RTT not measurable" (client does not answer
// ICMP); they count against loss but not into the RTT average.
func Stats(samples []Sample, now time.Time) (count, fails int, lossPct, avgRtt float64) {
	cut := now.Add(-Window)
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

// Sessions pings every online session's tunnel IP once. Runs in its own
// goroutine so a slow/unreachable client never blocks the session watcher.
func Sessions(sessions []session.VPNSession) {
	var wg sync.WaitGroup
	for _, s := range sessions {
		if !s.Online || s.TunnelIP == "" {
			continue
		}
		key, ip, rxBytes := session.Key(s), s.TunnelIP, s.BytesRx
		wg.Add(1)
		go func() {
			defer wg.Done()
			rx.mu.Lock()
			prev, had := rx.last[key]
			rx.last[key] = rxBytes
			rx.mu.Unlock()
			alive := had && rxBytes > prev
			ok, rtt := Ping(ip)
			if !ok && alive {
				// Client passes traffic but ignores server ICMP (firewall/NAT
				// policy). Not a loss; RTT simply unknown.
				ok, rtt = true, 0
			}
			Record(key, ok, rtt, time.Now())
		}()
	}
	wg.Wait()
}

// Apply attaches the sliding-window probe stats to the sessions returned by
// /api/sessions.
func Apply(sessions []session.VPNSession, now time.Time) {
	history.mu.Lock()
	defer history.mu.Unlock()
	for i := range sessions {
		if !sessions[i].Online {
			continue
		}
		count, fails, loss, rtt := Stats(history.hist[session.Key(sessions[i])], now)
		if count == 0 {
			continue
		}
		sessions[i].ProbeSamples = count
		sessions[i].ProbeFails = fails
		sessions[i].ProbeLossPct = loss
		sessions[i].ProbeRttMs = rtt
	}
}

// TrailingFailures counts consecutive failed probes at the end of the window.
func TrailingFailures(key string, now time.Time) int {
	history.mu.Lock()
	defer history.mu.Unlock()
	hist := history.hist[key]
	fails := 0
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].At.Before(now.Add(-Window)) {
			break
		}
		if hist[i].OK {
			break
		}
		fails++
	}
	return fails
}

// Prune drops history and receive baselines for sessions that are no longer
// online.
func Prune(live map[string]bool) {
	history.mu.Lock()
	defer history.mu.Unlock()
	for k := range history.hist {
		if !live[k] {
			delete(history.hist, k)
		}
	}
	rx.mu.Lock()
	for k := range rx.last {
		if !live[k] {
			delete(rx.last, k)
		}
	}
	rx.mu.Unlock()
}

// L2TPAlive reports whether the most recent session probe for an L2TP ppp
// interface succeeded. The L2TP reaper uses this to tell an orphaned ppp
// interface from a live plain-L2TP session that simply has no IPsec/IKE SA
// (iKuAi keeps dialling L2TP when the IKE handshake cannot complete).
func L2TPAlive(iface string, now time.Time) bool {
	history.mu.Lock()
	defer history.mu.Unlock()
	prefix := "l2tp|" + iface + "|"
	fresh := now.Add(-2 * Interval)
	for key, hist := range history.hist {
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

// Summary renders the probe record for a session that has just dropped, so
// the "下线" event says whether the path was already failing.
func Summary(key string) string {
	history.mu.Lock()
	hist := append([]Sample(nil), history.hist[key]...)
	history.mu.Unlock()
	now := time.Now()
	count, fails, loss, _ := Stats(hist, now)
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

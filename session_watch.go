package main

import (
	"fmt"
	"math"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// sessionWatchInterval is how often live sessions are re-collected to emit
// connect/disconnect events and to compute per-session realtime throughput.
// It can be overridden with ROUTER_VPN_SESSION_WATCH_INTERVAL (for tests).
var sessionWatchInterval = 2 * time.Second

// sessionRateMinInterval avoids dividing by a tiny elapsed time when the
// handler and the watcher sample the same session almost simultaneously; in
// that case the last computed rate is reused until enough time has passed.
const sessionRateMinInterval = 500 * time.Millisecond

// sessionRateHold keeps the last measured throughput for a few seconds when
// the daemon status file has not refreshed its byte counters yet. OpenVPN
// writes its status every 2 seconds while handlers sample more often; without
// this hold, current throughput would visibly flicker to 0 B/s between writes.
const sessionRateHold = 6 * time.Second

// sessionKey identifies one live session across polls. OpenVPN includes the
// start time so a reconnect (new client id / new virtual address) is seen as
// a new session instead of looking like a counter reset.
func sessionKey(s VPNSession) string {
	switch s.Protocol {
	case "openvpn":
		return strings.Join([]string{"openvpn", s.ClientID, s.Username, s.TunnelIP, s.Remote, s.Since}, "|")
	case "l2tp":
		return strings.Join([]string{"l2tp", s.Interface, s.Username, s.TunnelIP, s.Since}, "|")
	default:
		return strings.Join([]string{s.Protocol, s.Username, s.TunnelIP, s.Remote}, "|")
	}
}

type sessionRateSample struct {
	at     time.Time
	rx, tx int64
	rxRate float64
	txRate float64
}

// sessionRateCache keeps the previous byte counters per live session so the
// next collection can turn cumulative counters into bytes/second values.
type sessionRateCache struct {
	mu      sync.Mutex
	samples map[string]sessionRateSample
}

func (c *sessionRateCache) apply(sessions []VPNSession, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.samples == nil {
		c.samples = make(map[string]sessionRateSample)
	}
	seen := make(map[string]bool, len(sessions))
	for i := range sessions {
		if !sessions[i].Online {
			continue
		}
		key := sessionKey(sessions[i])
		seen[key] = true
		prev, ok := c.samples[key]
		if !ok {
			c.samples[key] = sessionRateSample{at: now, rx: sessions[i].BytesRx, tx: sessions[i].BytesTx}
			continue
		}
		if sessions[i].BytesRx == prev.rx && sessions[i].BytesTx == prev.tx {
			if now.Sub(prev.at) <= sessionRateHold {
				sessions[i].RxRate, sessions[i].TxRate = prev.rxRate, prev.txRate
			} else {
				// Idle: expire the held rate and rebase the sample so a later
				// burst is not averaged over the whole idle period.
				prev.at, prev.rxRate, prev.txRate = now, 0, 0
				c.samples[key] = prev
				sessions[i].RxRate, sessions[i].TxRate = 0, 0
			}
			continue
		}
		dt := now.Sub(prev.at).Seconds()
		if dt < sessionRateMinInterval.Seconds() {
			sessions[i].RxRate, sessions[i].TxRate = prev.rxRate, prev.txRate
			continue
		}
		if sessions[i].BytesRx < prev.rx || sessions[i].BytesTx < prev.tx {
			// Counter reset / reconnected session with a reused key: never
			// emit a negative or wildly wrong rate.
			prev.at, prev.rx, prev.tx, prev.rxRate, prev.txRate = now, sessions[i].BytesRx, sessions[i].BytesTx, 0, 0
			c.samples[key] = prev
			sessions[i].RxRate, sessions[i].TxRate = 0, 0
			continue
		}
		rxRate := roundRate(float64(sessions[i].BytesRx-prev.rx) / dt)
		txRate := roundRate(float64(sessions[i].BytesTx-prev.tx) / dt)
		c.samples[key] = sessionRateSample{
			at: now, rx: sessions[i].BytesRx, tx: sessions[i].BytesTx,
			rxRate: rxRate, txRate: txRate,
		}
		sessions[i].RxRate, sessions[i].TxRate = rxRate, txRate
	}
	for key := range c.samples {
		if !seen[key] {
			delete(c.samples, key)
		}
	}
}

func roundRate(v float64) float64 {
	return math.Round(v*10) / 10
}

func (a *App) applySessionRates(sessions []VPNSession, now time.Time) {
	a.ratesOnce.Do(func() {
		a.rates = &sessionRateCache{}
	})
	a.rates.apply(sessions, now)
}

type sessionChange struct {
	Level    string
	Category string
	Message  string
	Details  string
	Key      string
	Offline  bool
}

func protocolEventName(protocol string) string {
	switch protocol {
	case "openvpn":
		return "OpenVPN"
	case "l2tp":
		return "L2TP"
	case "wireguard":
		return "WireGuard"
	default:
		return protocol
	}
}

// sessionEventMessage renders e.g. "OpenVPN 客户端上线：xunmeng（10.8.0.2，112.20.102.146:18719）".
func sessionEventMessage(action string, s VPNSession) string {
	ident := s.Username
	if ident == "" {
		ident = s.TunnelIP
	}
	if ident == "" {
		ident = s.Interface
	}
	var details []string
	if s.TunnelIP != "" && s.TunnelIP != ident {
		details = append(details, s.TunnelIP)
	}
	if s.Interface != "" {
		details = append(details, s.Interface)
	}
	if s.Remote != "" {
		details = append(details, s.Remote)
	}
	msg := protocolEventName(s.Protocol) + " 客户端" + action + "：" + ident
	if len(details) > 0 {
		msg += "（" + strings.Join(details, "，") + "）"
	}
	return msg
}

func sessionEventDetails(s VPNSession) string {
	parts := []string{"protocol=" + s.Protocol}
	if s.Username != "" {
		parts = append(parts, "user="+s.Username)
	}
	if s.TunnelIP != "" {
		parts = append(parts, "tunnel="+s.TunnelIP)
	}
	if s.Interface != "" {
		parts = append(parts, "interface="+s.Interface)
	}
	if s.Remote != "" {
		parts = append(parts, "remote="+s.Remote)
	}
	if s.Since != "" {
		parts = append(parts, "since="+s.Since)
	}
	parts = append(parts, fmt.Sprintf("rx=%d", s.BytesRx), fmt.Sprintf("tx=%d", s.BytesTx))
	return strings.Join(parts, " ")
}

// diffSessions reports which sessions appeared or disappeared between two
// snapshots, ordered deterministically by session key.
func diffSessions(prev, cur map[string]VPNSession) []sessionChange {
	var keys []string
	for k := range prev {
		if _, ok := cur[k]; !ok {
			keys = append(keys, k)
		}
	}
	for k := range cur {
		if _, ok := prev[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []sessionChange
	for _, k := range keys {
		if s, ok := cur[k]; ok {
			out = append(out, sessionChange{Level: "info", Category: "client", Message: sessionEventMessage("上线", s), Details: sessionEventDetails(s)})
		} else {
			out = append(out, sessionChange{Level: "info", Category: "client", Message: sessionEventMessage("下线", prev[k]), Details: sessionEventDetails(prev[k]), Key: k, Offline: true})
		}
	}
	return out
}

// remoteHost extracts the bare IP/host from values like
// "udp4:112.20.102.146:18019", "udp6:[2001:db8::1]:51820" or
// "203.0.113.10:51622".
func remoteHost(remote string) string {
	remote = strings.TrimSpace(remote)
	for _, prefix := range []string{"udp4:", "udp6:", "tcp4:", "tcp6:", "udp:", "tcp:"} {
		if strings.HasPrefix(remote, prefix) {
			remote = strings.TrimPrefix(remote, prefix)
			break
		}
	}
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return strings.Trim(host, "[]")
	}
	return remote
}

func openVPNSessionNewer(a, b VPNSession) bool {
	ta, ea := time.Parse(time.RFC3339, a.Since)
	tb, eb := time.Parse(time.RFC3339, b.Since)
	if ea == nil && eb == nil && !ta.Equal(tb) {
		return ta.After(tb)
	}
	ia, _ := strconv.Atoi(a.ClientID)
	ib, _ := strconv.Atoi(b.ClientID)
	if ia != ib {
		return ia > ib
	}
	return sessionKey(a) > sessionKey(b)
}

// pickDuplicateOpenVPNSessions returns older OpenVPN sessions that share a
// username and real-address host with a newer session. That happens when a
// router redials (for example after a link check failure) while the old
// session is still waiting for ping-restart to clean it up; client-killing
// the older session removes the duplicate immediately.
func pickDuplicateOpenVPNSessions(sessions []VPNSession) []VPNSession {
	groups := make(map[string][]VPNSession)
	for _, s := range sessions {
		if s.Protocol != "openvpn" || !s.Online || s.Username == "" {
			continue
		}
		key := s.Username
		groups[key] = append(groups[key], s)
	}
	var out []VPNSession
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		sort.SliceStable(group, func(i, j int) bool { return openVPNSessionNewer(group[i], group[j]) })
		out = append(out, group[1:]...)
	}
	sort.Slice(out, func(i, j int) bool { return sessionKey(out[i]) < sessionKey(out[j]) })
	return out
}

func (a *App) sessionLimitsByUser() map[string]int {
	a.mu.Lock()
	defer a.mu.Unlock()
	limits := make(map[string]int, len(a.State.Users))
	for _, u := range a.State.Users {
		if u.MaxSessions > 0 && u.Username != "" {
			limits[u.Username] = u.MaxSessions
		}
	}
	return limits
}

func sessionStartedAt(s VPNSession) time.Time {
	raw := strings.TrimSpace(s.Since)
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return t
		}
	}
	return time.Time{}
}

// pickSessionsOverLimit returns the oldest online OpenVPN/L2TP sessions that
// exceed a user's configured concurrent dial limit. WireGuard peers are not
// dial sessions and are managed by service permissions instead.
func pickSessionsOverLimit(sessions []VPNSession, limits map[string]int) []VPNSession {
	groups := make(map[string][]VPNSession)
	for _, s := range sessions {
		if !s.Online || s.Username == "" {
			continue
		}
		if s.Protocol != "openvpn" && s.Protocol != "l2tp" {
			continue
		}
		if limits[s.Username] <= 0 {
			continue
		}
		groups[s.Username] = append(groups[s.Username], s)
	}
	var out []VPNSession
	for username, group := range groups {
		limit := limits[username]
		if len(group) <= limit {
			continue
		}
		sort.SliceStable(group, func(i, j int) bool {
			ti, tj := sessionStartedAt(group[i]), sessionStartedAt(group[j])
			if !ti.Equal(tj) {
				return ti.Before(tj)
			}
			return sessionKey(group[i]) < sessionKey(group[j])
		})
		out = append(out, group[:len(group)-limit]...)
	}
	sort.Slice(out, func(i, j int) bool { return sessionKey(out[i]) < sessionKey(out[j]) })
	return out
}

// runSessionWatcher polls live sessions to record connect/disconnect events,
// maintain realtime throughput rates, and clean up duplicate OpenVPN sessions.
func (a *App) runSessionWatcher() {
	interval := sessionWatchInterval
	if raw := strings.TrimSpace(os.Getenv("ROUTER_VPN_SESSION_WATCH_INTERVAL")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d >= 200*time.Millisecond {
			interval = d
		}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var known map[string]VPNSession
	lastKill := make(map[string]time.Time)
	killed := make(map[string]time.Time)
	lastProbe := time.Time{}
	probeWarned := make(map[string]bool)
	for range ticker.C {
		sessions := a.collectSessions()
		now := time.Now()
		a.settleUsage(sessions, now)
		a.syncBandwidth(sessions)
		if now.Sub(lastProbe) >= sessionProbeInterval {
			lastProbe = now
			snapshot := sessions
			go a.probeSessions(snapshot)
		}
		cur := make(map[string]VPNSession, len(sessions))
		for _, s := range sessions {
			if s.Online {
				cur[sessionKey(s)] = s
			}
		}
		if known == nil {
			// Treat sessions already connected when the panel starts as
			// online so the event log and server journal contain a visible
			// baseline and duplicate sessions are cleaned immediately.
			known = make(map[string]VPNSession)
		}
		// A client-killed session may linger in the status file until the next
		// status write. Suppress its regular offline event once it disappears
		// (the kill itself was already logged) and never announce it again.
		for key, at := range killed {
			if _, present := cur[key]; !present {
				delete(known, key)
				delete(killed, key)
				continue
			}
			if time.Since(at) > time.Minute {
				delete(killed, key)
			}
		}
		for _, ev := range diffSessions(known, cur) {
			category := ev.Category
			if category == "" {
				category = "client"
			}
			details := ev.Details
			if ev.Offline {
				if sum := probeHistorySummary(ev.Key); sum != "" {
					details += " " + sum
				}
			}
			a.appendEventC(ev.Level, category, ev.Message, details)
		}
		live := make(map[string]bool, len(cur))
		for k := range cur {
			live[k] = true
		}
		pruneSessionProbeHistory(live)
		for _, s := range cur {
			k := sessionKey(s)
			if trailingProbeFailures(k, now) >= 3 {
				if !probeWarned[k] {
					probeWarned[k] = true
					a.appendEventC("warn", "client", "客户端隧道探测连续 3 次无响应："+sessionEventMessage("探测异常", s), sessionEventDetails(s))
				}
			} else if probeWarned[k] {
				delete(probeWarned, k)
			}
		}
		limits := a.sessionLimitsByUser()
		for _, excess := range pickSessionsOverLimit(sessions, limits) {
			key := sessionKey(excess)
			if _, isKilled := killed[key]; isKilled {
				continue
			}
			if time.Since(lastKill[key]) < 10*time.Second {
				continue
			}
			lastKill[key] = time.Now()
			var err error
			switch excess.Protocol {
			case "openvpn":
				err = terminateOpenVPNSession(excess.ClientID, excess.Username)
			case "l2tp":
				if !terminateL2TPSession(excess.Interface) {
					err = fmt.Errorf("无法断开接口 %s", excess.Interface)
				}
			}
			if err != nil {
				a.appendEventC("warn", "client", "自动断开超出拨号上限会话失败："+sessionEventMessage("下线", excess)+"："+err.Error(), sessionEventDetails(excess))
				continue
			}
			killed[key] = time.Now()
			a.appendEventC("info", "client", fmt.Sprintf("超过单账号拨号上限（%d），自动断开较旧会话：%s", limits[excess.Username], sessionEventMessage("下线", excess)), sessionEventDetails(excess))
		}
		// Legacy duplicate cleanup applies to accounts without an explicit
		// aggregate dial limit; capped accounts use pickSessionsOverLimit above.
		legacy := make([]VPNSession, 0, len(sessions))
		for _, s := range sessions {
			if limits[s.Username] > 0 {
				continue
			}
			legacy = append(legacy, s)
		}
		for _, dup := range pickDuplicateOpenVPNSessions(legacy) {
			key := sessionKey(dup)
			if _, isKilled := killed[key]; isKilled {
				continue
			}
			if time.Since(lastKill[key]) < 10*time.Second {
				continue
			}
			lastKill[key] = time.Now()
			if err := terminateOpenVPNSession(dup.ClientID, dup.Username); err != nil {
				a.appendEventC("warn", "client", "自动断开重复 OpenVPN 会话失败："+sessionEventMessage("下线", dup)+"："+err.Error(), sessionEventDetails(dup))
				continue
			}
			killed[key] = time.Now()
			a.appendEventC("info", "client", "自动断开重复会话："+sessionEventMessage("下线", dup), sessionEventDetails(dup))
		}
		known = cur
	}
}

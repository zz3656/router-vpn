// Package session holds VPN session snapshots and the pure logic over them:
// OpenVPN/L2TP parser output, session identity keys, throughput smoothing,
// duplicate / over-limit selection, event rendering and reaper peer sets.
// OS collection, process control and state mutation stay in internal/app.
package session

import (
	"fmt"
	"math"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type VPNSession struct {
	Protocol      string  `json:"protocol"`
	Interface     string  `json:"interface,omitempty"`
	ClientID      string  `json:"client_id,omitempty"`
	WGPublicKey   string  `json:"wg_public_key,omitempty"`
	Username      string  `json:"username"`
	TunnelIP      string  `json:"tunnel_ip"`
	RemoteIP      string  `json:"remote_ip,omitempty"`
	RemotePort    string  `json:"remote_port,omitempty"`
	OnlineSeconds int64   `json:"online_seconds"`
	Remote        string  `json:"remote"`
	Since         string  `json:"since"`
	BytesRx       int64   `json:"bytes_rx"`
	BytesTx       int64   `json:"bytes_tx"`
	RxRate        float64 `json:"rx_rate"`
	TxRate        float64 `json:"tx_rate"`
	Online        bool    `json:"online"`
	LastHandshake int64   `json:"last_handshake,omitempty"`

	// Per-account billing-period cumulative counters, enriched by the API
	// from the durable usage ledger. BytesRx/BytesTx above remain the
	// counters for this individual connection/session.
	PeriodRxBytes    int64  `json:"period_rx_bytes,omitempty"`
	PeriodTxBytes    int64  `json:"period_tx_bytes,omitempty"`
	PeriodTotalBytes int64  `json:"period_total_bytes,omitempty"`
	QuotaBytes       int64  `json:"quota_bytes,omitempty"`
	PeriodKey        string `json:"period_key,omitempty"`

	// Active probe (server pings the tunnel IP every few seconds).
	ProbeSamples int     `json:"probe_samples,omitempty"`
	ProbeFails   int     `json:"probe_fails,omitempty"`
	ProbeLossPct float64 `json:"probe_loss_pct,omitempty"`
	ProbeRttMs   float64 `json:"probe_rtt_ms,omitempty"`
}

// StartedAt parses the session's Since timestamp.
func StartedAt(s VPNSession) time.Time {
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

// OnlineSeconds reports how long the session has been online at now.
func OnlineSeconds(s VPNSession, now time.Time) int64 {
	started := StartedAt(s)
	if started.IsZero() {
		return 0
	}
	secs := int64(now.Sub(started).Seconds())
	if secs < 0 {
		return 0
	}
	return secs
}

// SplitRemoteIPPort splits OpenVPN/WireGuard/L2TP remote endpoint strings into
// host and port.
func SplitRemoteIPPort(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	// OpenVPN reports "udp4:1.2.3.4:51820" or "udp6:[2001:db8::1]:51820";
	// WireGuard reports "1.2.3.4:51820" or "[2001:db8::1]:51820".
	if idx := strings.IndexByte(s, ':'); idx > 0 {
		prefix := strings.ToLower(s[:idx])
		switch prefix {
		case "udp4", "udp6", "tcp4", "tcp6":
			s = s[idx+1:]
		}
	}
	if host, port, err := net.SplitHostPort(s); err == nil {
		host = strings.Trim(strings.TrimSpace(host), "[]")
		if host == "" {
			return "", ""
		}
		return host, port
	}
	// L2TP peers are reported as a bare IP (xl2tpd userspace logs do not
	// include the UDP source port); return the IP and leave the port empty.
	if ip := net.ParseIP(strings.Trim(s, "[]")); ip != nil {
		return ip.String(), ""
	}
	return s, ""
}

// RemoteHost extracts the bare IP/host from values like
// "udp4:112.20.102.146:18019", "udp6:[2001:db8::1]:51820" or
// "203.0.113.10:51622".
func RemoteHost(remote string) string {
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

// Key identifies one live session across polls. OpenVPN includes the
// start time so a reconnect (new client id / new virtual address) is seen as
// a new session instead of looking like a counter reset.
func Key(s VPNSession) string {
	switch s.Protocol {
	case "openvpn":
		return strings.Join([]string{"openvpn", s.ClientID, s.Username, s.TunnelIP, s.Remote, s.Since}, "|")
	case "l2tp":
		return strings.Join([]string{"l2tp", s.Interface, s.Username, s.TunnelIP, s.Since}, "|")
	default:
		return strings.Join([]string{s.Protocol, s.Username, s.TunnelIP, s.Remote}, "|")
	}
}

const (
	// rateMinInterval avoids dividing by a tiny elapsed time when the
	// handler and the watcher sample the same session almost simultaneously; in
	// that case the last computed rate is reused until enough time has passed.
	rateMinInterval = 500 * time.Millisecond

	// rateHold keeps the last measured throughput for a few seconds when
	// the daemon status file has not refreshed its byte counters yet. OpenVPN
	// writes its status every 2 seconds while handlers sample more often; without
	// this hold, current throughput would visibly flicker to 0 B/s between writes.
	rateHold = 6 * time.Second
)

type rateSample struct {
	at     time.Time
	rx, tx int64
	rxRate float64
	txRate float64
}

// RateCache keeps the previous byte counters per live session so the next
// collection can turn cumulative counters into bytes/second values.
type RateCache struct {
	mu      sync.Mutex
	samples map[string]rateSample
}

// Apply fills RxRate/TxRate for every online session in sessions.
func (c *RateCache) Apply(sessions []VPNSession, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.samples == nil {
		c.samples = make(map[string]rateSample)
	}
	seen := make(map[string]bool, len(sessions))
	for i := range sessions {
		if !sessions[i].Online {
			continue
		}
		key := Key(sessions[i])
		seen[key] = true
		prev, ok := c.samples[key]
		if !ok {
			c.samples[key] = rateSample{at: now, rx: sessions[i].BytesRx, tx: sessions[i].BytesTx}
			continue
		}
		if sessions[i].BytesRx == prev.rx && sessions[i].BytesTx == prev.tx {
			if now.Sub(prev.at) <= rateHold {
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
		if dt < rateMinInterval.Seconds() {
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
		c.samples[key] = rateSample{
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

// Change is one online/offline transition produced by Diff.
type Change struct {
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

// EventMessage renders e.g. "OpenVPN 客户端上线：xunmeng（10.8.0.2，112.20.102.146:18719）".
func EventMessage(action string, s VPNSession) string {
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

func EventDetails(s VPNSession) string {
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

// Diff reports which sessions appeared or disappeared between two snapshots,
// ordered deterministically by session key.
func Diff(prev, cur map[string]VPNSession) []Change {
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
	var out []Change
	for _, k := range keys {
		if s, ok := cur[k]; ok {
			out = append(out, Change{Level: "info", Category: "client", Message: EventMessage("上线", s), Details: EventDetails(s)})
		} else {
			out = append(out, Change{Level: "info", Category: "client", Message: EventMessage("下线", prev[k]), Details: EventDetails(prev[k]), Key: k, Offline: true})
		}
	}
	return out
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
	return Key(a) > Key(b)
}

// PickDuplicateOpenVPNSessions returns older OpenVPN sessions that share a
// username and real-address host with a newer session. That happens when a
// router redials (for example after a link check failure) while the old
// session is still waiting for ping-restart to clean it up; client-killing
// the older session removes the duplicate immediately.
func PickDuplicateOpenVPNSessions(sessions []VPNSession) []VPNSession {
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
	sort.Slice(out, func(i, j int) bool { return Key(out[i]) < Key(out[j]) })
	return out
}

// PickSessionsOverLimit returns the oldest online OpenVPN/L2TP sessions that
// exceed a user's configured concurrent dial limit. WireGuard peers are not
// dial sessions and are managed by service permissions instead.
func PickSessionsOverLimit(sessions []VPNSession, limits map[string]int) []VPNSession {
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
			ti, tj := StartedAt(group[i]), StartedAt(group[j])
			if !ti.Equal(tj) {
				return ti.Before(tj)
			}
			return Key(group[i]) < Key(group[j])
		})
		out = append(out, group[:len(group)-limit]...)
	}
	sort.Slice(out, func(i, j int) bool { return Key(out[i]) < Key(out[j]) })
	return out
}

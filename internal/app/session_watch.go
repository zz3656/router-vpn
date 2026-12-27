package app

import (
	"fmt"
	"os"
	"router-vpn/internal/probe"
	"router-vpn/internal/session"
	"strings"
	"time"
)

// sessionWatchInterval is how often live sessions are re-collected to emit
// connect/disconnect events and to compute per-session realtime throughput.
// It can be overridden with ROUTER_VPN_SESSION_WATCH_INTERVAL (for tests).
var sessionWatchInterval = 2 * time.Second

func (a *App) applySessionRates(sessions []session.VPNSession, now time.Time) {
	a.ratesOnce.Do(func() {
		a.rates = &session.RateCache{}
	})
	a.rates.Apply(sessions, now)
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
	var known map[string]session.VPNSession
	lastKill := make(map[string]time.Time)
	killed := make(map[string]time.Time)
	lastProbe := time.Time{}
	probeWarned := make(map[string]bool)
	for range ticker.C {
		if a.frozen.Load() {
			continue
		}
		sessions := a.collectSessions()
		now := time.Now()
		a.settleUsage(sessions, now)
		a.syncBandwidth(sessions)
		if now.Sub(lastProbe) >= probe.Interval {
			lastProbe = now
			snapshot := sessions
			go probe.Sessions(snapshot)
		}
		cur := make(map[string]session.VPNSession, len(sessions))
		for _, s := range sessions {
			if s.Online {
				cur[session.Key(s)] = s
			}
		}
		if known == nil {
			// Treat sessions already connected when the panel starts as
			// online so the event log and server journal contain a visible
			// baseline and duplicate sessions are cleaned immediately.
			known = make(map[string]session.VPNSession)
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
		for _, ev := range session.Diff(known, cur) {
			category := ev.Category
			if category == "" {
				category = "client"
			}
			details := ev.Details
			if ev.Offline {
				if sum := probe.Summary(ev.Key); sum != "" {
					details += " " + sum
				}
			}
			a.appendEventC(ev.Level, category, ev.Message, details)
		}
		live := make(map[string]bool, len(cur))
		for k := range cur {
			live[k] = true
		}
		probe.Prune(live)
		for _, s := range cur {
			k := session.Key(s)
			if probe.TrailingFailures(k, now) >= 3 {
				if !probeWarned[k] {
					probeWarned[k] = true
					a.appendEventC("warn", "client", "客户端隧道探测连续 3 次无响应："+session.EventMessage("探测异常", s), session.EventDetails(s))
				}
			} else if probeWarned[k] {
				delete(probeWarned, k)
			}
		}
		limits := a.sessionLimitsByUser()
		for _, excess := range session.PickSessionsOverLimit(sessions, limits) {
			key := session.Key(excess)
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
				a.appendEventC("warn", "client", "自动断开超出拨号上限会话失败："+session.EventMessage("下线", excess)+"："+err.Error(), session.EventDetails(excess))
				continue
			}
			killed[key] = time.Now()
			a.appendEventC("info", "client", fmt.Sprintf("超过单账号拨号上限（%d），自动断开较旧会话：%s", limits[excess.Username], session.EventMessage("下线", excess)), session.EventDetails(excess))
		}
		// Legacy duplicate cleanup applies to accounts without an explicit
		// aggregate dial limit; capped accounts use session.PickSessionsOverLimit above.
		legacy := make([]session.VPNSession, 0, len(sessions))
		for _, s := range sessions {
			if limits[s.Username] > 0 {
				continue
			}
			legacy = append(legacy, s)
		}
		for _, dup := range session.PickDuplicateOpenVPNSessions(legacy) {
			key := session.Key(dup)
			if _, isKilled := killed[key]; isKilled {
				continue
			}
			if time.Since(lastKill[key]) < 10*time.Second {
				continue
			}
			lastKill[key] = time.Now()
			if err := terminateOpenVPNSession(dup.ClientID, dup.Username); err != nil {
				a.appendEventC("warn", "client", "自动断开重复 OpenVPN 会话失败："+session.EventMessage("下线", dup)+"："+err.Error(), session.EventDetails(dup))
				continue
			}
			killed[key] = time.Now()
			a.appendEventC("info", "client", "自动断开重复会话："+session.EventMessage("下线", dup), session.EventDetails(dup))
		}
		known = cur
	}
}

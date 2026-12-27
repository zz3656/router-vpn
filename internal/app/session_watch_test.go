package app

import (
	"router-vpn/internal/session"
	"testing"
	"time"
)

func ovpnSession(clientID, ip, tunnel, since string, rx, tx int64) session.VPNSession {
	return session.VPNSession{
		Protocol: "openvpn", ClientID: clientID, Username: "xunmeng",
		Remote: "udp4:" + ip, TunnelIP: tunnel, Since: since,
		BytesRx: rx, BytesTx: tx, Online: true,
	}
}

func TestRemoteHost(t *testing.T) {
	cases := map[string]string{
		"udp4:112.20.102.146:18019": "112.20.102.146",
		"udp6:[2001:db8::1]:51820":  "2001:db8::1",
		"203.0.113.10:51622":        "203.0.113.10",
		"udp4:203.0.113.10:1":       "203.0.113.10",
		"":                          "",
	}
	for in, want := range cases {
		if got := session.RemoteHost(in); got != want {
			t.Errorf("session.RemoteHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSessionKeyChangesOnReconnect(t *testing.T) {
	oldS := ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 0, 0)
	newS := ovpnSession("9", "112.20.102.146:18019", "10.8.0.4", "2026-12-21T17:06:00Z", 0, 0)
	if session.Key(oldS) == session.Key(newS) {
		t.Fatal("reconnected session must have a different key")
	}
	same := ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 100, 200)
	if session.Key(oldS) != session.Key(same) {
		t.Fatal("same session across polls must keep its key")
	}
}

func TestDiffSessionsEmitsOnlineAndOffline(t *testing.T) {
	oldS := ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 0, 0)
	newS := ovpnSession("9", "112.20.102.146:18769", "10.8.0.4", "2026-12-21T17:06:00Z", 0, 0)
	prev := map[string]session.VPNSession{session.Key(oldS): oldS}
	cur := map[string]session.VPNSession{session.Key(newS): newS}
	events := session.Diff(prev, cur)
	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d: %+v", len(events), events)
	}
	msgs := []string{events[0].Message, events[1].Message}
	foundOff, foundOn := false, false
	for _, m := range msgs {
		if m == "OpenVPN 客户端下线：xunmeng（10.8.0.3，udp4:112.20.102.146:18019）" {
			foundOff = true
		}
		if m == "OpenVPN 客户端上线：xunmeng（10.8.0.4，udp4:112.20.102.146:18769）" {
			foundOn = true
		}
	}
	if !foundOff || !foundOn {
		t.Fatalf("unexpected messages: %v", msgs)
	}
	if len(session.Diff(prev, prev)) != 0 {
		t.Fatal("unchanged snapshots should produce no events")
	}
}

func TestSessionRateCacheComputesBytesPerSecond(t *testing.T) {
	c := &session.RateCache{}
	s := ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 1000, 2000)
	t0 := time.Unix(1000, 0)
	sessions := []session.VPNSession{s}
	c.Apply(sessions, t0)
	if sessions[0].RxRate != 0 || sessions[0].TxRate != 0 {
		t.Fatalf("first sample should have zero rate, got %v/%v", sessions[0].RxRate, sessions[0].TxRate)
	}
	sessions = []session.VPNSession{ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 3000, 5000)}
	c.Apply(sessions, t0.Add(2*time.Second))
	if sessions[0].RxRate != 1000 || sessions[0].TxRate != 1500 {
		t.Fatalf("rate = %v/%v, want 1000/1500", sessions[0].RxRate, sessions[0].TxRate)
	}
	// A nearly simultaneous sample reuses the previous rate instead of
	// dividing the delta by a tiny elapsed time.
	fast := []session.VPNSession{ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 3010, 5010)}
	c.Apply(fast, t0.Add(2*time.Second+50*time.Millisecond))
	if fast[0].RxRate != 1000 || fast[0].TxRate != 1500 {
		t.Fatalf("fast sample rate = %v/%v, want reused 1000/1500", fast[0].RxRate, fast[0].TxRate)
	}
	// Counter resets (new session reusing nothing) never produce negative rates.
	reset := []session.VPNSession{ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 5, 5)}
	c.Apply(reset, t0.Add(6*time.Second))
	if reset[0].RxRate != 0 || reset[0].TxRate != 0 {
		t.Fatalf("reset counters rate = %v/%v, want 0/0", reset[0].RxRate, reset[0].TxRate)
	}
}

func TestSessionRateCacheHoldsAcrossUnchangedSamples(t *testing.T) {
	c := &session.RateCache{}
	t0 := time.Unix(2000, 0)
	s := []session.VPNSession{ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 1000, 2000)}
	c.Apply(s, t0)
	s = []session.VPNSession{ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 3000, 5000)}
	c.Apply(s, t0.Add(2*time.Second))
	if s[0].RxRate != 1000 || s[0].TxRate != 1500 {
		t.Fatalf("initial rate = %v/%v, want 1000/1500", s[0].RxRate, s[0].TxRate)
	}
	// Status file not rewritten yet: hold the last rate instead of flickering to 0.
	s = []session.VPNSession{ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 3000, 5000)}
	c.Apply(s, t0.Add(4*time.Second))
	if s[0].RxRate != 1000 || s[0].TxRate != 1500 {
		t.Fatalf("held rate = %v/%v, want 1000/1500", s[0].RxRate, s[0].TxRate)
	}
	// After the hold window an idle session reports 0.
	s = []session.VPNSession{ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 3000, 5000)}
	c.Apply(s, t0.Add(9*time.Second))
	if s[0].RxRate != 0 || s[0].TxRate != 0 {
		t.Fatalf("expired rate = %v/%v, want 0/0", s[0].RxRate, s[0].TxRate)
	}
	// A later burst is averaged from the idle rebase, not over the idle gap.
	s = []session.VPNSession{ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 3600, 5600)}
	c.Apply(s, t0.Add(11*time.Second))
	if s[0].RxRate != 300 || s[0].TxRate != 300 {
		t.Fatalf("post-idle burst rate = %v/%v, want 300/300", s[0].RxRate, s[0].TxRate)
	}
}

func TestPickDuplicateOpenVPNSessionsKeepsNewest(t *testing.T) {
	oldS := ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 10, 20)
	newS := ovpnSession("9", "112.20.102.146:18769", "10.8.0.4", "2026-12-21T17:06:00Z", 0, 0)
	sessions := []session.VPNSession{oldS, newS}
	kills := session.PickDuplicateOpenVPNSessions(sessions)
	if len(kills) != 1 {
		t.Fatalf("expected 1 duplicate to kill, got %d: %+v", len(kills), kills)
	}
	if kills[0].ClientID != "8" || kills[0].TunnelIP != "10.8.0.3" {
		t.Fatalf("killed wrong session: %+v", kills[0])
	}
	if kills := session.PickDuplicateOpenVPNSessions([]session.VPNSession{newS}); len(kills) != 0 {
		t.Fatalf("single session must not be killed: %+v", kills)
	}
}

func TestPickDuplicateOpenVPNSessionsSingleSessionPerUser(t *testing.T) {
	a := ovpnSession("8", "112.20.102.146:18019", "10.8.0.3", "2026-12-21T17:04:17Z", 0, 0)
	// Same username from a different source address is still a duplicate:
	// a router that reconnects through another NAT port/host must not leave
	// two online rows for one user.
	b := ovpnSession("9", "198.51.100.9:18769", "10.8.0.4", "2026-12-21T17:06:00Z", 0, 0)
	kills := session.PickDuplicateOpenVPNSessions([]session.VPNSession{a, b})
	if len(kills) != 1 || kills[0].ClientID != "8" {
		t.Fatalf("expected older same-user session to be killed, got %+v", kills)
	}
	// A second user is a separate session and must be kept.
	otherUser := b
	otherUser.Username = "other"
	if kills := session.PickDuplicateOpenVPNSessions([]session.VPNSession{a, otherUser}); len(kills) != 0 {
		t.Fatalf("sessions of different users must be kept: %+v", kills)
	}
	wg := session.VPNSession{Protocol: "wireguard", Username: "xunmeng", TunnelIP: "10.66.0.2", Remote: "112.20.102.146:51820", Online: true}
	if kills := session.PickDuplicateOpenVPNSessions([]session.VPNSession{a, wg}); len(kills) != 0 {
		t.Fatalf("non-openvpn sessions must be ignored: %+v", kills)
	}
}

func TestL2TPKeyChangesOnReconnect(t *testing.T) {
	a := session.VPNSession{Protocol: "l2tp", Interface: "ppp0", Username: "xunmeng", TunnelIP: "10.77.0.2", Since: "2026-12-21T17:31:00Z", Online: true}
	b := a
	b.Since = "2026-12-21T17:32:00Z"
	if session.Key(a) == session.Key(b) {
		t.Fatal("reconnected L2TP session on the same ppp interface must change key")
	}
}

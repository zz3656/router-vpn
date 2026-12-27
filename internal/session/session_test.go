package session

import (
	"strings"
	"testing"
	"time"
)

func TestKeyAndRemoteHelpers(t *testing.T) {
	s := VPNSession{Protocol: "openvpn", ClientID: "8", Username: "alice", TunnelIP: "10.8.0.3", Remote: "udp4:203.0.113.10:51622", Since: "2026-12-21T17:04:17Z"}
	if got := Key(s); !strings.Contains(got, "openvpn|8|alice|10.8.0.3|") {
		t.Fatalf("Key = %q", got)
	}
	if got := RemoteHost("udp4:203.0.113.10:51622"); got != "203.0.113.10" {
		t.Fatalf("RemoteHost = %q", got)
	}
	ip, port := SplitRemoteIPPort("udp6:[2001:db8::1]:51820")
	if ip != "2001:db8::1" || port != "51820" {
		t.Fatalf("SplitRemoteIPPort = %q %q", ip, port)
	}
}

func TestRateCacheComputesAndHolds(t *testing.T) {
	var c RateCache
	t0 := time.Unix(1000, 0)
	s := VPNSession{Protocol: "openvpn", ClientID: "8", Username: "alice", TunnelIP: "10.8.0.3", Remote: "udp4:203.0.113.10:51622", Since: "2026-12-21T17:04:17Z", BytesRx: 1000, BytesTx: 2000, Online: true}
	sessions := []VPNSession{s}
	c.Apply(sessions, t0)
	if sessions[0].RxRate != 0 || sessions[0].TxRate != 0 {
		t.Fatalf("first sample should be zero, got %v/%v", sessions[0].RxRate, sessions[0].TxRate)
	}
	s.BytesRx, s.BytesTx = 3000, 5000
	sessions = []VPNSession{s}
	c.Apply(sessions, t0.Add(2*time.Second))
	if sessions[0].RxRate != 1000 || sessions[0].TxRate != 1500 {
		t.Fatalf("rate = %v/%v", sessions[0].RxRate, sessions[0].TxRate)
	}
	sessions = []VPNSession{s}
	c.Apply(sessions, t0.Add(4*time.Second))
	if sessions[0].RxRate != 1000 || sessions[0].TxRate != 1500 {
		t.Fatalf("held rate = %v/%v", sessions[0].RxRate, sessions[0].TxRate)
	}
}

func TestPickDuplicateAndOverLimit(t *testing.T) {
	oldS := VPNSession{Protocol: "openvpn", ClientID: "8", Username: "alice", TunnelIP: "10.8.0.3", Remote: "udp4:203.0.113.10:18019", Since: "2026-12-21T17:04:17Z", Online: true}
	newS := VPNSession{Protocol: "openvpn", ClientID: "9", Username: "alice", TunnelIP: "10.8.0.4", Remote: "udp4:203.0.113.10:18769", Since: "2026-12-21T17:06:00Z", Online: true}
	dups := PickDuplicateOpenVPNSessions([]VPNSession{newS, oldS})
	if len(dups) != 1 || dups[0].ClientID != "8" {
		t.Fatalf("dups = %+v", dups)
	}
	over := PickSessionsOverLimit([]VPNSession{newS, oldS}, map[string]int{"alice": 1})
	if len(over) != 1 || over[0].ClientID != "8" {
		t.Fatalf("over = %+v", over)
	}
}

func TestDiffOrderAndEvents(t *testing.T) {
	a := VPNSession{Protocol: "openvpn", Username: "alice", TunnelIP: "10.8.0.2", Online: true}
	b := VPNSession{Protocol: "l2tp", Username: "bob", TunnelIP: "10.77.0.2", Interface: "ppp0", Online: true}
	prev := map[string]VPNSession{Key(a): a}
	cur := map[string]VPNSession{Key(b): b}
	changes := Diff(prev, cur)
	if len(changes) != 2 || changes[0].Offline || !changes[1].Offline {
		t.Fatalf("changes = %+v", changes)
	}
}

func TestParseOpenVPNAndL2TP(t *testing.T) {
	status := "OpenVPN CLIENT LIST\n" +
		"Updated,Sun Dec 20 15:00:00 2026\n" +
		"Common Name,Real Address,Bytes Received,Bytes Sent,Connected Since\n" +
		"alice,203.0.113.10:51622,123456,654321,Sun Dec 20 14:40:00 2026\n" +
		"ROUTING TABLE\n" +
		"Virtual Address,Common Name,Real Address,Last Ref\n" +
		"10.8.0.2,alice,203.0.113.10:51622,Sun Dec 20 15:00:00 2026\n" +
		"GLOBAL STATS\nMax bcast/mcast queue length,0\nEND\n"
	if got := ParseOpenVPN(strings.NewReader(status)); len(got) != 1 || got[0].Username != "alice" || got[0].TunnelIP != "10.8.0.2" {
		t.Fatalf("ParseOpenVPN = %+v", got)
	}
	out := "3: ppp0    inet 10.77.0.1 peer 10.77.0.2/32 scope global ppp0\n"
	got := ParseL2TP(out, nil, map[string]string{"ppp0": "198.51.100.7"}, map[string]string{"ppp0": "alice"})
	if len(got) != 1 || got[0].Username != "alice" || got[0].TunnelIP != "10.77.0.2" || got[0].Remote != "198.51.100.7" {
		t.Fatalf("ParseL2TP = %+v", got)
	}
}

func TestReaperPeerSets(t *testing.T) {
	peers, ok := XFRMPeerSet("src 10.0.0.1 dst 198.51.100.7\n\tdir out\n")
	if !ok || !peers["198.51.100.7"] {
		t.Fatalf("XFRMPeerSet = %+v %v", peers, ok)
	}
	ike := IKEPeerSet("	ikuai[1]: ESTABLISHED 3 seconds ago, 172.16.0.2[ikuai]...198.51.100.7[198.51.100.7]")
	if !ike["198.51.100.7"] {
		t.Fatalf("IKEPeerSet = %+v", ike)
	}
	stale := PickStaleL2TPInterfaces(map[string]string{"ppp0": "198.51.100.7", "ppp1": "198.51.100.8"}, map[string]bool{"198.51.100.7": true})
	if len(stale) != 1 || stale[0] != "ppp1" {
		t.Fatalf("PickStaleL2TPInterfaces = %+v", stale)
	}
	if !IsPPPInterface("ppp12") || IsPPPInterface("eth0") {
		t.Fatal("IsPPPInterface mismatch")
	}
}

package app

import (
	"os"
	"path/filepath"
	"router-vpn/internal/session"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/domain"
)

func TestParseOpenVPNSessionsVersion1(t *testing.T) {
	status := `OpenVPN CLIENT LIST
Updated,Sun Dec 20 15:00:00 2026
Common Name,Real Address,Bytes Received,Bytes Sent,Connected Since
alice,203.0.113.10:51622,123456,654321,Sun Dec 20 14:40:00 2026
ROUTING TABLE
Virtual Address,Common Name,Real Address,Last Ref
10.8.0.2,alice,203.0.113.10:51622,Sun Dec 20 15:00:00 2026
GLOBAL STATS
Max bcast/mcast queue length,0
END
`
	sessions := session.ParseOpenVPN(strings.NewReader(status))
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	s := sessions[0]
	if s.Protocol != "openvpn" || s.Username != "alice" {
		t.Fatalf("unexpected protocol/username: %+v", s)
	}
	if s.Remote != "203.0.113.10:51622" {
		t.Errorf("remote = %q", s.Remote)
	}
	if s.TunnelIP != "10.8.0.2" {
		t.Errorf("v1 routing table should supply virtual address 10.8.0.2, got %q", s.TunnelIP)
	}
	if s.BytesRx != 123456 || s.BytesTx != 654321 {
		t.Errorf("bytes = %d/%d", s.BytesRx, s.BytesTx)
	}
	wantSince, _ := time.ParseInLocation("2006-01-02 15:04:05", "2026-12-20 14:40:00", time.Local)
	if s.Since != wantSince.Format(time.RFC3339) {
		t.Errorf("since = %q, want %q", s.Since, wantSince.Format(time.RFC3339))
	}
	if !s.Online {
		t.Error("session should be online")
	}
}

func TestParseOpenVPNSessionsVersion2(t *testing.T) {
	status := `OpenVPN CLIENT LIST
Updated,Sun Dec 20 15:00:00 2026
Common Name,Real Address,Bytes Received,Bytes Sent,Connected Since
CLIENT_LIST,Common Name,Real Address,Virtual Address,Virtual IPv6 Address,Bytes Received,Bytes Sent,Connected Since,Connected Since (time_t),Username,Client ID,Peer ID,Data Channel Cipher
CLIENT_LIST,bob,198.51.100.7:40000,10.8.0.3,,111,222,Sun Dec 20 14:00:00 2026,1766210400,bob,0,0,AES-256-GCM
ROUTING TABLE
Virtual Address,Common Name,Real Address,Last Ref
10.8.0.3,bob,198.51.100.7:40000,Sun Dec 20 15:00:00 2026
GLOBAL STATS
Max bcast/mcast queue length,0
END
`
	sessions := session.ParseOpenVPN(strings.NewReader(status))
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	s := sessions[0]
	if s.Username != "bob" || s.TunnelIP != "10.8.0.3" || s.Remote != "198.51.100.7:40000" {
		t.Fatalf("unexpected session: %+v", s)
	}
	if s.BytesRx != 111 || s.BytesTx != 222 {
		t.Errorf("bytes = %d/%d", s.BytesRx, s.BytesTx)
	}
	if s.ClientID != "0" {
		t.Errorf("client id = %q, want 0", s.ClientID)
	}
	want := time.Unix(1766210400, 0).Format(time.RFC3339)
	if s.Since != want {
		t.Errorf("since = %q, want %q", s.Since, want)
	}
}

func TestParseOpenVPNSessionsVersion2RealHeaderPrefix(t *testing.T) {
	// OpenVPN 2.6 writes typed rows: HEADER,CLIENT_LIST,... and CLIENT_LIST,...
	status := `TITLE,OpenVPN 2.7.0 x86_64-pc-linux-gnu
TIME,Mon Dec 21 21:00:00 2026,1766322000
HEADER,CLIENT_LIST,Common Name,Real Address,Virtual Address,Virtual IPv6 Address,Bytes Received,Bytes Sent,Connected Since,Connected Since (time_t),Username,Client ID,Peer ID,Data Channel Cipher
CLIENT_LIST,erin,198.51.100.20:41000,10.8.0.10,,1000,2000,Mon Dec 21 20:00:00 2026,1766318400,erin,1,2,AES-256-GCM
HEADER,ROUTING_TABLE,Virtual Address,Common Name,Real Address,Last Ref,Last Ref (time_t)
ROUTING_TABLE,10.8.0.10,erin,198.51.100.20:41000,Mon Dec 21 21:00:00 2026,1766322000
GLOBAL_STATS,Max bcast/mcast queue length,0
END
`
	sessions := session.ParseOpenVPN(strings.NewReader(status))
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d: %+v", len(sessions), sessions)
	}
	s := sessions[0]
	if s.Username != "erin" || s.TunnelIP != "10.8.0.10" || s.Remote != "198.51.100.20:41000" {
		t.Fatalf("unexpected session: %+v", s)
	}
	if s.BytesRx != 1000 || s.BytesTx != 2000 {
		t.Errorf("bytes = %d/%d", s.BytesRx, s.BytesTx)
	}
	if s.Since != time.Unix(1766318400, 0).Format(time.RFC3339) {
		t.Errorf("since = %q", s.Since)
	}
}

func TestParseOpenVPNSessionsVersion3RealHeaderPrefix(t *testing.T) {
	status := "TITLE\tOpenVPN 2.7.0 x86_64-pc-linux-gnu\n" +
		"TIME\tMon Dec 21 21:00:00 2026,1766322000\n" +
		"HEADER\tCLIENT_LIST\tCommon Name\tReal Address\tVirtual Address\tVirtual IPv6 Address\tBytes Received\tBytes Sent\tConnected Since\tConnected Since (time_t)\tUsername\tClient ID\tPeer ID\tData Channel Cipher\n" +
		"CLIENT_LIST\tfrank\t192.0.2.30:50000\t10.8.0.11\t\t55\t66\tMon Dec 21 20:30:00 2026\t1766320200\tfrank\t3\t4\tAES-256-GCM\n" +
		"HEADER\tROUTING_TABLE\tVirtual Address\tCommon Name\tReal Address\tLast Ref\tLast Ref (time_t)\n" +
		"ROUTING_TABLE\t10.8.0.11\tfrank\t192.0.2.30:50000\tMon Dec 21 21:00:00 2026\t1766322000\n" +
		"GLOBAL_STATS\tMax bcast/mcast queue length\t0\n" +
		"END\n"
	sessions := session.ParseOpenVPN(strings.NewReader(status))
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d: %+v", len(sessions), sessions)
	}
	s := sessions[0]
	if s.Username != "frank" || s.TunnelIP != "10.8.0.11" || s.Remote != "192.0.2.30:50000" {
		t.Fatalf("unexpected session: %+v", s)
	}
	if s.BytesRx != 55 || s.BytesTx != 66 {
		t.Errorf("bytes = %d/%d", s.BytesRx, s.BytesTx)
	}
	if s.ClientID != "3" {
		t.Errorf("client id = %q, want 3", s.ClientID)
	}
}

func TestParseOpenVPNSessionsVersion3Tabs(t *testing.T) {
	status := "OpenVPN CLIENT LIST\n" +
		"Updated,Sun Dec 20 15:00:00 2026\n" +
		"CLIENT_LIST\tCommon Name\tReal Address\tVirtual Address\tVirtual IPv6 Address\tBytes Received\tBytes Sent\tConnected Since\tConnected Since (time_t)\tUsername\tClient ID\tPeer ID\tData Channel Cipher\n" +
		"CLIENT_LIST\tcarol\t192.0.2.9:33333\t10.8.0.4\t\t10\t20\tSun Dec 20 15:00:00 2026\t1766223600\tcarol\t0\t0\tAES-256-GCM\n" +
		"CLIENT_LIST\tdave\t192.0.2.10:33334\t10.8.0.5\t\t30\t40\tSun Dec 20 15:01:00 2026\t1766223660\tdave\t1\t1\tAES-256-GCM\n" +
		"ROUTING TABLE\n" +
		"10.8.0.4\tcarol\t192.0.2.9:33333\tSun Dec 20 15:00:00 2026\n" +
		"GLOBAL STATS\n"
	sessions := session.ParseOpenVPN(strings.NewReader(status))
	if len(sessions) != 2 {
		t.Fatalf("expected 2 sessions, got %d: %+v", len(sessions), sessions)
	}
	if sessions[0].Username != "carol" || sessions[0].TunnelIP != "10.8.0.4" {
		t.Errorf("first session = %+v", sessions[0])
	}
	if sessions[1].Username != "dave" || sessions[1].BytesTx != 40 {
		t.Errorf("second session = %+v", sessions[1])
	}
	for _, s := range sessions {
		if strings.Contains(s.TunnelIP, "\t") || strings.Contains(s.Username, "\t") {
			t.Errorf("tab leaked into parsed values: %+v", s)
		}
	}
}

func TestParseOpenVPNSessionsIgnoresUndefPlaceholder(t *testing.T) {
	status := "TITLE\tOpenVPN 2.7.0\n" +
		"HEADER\tCLIENT_LIST\tCommon Name\tReal Address\tVirtual Address\tVirtual IPv6 Address\tBytes Received\tBytes Sent\tConnected Since\tConnected Since (time_t)\tUsername\tClient ID\tPeer ID\tData Channel Cipher\n" +
		"CLIENT_LIST\tUNDEF\t192.0.2.9:33333\t\t\t215\t2123\tMon Dec 21 20:30:00 2026\t1766320200\tUNDEF\t6\t0\tBF-CBC\n" +
		"CLIENT_LIST\terin\t192.0.2.9:33334\t10.8.0.7\t\t10\t20\tMon Dec 21 20:31:00 2026\t1766320260\terin\t7\t0\tAES-256-GCM\n" +
		"END\n"
	sessions := session.ParseOpenVPN(strings.NewReader(status))
	if len(sessions) != 1 {
		t.Fatalf("expected only the named session, got %d: %+v", len(sessions), sessions)
	}
	if sessions[0].Username != "erin" {
		t.Fatalf("unexpected session: %+v", sessions[0])
	}
}

func TestParseOpenVPNSessionsRoutingTableFillsMissingVirtualAddress(t *testing.T) {
	status := "TITLE\tOpenVPN 2.7.0\n" +
		"HEADER\tCLIENT_LIST\tCommon Name\tReal Address\tVirtual Address\tBytes Received\tBytes Sent\tConnected Since\tConnected Since (time_t)\tUsername\tClient ID\n" +
		"CLIENT_LIST\tgina\t198.51.100.30:41000\t\t10\t20\t2026-12-22 01:00:00\t1797872400\tgina\t0\n" +
		"HEADER\tROUTING_TABLE\tVirtual Address\tCommon Name\tReal Address\tLast Ref\n" +
		"ROUTING_TABLE\t10.8.0.7\tgina\t198.51.100.30:41000\t2026-12-22 01:00:00\n" +
		"GLOBAL_STATS\tMax bcast/mcast queue length\t0\nEND\n"
	sessions := session.ParseOpenVPN(strings.NewReader(status))
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %+v", sessions)
	}
	if sessions[0].TunnelIP != "10.8.0.7" {
		t.Fatalf("TunnelIP = %q, want 10.8.0.7 from routing table", sessions[0].TunnelIP)
	}
}

func TestParseL2TPCallPIDs(t *testing.T) {
	logText := "Dec 21 17:45:14 host xl2tpd[1]: xl2tpd[1]: Call established with 112.20.102.146, PID: 25043, Local: 40730, Remote: 15134\n" +
		"Dec 21 17:50:00 host xl2tpd[1]: xl2tpd[1]: Call established with 203.0.113.9, PID: 25200, Local: 1, Remote: 2\n" +
		"Dec 22 01:00:00 host xl2tpd[1]: xl2tpd[1]: Call established with 2001:db8::5, PID: 25555, Local: 1, Remote: 2\n"
	got := session.ParseL2TPCallPIDs(logText)
	if got["25043"] != "112.20.102.146" || got["25200"] != "203.0.113.9" || got["25555"] != "2001:db8::5" {
		t.Fatalf("parsed PIDs = %+v", got)
	}
}

func TestParseOpenVPNSessionsEmpty(t *testing.T) {
	status := `OpenVPN CLIENT LIST
Updated,Sun Dec 20 15:00:00 2026
Common Name,Real Address,Bytes Received,Bytes Sent,Connected Since
ROUTING TABLE
Virtual Address,Common Name,Real Address,Last Ref
GLOBAL STATS
Max bcast/mcast queue length,0
END
`
	if sessions := session.ParseOpenVPN(strings.NewReader(status)); len(sessions) != 0 {
		t.Fatalf("expected no sessions, got %+v", sessions)
	}
}

func TestParseL2TPSessionsUsesClientAddress(t *testing.T) {
	users := []domain.User{
		{Username: "alice", L2TPAddress: "10.77.0.2", Enabled: true},
		{Username: "bob", L2TPAddress: "10.77.0.3", Enabled: true},
	}
	addrOut := "1: lo    inet 127.0.0.1/8 scope host lo\\       valid_lft forever\n" +
		"83: ppp1    inet 10.77.0.1 peer 10.77.0.2/32 scope global ppp1\\       valid_lft forever\n" +
		"84: ppp2    inet 10.77.0.1 peer 10.77.0.3/32 scope global ppp2\\       valid_lft forever\n"
	remotes := map[string]string{"ppp1": "203.0.113.10"}
	sessions := session.ParseL2TP(addrOut, users, remotes, nil)
	if len(sessions) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(sessions))
	}
	s := sessions[0]
	if s.Protocol != "l2tp" || s.Username != "alice" || s.Interface != "ppp1" {
		t.Fatalf("unexpected session: %+v", s)
	}
	if s.TunnelIP != "10.77.0.2" {
		t.Errorf("tunnel IP = %q, want client address 10.77.0.2 (not server 10.77.0.1)", s.TunnelIP)
	}
	if s.Remote != "203.0.113.10" {
		t.Errorf("remote = %q, want public endpoint", s.Remote)
	}
	if sessions[1].Username != "bob" || sessions[1].TunnelIP != "10.77.0.3" {
		t.Errorf("second session = %+v", sessions[1])
	}
}

func TestParseL2TPSessionsUsesDialMappingForDynamicPool(t *testing.T) {
	addrOut := "83: ppp1    inet 10.77.0.1 peer 10.77.0.24/32 scope global ppp1\\       valid_lft forever\n"
	users := []domain.User{{Username: "alice", Enabled: true}, {Username: "bob", Enabled: true}}
	sessions := session.ParseL2TP(addrOut, users, map[string]string{"ppp1": "203.0.113.10"}, map[string]string{"ppp1": "bob"})
	if len(sessions) != 1 || sessions[0].Username != "bob" || sessions[0].TunnelIP != "10.77.0.24" {
		t.Fatalf("unexpected dynamic-pool session: %+v", sessions)
	}
}

func TestParseL2TPSessionsHandlesReversedAddressOrder(t *testing.T) {
	users := []domain.User{{Username: "alice", L2TPAddress: "10.77.0.2", Enabled: true}}
	addrOut := "83: ppp1    inet 10.77.0.2 peer 10.77.0.1/32 scope global ppp1\\       valid_lft forever\n"
	sessions := session.ParseL2TP(addrOut, users, nil, nil)
	if len(sessions) != 1 || sessions[0].Username != "alice" || sessions[0].TunnelIP != "10.77.0.2" {
		t.Fatalf("unexpected sessions: %+v", sessions)
	}
}

func TestParseL2TPSessionsIgnoresNonPPP(t *testing.T) {
	addrOut := "2: enp2s0    inet 172.16.0.2/16 brd 172.16.255.255 scope global enp2s0\\       valid_lft forever\n"
	if sessions := session.ParseL2TP(addrOut, []domain.User{{Username: "a", L2TPAddress: "10.77.0.2"}}, nil, nil); len(sessions) != 0 {
		t.Fatalf("unexpected sessions: %+v", sessions)
	}
}

func TestParseL2TPSessionIfacesAndTunnelRemotes(t *testing.T) {
	sessionOut := `Session 18832
 in tunnel 39012
  Peer session 4981, tunnel 51837
  interface name: ppp1
  offset 0, peer offset 0
Session 18833
 in tunnel 39013
  Peer session 4982, tunnel 51838
  interface name: ppp2
  offset 0, peer offset 0
`
	tunnelOut := `Tunnel 39012, encap UDP
  From 172.16.0.2 to 203.0.113.5
  Peer tunnel 51837
  UDP source / dest ports: 1701/1701
  UDP checksum: disabled
Tunnel 39013, encap UDP
  From 172.16.0.2 to 198.51.100.20
  Peer tunnel 51838
  UDP source / dest ports: 1701/1701
  UDP checksum: disabled
`
	ifaces := session.ParseL2TPSessionIfaces(sessionOut)
	if ifaces["ppp1"] != "39012" || ifaces["ppp2"] != "39013" {
		t.Fatalf("ifaces = %+v", ifaces)
	}
	remotes := session.ParseL2TPTunnelRemotes(tunnelOut)
	if remotes["39012"] != "203.0.113.5" || remotes["39013"] != "198.51.100.20" {
		t.Fatalf("remotes = %+v", remotes)
	}
}

func TestParseL2TPEmptyAndGarbage(t *testing.T) {
	if got := session.ParseL2TPSessionIfaces(""); len(got) != 0 {
		t.Fatalf("expected empty, got %+v", got)
	}
	if got := session.ParseL2TPTunnelRemotes("garbage\n  From nowhere\n"); len(got) != 0 {
		t.Fatalf("expected empty, got %+v", got)
	}
}

func TestSplitRemoteIPPort(t *testing.T) {
	cases := []struct {
		raw, ip, port string
	}{
		{"udp4:172.16.254.252:56532", "172.16.254.252", "56532"},
		{"udp6:[2001:db8::1]:51820", "2001:db8::1", "51820"},
		{"tcp4:203.0.113.10:443", "203.0.113.10", "443"},
		{"203.0.113.10:1194", "203.0.113.10", "1194"},
		{"172.16.254.252", "172.16.254.252", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		ip, port := session.SplitRemoteIPPort(c.raw)
		if ip != c.ip || port != c.port {
			t.Errorf("session.SplitRemoteIPPort(%q) = (%q,%q), want (%q,%q)", c.raw, ip, port, c.ip, c.port)
		}
	}
}

func TestSessionOnlineSeconds(t *testing.T) {
	now := time.Date(2026, 12, 22, 22, 0, 0, 0, time.Local)
	s := session.VPNSession{Since: now.Add(-95 * time.Second).Format(time.RFC3339)}
	if got := session.OnlineSeconds(s, now); got != 95 {
		t.Fatalf("online seconds = %d, want 95", got)
	}
	if got := session.OnlineSeconds(session.VPNSession{}, now); got != 0 {
		t.Fatalf("empty since should yield 0, got %d", got)
	}
	s.Since = now.Add(30 * time.Second).Format(time.RFC3339)
	if got := session.OnlineSeconds(s, now); got != 0 {
		t.Fatalf("future since should clamp to 0, got %d", got)
	}
}

func TestCollectSessionsCached(t *testing.T) {
	old := openVPNStatusPath
	openVPNStatusPath = filepath.Join(t.TempDir(), "openvpn-status.txt")
	t.Cleanup(func() { openVPNStatusPath = old })
	write := func(user string) {
		t.Helper()
		status := "OpenVPN CLIENT LIST\n" +
			"Updated,Sun Dec 20 15:00:00 2026\n" +
			"Common Name,Real Address,Bytes Received,Bytes Sent,Connected Since\n" +
			user + ",203.0.113.10:51622,1,2,Sun Dec 20 14:40:00 2026\n" +
			"ROUTING TABLE\n" +
			"Virtual Address,Common Name,Real Address,Last Ref\n" +
			"10.8.0.2," + user + ",203.0.113.10:51622,Sun Dec 20 15:00:00 2026\n" +
			"GLOBAL STATS\n" +
			"Max bcast/mcast queue length,0\nEND\n"
		if err := os.WriteFile(openVPNStatusPath, []byte(status), 0600); err != nil {
			t.Fatal(err)
		}
	}
	name := func(sessions []session.VPNSession) string {
		if len(sessions) != 1 {
			t.Fatalf("sessions = %+v, want exactly 1", sessions)
		}
		return sessions[0].Username
	}
	write("alice")
	a := &App{}
	if got := name(a.collectSessionsCached()); got != "alice" {
		t.Fatalf("first collect = %q", got)
	}
	// TTL 内换源文件仍命中缓存。
	write("bob")
	if got := name(a.collectSessionsCached()); got != "alice" {
		t.Fatalf("within TTL cache should keep alice, got %q", got)
	}
	// 调用方修改自己的副本不影响缓存。
	first := a.collectSessionsCached()
	first[0].Username = "mutated"
	if got := name(a.collectSessionsCached()); got != "alice" {
		t.Fatalf("cached snapshot was mutated, got %q", got)
	}
	// 失效后立即重采。
	a.invalidateSessionCache()
	if got := name(a.collectSessionsCached()); got != "bob" {
		t.Fatalf("after invalidate = %q, want bob", got)
	}
	// TTL 过期后重采。
	write("carol")
	a.sessionCacheMu.Lock()
	a.sessionCacheAt = time.Now().Add(-2 * sessionsCacheTTL)
	a.sessionCacheMu.Unlock()
	if got := name(a.collectSessionsCached()); got != "carol" {
		t.Fatalf("after TTL = %q, want carol", got)
	}
}

package app

import (
	"reflect"
	"router-vpn/internal/session"
	"testing"
)

func TestXFRMPeerSetParsesStates(t *testing.T) {
	out := `src 172.16.0.2 dst 172.16.254.252
	proto esp spi 0xc8f4834c reqid 1 mode transport
	replay-window 32 flag af-unspec
	auth-trunc hmac(sha256) 0xdeadbeef 128
	enc cbc(aes) 0x1234
src 172.16.0.2 dst 172.16.254.252
	proto esp spi 0xc1287b06 reqid 1 mode transport
src 172.16.0.2 dst 203.0.113.9
	proto esp spi 0x1111 reqid 2 mode tunnel
`
	peers, ok := session.XFRMPeerSet(out)
	if !ok {
		t.Fatal("expected parseable output")
	}
	if !peers["172.16.254.252"] || !peers["203.0.113.9"] || len(peers) != 2 {
		t.Fatalf("peers = %v", peers)
	}
}

func TestXFRMPeerSetEmptyIsValid(t *testing.T) {
	peers, ok := session.XFRMPeerSet("")
	if !ok || len(peers) != 0 {
		t.Fatalf("empty output: peers=%v ok=%v", peers, ok)
	}
}

func TestXFRMPeerSetRejectsUnrecognizedOutput(t *testing.T) {
	if _, ok := session.XFRMPeerSet("something unexpected\n"); ok {
		t.Fatal("unrecognized non-empty output must not be treated as zero SAs")
	}
}

func TestPickStaleL2TPInterfaces(t *testing.T) {
	remotes := map[string]string{
		"ppp0": "172.16.254.252",
		"ppp1": "198.51.100.7",
		"ppp2": "",
		"eth0": "172.16.254.252",
	}
	peers := map[string]bool{"172.16.254.252": true}
	got := session.PickStaleL2TPInterfaces(remotes, peers)
	want := []string{"ppp1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stale = %v, want %v", got, want)
	}
}

func TestIKEPeerSetParsesEstablishedPeers(t *testing.T) {
	out := `	ikuai[1]: ESTABLISHED 3 seconds ago, 172.16.0.2[ikuai]...203.0.113.5[203.0.113.5]
	peer2[2]: CONNECTING, 172.16.0.2[peer2]...198.51.100.7[198.51.100.7]
	peer3[3]: ESTABLISHED 1 second ago, 172.16.0.2[peer3]...not-an-ip[not-an-ip]
	peer4[4]: ESTABLISHED 1 second ago, 172.16.0.2[peer4]...2001:db8::9[2001:db8::9]
	IKEv1, ESTABLISHED without ellipsis
`
	got := session.IKEPeerSet(out)
	if len(got) != 2 || !got["203.0.113.5"] || !got["2001:db8::9"] {
		t.Fatalf("session.IKEPeerSet = %v", got)
	}
	if peers := session.IKEPeerSet(""); len(peers) != 0 {
		t.Fatalf("empty output should have no peers, got %v", peers)
	}
}

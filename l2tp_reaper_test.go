package main

import (
	"reflect"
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
	peers, ok := xfrmPeerSet(out)
	if !ok {
		t.Fatal("expected parseable output")
	}
	if !peers["172.16.254.252"] || !peers["203.0.113.9"] || len(peers) != 2 {
		t.Fatalf("peers = %v", peers)
	}
}

func TestXFRMPeerSetEmptyIsValid(t *testing.T) {
	peers, ok := xfrmPeerSet("")
	if !ok || len(peers) != 0 {
		t.Fatalf("empty output: peers=%v ok=%v", peers, ok)
	}
}

func TestXFRMPeerSetRejectsUnrecognizedOutput(t *testing.T) {
	if _, ok := xfrmPeerSet("something unexpected\n"); ok {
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
	got := pickStaleL2TPInterfaces(remotes, peers)
	want := []string{"ppp1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stale = %v, want %v", got, want)
	}
}

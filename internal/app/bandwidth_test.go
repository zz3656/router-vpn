package app

import (
	"router-vpn/internal/session"
	"strings"
	"testing"

	"router-vpn/internal/domain"
)

func TestCollectBandwidthRules(t *testing.T) {
	users := []domain.User{
		{Username: "limited", UploadKbps: 512, DownloadKbps: 2048, WGAddress: "10.66.0.2", L2TPAddress: "10.77.0.2"},
		{Username: "unlimited", WGAddress: "10.66.0.3"},
		{Username: "offline", UploadKbps: 100, WGAddress: "10.66.0.4"},
	}
	sessions := []session.VPNSession{
		{Protocol: "openvpn", Username: "limited", TunnelIP: "10.8.0.2", Online: true},
		{Protocol: "l2tp", Username: "limited", Interface: "ppp0", TunnelIP: "10.77.0.2", Online: true},
		{Protocol: "wireguard", Username: "limited", TunnelIP: "10.66.0.2", Online: true},
		{Protocol: "wireguard", Username: "unlimited", TunnelIP: "10.66.0.3", Online: true},
		{Protocol: "wireguard", Username: "offline", TunnelIP: "10.66.0.4", Online: false},
	}
	rules := collectBandwidthRules(users, sessions)
	if len(rules) != 3 {
		t.Fatalf("rules = %+v", rules)
	}
	script := buildBandwidthScriptFromRules(rules)
	for _, want := range []string{
		"tc qdisc add dev 'tun0' root handle 1: htb default 1",
		"tc class add dev 'tun0' parent 1:1 classid 1:10 htb rate 2048kbit ceil 2048kbit",
		"u32 match ip dst '10.8.0.2/32' flowid 1:10",
		"police rate 512kbit burst 64k drop",
		"dev 'ppp0'",
		"dev 'wg0'",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q\n%s", want, script)
		}
	}
	if strings.Contains(script, "10.66.0.4") || strings.Contains(script, "10.66.0.3") {
		t.Errorf("unexpected unlimited/offline rule in script\n%s", script)
	}
	empty := buildBandwidthScriptFromRules(nil)
	if !strings.Contains(empty, "tc qdisc del dev") || !strings.Contains(empty, "command -v tc") {
		t.Errorf("empty script should clean old qdiscs:\n%s", empty)
	}
}

func TestBandwidthScriptOnlyUploadOrDownload(t *testing.T) {
	u := domain.User{Username: "up", UploadKbps: 256, WGAddress: "10.66.0.2"}
	s := []session.VPNSession{{Protocol: "wireguard", Username: "up", TunnelIP: "10.66.0.2", Online: true}}
	script := buildBandwidthScriptFromRules(collectBandwidthRules([]domain.User{u}, s))
	if strings.Contains(script, "classid 1:10 htb") {
		t.Errorf("upload-only user should not get egress class:\n%s", script)
	}
	if !strings.Contains(script, "police rate 256kbit") {
		t.Errorf("upload limit missing:\n%s", script)
	}
}

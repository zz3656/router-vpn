package system

import (
	"net"
	"testing"
)

func TestInterfaceRoleAndRank(t *testing.T) {
	cases := []struct {
		name, wan, role string
		rank            int
	}{
		{"eth0", "eth0", "WAN", 0},
		{"wg0", "eth0", "WireGuard", 1},
		{"tun0", "eth0", "OpenVPN", 2},
		{"ppp0", "eth0", "L2TP", 3},
		{"eth1", "eth0", "接口", 4},
		{"docker0", "eth0", "接口", 4},
		{"wg0", "wg0", "WAN", 0}, // WAN 优先于协议前缀
	}
	for _, c := range cases {
		if got := interfaceRole(c.name, c.wan); got != c.role {
			t.Errorf("interfaceRole(%q, %q) = %q, want %q", c.name, c.wan, got, c.role)
		}
		if got := interfaceRoleRank(c.role); got != c.rank {
			t.Errorf("interfaceRoleRank(%q) = %d, want %d", c.role, got, c.rank)
		}
	}
	if got := interfaceRoleRank("unknown"); got != 4 {
		t.Errorf("interfaceRoleRank(unknown) = %d, want 4", got)
	}
}

func TestPositiveRate(t *testing.T) {
	if got := positiveRate(1000, 2); got != 500 {
		t.Errorf("positiveRate(1000, 2) = %v, want 500", got)
	}
	if got := positiveRate(1, 4); got != 0.25 {
		t.Errorf("positiveRate(1, 4) = %v, want 0.25", got)
	}
	for _, c := range []struct {
		delta   int64
		seconds float64
	}{
		{0, 2}, {-10, 2}, {100, 0}, {100, -1},
	} {
		if got := positiveRate(c.delta, c.seconds); got != 0 {
			t.Errorf("positiveRate(%d, %v) = %v, want 0", c.delta, c.seconds, got)
		}
	}
}

func TestIncludeSystemInterface(t *testing.T) {
	up := net.FlagUp | net.FlagRunning
	down := net.FlagBroadcast
	cases := []struct {
		iface net.Interface
		wan   string
		want  bool
	}{
		{net.Interface{Name: "lo", Flags: up}, "eth0", false},
		{net.Interface{Name: "eth0", Flags: up}, "eth0", true},
		{net.Interface{Name: "eth0", Flags: down}, "eth0", true}, // WAN 始终保留
		{net.Interface{Name: "eth1", Flags: up}, "eth0", true},
		{net.Interface{Name: "eth1", Flags: down}, "eth0", false},
		{net.Interface{Name: "wg0", Flags: down}, "eth0", true},
		{net.Interface{Name: "tun0", Flags: down}, "eth0", true},
		{net.Interface{Name: "ppp0", Flags: down}, "eth0", true},
		{net.Interface{Name: "docker0", Flags: up}, "eth0", false},
		{net.Interface{Name: "veth1234", Flags: up}, "eth0", false},
		{net.Interface{Name: "br-abc123", Flags: up}, "eth0", false},
		{net.Interface{Name: "virbr0", Flags: up}, "eth0", false},
	}
	for _, c := range cases {
		if got := includeSystemInterface(c.iface, c.wan); got != c.want {
			t.Errorf("includeSystemInterface(%s, %s) = %v, want %v", c.iface.Name, c.wan, got, c.want)
		}
	}
}

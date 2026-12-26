package main

import (
	"testing"

	"router-vpn/internal/domain"
)

func TestRandomServicePorts(t *testing.T) {
	const panel = 8080
	for i := 0; i < 32; i++ {
		ovpn, l2tp, wg, err := randomServicePorts(panel)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		ports := []int{ovpn, l2tp, wg}
		seen := map[int]bool{}
		for _, p := range ports {
			if p < 20000 || p >= 60000 {
				t.Fatalf("port %d outside uncommon range 20000-59999", p)
			}
			if p == 500 || p == 4500 || p == panel {
				t.Fatalf("port %d collides with IPsec fixed port or panel port", p)
			}
			if p == domain.DefaultOpenVPNPort || p == domain.DefaultL2TPPort || p == domain.DefaultWireGuardPort {
				t.Fatalf("port %d is a well-known default port", p)
			}
			if seen[p] {
				t.Fatalf("duplicate port %d", p)
			}
			seen[p] = true
		}
	}
}

func TestHasAdvancedChange(t *testing.T) {
	cases := []struct {
		list []string
		want bool
	}{
		{nil, false},
		{[]string{"port"}, false},
		{[]string{"port", "pool"}, false},
		{[]string{"advanced(mtu)"}, true},
		{[]string{"port", "advanced(mtu,keepalive)"}, true},
	}
	for _, c := range cases {
		if got := hasAdvancedChange(c.list); got != c.want {
			t.Fatalf("hasAdvancedChange(%v) = %v, want %v", c.list, got, c.want)
		}
	}
}

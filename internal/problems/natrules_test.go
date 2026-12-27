package problems

import (
	"strings"
	"testing"
)

func TestMissingNATRulesComplete(t *testing.T) {
	postrouting := `-P POSTROUTING ACCEPT
-A POSTROUTING -s 10.8.0.0/24 -o enp2s0 -j MASQUERADE
-A POSTROUTING -s 10.66.0.0/24 -o enp2s0 -j MASQUERADE
-A POSTROUTING -s 10.77.0.0/24 -o enp2s0 -j MASQUERADE
`
	forward := `-P FORWARD ACCEPT
-A FORWARD -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
-A FORWARD -s 10.8.0.0/24 -j ACCEPT
-A FORWARD -s 10.66.0.0/24 -j ACCEPT
-A FORWARD -s 10.77.0.0/24 -j ACCEPT
`
	if missing := MissingNATRules(postrouting, forward); len(missing) != 0 {
		t.Fatalf("complete rules reported missing: %v", missing)
	}
}

func TestMissingNATRulesDetectsFlushedRules(t *testing.T) {
	postrouting := "-P POSTROUTING ACCEPT\n-A POSTROUTING -s 10.8.0.0/24 -o enp2s0 -j MASQUERADE\n"
	forward := "-P FORWARD DROP\n-A FORWARD -s 10.77.0.0/24 -j ACCEPT\n"
	missing := MissingNATRules(postrouting, forward)
	joined := strings.Join(missing, "\n")
	for _, want := range []string{
		"10.66.0.0/24 缺少 POSTROUTING MASQUERADE",
		"10.77.0.0/24 缺少 POSTROUTING MASQUERADE",
		"10.8.0.0/24 缺少 FORWARD ACCEPT",
		"10.66.0.0/24 缺少 FORWARD ACCEPT",
		"FORWARD 缺少 RELATED,ESTABLISHED 放行",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing output did not include %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "10.8.0.0/24 缺少 POSTROUTING") || strings.Contains(joined, "10.77.0.0/24 缺少 FORWARD") {
		t.Errorf("present rules should not be reported: %s", joined)
	}
}

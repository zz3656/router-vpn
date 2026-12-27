package app

import (
	"sync"
	"time"

	"router-vpn/internal/problems"
	"router-vpn/internal/sysops"
)

// checkNATRules reads the live iptables rules. The boolean is false when the
// commands are unavailable or fail (for example in an unprivileged preview);
// callers then skip the NAT problem instead of reporting a false alarm.
func checkNATRules() ([]string, bool) {
	natOut, err := sysops.Output(sysops.TimeoutProbe, "iptables", "-w", "-t", "nat", "-S", "POSTROUTING")
	if err != nil {
		return nil, false
	}
	fwOut, err := sysops.Output(sysops.TimeoutProbe, "iptables", "-w", "-S", "FORWARD")
	if err != nil {
		return nil, false
	}
	return problems.MissingNATRules(string(natOut), string(fwOut)), true
}

// checkNATRulesCached bounds how often the status poll shells out to iptables:
// the rules change only when the admin/panel restarts the NAT unit.
var natCheckCache struct {
	mu      sync.Mutex
	at      time.Time
	missing []string
	checked bool
}

func checkNATRulesCached() ([]string, bool) {
	natCheckCache.mu.Lock()
	defer natCheckCache.mu.Unlock()
	if !natCheckCache.at.IsZero() && time.Since(natCheckCache.at) < 5*time.Second {
		return append([]string(nil), natCheckCache.missing...), natCheckCache.checked
	}
	missing, checked := checkNATRules()
	natCheckCache.at = time.Now()
	natCheckCache.missing = missing
	natCheckCache.checked = checked
	return append([]string(nil), missing...), checked
}

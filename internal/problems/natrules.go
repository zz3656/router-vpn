package problems

import "strings"

// natSubnets are the routed client pools that router-vpn/nat.sh maintains.
var natSubnets = []string{"10.8.0.0/24", "10.66.0.0/24", "10.77.0.0/24"}

// MissingNATRules inspects `iptables -t nat -S POSTROUTING` and
// `iptables -S FORWARD` text and returns the RouterVPN rules that are absent.
// Pure so it can be tested without touching the host firewall.
func MissingNATRules(postrouting, forward string) []string {
	var missing []string
	natLines := strings.Split(postrouting, "\n")
	fwLines := strings.Split(forward, "\n")

	hasRule := func(lines []string, tokens ...string) bool {
		for _, line := range lines {
			ok := true
			for _, token := range tokens {
				if !strings.Contains(line, token) {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
		return false
	}

	for _, subnet := range natSubnets {
		if !hasRule(natLines, "-s "+subnet+" ", "-j MASQUERADE") {
			missing = append(missing, subnet+" 缺少 POSTROUTING MASQUERADE")
		}
		if !hasRule(fwLines, "-s "+subnet+" ", "-j ACCEPT") {
			missing = append(missing, subnet+" 缺少 FORWARD ACCEPT")
		}
	}
	if !hasRule(fwLines, "RELATED,ESTABLISHED", "-j ACCEPT") {
		missing = append(missing, "FORWARD 缺少 RELATED,ESTABLISHED 放行")
	}
	return missing
}

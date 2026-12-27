package session

import (
	"net"
	"regexp"
	"strings"
)

var pppInterfaceRE = regexp.MustCompile(`^ppp[0-9]+$`)

// IsPPPInterface reports whether name is a pppN interface.
func IsPPPInterface(name string) bool {
	return pppInterfaceRE.MatchString(name)
}

// XFRMPeerSet extracts the remote peer addresses that currently have an XFRM
// state from `ip xfrm state` output. The boolean is false when non-empty
// output does not contain any recognizable "dst <ip>" entry, so callers never
// treat an unparseable command result as "no active SAs".
func XFRMPeerSet(out string) (map[string]bool, bool) {
	peers := make(map[string]bool)
	found := false
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] != "dst" {
				continue
			}
			ip := strings.TrimSuffix(strings.TrimSpace(fields[i+1]), "/32")
			if ip == "" {
				continue
			}
			peers[ip] = true
			found = true
		}
	}
	if strings.TrimSpace(out) != "" && !found {
		return nil, false
	}
	return peers, true
}

// IKEPeerSet extracts remote peer addresses that currently have an ESTABLISHED
// IKE_SA from `ipsec statusall` output. A live IKE_SA means the peer is still
// reachable, so its ppp session must not be treated as orphaned merely because
// a CHILD_SA is temporarily absent.
func IKEPeerSet(out string) map[string]bool {
	peers := make(map[string]bool)
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, " ESTABLISHED ") || !strings.Contains(line, "...") {
			continue
		}
		rest := line[strings.LastIndex(line, "...")+3:]
		if i := strings.IndexByte(rest, '['); i >= 0 {
			rest = rest[:i]
		}
		rest = strings.TrimSpace(rest)
		if ip := net.ParseIP(rest); ip != nil {
			peers[rest] = true
		}
	}
	return peers
}

// PickStaleL2TPInterfaces returns ppp interfaces whose mapped L2TP peer has no
// active XFRM SA. Interfaces without a known peer are left alone.
func PickStaleL2TPInterfaces(remoteByInterface map[string]string, xfrmPeers map[string]bool) []string {
	var stale []string
	for iface, peer := range remoteByInterface {
		if !pppInterfaceRE.MatchString(iface) || peer == "" {
			continue
		}
		if !xfrmPeers[peer] {
			stale = append(stale, iface)
		}
	}
	return stale
}

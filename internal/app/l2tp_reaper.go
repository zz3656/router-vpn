package app

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"router-vpn/internal/sysops"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	l2tpReapInterval = 30 * time.Second
	// Require three consecutive samples without an IPsec SA for the peer
	// before terminating a ppp interface, to avoid racing SA renegotiation.
	l2tpReapMisses = 3
)

var pppInterfaceRE = regexp.MustCompile(`^ppp[0-9]+$`)

// xfrmPeerSet extracts the remote peer addresses that currently have an XFRM
// state from `ip xfrm state` output. The boolean is false when non-empty
// output does not contain any recognizable "dst <ip>" entry, so callers never
// treat an unparseable command result as "no active SAs".
func xfrmPeerSet(out string) (map[string]bool, bool) {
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

// ikePeerSet extracts remote peer addresses that currently have an ESTABLISHED
// IKE_SA from `ipsec statusall` output. A live IKE_SA means the peer is still
// reachable, so its ppp session must not be treated as orphaned merely because
// a CHILD_SA is temporarily absent.
func ikePeerSet(out string) map[string]bool {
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

// pickStaleL2TPInterfaces returns ppp interfaces whose mapped L2TP peer has no
// active XFRM SA. Interfaces without a known peer are left alone.
func pickStaleL2TPInterfaces(remoteByInterface map[string]string, xfrmPeers map[string]bool) []string {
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

func pppPidFile(iface string) string {
	candidates := []string{
		"/run/" + iface + ".pid",
		"/run/ppp-" + iface + ".pid",
		"/var/run/" + iface + ".pid",
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		fields := strings.Fields(string(data))
		if len(fields) == 0 {
			continue
		}
		if pid, err := strconv.Atoi(fields[0]); err == nil && pid > 1 {
			return path
		}
	}
	return ""
}

// killPPPInterface terminates pppd for an orphaned ppp interface. The panel
// runs as root in production; in an unprivileged preview this is a no-op.
func killPPPInterface(iface string) bool {
	if !pppInterfaceRE.MatchString(iface) {
		return false
	}
	path := pppPidFile(iface)
	if path == "" {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return false
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 1 {
		return false
	}
	return syscall.Kill(pid, syscall.SIGTERM) == nil
}

// terminateL2TPSessionsForPeer closes every active L2TP/PPP session assigned
// to one client tunnel address (legacy static allocation or fallback).
func terminateL2TPSessionsForPeer(peer string) int {
	if net.ParseIP(strings.TrimSpace(peer)) == nil {
		return 0
	}
	out, err := sysops.Output(sysops.TimeoutProbe, "ip", "-4", "-o", "addr", "show")
	if err != nil {
		return 0
	}
	killed := 0
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || !pppInterfaceRE.MatchString(fields[1]) {
			continue
		}
		matched := false
		for i := 2; i+1 < len(fields); i++ {
			if fields[i] == "peer" {
				addr := strings.TrimSuffix(strings.TrimSuffix(fields[i+1], "/32"), "\\")
				if addr == peer {
					matched = true
				}
			}
		}
		if matched && killPPPInterface(fields[1]) {
			killed++
		}
	}
	return killed
}

// terminateL2TPSessionsForUser closes ppp sessions mapped to username by the
// pppd ip-up hook written by the panel.
func terminateL2TPSessionsForUser(username string) int {
	if username == "" {
		return 0
	}
	killed := 0
	for iface, name := range l2tpUsersByInterface() {
		if name == username && killPPPInterface(iface) {
			killed++
		}
	}
	return killed
}

func terminateL2TPSessionsForAccount(username, legacyAddress string) int {
	if n := terminateL2TPSessionsForUser(username); n > 0 {
		return n
	}
	if legacyAddress != "" {
		return terminateL2TPSessionsForPeer(legacyAddress)
	}
	return 0
}

// terminateL2TPSession closes one specific L2TP ppp interface. It returns
// false when the interface is not an active L2TP session or cannot be killed.
func terminateL2TPSession(iface string) bool {
	if !pppInterfaceRE.MatchString(iface) {
		return false
	}
	if _, ok := l2tpRemoteEndpoints()[iface]; !ok {
		return false
	}
	return killPPPInterface(iface)
}

// runL2TPReaper periodically removes ppp interfaces whose IPsec SA is gone
// (for example after DPD cleared a vanished client). Server-side LCP echo
// failure is disabled for iKuai compatibility, so this is the dead-session
// cleanup path for clients that never reconnect.
func (a *App) runL2TPReaper() {
	ticker := time.NewTicker(l2tpReapInterval)
	defer ticker.Stop()
	misses := make(map[string]int)
	for range ticker.C {
		remotes := l2tpRemoteEndpoints()
		if len(remotes) == 0 {
			misses = make(map[string]int)
			continue
		}
		out, err := sysops.Output(sysops.TimeoutProbe, "ip", "xfrm", "state")
		if err != nil {
			continue
		}
		peers, ok := xfrmPeerSet(string(out))
		if !ok {
			continue
		}
		if ikeOut, ikeErr := sysops.Output(sysops.TimeoutProbe, "ipsec", "statusall"); ikeErr == nil {
			for peer := range ikePeerSet(string(ikeOut)) {
				peers[peer] = true
			}
		}
		stale := pickStaleL2TPInterfaces(remotes, peers)
		now := time.Now()
		staleSet := make(map[string]bool, len(stale))
		for _, iface := range stale {
			// A ppp session without an IPsec/IKE SA can still be the live
			// data path: iKuai's L2TP client dials L2TP even when the IKE
			// handshake cannot complete (e.g. replies filtered on the path).
			// Keep such a session as long as its tunnel probe still succeeds
			// and only reap interfaces that stopped answering.
			if l2tpProbeAlive(iface, now) {
				continue
			}
			staleSet[iface] = true
			misses[iface]++
			if misses[iface] < l2tpReapMisses {
				continue
			}
			if killPPPInterface(iface) {
				a.appendEvent("warn", fmt.Sprintf("清理失效 L2TP 会话：%s（对端 %s 无 IPsec SA 且无 IKE SA，探测无响应）", iface, remotes[iface]))
				delete(misses, iface)
				delete(staleSet, iface)
			}
		}
		for iface := range misses {
			if _, present := remotes[iface]; !present || !staleSet[iface] {
				delete(misses, iface)
			}
		}
	}
}

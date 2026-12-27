// Package bandwidth derives per-user traffic-shaping rules from live VPN
// sessions and renders the idempotent tc script that enforces them. It is
// pure: applying the script is left to the caller.
package bandwidth

import (
	"fmt"
	"net"
	"sort"
	"strings"

	"router-vpn/internal/domain"
	"router-vpn/internal/session"
)

// DevsPath records which tunnel devices currently carry shaping qdiscs so the
// next script run can clean them up before re-applying rules.
const DevsPath = "/run/router-vpn-bandwidth.devs"

// Rule is one shaped client: DownloadKbps caps server->client via HTB, and
// UploadKbps caps client->server via ingress policing.
type Rule struct {
	Dev          string
	Username     string
	IP           string
	UploadKbps   int
	DownloadKbps int
}

// Device maps a protocol session to the shared tunnel device that carries its
// traffic: OpenVPN and WireGuard multiplex all clients on tun0/wg0, while each
// L2TP client has its own ppp interface.
func Device(protocol, iface string) string {
	switch protocol {
	case "openvpn":
		return "tun0"
	case "wireguard":
		return "wg0"
	case "l2tp":
		if strings.HasPrefix(iface, "ppp") {
			return iface
		}
	}
	return ""
}

// CollectRules returns the sorted, de-duplicated set of shaping rules for
// online sessions whose user has a non-zero bandwidth limit.
func CollectRules(users []domain.User, sessions []session.VPNSession) []Rule {
	byName := make(map[string]domain.User, len(users))
	for _, u := range users {
		byName[u.Username] = u
	}
	seen := make(map[string]bool)
	var rules []Rule
	for _, s := range sessions {
		if !s.Online {
			continue
		}
		u, ok := byName[s.Username]
		if !ok || (u.UploadKbps <= 0 && u.DownloadKbps <= 0) {
			continue
		}
		dev := Device(s.Protocol, s.Interface)
		if dev == "" {
			continue
		}
		ip := strings.TrimSpace(s.TunnelIP)
		if net.ParseIP(ip) == nil {
			if s.Protocol == "l2tp" && net.ParseIP(u.L2TPAddress) != nil {
				ip = u.L2TPAddress
			} else if s.Protocol == "wireguard" && net.ParseIP(u.WGAddress) != nil {
				ip = u.WGAddress
			} else {
				continue
			}
		}
		key := dev + "|" + s.Username + "|" + ip
		if seen[key] {
			continue
		}
		seen[key] = true
		rules = append(rules, Rule{
			Dev: dev, Username: s.Username, IP: ip,
			UploadKbps: u.UploadKbps, DownloadKbps: u.DownloadKbps,
		})
	}
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].Dev != rules[j].Dev {
			return rules[i].Dev < rules[j].Dev
		}
		if rules[i].Username != rules[j].Username {
			return rules[i].Username < rules[j].Username
		}
		return rules[i].IP < rules[j].IP
	})
	return rules
}

// BuildScript builds an idempotent shell script that replaces only RouterVPN
// tunnel-interface qdiscs. Egress (server -> client, client download) is
// shaped with HTB per destination tunnel IP; ingress (client -> server, client
// upload) is policed per source tunnel IP.
func BuildScript(rules []Rule) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n# Managed by RouterVPN. Do not edit manually.\n")
	b.WriteString("PATH=/usr/sbin:/usr/bin:/sbin:/bin\n")
	devs := DevsPath
	b.WriteString("OLD=$(cat " + shellSingleQuote(devs) + " 2>/dev/null || true)\n")
	b.WriteString("for dev in $OLD; do\n")
	b.WriteString("  case \"$dev\" in *[!a-zA-Z0-9_.-]*) continue;; esac\n")
	b.WriteString("  [ -d \"/sys/class/net/$dev\" ] || continue\n")
	b.WriteString("  tc qdisc del dev \"$dev\" root 2>/dev/null || true\n")
	b.WriteString("  tc qdisc del dev \"$dev\" ingress 2>/dev/null || true\n")
	b.WriteString("done\n")
	b.WriteString(": > " + shellSingleQuote(devs) + "\n")
	b.WriteString("command -v tc >/dev/null 2>&1 || exit 0\n")
	if len(rules) == 0 {
		return b.String()
	}
	byDev := make(map[string][]Rule)
	for _, r := range rules {
		byDev[r.Dev] = append(byDev[r.Dev], r)
	}
	var devices []string
	for dev := range byDev {
		devices = append(devices, dev)
	}
	sort.Strings(devices)
	for _, dev := range devices {
		rs := byDev[dev]
		q := shellSingleQuote(dev)
		fmt.Fprintf(&b, "if [ -d /sys/class/net/%s ]; then\n", dev)
		fmt.Fprintf(&b, "  tc qdisc del dev %s root 2>/dev/null || true\n", q)
		fmt.Fprintf(&b, "  tc qdisc del dev %s ingress 2>/dev/null || true\n", q)
		fmt.Fprintf(&b, "  tc qdisc add dev %s root handle 1: htb default 1 || exit 0\n", q)
		fmt.Fprintf(&b, "  tc class add dev %s parent 1: classid 1:1 htb rate 10000mbit ceil 10000mbit\n", q)
		fmt.Fprintf(&b, "  tc qdisc add dev %s handle ffff: ingress\n", q)
		for i, r := range rs {
			ip := shellSingleQuote(r.IP + "/32")
			prio := 10 + i
			if r.DownloadKbps > 0 {
				classid := fmt.Sprintf("1:%d", 10+i)
				fmt.Fprintf(&b, "  tc class add dev %s parent 1:1 classid %s htb rate %dkbit ceil %dkbit\n", q, classid, r.DownloadKbps, r.DownloadKbps)
				fmt.Fprintf(&b, "  tc filter add dev %s parent 1: protocol ip prio %d u32 match ip dst %s flowid %s\n", q, prio, ip, classid)
			}
			if r.UploadKbps > 0 {
				fmt.Fprintf(&b, "  tc filter add dev %s parent ffff: protocol ip prio %d u32 match ip src %s police rate %dkbit burst 64k drop\n", q, prio, ip, r.UploadKbps)
			}
		}
		fmt.Fprintf(&b, "  echo %s >> %s\n", shellSingleQuote(dev), shellSingleQuote(devs))
		b.WriteString("fi\n")
	}
	return b.String()
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

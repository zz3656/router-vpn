package domain

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	OpenVPNPoolPrefix = "10.8.0"
	L2TPPoolPrefix    = "10.77.0"
	WGPoolPrefix      = "10.66.0"
)

func PoolPrefix(service string) (string, string) {
	switch service {
	case "openvpn":
		return OpenVPNPoolPrefix, "OpenVPN"
	case "l2tp":
		return L2TPPoolPrefix, "L2TP"
	case "wireguard":
		return WGPoolPrefix, "WireGuard"
	}
	return "", ""
}

func DefaultPool(service string) (string, string) {
	prefix, _ := PoolPrefix(service)
	if prefix == "" {
		return "", ""
	}
	end := "254"
	if service == "openvpn" {
		end = "253"
	}
	return prefix + ".2", prefix + "." + end
}

// PoolForService returns the configured pool range, falling back to the
// default range for legacy states or malformed stored values.
func PoolForService(st State, service string) (string, string) {
	var start, end string
	switch service {
	case "openvpn":
		start, end = st.OpenVPNPoolStart, st.OpenVPNPoolEnd
	case "l2tp":
		start, end = st.L2TPPoolStart, st.L2TPPoolEnd
	case "wireguard":
		start, end = st.WGPoolStart, st.WGPoolEnd
	}
	if _, err := ParsePoolRange(service, start, end); err != nil {
		return DefaultPool(service)
	}
	return strings.TrimSpace(start), strings.TrimSpace(end)
}

type IPPoolRange struct {
	Start, End         string
	StartHost, EndHost int
}

func ParsePoolRange(service, start, end string) (IPPoolRange, error) {
	prefix, label := PoolPrefix(service)
	if prefix == "" {
		return IPPoolRange{}, fmt.Errorf("未知服务：%s", service)
	}
	start = strings.TrimSpace(start)
	end = strings.TrimSpace(end)
	if start == "" || end == "" {
		return IPPoolRange{}, fmt.Errorf("%s 地址池需要填写起始和结束 IP", label)
	}
	startHost, ok := PoolOctet(start, prefix)
	if !ok || startHost < 2 || startHost > 254 {
		return IPPoolRange{}, fmt.Errorf("%s 地址池起始 IP 需在 %s.0/24 内，且为 .2-.254 的主机地址", label, prefix)
	}
	endHost, ok := PoolOctet(end, prefix)
	if !ok || endHost < 2 || endHost > 254 {
		return IPPoolRange{}, fmt.Errorf("%s 地址池结束 IP 需在 %s.0/24 内，且为 .2-.254 的主机地址", label, prefix)
	}
	if startHost > endHost {
		return IPPoolRange{}, fmt.Errorf("%s 地址池起始 IP 不能大于结束 IP", label)
	}
	return IPPoolRange{Start: start, End: end, StartHost: startHost, EndHost: endHost}, nil
}

func PoolOctet(address, prefix string) (int, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(address), prefix+".")
	if !ok || rest == "" || strings.Contains(rest, ".") {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	if err != nil || strconv.Itoa(n) != rest {
		return 0, false
	}
	if n < 0 || n > 255 {
		return 0, false
	}
	return n, true
}

func NormalizePools(st *State) bool {
	changed := false
	for _, service := range VPNServices {
		var start, end string
		switch service {
		case "openvpn":
			start, end = st.OpenVPNPoolStart, st.OpenVPNPoolEnd
		case "l2tp":
			start, end = st.L2TPPoolStart, st.L2TPPoolEnd
		case "wireguard":
			start, end = st.WGPoolStart, st.WGPoolEnd
		}
		if _, err := ParsePoolRange(service, start, end); err != nil {
			ds, de := DefaultPool(service)
			switch service {
			case "openvpn":
				st.OpenVPNPoolStart, st.OpenVPNPoolEnd = ds, de
			case "l2tp":
				st.L2TPPoolStart, st.L2TPPoolEnd = ds, de
			case "wireguard":
				st.WGPoolStart, st.WGPoolEnd = ds, de
			}
			changed = true
		}
	}
	return changed
}

func NextFreeHost(users []User, prefix string, addressOf func(User) string) (string, bool) {
	return NextFreeHostInRange(users, prefix, 2, 254, addressOf)
}

func NextFreeHostInRange(users []User, prefix string, startHost, endHost int, addressOf func(User) string) (string, bool) {
	used := make(map[int]bool, len(users))
	for _, u := range users {
		if host := HostOctet(addressOf(u), prefix); host > 0 {
			used[host] = true
		}
	}
	for host := startHost; host <= endHost; host++ {
		if !used[host] {
			return fmt.Sprintf("%s.%d", prefix, host), true
		}
	}
	return "", false
}

func HostOctet(address, prefix string) int {
	rest, ok := strings.CutPrefix(strings.TrimSpace(address), prefix+".")
	if !ok || rest == "" || strings.Contains(rest, ".") {
		return 0
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 2 || n > 254 {
		return 0
	}
	return n
}

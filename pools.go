package main

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	openVPNPoolPrefix = "10.8.0"
	l2tpPoolPrefix    = "10.77.0"
	wgPoolPrefix      = "10.66.0"
)

func poolPrefix(service string) (string, string) {
	switch service {
	case "openvpn":
		return openVPNPoolPrefix, "OpenVPN"
	case "l2tp":
		return l2tpPoolPrefix, "L2TP"
	case "wireguard":
		return wgPoolPrefix, "WireGuard"
	}
	return "", ""
}

func defaultPool(service string) (string, string) {
	prefix, _ := poolPrefix(service)
	if prefix == "" {
		return "", ""
	}
	end := "254"
	if service == "openvpn" {
		end = "253"
	}
	return prefix + ".2", prefix + "." + end
}

// poolForService returns the configured pool range, falling back to the
// default range for legacy states or malformed stored values.
func poolForService(st State, service string) (string, string) {
	var start, end string
	switch service {
	case "openvpn":
		start, end = st.OpenVPNPoolStart, st.OpenVPNPoolEnd
	case "l2tp":
		start, end = st.L2TPPoolStart, st.L2TPPoolEnd
	case "wireguard":
		start, end = st.WGPoolStart, st.WGPoolEnd
	}
	if _, err := parsePoolRange(service, start, end); err != nil {
		return defaultPool(service)
	}
	return strings.TrimSpace(start), strings.TrimSpace(end)
}

type ipPoolRange struct {
	Start, End         string
	StartHost, EndHost int
}

func parsePoolRange(service, start, end string) (ipPoolRange, error) {
	prefix, label := poolPrefix(service)
	if prefix == "" {
		return ipPoolRange{}, fmt.Errorf("未知服务：%s", service)
	}
	start = strings.TrimSpace(start)
	end = strings.TrimSpace(end)
	if start == "" || end == "" {
		return ipPoolRange{}, fmt.Errorf("%s 地址池需要填写起始和结束 IP", label)
	}
	startHost, ok := poolOctet(start, prefix)
	if !ok || startHost < 2 || startHost > 254 {
		return ipPoolRange{}, fmt.Errorf("%s 地址池起始 IP 需在 %s.0/24 内，且为 .2-.254 的主机地址", label, prefix)
	}
	endHost, ok := poolOctet(end, prefix)
	if !ok || endHost < 2 || endHost > 254 {
		return ipPoolRange{}, fmt.Errorf("%s 地址池结束 IP 需在 %s.0/24 内，且为 .2-.254 的主机地址", label, prefix)
	}
	if startHost > endHost {
		return ipPoolRange{}, fmt.Errorf("%s 地址池起始 IP 不能大于结束 IP", label)
	}
	return ipPoolRange{Start: start, End: end, StartHost: startHost, EndHost: endHost}, nil
}

func poolOctet(address, prefix string) (int, bool) {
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

func normalizePools(st *State) bool {
	changed := false
	for _, service := range vpnServices {
		var start, end string
		switch service {
		case "openvpn":
			start, end = st.OpenVPNPoolStart, st.OpenVPNPoolEnd
		case "l2tp":
			start, end = st.L2TPPoolStart, st.L2TPPoolEnd
		case "wireguard":
			start, end = st.WGPoolStart, st.WGPoolEnd
		}
		if _, err := parsePoolRange(service, start, end); err != nil {
			ds, de := defaultPool(service)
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

package main

import (
	"fmt"
	"net"
	"strings"
)

// WireGuardAdvanced holds WireGuard server knobs exposed in the advanced modal.
// Zero values = defaults (MTU 1420, keepalive 10s, AllowedIPs 0.0.0.0/0, PSK on).
type WireGuardAdvanced struct {
	MTU            int      `json:"mtu,omitempty"`              // 0 = 1420
	Keepalive      int      `json:"keepalive,omitempty"`        // 0 = default 10s; -1 = off
	AllowedIPsMode string   `json:"allowed_ips_mode,omitempty"` // "all" (default) | "tunnel" | "custom"
	AllowedIPs     []string `json:"allowed_ips,omitempty"`      // used when mode = custom
	DisablePSK     bool     `json:"disable_psk,omitempty"`
	ExtraConfig    string   `json:"extra_config,omitempty"` // whitelisted extra [Interface] keys
}

func (a WireGuardAdvanced) effective() WireGuardAdvanced {
	if a.MTU == 0 {
		a.MTU = 1420
	}
	if a.Keepalive == 0 {
		a.Keepalive = 10
	}
	switch a.AllowedIPsMode {
	case "tunnel", "custom":
	default:
		a.AllowedIPsMode = "all"
	}
	return a
}

func (a WireGuardAdvanced) allowedIPsText() string {
	a = a.effective()
	switch a.AllowedIPsMode {
	case "tunnel":
		return "10.66.0.0/24"
	case "custom":
		return strings.Join(a.AllowedIPs, ", ")
	default:
		return "0.0.0.0/0"
	}
}

func normalizeWireGuardAdvanced(in WireGuardAdvanced) (WireGuardAdvanced, error) {
	adv := in.effective()
	if in.MTU != 0 && (in.MTU < 1280 || in.MTU > 1500) {
		return adv, fmt.Errorf("WireGuard MTU 需在 1280-1500 之间")
	}
	if in.Keepalive < -1 || in.Keepalive > 65535 {
		return adv, fmt.Errorf("心跳间隔需在 1-65535 秒之间（0 = 关闭）")
	}
	switch in.AllowedIPsMode {
	case "", "all", "tunnel", "custom":
	default:
		return adv, fmt.Errorf("允许目标网段模式只能是 all、tunnel 或 custom")
	}
	list := make([]string, 0, len(in.AllowedIPs))
	seen := map[string]bool{}
	for _, raw := range in.AllowedIPs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		_, ipnet, err := net.ParseCIDR(raw)
		if err != nil {
			return adv, fmt.Errorf("允许目标网段格式错误（需要 CIDR，如 192.168.10.0/24）：%s", raw)
		}
		cidr := ipnet.String()
		if seen[cidr] {
			continue
		}
		seen[cidr] = true
		list = append(list, cidr)
	}
	if len(list) > 16 {
		return adv, fmt.Errorf("允许目标网段最多 16 条")
	}
	if adv.AllowedIPsMode == "custom" {
		if len(list) == 0 {
			return adv, fmt.Errorf("允许目标网段选择“自定义”时至少填一条 CIDR")
		}
		adv.AllowedIPs = list
	} else {
		adv.AllowedIPs = nil
	}
	extra, err := normalizeExtraConfig("wireguard", in.ExtraConfig)
	if err != nil {
		return adv, err
	}
	adv.ExtraConfig = extra
	return adv, nil
}

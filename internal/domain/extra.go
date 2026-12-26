package domain

import (
	"fmt"
	"strings"
)

var OpenVPNExtraWhitelist = map[string]bool{
	"tcp-queue-limit": true, "mtu-disc": true, "mssfix": true, "fragment": true,
	"sndbuf": true, "rcvbuf": true, "txqueuelen": true, "link-mtu": true,
	"socket-flags": true, "replay-window": true,
}

var L2TPExtraWhitelist = map[string]bool{
	"asyncmap": true, "ipcp-accept-local": true, "ipcp-accept-remote": true,
	"usepeerdns": true, "lcp-restart": true, "lcp-max-terminate": true,
	"lcp-max-configure": true, "lcp-max-failure": true,
}

var WireGuardExtraWhitelist = map[string]bool{
	"FwMark": true, "SaveConfig": true, "Table": true,
}

func ExtraConfigValueOK(s string) bool {
	if len(s) > 200 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == ' ' || r == '-' || r == '.' || r == ':' || r == '/' || r == '@' || r == '+' || r == '=' || r == ',' || r == '_':
		default:
			return false
		}
	}
	return true
}

func NormalizeExtraConfig(kind, raw string) (string, error) {
	raw = strings.ReplaceAll(raw, "\r", "\n")
	lines := strings.Split(raw, "\n")
	out := make([]string, 0, len(lines))
	total := 0
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		total++
		if total > 32 {
			return "", fmt.Errorf("附加配置最多 32 行")
		}
		if len(ln) > 256 {
			return "", fmt.Errorf("附加配置单行过长（最多 256 字符）：%s", ln)
		}
		if !ExtraConfigValueOK(ln) {
			return "", fmt.Errorf("附加配置含非法字符（仅允许字母数字与空格 -._:/@+=,_）：%s", ln)
		}
		fields := strings.Fields(ln)
		if len(fields) == 0 {
			continue
		}
		switch kind {
		case "openvpn":
			if !OpenVPNExtraWhitelist[fields[0]] {
				return "", fmt.Errorf("附加配置不允许的指令：%s（白名单：tcp-queue-limit、mtu-disc、mssfix、fragment、sndbuf、rcvbuf、txqueuelen、link-mtu、socket-flags、replay-window）", fields[0])
			}
			out = append(out, ln)
		case "l2tp":
			if !L2TPExtraWhitelist[fields[0]] {
				return "", fmt.Errorf("附加配置不允许的选项：%s（白名单：asyncmap、ipcp-accept-local、ipcp-accept-remote、usepeerdns、lcp-restart、lcp-max-terminate、lcp-max-configure、lcp-max-failure）", fields[0])
			}
			out = append(out, ln)
		case "wireguard":
			if !strings.Contains(ln, "=") {
				return "", fmt.Errorf("WireGuard 附加配置需要 Key = Value 格式：%s", ln)
			}
			key := strings.TrimSpace(strings.SplitN(ln, "=", 2)[0])
			if !WireGuardExtraWhitelist[key] {
				return "", fmt.Errorf("附加配置不允许的键：%s（白名单：FwMark、SaveConfig、Table）", key)
			}
			out = append(out, ln)
		}
	}
	joined := strings.Join(out, "\n")
	if len(joined) > 2048 {
		return "", fmt.Errorf("附加配置总长度过长（最多 2048 字符）")
	}
	return joined, nil
}

func ValidateServicePortFor(st State, name string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("端口需为 1-65535 之间的整数")
	}
	if port == 500 || port == 4500 {
		return fmt.Errorf("端口 %d 已被 IPsec 固定端口占用", port)
	}
	if port == PanelPortOf(st) {
		return fmt.Errorf("端口 %d 已被面板占用", port)
	}
	ovpnPort := OpenVPNPortOf(st)
	L2TPPort := L2TPPortOf(st)
	wgPort := WireGuardPortOf(st)
	switch name {
	case "openvpn":
		if port == L2TPPort || port == wgPort {
			return fmt.Errorf("OpenVPN 不能与 L2TP 或 WireGuard 使用相同端口")
		}
	case "l2tp":
		if port == ovpnPort || port == wgPort {
			return fmt.Errorf("L2TP 不能与 OpenVPN 或 WireGuard 使用相同端口")
		}
	case "wireguard":
		if port == ovpnPort || port == L2TPPort {
			return fmt.Errorf("WireGuard 不能与 OpenVPN 或 L2TP 使用相同端口")
		}
	default:
		return fmt.Errorf("未知服务")
	}
	return nil
}

func ContainsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

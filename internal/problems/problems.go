// Package problems turns raw panel status into the ordered, actionable list
// shown in the panel-wide banner. It is pure: no systemctl, iptables or /proc
// access happens here, so every rule can be unit tested in isolation.
package problems

import (
	"fmt"
	"sort"
	"strings"

	"router-vpn/internal/service"
	"router-vpn/internal/session"
)

// Problem is one actionable finding shown in the panel-wide banner.
type Problem struct {
	Code        string `json:"code"`
	Level       string `json:"level"`
	Protocol    string `json:"protocol,omitempty"`
	Title       string `json:"title"`
	Detail      string `json:"detail,omitempty"`
	Action      string `json:"action,omitempty"`
	ActionLabel string `json:"action_label,omitempty"`
}

const PoolWarnThreshold = 230 // of 253 usable host addresses per /24 pool

// ServiceState is the subset of a protocol service view the problem rules
// inspect.
type ServiceState struct {
	Active bool
	Failed bool
	Unit   string
}

type Input struct {
	Services    map[string]ServiceState
	WANFound    bool
	WANName     string
	WANUp       bool
	NATMissing  []string
	DiskPercent float64
	DiskUsed    int64
	DiskTotal   int64
	MemPercent  float64
	Sessions    []session.VPNSession
	WGUsed      int
	L2TPUsed    int

	EnabledServices map[string]bool // nil / empty = all protocols enabled (legacy)

	LedgerUntrusted bool
	LedgerReason    string
}

func serviceEnabledIn(m map[string]bool, name string) bool {
	if len(m) == 0 {
		return true
	}
	v, ok := m[name]
	return !ok || v
}

// Build turns raw status into specific, ordered problems.
func Build(in Input) []Problem {
	var out []Problem
	if in.LedgerUntrusted {
		out = append(out, Problem{
			Code: "ledger.untrusted", Level: "error",
			Title:  "流量账本不可信",
			Detail: in.LedgerReason + "。已停止记账、扣费与自动封禁/解封，现有停用状态保持不变；请先看事件日志，再用 router-vpn restore <快照目录> 恢复，或确认历史可丢弃后执行 router-vpn ledger-reset",
			Action: "#/usage", ActionLabel: "查看流量",
		})
	}
	for _, key := range []string{"openvpn", "l2tp", "wireguard"} {
		svc, ok := in.Services[key]
		if !ok {
			continue
		}
		if !serviceEnabledIn(in.EnabledServices, key) {
			continue
		}
		label := service.Label(key)
		if svc.Failed {
			out = append(out, Problem{
				Code: "service.failed", Level: "error", Protocol: key,
				Title:  label + " 服务异常",
				Detail: "systemd 报告 " + svc.Unit + " 失败；重启服务后仍失败请查看日志",
				Action: "#/services", ActionLabel: "管理服务",
			})
		} else if !svc.Active {
			out = append(out, Problem{
				Code: "service.stopped", Level: "warn", Protocol: key,
				Title:  label + " 未运行",
				Detail: "该协议的客户端当前无法连接；如非有意停用，请在服务页启动",
				Action: "#/services", ActionLabel: "管理服务",
			})
		}
	}
	if !in.WANFound {
		out = append(out, Problem{
			Code: "wan.missing", Level: "warn",
			Title:  "未找到默认路由接口",
			Detail: "主机没有 IPv4 默认路由，NAT 和客户端上网会失效",
		})
	} else if !in.WANUp {
		out = append(out, Problem{
			Code: "wan.down", Level: "error",
			Title:  "WAN 接口 " + in.WANName + " 离线",
			Detail: "默认路由所在接口处于 down 状态，VPN 客户端无法出网",
		})
	}
	if len(in.NATMissing) > 0 {
		out = append(out, Problem{
			Code: "nat.missing", Level: "error",
			Title:  "NAT 转发规则缺失",
			Detail: "缺少：" + strings.Join(in.NATMissing, "；") + "。VPN 客户端可能无法访问外网，可重启 router-vpn-nat.service 重新写入规则",
		})
	}
	if in.DiskPercent >= 92 {
		out = append(out, Problem{
			Code: "disk.high", Level: "error",
			Title:  fmt.Sprintf("存储空间不足：已使用 %.0f%%", in.DiskPercent),
			Detail: fmt.Sprintf("已用 %s / %s，请清理日志或旧配置", FormatBytes(in.DiskUsed), FormatBytes(in.DiskTotal)),
		})
	}
	if in.MemPercent >= 92 {
		out = append(out, Problem{
			Code: "mem.high", Level: "warn",
			Title:  fmt.Sprintf("内存占用过高：已使用 %.0f%%", in.MemPercent),
			Detail: "主机可用内存不足，面板和 VPN 守护进程可能被 OOM 终止",
		})
	}

	ifacesByUser := make(map[string][]string)
	for _, s := range in.Sessions {
		if s.Protocol != "l2tp" || !s.Online || s.Username == "" {
			continue
		}
		ifacesByUser[s.Username] = append(ifacesByUser[s.Username], s.Interface)
	}
	names := make([]string, 0, len(ifacesByUser))
	for name := range ifacesByUser {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ifaces := ifacesByUser[name]
		if len(ifaces) <= 1 {
			continue
		}
		sort.Strings(ifaces)
		out = append(out, Problem{
			Code: "l2tp.duplicate", Level: "warn", Protocol: "l2tp",
			Title:  fmt.Sprintf("用户 %s 存在 %d 个 L2TP 会话", name, len(ifaces)),
			Detail: strings.Join(ifaces, "、") + " · 可能为爱快重拨残留（已知问题）",
			Action: "#/connections", ActionLabel: "查看连接",
		})
	}

	if in.WGUsed >= PoolWarnThreshold {
		out = append(out, Problem{
			Code: "pool.wireguard", Level: "warn", Protocol: "wireguard",
			Title:  fmt.Sprintf("WireGuard 地址池即将耗尽（%d / 253）", in.WGUsed),
			Detail: "10.66.0.0/24 可分配地址不足，请清理不再使用的用户",
			Action: "#/users", ActionLabel: "管理用户",
		})
	}
	if in.L2TPUsed >= PoolWarnThreshold {
		out = append(out, Problem{
			Code: "pool.l2tp", Level: "warn", Protocol: "l2tp",
			Title:  fmt.Sprintf("L2TP 地址池即将耗尽（%d / 253）", in.L2TPUsed),
			Detail: "10.77.0.0/24 可分配地址不足，请清理不再使用的用户",
			Action: "#/users", ActionLabel: "管理用户",
		})
	}
	return out
}

func FormatBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

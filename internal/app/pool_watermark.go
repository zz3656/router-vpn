package app

// pool_watermark.go：各协议地址池水位（P2 #7）。
// 地址池容量来自当前配置的起止地址；WireGuard 的地址在创建用户时静态分配，
// 因此口径是「已分配」（包含停用用户，因为地址仍被占用）；OpenVPN 与 L2TP
// 是动态地址池，口径是「在线占用」（只统计当前在线会话实际占用的隧道地址）。

import (
	"math"

	"router-vpn/internal/domain"
	"router-vpn/internal/session"
)

// poolWatermark 描述某个协议地址池的占用情况。
type poolWatermark struct {
	Total   int
	Used    int
	Free    int
	Percent float64
	Scope   string // "allocated"（已分配）或 "online"（在线占用）
}

// poolWatermarksFor 计算三个协议在给定状态与会话快照下的地址池水位。
func poolWatermarksFor(st domain.State, sessions []session.VPNSession) map[string]poolWatermark {
	out := make(map[string]poolWatermark, len(domain.VPNServices))
	for _, protocol := range domain.VPNServices {
		start, end := domain.PoolForService(st, protocol)
		out[protocol] = computePoolWatermark(protocol, start, end, st.Users, sessions)
	}
	return out
}

// computePoolWatermark 按协议口径统计地址池占用。
func computePoolWatermark(protocol, start, end string, users []domain.User, sessions []session.VPNSession) poolWatermark {
	r, err := domain.ParsePoolRange(protocol, start, end)
	if err != nil {
		return poolWatermark{}
	}
	prefix, _ := domain.PoolPrefix(protocol)
	total := r.EndHost - r.StartHost + 1
	usedHosts := make(map[int]struct{})
	scope := "online"
	if protocol == "wireguard" {
		scope = "allocated"
		for _, u := range users {
			if host, ok := poolHostInRange(u.WGAddress, prefix, r); ok {
				usedHosts[host] = struct{}{}
			}
		}
	} else {
		for _, s := range sessions {
			if !s.Online || s.Protocol != protocol {
				continue
			}
			if host, ok := poolHostInRange(s.TunnelIP, prefix, r); ok {
				usedHosts[host] = struct{}{}
			}
		}
	}
	used := len(usedHosts)
	if used > total {
		used = total
	}
	free := total - used
	percent := 0.0
	if total > 0 {
		percent = math.Round(float64(used)*1000/float64(total)) / 10
	}
	return poolWatermark{Total: total, Used: used, Free: free, Percent: percent, Scope: scope}
}

func poolHostInRange(address, prefix string, r domain.IPPoolRange) (int, bool) {
	host, ok := domain.PoolOctet(address, prefix)
	if !ok || host < r.StartHost || host > r.EndHost {
		return 0, false
	}
	return host, true
}

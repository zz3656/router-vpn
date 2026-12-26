package service

import "strings"

// UnitState 是 systemd 一个单元的简化健康状态。
type UnitState struct {
	Active  bool
	Enabled bool
	Failed  bool
}

// ParseSystemdShow parses `systemctl show -p Id,ActiveState,UnitFileState,LoadState`
// output for one or more units. Semantics mirror systemctl is-active /
// is-enabled / is-failed so service views stay identical while spawning a
// single subprocess instead of one per property per unit.
func ParseSystemdShow(output string) map[string]UnitState {
	out := map[string]UnitState{}
	cur := ""
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			cur = ""
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if key == "Id" {
			cur = val
			if _, exists := out[cur]; !exists {
				out[cur] = UnitState{}
			}
			continue
		}
		if cur == "" {
			continue
		}
		st := out[cur]
		switch key {
		case "ActiveState":
			switch val {
			case "active", "activating", "reloading", "refreshing":
				st.Active = true
			}
			if val == "failed" {
				st.Failed = true
			}
		case "UnitFileState":
			switch val {
			case "enabled", "enabled-runtime", "static", "generated", "alias", "linked", "linked-runtime", "indirect", "transient":
				st.Enabled = true
			}
		case "LoadState":
			if val == "error" {
				st.Failed = true
			}
		}
		out[cur] = st
	}
	return out
}

// HealthFrom derives active/enabled/failed for a unit group from a pre-fetched
// state map (see ParseSystemdShow).
func HealthFrom(states map[string]UnitState, units ...string) (active, enabled, failed bool) {
	active = true
	enabled = true
	for _, unit := range units {
		st := states[unit]
		if !st.Active {
			active = false
		}
		if !st.Enabled {
			enabled = false
		}
		if st.Failed {
			failed = true
		}
	}
	return
}

// StateLabel 把活跃/失败标记映射为前端展示的 running / failed / stopped。
func StateLabel(active, failed bool) string {
	if active {
		return "running"
	}
	if failed {
		return "failed"
	}
	return "stopped"
}

// Label 返回协议的用户可读名称。
func Label(name string) string {
	switch name {
	case "openvpn":
		return "OpenVPN"
	case "l2tp":
		return "L2TP/IPsec"
	case "wireguard":
		return "WireGuard"
	default:
		return name
	}
}

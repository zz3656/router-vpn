package main

import (
	"strings"
)

type unitState struct {
	active  bool
	enabled bool
	failed  bool
}

// parseSystemdShow parses `systemctl show -p Id,ActiveState,UnitFileState,LoadState`
// output for one or more units. Semantics mirror systemctl is-active /
// is-enabled / is-failed so service views stay identical while spawning a
// single subprocess instead of one per property per unit.
func parseSystemdShow(output string) map[string]unitState {
	out := map[string]unitState{}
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
				out[cur] = unitState{}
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
				st.active = true
			}
			if val == "failed" {
				st.failed = true
			}
		case "UnitFileState":
			switch val {
			case "enabled", "enabled-runtime", "static", "generated", "alias", "linked", "linked-runtime", "indirect", "transient":
				st.enabled = true
			}
		case "LoadState":
			if val == "error" {
				st.failed = true
			}
		}
		out[cur] = st
	}
	return out
}

// systemdUnitStates queries all requested units in one systemctl call.
func systemdUnitStates(units []string) map[string]unitState {
	if len(units) == 0 {
		return map[string]unitState{}
	}
	args := append([]string{"show", "--property=Id,ActiveState,UnitFileState,LoadState"}, units...)
	data, _ := outputTimeout(cmdTimeoutProbe, "systemctl", args...)
	return parseSystemdShow(string(data))
}

// serviceHealthFrom derives active/enabled/failed for a unit group from a
// pre-fetched state map (see systemdUnitStates).
func serviceHealthFrom(states map[string]unitState, units ...string) (active, enabled, failed bool) {
	active = true
	enabled = true
	for _, unit := range units {
		st := states[unit]
		if !st.active {
			active = false
		}
		if !st.enabled {
			enabled = false
		}
		if st.failed {
			failed = true
		}
	}
	return
}

func serviceHealth(units ...string) (active, enabled, failed bool) {
	return serviceHealthFrom(systemdUnitStates(units), units...)
}

func serviceState(active, failed bool) string {
	if active {
		return "running"
	}
	if failed {
		return "failed"
	}
	return "stopped"
}

func serviceLabel(name string) string {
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

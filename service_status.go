package main

import "router-vpn/internal/service"

// systemdUnitStates queries all requested units in one systemctl call.
func systemdUnitStates(units []string) map[string]service.UnitState {
	if len(units) == 0 {
		return map[string]service.UnitState{}
	}
	args := append([]string{"show", "--property=Id,ActiveState,UnitFileState,LoadState"}, units...)
	data, _ := outputTimeout(cmdTimeoutProbe, "systemctl", args...)
	return service.ParseSystemdShow(string(data))
}

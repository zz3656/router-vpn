package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
)

func (a *App) setOpenVPNLZO(enabled bool) error {
	defer a.invalidateCaches()
	a.mu.Lock()
	defer a.mu.Unlock()
	if openVPNLZOOf(a.State) == enabled {
		return nil
	}
	old := a.State.OpenVPNLZO
	v := enabled
	a.State.OpenVPNLZO = &v
	if err := a.saveLocked(); err != nil {
		a.State.OpenVPNLZO = old
		return err
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
	}
	if err := writeOpenVPNServerConfig(a.State); err != nil {
		a.State.OpenVPNLZO = old
		_ = a.saveLocked()
		return err
	}
	if isActive("router-vpn-openvpn.service") {
		return restartUnit("router-vpn-openvpn.service")
	}
	return nil
}

func (a *App) setServiceAutostart(name string, enabled bool) error {
	defer a.invalidateCaches()
	var units []string
	switch name {
	case "openvpn":
		units = []string{"router-vpn-openvpn.service"}
	case "l2tp":
		units = []string{"strongswan-starter.service", "xl2tpd.service"}
	case "wireguard":
		units = []string{"wg-quick@wg0.service"}
	default:
		return fmt.Errorf("unknown service %q", name)
	}
	action := "disable"
	if enabled {
		action = "enable"
	}
	for _, unit := range units {
		if err := runSystemctl(action, unit); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) setService(name string, enabled bool) error {
	defer a.invalidateCaches()
	a.mu.Lock()
	defer a.mu.Unlock()
	switch name {
	case "openvpn":
		if err := writeOpenVPNServerConfig(a.State); err != nil {
			return err
		}
		if err := runSystemctl("restart", "router-vpn-nat.service"); err != nil {
			log.Printf("nat service warning: %v", err)
		}
		if enabled {
			return restartUnit("router-vpn-openvpn.service")
		}
		return stopUnit("router-vpn-openvpn.service")
	case "l2tp":
		if err := writeL2TPConfigs(a.State); err != nil {
			return err
		}
		_ = runSystemctl("restart", "router-vpn-nat.service")
		if enabled {
			if err := restartUnit("strongswan-starter.service"); err != nil {
				return err
			}
			return restartUnit("xl2tpd.service")
		}
		_ = stopUnit("xl2tpd.service")
		return stopUnit("strongswan-starter.service")
	case "wireguard":
		if err := writeWireGuardConfig(a.State); err != nil {
			return err
		}
		if err := runSystemctl("restart", "router-vpn-nat.service"); err != nil {
			log.Printf("nat service warning: %v", err)
		}
		if enabled {
			return restartUnit("wg-quick@wg0.service")
		}
		return stopUnit("wg-quick@wg0.service")
	default:
		return fmt.Errorf("unknown service %q", name)
	}
}

func isActive(unit string) bool {
	return exec.Command("systemctl", "is-active", "--quiet", unit).Run() == nil
}

func restartUnit(unit string) error {
	_ = exec.Command("systemctl", "reset-failed", unit).Run()
	return runSystemctl("restart", unit)
}

func stopUnit(unit string) error {
	return runSystemctl("stop", unit)
}

func runSystemctl(args ...string) error {
	cmd := exec.Command("systemctl", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// setUserEnabledFlag records whether the admin considers a protocol enabled
// (start = true, stop = false) so the overview and problem banner only track
// the protocols the admin actually wants running.
func (a *App) setUserEnabledFlag(name string, enabled bool) {
	defer a.invalidateCaches()
	a.mu.Lock()
	if a.State.EnabledServices == nil {
		a.State.EnabledServices = map[string]bool{}
		for _, k := range allServiceKeys {
			a.State.EnabledServices[k] = true
		}
	}
	if a.State.EnabledServices[name] == enabled {
		a.mu.Unlock()
		return
	}
	a.State.EnabledServices[name] = enabled
	if err := a.saveLocked(); err != nil {
		log.Printf("save enabled_services warning: %v", err)
	}
	a.mu.Unlock()
}

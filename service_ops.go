package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"router-vpn/internal/sysops"
)

// natUnit 是面板自己管的 NAT/转发 oneshot 单元：重启它只是重跑 nat.sh（幂等地
// 补 iptables/ufw 规则），不影响任何现有隧道，所以计划里把它标成尽力而为。
const natUnit = "router-vpn-nat.service"

// serviceProvisioned reports whether a protocol's server secrets/configs have
// already been generated. Installation only prepares the panel; each protocol
// is provisioned lazily when the admin enables it (wizard step 2 or 服务页).
func serviceProvisioned(st State, name string) bool {
	switch name {
	case "openvpn":
		if _, err := os.Stat(filepath.Join(openVPNDir, "ca.crt")); err != nil {
			return false
		}
		_, err := os.Stat(filepath.Join(openVPNDir, "server.crt"))
		return err == nil
	case "l2tp":
		return strings.TrimSpace(st.L2TPPSK) != ""
	case "wireguard":
		return strings.TrimSpace(st.WGServerPrivateKey) != "" && strings.TrimSpace(st.WGServerPublicKey) != ""
	}
	return false
}

// ensureServiceSecretsLocked lazily generates the server-side secrets/certs for
// a protocol the first time it is enabled and persists state. Caller must hold
// a.mu (or be single-threaded startup).
func (a *App) ensureServiceSecretsLocked(name string) error {
	switch name {
	case "openvpn":
		if err := os.MkdirAll(openVPNDir, 0700); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(openVPNDir, "ca.crt")); os.IsNotExist(err) {
			if err := generateOpenVPNCerts(a.State.PublicHost); err != nil {
				return err
			}
		}
		return writeOpenVPNAuthScript()
	case "l2tp":
		if strings.TrimSpace(a.State.L2TPPSK) == "" {
			psk, err := randomToken(24)
			if err != nil {
				return err
			}
			a.State.L2TPPSK = psk
			return a.saveLocked()
		}
	case "wireguard":
		if strings.TrimSpace(a.State.WGServerPrivateKey) == "" || strings.TrimSpace(a.State.WGServerPublicKey) == "" {
			priv, err := wgGenKey()
			if err != nil {
				return err
			}
			pub, err := wgPubKey(priv)
			if err != nil {
				return err
			}
			a.State.WGServerPrivateKey = priv
			a.State.WGServerPublicKey = pub
			return a.saveLocked()
		}
	}
	return nil
}

// managedFiles 返回一次保存里某个协议会被重写的受管配置（含 NAT 脚本）。预览
// （dry-run）用它告诉运维「会动哪些文件」。
func managedFiles(name string) []string {
	files := []string{filepath.Join(baseDir, "nat.sh")}
	switch name {
	case "openvpn":
		files = append(files, filepath.Join(openVPNDir, "ca-bundle.crt"), openVPNServer)
	case "l2tp":
		files = append(files, ipsecConf, ipsecSecrets, l2tpSecrets, xl2tpdConf, pppOptions, pppChapSecrets, pppUpHook, pppDownHook)
	case "wireguard":
		files = append(files, wireGuardConf)
	}
	return files
}

// writeManagedFile 重写一份受管配置：kind 是 openvpn / l2tp / wireguard / nat。
// 所有改配置的路径都走这里，单测用 applyFilesHook 注入写入失败来验证回滚。
func (a *App) writeManagedFile(kind string, st State) error {
	if a.applyFilesHook != nil {
		return a.applyFilesHook(kind, st)
	}
	switch kind {
	case "openvpn":
		return writeOpenVPNServerConfig(st)
	case "l2tp":
		return writeL2TPConfigs(st)
	case "wireguard":
		return writeWireGuardConfig(st)
	case "nat":
		return writeNATScript(st)
	}
	return fmt.Errorf("未知配置类型 %q", kind)
}

// writeAllManagedFiles 重写三个协议的配置与 NAT 脚本（全局设置用）。
func (a *App) writeAllManagedFiles(st State) error {
	for _, kind := range []string{"openvpn", "l2tp", "wireguard", "nat"} {
		if err := a.writeManagedFile(kind, st); err != nil {
			return err
		}
	}
	return nil
}

// activeUnits 探测单元当前是否在跑（只读），用于生成计划与决定回滚范围。
func activeUnits(units []string) map[string]bool {
	out := make(map[string]bool, len(units))
	for _, u := range units {
		out[u] = isActive(u)
	}
	return out
}

// probeActive 探测单元活跃状态；测试（skipApplyFiles）下不去碰 systemctl。
func (a *App) probeActive(units []string) map[string]bool {
	if a.skipApplyFiles {
		return map[string]bool{}
	}
	return activeUnits(units)
}

// probeAutostart 探测协议单元是否已设开机自启；测试下同样不去碰 systemctl。
func (a *App) probeAutostart(name string) bool {
	if a.skipApplyFiles {
		return false
	}
	return isActiveUnitEnabled(name)
}

// allServiceUnits 返回三个协议的全部 systemd 单元。
func allServiceUnits() []string {
	out := []string{}
	for _, name := range allServiceKeys {
		out = append(out, serviceUnits(name)...)
	}
	return out
}

// managedFilesAll 返回全局设置保存会重写的全部受管配置（去重）。
func managedFilesAll() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, name := range allServiceKeys {
		for _, f := range managedFiles(name) {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	return out
}

// commitServicePlan 落盘 state → 重写 kinds 里的受管配置 → 执行计划 → 等待被重启
// 的单元 active。任何一步失败都把 state 与配置一起退回 oldState 并按旧配置把服务
// 拉起来，运维不会看到「state 已改、配置没改」或「配置已改、服务起不来」的现场。
//
// 调用方必须持有 a.mu，且 a.State 已经是新值。
func (a *App) commitServicePlan(plan sysops.Plan, oldState State, kinds []string) error {
	if err := a.saveLocked(); err != nil {
		a.State = oldState
		return asInternal("service.save", err)
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
	}
	for _, kind := range kinds {
		if err := a.writeManagedFile(kind, a.State); err != nil {
			a.rollbackService(oldState, kinds, nil)
			return asInternal("service.config", err)
		}
	}
	if err := plan.Apply(); err != nil {
		var se *sysops.StepError
		if errors.As(err, &se) && (se.Step.Action == sysops.ActionEnable || se.Step.Action == sysops.ActionDisable) {
			// 开机自启只是 systemd 开关：配置与重启都已生效，不因为它失败而整体回滚。
			return asInternal("service.autostart", se.Err)
		}
		a.rollbackService(oldState, kinds, plan.RestartedUnits())
		return asInternal("service.restart", err)
	}
	if units := plan.RestartedUnits(); len(units) > 0 && !sysops.WaitActive(units, 10*time.Second) {
		a.rollbackService(oldState, kinds, units)
		sysops.WaitActive(units, 3*time.Second)
		return errConflict("service.rollback", "保存后服务未能正常启动，已自动回滚到原配置（请检查各字段组合是否兼容）")
	}
	return nil
}

// rollbackService 把 state 与受管配置一起退回 old，并按 restartUnits 重新拉起
// 守护进程——只拉起计划里真正重启过的单元，避免把本来停着的服务顺手启动
// （旧的回滚路径会把该协议的全部单元都重启一遍）。
// 调用方必须持有 a.mu。
func (a *App) rollbackService(old State, kinds []string, restartUnits []string) {
	a.State = old
	if err := a.saveLocked(); err != nil {
		log.Printf("回滚 state 失败: %v", err)
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return
	}
	for _, k := range kinds {
		if err := a.writeManagedFile(k, old); err != nil {
			log.Printf("回滚 %s 配置失败: %v", k, err)
		}
	}
	_ = runSystemctl("restart", natUnit)
	for _, u := range restartUnits {
		if err := restartUnit(u); err != nil {
			log.Printf("回滚重启 %s 失败: %v", u, err)
		}
	}
}

func (a *App) setOpenVPNLZO(enabled bool) error {
	defer a.invalidateCaches()
	a.mu.Lock()
	defer a.mu.Unlock()
	if openVPNLZOOf(a.State) == enabled {
		return nil
	}
	old := a.State
	v := enabled
	a.State.OpenVPNLZO = &v
	plan := planForServiceChange("openvpn", []string{"lzo"}, a.probeActive(serviceUnits("openvpn")))
	return a.commitServicePlan(plan, old, []string{"openvpn", "nat"})
}

func (a *App) setServiceAutostart(name string, enabled bool) error {
	defer a.invalidateCaches()
	units := serviceUnits(name)
	if len(units) == 0 {
		return fmt.Errorf("unknown service %q", name)
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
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
	provisioned := serviceProvisioned(a.State, name)
	if enabled && !provisioned {
		if err := a.ensureServiceSecretsLocked(name); err != nil {
			return err
		}
		provisioned = true
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
	}
	if provisioned {
		if err := a.writeManagedFile(name, a.State); err != nil {
			return err
		}
	}
	if err := runSystemctl("restart", natUnit); err != nil {
		log.Printf("nat service warning: %v", err)
	}
	switch name {
	case "openvpn":
		if enabled {
			return restartUnit("router-vpn-openvpn.service")
		}
		return stopUnit("router-vpn-openvpn.service")
	case "l2tp":
		if enabled {
			if err := restartUnit("strongswan-starter.service"); err != nil {
				return err
			}
			return restartUnit("xl2tpd.service")
		}
		_ = stopUnit("xl2tpd.service")
		return stopUnit("strongswan-starter.service")
	case "wireguard":
		if enabled {
			return restartUnit("wg-quick@wg0.service")
		}
		return stopUnit("wg-quick@wg0.service")
	default:
		return fmt.Errorf("unknown service %q", name)
	}
}

func isActive(unit string) bool {
	return sysops.UnitActive(unit)
}

func restartUnit(unit string) error {
	return sysops.RestartUnit(unit)
}

func stopUnit(unit string) error {
	return sysops.StopUnit(unit)
}

func runSystemctl(args ...string) error {
	return sysops.Run(args...)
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

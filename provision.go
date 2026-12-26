package main

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"router-vpn/internal/config"
	"router-vpn/internal/domain"
	"router-vpn/internal/sysops"
)

// 受管配置路径常量定义在 internal/config，这里保留同名别名，调用点不用改。
const (
	baseDir        = config.BaseDir
	dataDir        = config.DataDir
	etcDir         = config.EtcDir
	openVPNDir     = config.OpenVPNDir
	openVPNServer  = config.OpenVPNServer
	openVPNAuthSh  = config.OpenVPNAuthSh
	wireGuardConf  = config.WireGuardConf
	ipsecConf      = config.IPSecConf
	ipsecSecrets   = config.IPSecSecrets
	xl2tpdConf     = config.XL2TPDConf
	pppOptions     = config.PPPOptions
	pppChapSecrets = config.PPPChapSecrets
	l2tpSecrets    = config.L2TPSecrets
	pppUpHook      = config.PPPUpHook
	pppDownHook    = config.PPPDownHook
)

func initPanelPortFromEnv() (int, error) {
	raw := strings.TrimSpace(os.Getenv("ROUTER_VPN_PANEL_PORT"))
	if raw == "" {
		return 8080, nil
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1024 || port > 65535 {
		return 0, fmt.Errorf("ROUTER_VPN_PANEL_PORT 需为 1024-65535 之间的整数")
	}
	if port == 500 || port == 4500 {
		return 0, fmt.Errorf("ROUTER_VPN_PANEL_PORT 不能与 IPsec 固定端口 500/4500 冲突")
	}
	return port, nil
}

// randomServicePorts picks three distinct uncommon listening ports (five-digit
// range 20000-59999) for OpenVPN/L2TP/WireGuard on a fresh installation, so a
// new deployment never sits on well-known ports (1194/1701/51820). The panel
// port and the IPsec fixed ports 500/4500 are excluded.
func randomServicePorts(panelPort int) (ovpn, l2tp, wg int, err error) {
	used := map[int]bool{500: true, 4500: true, panelPort: true}
	pick := func() (int, error) {
		for i := 0; i < 128; i++ {
			n, err := rand.Int(rand.Reader, big.NewInt(40000))
			if err != nil {
				return 0, err
			}
			p := int(n.Int64()) + 20000
			if !used[p] {
				used[p] = true
				return p, nil
			}
		}
		return 0, fmt.Errorf("无法生成随机服务端口")
	}
	if ovpn, err = pick(); err != nil {
		return 0, 0, 0, err
	}
	if l2tp, err = pick(); err != nil {
		return 0, 0, 0, err
	}
	if wg, err = pick(); err != nil {
		return 0, 0, 0, err
	}
	return ovpn, l2tp, wg, nil
}

// initCredentialsFromEnv resolves the administrator username/password and
// entry path for a fresh installation from environment variables. Empty
// values fall back to defaults: user "admin", random 12-char password and a
// random 8-char entry path. customPass is true when the password was supplied
// by the installer (so the first-run wizard does not force another change).
func initCredentialsFromEnv() (adminUser, adminPass, entry string, customPass bool, err error) {
	adminUser = strings.TrimSpace(os.Getenv("ROUTER_VPN_ADMIN_USER"))
	if adminUser == "" {
		adminUser = "admin"
	} else if !domain.UsernameRE.MatchString(adminUser) {
		return "", "", "", false, fmt.Errorf("ROUTER_VPN_ADMIN_USER 需为 2-32 位字母、数字、下划线、点或短横线")
	}
	adminPass = os.Getenv("ROUTER_VPN_ADMIN_PASSWORD")
	if strings.TrimSpace(adminPass) == "" {
		adminPass, err = randomToken(12)
		if err != nil {
			return "", "", "", false, err
		}
	} else {
		if !domain.ValidPassword(adminPass) {
			return "", "", "", false, fmt.Errorf("ROUTER_VPN_ADMIN_PASSWORD 长度需为 4-64，且不能含空白、引号或反斜杠")
		}
		customPass = true
	}
	entry = strings.ToLower(strings.TrimSpace(os.Getenv("ROUTER_VPN_ENTRY_PATH")))
	if entry == "" {
		entry, err = generateEntryPath()
		if err != nil {
			return "", "", "", false, err
		}
	} else if !validEntryPath(entry) {
		return "", "", "", false, fmt.Errorf("ROUTER_VPN_ENTRY_PATH 需为 6-32 位小写字母或数字，且不能是 api/assets 等保留路径")
	}
	return adminUser, adminPass, entry, customPass, nil
}

func initInstall() error {
	if _, err := os.Stat(statePath); err == nil {
		return fmt.Errorf("state already exists at %s", statePath)
	}
	panelPort, err := initPanelPortFromEnv()
	if err != nil {
		return err
	}
	adminUser, adminPass, entry, customPass, err := initCredentialsFromEnv()
	if err != nil {
		return err
	}
	publicHost := strings.TrimSpace(os.Getenv("ROUTER_VPN_PUBLIC_HOST"))
	if publicHost == "" {
		publicHost = "172.16.0.2"
	}
	ovpnPort, l2tpPort, wgPort, err := randomServicePorts(panelPort)
	if err != nil {
		return err
	}
	for _, d := range []string{baseDir, dataDir, etcDir, openVPNDir, "/etc/wireguard", filepath.Join(etcDir, "backup")} {
		if err := os.MkdirAll(d, 0700); err != nil {
			return err
		}
	}
	backupOnce(ipsecConf)
	backupOnce(ipsecSecrets)
	backupOnce(xl2tpdConf)
	backupOnce(pppChapSecrets)
	// 首次安装只初始化面板：管理员账号/密码、面板端口、安全入口、公网地址。
	// VPN 密钥/证书/PSK 与各协议配置在首次登录向导启用对应服务时生成（见 ensureServiceSecrets）。
	st := domain.State{
		Schema:            11,
		AdminUser:         adminUser,
		AdminPasswordHash: hashAdminPassword(adminPass),
		PublicHost:        publicHost,
		OpenVPNPort:       ovpnPort,
		L2TPPort:          l2tpPort,
		WireGuardPort:     wgPort,
		PanelPort:         panelPort,
		DNS:               append([]string(nil), domain.DefaultDNS...),
		WGNextIP:          2,
		L2TPNextIP:        2,
		Users:             []domain.User{},
		EntryEnabled:      true,
		EntryPath:         entry,
		SetupDone:         false,
		InitialPassword:   !customPass,
		EnabledServices:   map[string]bool{"openvpn": false, "l2tp": false, "wireguard": false},
	}
	a := &App{State: st}
	if err := a.saveLocked(); err != nil {
		return err
	}
	if err := writeNATScript(st); err != nil {
		return err
	}
	if err := writeSystemdUnits(); err != nil {
		return err
	}
	if err := runCmdOK("systemctl", "daemon-reload"); err != nil {
		return err
	}
	// VPN 服务保持停止，直到首次登录向导中选择启用
	for _, unit := range []string{"router-vpn-openvpn.service", "wg-quick@wg0.service", "strongswan-starter.service", "xl2tpd.service"} {
		_ = runCmdOK("systemctl", "disable", "--now", unit)
	}
	_ = runCmdOK("systemctl", "enable", "--now", "router-vpn-nat.service")
	fmt.Printf("RouterVPN initialized\n")
	fmt.Printf("Panel:      http://%s:%d/\n", publicHost, domain.PanelPortOf(st))
	fmt.Printf("Entry:      http://%s:%d/%s\n", publicHost, domain.PanelPortOf(st), st.EntryPath)
	fmt.Printf("Admin:      %s\n", st.AdminUser)
	fmt.Printf("Password:   %s\n", adminPass)
	return nil
}

func backupOnce(path string) {
	src, err := os.ReadFile(path)
	if err != nil {
		return
	}
	dst := filepath.Join(etcDir, "backup", filepath.Base(path)+".orig")
	if _, err := os.Stat(dst); err == nil {
		return
	}
	_ = sysops.WriteConfig(dst, src, 0600)
}

func execute(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func runCmdOK(name string, args ...string) error {
	_, err := execute(name, args...)
	return err
}

func writeNATScript(st domain.State) error {
	return sysops.WriteConfig(filepath.Join(baseDir, "nat.sh"), []byte(config.NATScriptText(st)), 0755)
}

// repairInstall rebuilds managed configs and systemd units from an existing
// state.json. It is used when the units/configs are missing but the data was
// kept (e.g. uninstall without --purge followed by a reinstall).
func repairInstall() error {
	if _, err := os.Stat(statePath); err != nil {
		return fmt.Errorf("找不到 %s：没有可修复的安装数据", statePath)
	}
	for _, d := range []string{baseDir, dataDir, etcDir, openVPNDir, "/etc/wireguard", filepath.Join(etcDir, "backup")} {
		if err := os.MkdirAll(d, 0700); err != nil {
			return err
		}
	}
	a, err := loadApp()
	if err != nil {
		return err
	}
	// 只为「曾启用过或已生成密钥」的服务重建配置；从未启用的协议保持未初始化，
	// 由首次登录向导按需生成（见 ensureServiceSecrets）。
	effective := effectiveEnabledServices(a.State.EnabledServices)
	for _, k := range allServiceKeys {
		if effective[k] && !serviceProvisioned(a.State, k) {
			if k == "openvpn" {
				fmt.Println("重建 OpenVPN 服务器证书与服务配置（旧客户端 .ovpn 需要重新下载）")
			}
			if err := a.ensureServiceSecrets(k); err != nil {
				return err
			}
		}
	}
	if serviceProvisioned(a.State, "openvpn") {
		if err := writeOpenVPNAuthScript(); err != nil {
			return err
		}
		if err := writeOpenVPNServerConfig(a.State); err != nil {
			return err
		}
	}
	if serviceProvisioned(a.State, "l2tp") {
		if err := writeL2TPConfigs(a.State); err != nil {
			return err
		}
	}
	if serviceProvisioned(a.State, "wireguard") {
		if err := writeWireGuardConfig(a.State); err != nil {
			return err
		}
	}
	if err := writeNATScript(a.State); err != nil {
		return err
	}
	if err := writeSystemdUnits(); err != nil {
		return err
	}
	_ = runCmdOK("systemctl", "daemon-reload")
	fmt.Println("RouterVPN 已按现有 state 重建配置与服务单元（用户/计费数据未改动）")
	return nil
}

func writeSystemdUnits() error {
	natUnit := `[Unit]
Description=RouterVPN NAT and forwarding
After=network-online.target
Wants=network-online.target
Before=router-vpn-openvpn.service wg-quick@wg0.service strongswan-starter.service xl2tpd.service

[Service]
Type=oneshot
ExecStart=/opt/router-vpn/nat.sh
RemainAfterExit=yes

[Install]
WantedBy=multi-user.target
`
	panelUnit := `[Unit]
Description=RouterVPN panel
After=network-online.target router-vpn-nat.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=/opt/router-vpn/router-vpn serve
Restart=on-failure
RestartSec=2

[Install]
WantedBy=multi-user.target
`
	ovpnUnit := `[Unit]
Description=RouterVPN OpenVPN server
After=network-online.target router-vpn-nat.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/sbin/openvpn --config /etc/router-vpn/openvpn/server.conf
Restart=on-failure
RestartSec=2
LimitNPROC=100

[Install]
WantedBy=multi-user.target
`
	for path, content := range map[string]string{
		"/etc/systemd/system/router-vpn-nat.service":     natUnit,
		"/etc/systemd/system/router-vpn.service":         panelUnit,
		"/etc/systemd/system/router-vpn-openvpn.service": ovpnUnit,
	} {
		if err := sysops.WriteConfig(path, []byte(content), 0644); err != nil {
			return err
		}
	}
	return nil
}

package main

import (
	"router-vpn/internal/sysops"
)

// systemdUnitFiles 返回面板自己管理的三个 systemd 单元。单元带加固项（Phase 4g）：
// 面板只需要写受管配置目录、数据目录和自己所在的 /opt/router-vpn，其余文件系统
// 只读；OpenVPN 只额外需要 /run（auth-file 限速文件）与自身配置目录。
func systemdUnitFiles() map[string]string {
	natUnit := `[Unit]
Description=RouterVPN NAT and forwarding
After=network-online.target
Wants=network-online.target
Before=router-vpn-openvpn.service wg-quick@wg0.service strongswan-starter.service xl2tpd.service

[Service]
Type=oneshot
ExecStart=/opt/router-vpn/nat.sh
RemainAfterExit=yes
# nat.sh 要写 iptables / ip rule / sysctl，保持 root 但不再需要额外提权。
NoNewPrivileges=true
PrivateTmp=true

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
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ProtectKernelTunables=true
ProtectKernelLogs=true
ProtectControlGroups=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
RestrictSUIDSGID=true
LockPersonality=true
ReadWritePaths=-/etc/router-vpn -/etc/wireguard -/etc/xl2tpd -/etc/ppp -/etc/ipsec.conf -/etc/ipsec.secrets -/etc/systemd/system -/var/lib/router-vpn -/opt/router-vpn -/run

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
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ProtectKernelLogs=true
RestrictSUIDSGID=true
LockPersonality=true
ReadWritePaths=-/etc/router-vpn/openvpn -/run

[Install]
WantedBy=multi-user.target
`
	return map[string]string{
		"/etc/systemd/system/router-vpn-nat.service":     natUnit,
		"/etc/systemd/system/router-vpn.service":         panelUnit,
		"/etc/systemd/system/router-vpn-openvpn.service": ovpnUnit,
	}
}

func writeSystemdUnits() error {
	for path, content := range systemdUnitFiles() {
		if err := sysops.WriteConfig(path, []byte(content), 0644); err != nil {
			return err
		}
	}
	return nil
}

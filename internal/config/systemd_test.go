package config

import (
	"strings"
	"testing"
)

// TestSystemdUnitsAreHardened：面板单元必须带基础加固项；ReadWritePaths 必须覆盖
// 面板会写的全部位置（受管配置、数据目录、/opt/router-vpn、/run），否则
// ProtectSystem=strict 下服务起不来（Phase 4g）。
func TestSystemdUnitsAreHardened(t *testing.T) {
	units := SystemdUnitFiles()
	panel, ok := units["/etc/systemd/system/router-vpn.service"]
	if !ok {
		t.Fatal("missing panel unit")
	}
	for _, want := range []string{
		"NoNewPrivileges=true",
		"PrivateTmp=true",
		"ProtectSystem=strict",
		"ProtectHome=true",
		"RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK",
		"RestrictSUIDSGID=true",
		"LockPersonality=true",
		"ReadWritePaths=",
	} {
		if !strings.Contains(panel, want) {
			t.Errorf("panel unit missing %q", want)
		}
	}
	for _, path := range []string{"/etc/router-vpn", "/etc/wireguard", "/etc/xl2tpd", "/etc/ppp", "/etc/ipsec.conf", "/etc/ipsec.secrets", "/etc/systemd/system", "/var/lib/router-vpn", "/opt/router-vpn", "/run"} {
		if !strings.Contains(panel, "-"+path) {
			t.Errorf("panel unit ReadWritePaths missing %s", path)
		}
	}
	ovpn := units["/etc/systemd/system/router-vpn-openvpn.service"]
	if !strings.Contains(ovpn, "ProtectSystem=strict") || !strings.Contains(ovpn, "ReadWritePaths=-/etc/router-vpn/openvpn -/run") {
		t.Errorf("openvpn unit not hardened as expected:\n%s", ovpn)
	}
	nat := units["/etc/systemd/system/router-vpn-nat.service"]
	if !strings.Contains(nat, "NoNewPrivileges=true") {
		t.Errorf("nat unit missing NoNewPrivileges")
	}
}

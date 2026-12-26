// Package config 渲染 RouterVPN 的受管配置文件文本：OpenVPN / L2TP / WireGuard
// 服务端与客户端配置、NAT 脚本、ppp 钩子脚本。这里的函数只把 domain 模型拼成
// 文本，不写文件、不执行命令、不读环境；落盘与重启属于 internal/sysops 与 main。
package config

const (
	BaseDir        = "/opt/router-vpn"
	DataDir        = "/var/lib/router-vpn"
	EtcDir         = "/etc/router-vpn"
	OpenVPNDir     = "/etc/router-vpn/openvpn"
	OpenVPNServer  = "/etc/router-vpn/openvpn/server.conf"
	OpenVPNAuthSh  = "/opt/router-vpn/openvpn-auth.sh"
	WireGuardConf  = "/etc/wireguard/wg0.conf"
	IPSecConf      = "/etc/ipsec.conf"
	IPSecSecrets   = "/etc/ipsec.secrets"
	XL2TPDConf     = "/etc/xl2tpd/xl2tpd.conf"
	PPPOptions     = "/etc/ppp/options.xl2tpd"
	PPPChapSecrets = "/etc/ppp/chap-secrets"
	L2TPSecrets    = "/etc/xl2tpd/l2tp-secrets"
	PPPUpHook      = "/etc/ppp/ip-up.d/router-vpn"
	PPPDownHook    = "/etc/ppp/ip-down.d/router-vpn"
)

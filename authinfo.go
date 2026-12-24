package main

import "fmt"

type authInfoItem struct {
	Protocol string `json:"protocol"`
	Label    string `json:"label"`
	Text     string `json:"text"`
}

// buildUserAuthInfo assembles copy-ready credential text for every service the
// user has enabled, so an operator can paste it straight to a customer.
func buildUserAuthInfo(user User, publicHost string, ovpnPort, l2tpPort, wgPort int, serverWGPublic string, dns []string, l2tpPSK string, ovpnAdv OpenVPNAdvanced, wgAdv WireGuardAdvanced) []authInfoItem {
	items := []authInfoItem{}
	if user.allowsService("openvpn") {
		if cfg, err := openVPNClientConfig(publicHost, ovpnPort, user, ovpnAdv); err == nil {
			protoLabel := "UDP"
			if ovpnAdv.effective().Proto == "tcp" {
				protoLabel = "TCP"
			}
			text := fmt.Sprintf("【OpenVPN 接入信息】用户：%s\n服务器：%s\n端口：%d（%s）\n用户名：%s\n密码：%s\n说明：账号密码 + 客户端证书认证；完整 .ovpn 配置见下方，可保存为 %s.ovpn 直接导入。\n\n%s",
				user.Username, publicHost, ovpnPort, protoLabel, user.Username, user.Password, user.Username, cfg)
			items = append(items, authInfoItem{Protocol: "openvpn", Label: "OpenVPN", Text: text})
		}
	}
	if user.allowsService("l2tp") {
		text := fmt.Sprintf("【L2TP/IPsec 接入信息】用户：%s\n服务器：%s\n端口：%d（UDP；IPsec IKE 使用 UDP 500/4500）\n用户名：%s\n密码：%s\nIPsec 预共享密钥（PSK）：%s\n",
			user.Username, publicHost, l2tpPort, user.Username, user.Password, l2tpPSK)
		items = append(items, authInfoItem{Protocol: "l2tp", Label: "L2TP/IPsec", Text: text})
	}
	if user.allowsService("wireguard") {
		cfg := wireGuardClientConfig(publicHost, wgPort, serverWGPublic, user, dns, wgAdv)
		text := fmt.Sprintf("【WireGuard 接入信息】用户：%s\n服务器：%s\n端口：%d（UDP）\n说明：完整配置见下方，可保存为 %s.conf 导入客户端。\n\n%s",
			user.Username, publicHost, wgPort, user.Username, cfg)
		items = append(items, authInfoItem{Protocol: "wireguard", Label: "WireGuard", Text: text})
	}
	return items
}

package service

import (
	"fmt"
	"strings"

	"router-vpn/internal/config"
	"router-vpn/internal/domain"
)

// AuthInfoItem 是用户页「复制接入信息」的一条可复制内容。
type AuthInfoItem struct {
	Protocol string `json:"protocol"`
	Label    string `json:"label"`
	Hint     string `json:"hint,omitempty"`
	Text     string `json:"text"`

	// Fields 是「逐项单值复制」的按钮数据（爱快 OpenVPN 填写项：静态密钥 / CA 证书 /
	// 客户端证书 / 客户端私钥），与 Text 同源（IKuaiOpenVPNGuide 的行），前端一行小按钮
	// 点击即复制，不用从整段文本里挑。
	Fields []AuthField `json:"fields,omitempty"`
}

// AuthField 是单个逐字段复制按钮的数据。
type AuthField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// OpenVPNAuthFields 从爱快向导里取逐项单值按钮的数据（静态密钥 / CA / 客户端证书 /
// 客户端私钥）。顺序与爱快表单一致；tls_mode=off 时没有静态密钥行。
func OpenVPNAuthFields(g IKuaiGuide) []AuthField {
	var fields []AuthField
	for _, key := range []string{"tls_auth", "ca", "cert", "key"} {
		row, ok := IKuaiGuideRow(g, key)
		if !ok || strings.TrimSpace(row.Value) == "" {
			continue
		}
		fields = append(fields, AuthField{Key: row.Key, Label: row.Label, Value: row.Value})
	}
	return fields
}

// BuildUserAuthInfo assembles copy-ready credential text for every service the
// user has enabled. 用户页「复制」弹窗只保留 OpenVPN 的爱快填写项（+ 四个单值复制按钮）；
// 标准客户端的 .ovpn / .conf 走用户详情里的下载，L2TP 仍给一段连接信息。
// globalCA 是全局服务端 CA（由调用方读取 ca.crt 后传入）。
func BuildUserAuthInfo(user domain.User, publicHost string, ovpnPort, l2tpPort, wgPort int, serverWGPublic string, dns []string, l2tpPSK string, taKey string, globalCA string, ovpnAdv domain.OpenVPNAdvanced, wgAdv domain.WireGuardAdvanced, ovpnLZO bool) []AuthInfoItem {
	items := []AuthInfoItem{}
	if user.AllowsService("openvpn") {
		advEff := ovpnAdv.Effective()
		// 「爱快填写项」与用户详情里的「爱快填写向导」同源（IKuaiOpenVPNGuide），
		// 避免两处文案漂移。CA 字段校验的是服务端证书，必须给全局服务端 CA。
		guide := IKuaiOpenVPNGuide(IKuaiGuideInput{
			Host:     publicHost,
			Port:     ovpnPort,
			User:     user,
			Adv:      advEff,
			DNS:      dns,
			TAKey:    taKey,
			GlobalCA: globalCA,
			LZO:      ovpnLZO,
		})
		items = append(items, AuthInfoItem{
			Protocol: "openvpn",
			Label:    "OpenVPN · 爱快填写项（逐字段）",
			Hint:     "爱快客户端逐字段粘贴",
			Text:     guide.Text,
			Fields:   OpenVPNAuthFields(guide),
		})
	}
	if user.AllowsService("l2tp") {
		text := fmt.Sprintf("【L2TP/IPsec 接入信息】用户：%s\n服务器：%s\n端口：%d（UDP；IPsec IKE 使用 UDP 500/4500）\n用户名：%s\n密码：%s\nIPsec 预共享密钥（PSK）：%s\n",
			user.Username, publicHost, l2tpPort, user.Username, user.Password, l2tpPSK)
		items = append(items, AuthInfoItem{Protocol: "l2tp", Label: "L2TP/IPsec · 连接信息（含 PSK）", Hint: "路由器 L2TP/IPsec 客户端逐项填写", Text: text})
	}
	if user.AllowsService("wireguard") {
		cfg := config.WireGuardClientConfigText(publicHost, wgPort, serverWGPublic, user, dns, wgAdv)
		text := fmt.Sprintf("【WireGuard 完整配置】把下面全部内容保存为 %s.conf，再在 WireGuard 客户端导入该文件（或扫码/粘贴整段配置）。\n\n%s",
			user.Username, cfg)
		items = append(items, AuthInfoItem{Protocol: "wireguard", Label: "WireGuard · 完整配置（保存为 .conf 导入）", Hint: "保存为 .conf 文件后导入", Text: text})
	}
	return items
}

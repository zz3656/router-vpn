package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"router-vpn/internal/domain"
)

type authInfoItem struct {
	Protocol string `json:"protocol"`
	Label    string `json:"label"`
	Hint     string `json:"hint,omitempty"`
	Text     string `json:"text"`

	// Fields 是「逐项单值复制」的按钮数据（爱快 OpenVPN 填写项：静态密钥 / CA 证书 /
	// 客户端证书 / 客户端私钥），与 Text 同源（ikuaiOpenVPNGuide 的行），前端一行小按钮
	// 点击即复制，不用从整段文本里挑。
	Fields []authField `json:"fields,omitempty"`
}

type authField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// buildOpenVPNGlobalCA returns the shared server CA that signs the server
// certificate. iKuai's "CA 证书" field is used to verify the SERVER cert, so it
// must be this global CA — not the user's personal CA (which only signs the
// client cert and cannot verify the server). Seam for tests.
var buildOpenVPNGlobalCA = func() string {
	if b, err := os.ReadFile(filepath.Join(openVPNDir, "ca.crt")); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

// readOpenVPNTAKey reads the server-side static key (ta.key). Missing file
// yields an empty string; callers surface that as a warning.
func readOpenVPNTAKey() string {
	if b, err := os.ReadFile(filepath.Join(openVPNDir, "ta.key")); err == nil {
		return string(b)
	}
	return ""
}

// openVPNAuthFields 从爱快向导里取逐项单值按钮的数据（静态密钥 / CA / 客户端证书 /
// 客户端私钥）。顺序与爱快表单一致；tls_mode=off 时没有静态密钥行。
func openVPNAuthFields(g ikuaiGuide) []authField {
	var fields []authField
	for _, key := range []string{"tls_auth", "ca", "cert", "key"} {
		row, ok := ikuaiGuideRow(g, key)
		if !ok || strings.TrimSpace(row.Value) == "" {
			continue
		}
		fields = append(fields, authField{Key: row.Key, Label: row.Label, Value: row.Value})
	}
	return fields
}

// buildUserAuthInfo assembles copy-ready credential text for every service the
// user has enabled. 用户页「复制」弹窗只保留 OpenVPN 的爱快填写项（+ 四个单值复制按钮）；
// 标准客户端的 .ovpn / .conf 走用户详情里的下载，L2TP 仍给一段连接信息。
func buildUserAuthInfo(user domain.User, publicHost string, ovpnPort, l2tpPort, wgPort int, serverWGPublic string, dns []string, l2tpPSK string, taKey string, ovpnAdv domain.OpenVPNAdvanced, wgAdv domain.WireGuardAdvanced, ovpnLZO bool) []authInfoItem {
	items := []authInfoItem{}
	if user.AllowsService("openvpn") {
		advEff := ovpnAdv.Effective()
		// 「爱快填写项」与用户详情里的「爱快填写向导」同源（ikuaiOpenVPNGuide），
		// 避免两处文案漂移。CA 字段校验的是服务端证书，必须给全局服务端 CA。
		guide := ikuaiOpenVPNGuide(ikuaiGuideInput{
			Host:     publicHost,
			Port:     ovpnPort,
			User:     user,
			Adv:      advEff,
			DNS:      dns,
			TAKey:    taKey,
			GlobalCA: buildOpenVPNGlobalCA(),
			LZO:      ovpnLZO,
		})
		items = append(items, authInfoItem{
			Protocol: "openvpn",
			Label:    "OpenVPN · 爱快填写项（逐字段）",
			Hint:     "爱快客户端逐字段粘贴",
			Text:     guide.Text,
			Fields:   openVPNAuthFields(guide),
		})
	}
	if user.AllowsService("l2tp") {
		text := fmt.Sprintf("【L2TP/IPsec 接入信息】用户：%s\n服务器：%s\n端口：%d（UDP；IPsec IKE 使用 UDP 500/4500）\n用户名：%s\n密码：%s\nIPsec 预共享密钥（PSK）：%s\n",
			user.Username, publicHost, l2tpPort, user.Username, user.Password, l2tpPSK)
		items = append(items, authInfoItem{Protocol: "l2tp", Label: "L2TP/IPsec · 连接信息（含 PSK）", Hint: "路由器 L2TP/IPsec 客户端逐项填写", Text: text})
	}
	if user.AllowsService("wireguard") {
		cfg := wireGuardClientConfig(publicHost, wgPort, serverWGPublic, user, dns, wgAdv)
		text := fmt.Sprintf("【WireGuard 完整配置】把下面全部内容保存为 %s.conf，再在 WireGuard 客户端导入该文件（或扫码/粘贴整段配置）。\n\n%s",
			user.Username, cfg)
		items = append(items, authInfoItem{Protocol: "wireguard", Label: "WireGuard · 完整配置（保存为 .conf 导入）", Hint: "保存为 .conf 文件后导入", Text: text})
	}
	return items
}

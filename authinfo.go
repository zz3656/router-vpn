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
}

// buildOpenVPNClientConfig is a seam so tests can supply a config without the
// server CA/ta.key files on disk.
var buildOpenVPNClientConfig = openVPNClientConfig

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

// buildUserAuthInfo assembles copy-ready credential text for every service the
// user has enabled. OpenVPN is split by intent (connection fields / importable
// .ovpn / iKuai field-by-field) so the operator knows what to do with the copy
// instead of receiving one opaque blob.
func buildUserAuthInfo(user domain.User, publicHost string, ovpnPort, l2tpPort, wgPort int, serverWGPublic string, dns []string, l2tpPSK string, taKey string, ovpnAdv domain.OpenVPNAdvanced, wgAdv domain.WireGuardAdvanced, ovpnLZO bool) []authInfoItem {
	items := []authInfoItem{}
	if user.AllowsService("openvpn") {
		advEff := ovpnAdv.Effective()
		protoLabel := "UDP"
		if advEff.Proto == "tcp" {
			protoLabel = "TCP"
		}
		conn := fmt.Sprintf("【OpenVPN 连接信息】\n服务器：%s\n端口：%d（%s）\n用户名：%s\n密码：%s\n说明：标准客户端另需导入 .ovpn 配置文件（用户详情可下载）；爱快客户端另复制「爱快填写项」。\n",
			publicHost, ovpnPort, protoLabel, user.Username, user.Password)
		items = append(items, authInfoItem{
			Protocol: "openvpn",
			Label:    "OpenVPN · 连接信息（地址/端口/账号/密码）",
			Hint:     "标准客户端还需导入 .ovpn；爱快另复制「爱快填写项」",
			Text:     conn,
		})
		if cfg, err := buildOpenVPNClientConfig(publicHost, ovpnPort, user, ovpnAdv); err == nil {
			text := fmt.Sprintf("【OpenVPN 完整配置】把下面全部内容保存为 %s.ovpn，再在 OpenVPN 客户端导入该文件（Tunnelblick / OpenVPN Connect / 命令行 openvpn --config %s.ovpn）。不要逐字段粘贴。\n\n%s",
				user.Username, user.Username, cfg)
			items = append(items, authInfoItem{
				Protocol: "openvpn",
				Label:    "OpenVPN · 完整配置（保存为 .ovpn 导入）",
				Hint:     "保存为 .ovpn 文件后导入",
				Text:     text,
			})
		}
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

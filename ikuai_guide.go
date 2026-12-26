package main

import (
	"fmt"
	"strings"

	"router-vpn/internal/domain"
)

// 爱快（iKuai）OpenVPN 客户端填写向导 —— 单一数据源。
//
// 结构化 sections 给面板「逐字段向导」渲染，Text 给「复制接入信息」里的
// 「爱快填写项」，两者由同一个 guide 生成，杜绝两处文案漂移。
// 只读 state / openVPNDir 下的 ca.crt、ta.key 与用户证书字段；不写盘、不重启服务。
//
// 行（row）kind 取值：text | choice | toggle | pem | blank。

// ikuaiOpenVPNTunnelCIDR 与 config.OpenVPNServerConfigText 里硬编码的
// `server 10.8.0.0 255.255.255.0` 保持一致；将来网段可配时改从 state 派生。
const ikuaiOpenVPNTunnelCIDR = "10.8.0.0/24"

type ikuaiRow struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Value    string `json:"value"`
	Kind     string `json:"kind"`
	Required bool   `json:"required"`
	Secret   bool   `json:"secret,omitempty"`   // true = 前端不渲染明文，只给「复制」
	Copy     bool   `json:"copy,omitempty"`     // true = 给「复制」按钮
	Source   string `json:"source,omitempty"`   // 这个值来自面板哪里
	Note     string `json:"note,omitempty"`     // 向导里的小字
	Emphasis bool   `json:"emphasis,omitempty"` // true = 最易错项，界面加粗
}

type ikuaiSection struct {
	Key   string     `json:"key"`
	Title string     `json:"title"`
	Rows  []ikuaiRow `json:"rows"`
}

type ikuaiFix struct {
	Label  string                 `json:"label"`
	Method string                 `json:"method"`
	Path   string                 `json:"path"`
	Body   map[string]interface{} `json:"body"`
}

type ikuaiCompat struct {
	Level  string    `json:"level"` // ok | warn | error
	Title  string    `json:"title"`
	Detail string    `json:"detail"`
	Fix    *ikuaiFix `json:"fix,omitempty"`
}

type ikuaiServerInfo struct {
	Host             string   `json:"host"`
	Port             int      `json:"port"`
	Proto            string   `json:"proto"`
	TLSMode          string   `json:"tls_mode"`
	AuthMode         string   `json:"auth_mode"`
	VerifyClientCert string   `json:"verify_client_cert"`
	TunnelCIDR       string   `json:"tunnel_cidr"`
	Cipher           string   `json:"cipher"`
	DataCiphers      []string `json:"data_ciphers"`
	AuthDigest       string   `json:"auth_digest"`
	LZO              bool     `json:"lzo"`
	TUNMTU           int      `json:"tun_mtu"`
	PushDNS          []string `json:"push_dns"`
	PushRoutes       []string `json:"push_routes"`
}

type ikuaiGuide struct {
	Server   ikuaiServerInfo `json:"server"`
	Compat   ikuaiCompat     `json:"compat"`
	Warnings []string        `json:"warnings,omitempty"`
	Sections []ikuaiSection  `json:"sections"`
	Text     string          `json:"text"`

	// instruction 是「认证方式」那句人话指引，只用于生成 Text，不单独下发。
	instruction string `json:"-"`
}

type ikuaiGuideInput struct {
	Host     string
	Port     int
	User     domain.User
	Adv      domain.OpenVPNAdvanced // 调用方传 effective()
	DNS      []string
	TAKey    string
	GlobalCA string
	LZO      bool
}

// ikuaiCompatOf 按服务端模式判定「爱快能不能连」，先给结论再给填法。
func ikuaiCompatOf(adv domain.OpenVPNAdvanced) ikuaiCompat {
	staticKey := adv.TLSMode != "off"
	certOnly := adv.AuthMode == "cert-only"
	switch {
	case staticKey && certOnly && adv.TLSMode == "tls-crypt":
		return ikuaiCompat{
			Level:  "ok",
			Title:  "爱快可用：静态密钥(tls-crypt) ＋ 仅客户端证书",
			Detail: "爱快静态密钥模式不发送账号密码，服务端按证书 CN 识别用户，无需填用户名/密码；tls-crypt 加密整个控制通道，可规避家宽 DPI 按协议指纹封端口。",
		}
	case staticKey && certOnly:
		return ikuaiCompat{
			Level:  "warn",
			Title:  "爱快可用：静态密钥(tls-auth) ＋ 仅客户端证书（防封较弱）",
			Detail: "tls-auth 只给控制通道加 HMAC，报文仍可被协议指纹识别；家宽 DPI 环境下建议把 TLS 认证方式改为 tls-crypt。",
		}
	case staticKey && !certOnly:
		return ikuaiCompat{
			Level:  "error",
			Title:  "当前配置爱快连不上",
			Detail: fmt.Sprintf("爱快「静态密钥(%s)」模式不发送账号密码，而服务端仍要求账号密码认证（auth-user-pass-verify），空凭据必然握手失败。请到「服务 → OpenVPN → 高级配置」把「客户端认证方式」改为「仅客户端证书」；或把 TLS 认证方式改为关闭，让爱快改用「账号认证」。", adv.TLSMode),
			Fix:    ikuaiCertOnlyFix(adv),
		}
	case !staticKey && !certOnly && adv.VerifyClientCert == "none":
		return ikuaiCompat{
			Level:  "warn",
			Title:  "爱快可用：账号认证（明文，无防封）",
			Detail: "TLS 静态密钥已关闭且不校验客户端证书，爱快用「账号认证」+ CA + 用户名/密码即可连接；控制通道明文，家宽 DPI 可能按协议指纹封端口。",
		}
	case !staticKey && !certOnly:
		return ikuaiCompat{
			Level:  "warn",
			Title:  "待实测：账号认证 ＋ 服务端强制证书校验",
			Detail: "爱快「账号认证」模式下客户端证书/私钥按官方帮助为可选，但服务端 verify-client-cert=require 会强制要求证书；该组合尚未在爱快上验证，建议改用「仅客户端证书」或把证书校验改为 none。",
		}
	default: // TLS 关闭 + 仅客户端证书
		return ikuaiCompat{
			Level:  "warn",
			Title:  "待实测：TLS 关闭 ＋ 仅客户端证书",
			Detail: "服务端不写 auth-user-pass-verify，爱快「账号认证」模式带客户端证书理论上可连，但未在爱快上验证；建议改用 tls-crypt ＋ 仅客户端证书。",
		}
	}
}

// ikuaiCertOnlyFix 生成「一键改为仅客户端证书」的写操作。注意：面板保存高级配置
// 会重写配置并重启 OpenVPN，所以前端必须先弹确认框（会中断现有连接）。
// body 里带完整的当前高级参数 —— 只传 auth_mode 会把其它字段重置成默认值。
func ikuaiCertOnlyFix(adv domain.OpenVPNAdvanced) *ikuaiFix {
	fixed := adv
	fixed.AuthMode = "cert-only"
	fixed.VerifyClientCert = "require"
	return &ikuaiFix{
		Label:  "改为「仅客户端证书」",
		Method: "PUT",
		Path:   "/api/services/openvpn/advanced",
		Body:   map[string]interface{}{"advanced": fixed},
	}
}

func ikuaiMethodLabel(tlsMode string) string {
	if tlsMode == "off" {
		return "账号认证"
	}
	return fmt.Sprintf("静态密钥(%s)", tlsMode)
}

// stripOpenVPNStaticKeyComments 去掉 ta.key 开头 OpenVPN 自带的注释行
// （`#` / `# 2048 bit OpenVPN static key` / `#`），只留 -----BEGIN…-----END----- 本体。
// 爱快 OpenVPN 客户端的静态密钥字段用 `#` 表示空格、`@` 表示换行做内部编码，
// 把带 `#` 注释头的整份文件粘进去会被爱快解码错位（必须手工删掉注释行才能保存），
// 所以给爱快的静态密钥一律剥掉注释与空行。
func stripOpenVPNStaticKeyComments(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return strings.TrimSpace(raw)
	}
	return strings.Join(out, "\n")
}

// ikuaiCipherChoices 是 2026-12-26 在爱快 V4 客户端「加密算法」下拉里逐屏截图看到的选项。
//
// 官方帮助文档只列了十种老算法（BF/DES/RC2），与实际 UI 不符：UI 里还有
// AES-128/192/256 的 CBC/OFB/CFB/CFB1/CFB8、AES-256-GCM、CAST5、DESX、SEED 与 none。
// 以 UI 为准 —— 没在截图里出现过的算法（例如 AES-128-GCM、CHACHA20-POLY1305）按「下拉里没有」
// 处理，让向导给出「附加配置」兜底，而不是让用户去下拉里瞎找。
var ikuaiCipherChoices = map[string]bool{
	"BF-CBC": true, "BF-CFB": true, "BF-OFB": true,
	"DES-CBC": true, "DES-CFB": true, "DES-OFB": true, "DES-CFB1": true, "DES-CFB8": true,
	"DES-EDE-CBC": true, "DES-EDE3-CBC": true,
	"DES-EDE-CFB": true, "DES-EDE3-CFB": true,
	"DES-EDE-OFB": true, "DES-EDE3-OFB": true,
	"DES-EDE3-CFB1": true, "DES-EDE3-CFB8": true,
	"DESX-CBC": true,
	"RC2-CBC":  true, "RC2-CFB": true, "RC2-OFB": true, "RC2-40-CBC": true, "RC2-64-CBC": true,
	"CAST5-CBC": true, "CAST5-CFB": true, "CAST5-OFB": true,
	"AES-128-CBC": true, "AES-128-OFB": true, "AES-128-CFB": true, "AES-128-CFB1": true, "AES-128-CFB8": true,
	"AES-192-CBC": true, "AES-192-OFB": true, "AES-192-CFB": true, "AES-192-CFB1": true, "AES-192-CFB8": true,
	"AES-256-CBC": true, "AES-256-OFB": true, "AES-256-CFB": true, "AES-256-CFB1": true, "AES-256-CFB8": true,
	"AES-256-GCM": true,
	"SEED-CBC":    true, "SEED-OFB": true, "SEED-CFB": true,
	"none": true,
}

var ikuaiCipherChoicesUpper = func() map[string]bool {
	m := make(map[string]bool, len(ikuaiCipherChoices))
	for k := range ikuaiCipherChoices {
		m[strings.ToUpper(k)] = true
	}
	return m
}()

// ikuaiCipherInDropdown 大小写不敏感（面板里可能写成 aes-256-gcm；下拉里是 none 小写）。
func ikuaiCipherInDropdown(cipher string) bool {
	return ikuaiCipherChoicesUpper[strings.ToUpper(strings.TrimSpace(cipher))]
}

func ikuaiOpenVPNGuide(in ikuaiGuideInput) ikuaiGuide {
	adv := in.Adv.Effective()
	staticKey := adv.TLSMode != "off"
	certOnly := adv.AuthMode == "cert-only"
	protoLabel := "UDP"
	if adv.Proto == "tcp" {
		protoLabel = "TCP"
	}
	cipher := ""
	if len(adv.DataCiphers) > 0 {
		cipher = adv.DataCiphers[0]
	}
	dns := adv.PushDNS
	if len(dns) == 0 {
		dns = in.DNS
	}

	g := ikuaiGuide{
		Server: ikuaiServerInfo{
			Host:             in.Host,
			Port:             in.Port,
			Proto:            adv.Proto,
			TLSMode:          adv.TLSMode,
			AuthMode:         adv.AuthMode,
			VerifyClientCert: adv.VerifyClientCert,
			TunnelCIDR:       ikuaiOpenVPNTunnelCIDR,
			Cipher:           cipher,
			DataCiphers:      append([]string(nil), adv.DataCiphers...),
			AuthDigest:       adv.AuthDigest,
			LZO:              in.LZO,
			TUNMTU:           adv.TUNMTU,
			PushDNS:          append([]string(nil), dns...),
			PushRoutes:       append([]string(nil), adv.PushRoutes...),
		},
		Compat: ikuaiCompatOf(adv),
	}

	// 分段顺序与爱快 V4 官方表单一致（帮助文档「界面功能概览」）：
	// 基础连接参数 → 认证方式与账号/密钥 → 证书与私钥 → 线路、协议与类型 →
	// 加密、压缩与 MTU → 附加配置与路由推送 → 定时重拨与线路检测 → 备注。
	// 用户可以照着向导从上往下一次填完，不用在爱快表单里来回跳。

	// ---- ① 基础连接参数 ----
	conn := ikuaiSection{Key: "conn", Title: "① 基础连接参数", Rows: []ikuaiRow{
		{Key: "dial_name", Label: "拨号名称", Value: "rv-" + in.User.Username, Kind: "text", Required: true, Copy: true, Note: "任意，仅用于在爱快里识别这条隧道"},
		{Key: "remote_addr", Label: "服务器地址 / 域名", Value: in.Host, Kind: "text", Required: true, Copy: true, Note: "面板「设置」里的公网地址"},
		{Key: "remote_port", Label: "服务端口", Value: fmt.Sprintf("%d", in.Port), Kind: "text", Required: true, Copy: true, Note: "必须与面板 OpenVPN 监听端口一致；爱快默认 1194，我方用非常用端口"},
	}}

	// ---- ② 认证方式与账号/密钥 ----
	// 官方文档：三种认证方式在选定后才决定下方显示账号字段还是静态密钥字段，
	// 选错会整套更换 —— 所以认证方式必须放在这一段的最前面并加粗。
	auth := ikuaiSection{Key: "auth", Title: "② 认证方式与账号/密钥", Rows: []ikuaiRow{
		{Key: "method", Label: "认证方式", Value: ikuaiMethodLabel(adv.TLSMode), Kind: "choice", Required: true, Emphasis: true,
			Note: "最易错项：爱快只有「账号认证 / 静态密钥(tls-auth) / 静态密钥(tls-crypt)」三种，必须与面板「高级配置 → TLS 认证方式」一致；选错后下方的账号字段与静态密钥字段会整套更换"},
	}}
	if staticKey {
		note := fmt.Sprintf("%s 静态密钥（服务端 ta.key，已去掉 OpenVPN 的 # 注释头只留 BEGIN/END 本体，整段粘贴），与 CA / 客户端证书 / 客户端私钥一起填", adv.TLSMode)
		if strings.TrimSpace(in.TAKey) == "" {
			note = "服务端缺少 ta.key 文件，请先在服务端重新生成静态密钥"
		}
		auth.Rows = append(auth.Rows,
			ikuaiRow{Key: "tls_auth", Label: "静态密钥", Value: stripOpenVPNStaticKeyComments(in.TAKey), Kind: "pem", Required: true, Copy: true,
				Source: fmt.Sprintf("服务端 ta.key（%s）", adv.TLSMode),
				Note:   note},
			ikuaiRow{Key: "username", Label: "用户名", Kind: "blank",
				Note: "认证方式选静态密钥后爱快不显示账号字段；还看得到用户名 / 密码就说明认证方式没选对"},
			ikuaiRow{Key: "password", Label: "密码", Kind: "blank",
				Note: "静态密钥模式不发送账号密码，无需填写"},
		)
	} else {
		auth.Rows = append(auth.Rows,
			ikuaiRow{Key: "username", Label: "用户名", Value: in.User.Username, Kind: "text", Required: true, Copy: true, Note: "面板里的用户名"},
			ikuaiRow{Key: "password", Label: "密码", Value: in.User.Password, Kind: "text", Required: true, Secret: true, Copy: true, Note: "向导里不显示明文，只提供复制"},
		)
	}

	// ---- ③ 证书与私钥 ----
	certRequired := staticKey || adv.VerifyClientCert == "require"
	certNote := "服务端按证书 CN 识别用户"
	switch {
	case staticKey:
		certNote = "静态密钥模式下必填；服务端按证书 CN 识别用户"
	case adv.VerifyClientCert == "require":
		certNote = "服务端强制校验客户端证书，必须填"
	default:
		certNote = "可选（服务端未强制校验客户端证书）"
	}
	certs := ikuaiSection{Key: "certs", Title: "③ 证书与私钥", Rows: []ikuaiRow{
		{Key: "ca", Label: "CA 证书", Value: in.GlobalCA, Kind: "pem", Required: true, Copy: true,
			Source: "全局服务端 CA（/etc/router-vpn/openvpn/ca.crt）",
			Note:   "三种认证方式下都必填（缺它爱快无法保存）；用于校验服务端证书，不要填用户个人 CA"},
		{Key: "cert", Label: "客户端证书", Value: in.User.OVPNClientCert, Kind: "pem", Required: certRequired, Copy: true,
			Source: "该用户的客户端证书（CN = 用户名）",
			Note:   certNote},
		{Key: "key", Label: "客户端私钥", Value: in.User.OVPNClientKey, Kind: "pem", Required: certRequired, Secret: true, Copy: true,
			Source: "该用户的客户端私钥",
			Note:   "向导里不显示明文，只提供复制"},
	}}

	// ---- ④ 线路、协议与类型 ----
	protoNote := "必须与服务端一致"
	if adv.Proto == "tcp" {
		protoNote = "服务端为 TCP，必须选 TCP（本项目实测爱快 TCP 容易被 reset，能用 UDP 就别用 TCP）"
	}
	protoSec := ikuaiSection{Key: "proto_type", Title: "④ 线路、协议与类型", Rows: []ikuaiRow{
		{Key: "line", Label: "线路", Value: "自动", Kind: "choice", Required: true, Note: "建议自动；多线时可指定具体线路（如 wan1）"},
		{Key: "proto", Label: "隧道协议", Value: protoLabel, Kind: "choice", Required: true, Note: protoNote},
		{Key: "dev", Label: "隧道类型", Value: "TUN", Kind: "choice", Required: true, Note: "服务端为 dev tun；TAP 用于二层桥接，本项目不要选"},
	}}

	// ---- ⑤ 加密、压缩与 MTU ----
	// 加密算法下拉（2026-12-26 实测截图）：含 AES-128/192/256 的 CBC/OFB/CFB/CFB1/CFB8、
	// AES-256-GCM、CAST5、DESX、SEED、BF/DES/RC2 与 none。所以服务端首选算法通常能直接选到，
	// 只有下拉里没有的算法才需要「附加配置」兜底。老算法与 none 绝不能选：服务端 data-ciphers 不含它们。
	inDropdown := ikuaiCipherInDropdown(cipher)
	cipherNote := fmt.Sprintf("下拉里直接选「%s」（爱快 V4 客户端实测有此选项）；不要选 BF/DES/RC2/CAST5/SEED 等老算法或 none —— 服务端 data-ciphers 不含它们，握手会失败", cipher)
	extraNote := fmt.Sprintf("一般不用填：下拉已能选到 %s", cipher)
	if !inDropdown {
		cipherNote = fmt.Sprintf("爱快下拉里没看到「%s」（截图确认的选项里有 AES-256-GCM 与 AES-*-CBC 等）：先在下面「附加配置」写 cipher %s 兜底，或把服务端 data-ciphers 首选改成 AES-256-GCM", cipher, cipher)
		extraNote = fmt.Sprintf("必填：下拉没有 %s，用这行强制指定", cipher)
	}
	lzoValue := "保持默认开启"
	lzoNote := "服务端 compress migrate：兼容开/关 LZO 的客户端"
	if !in.LZO {
		lzoValue = "关闭"
		lzoNote = "服务端 allow-compression no：爱快开着 LZO 可能握手失败"
	}
	mtuValue := "1400（爱快默认）"
	mtuNote := "爱快只接受 1400–1500；服务端未设置 tun-mtu（等效 1500），填 1400 更稳"
	if adv.TUNMTU > 0 {
		mtuValue = fmt.Sprintf("%d", adv.TUNMTU)
		mtuNote = "与服务端 tun-mtu 一致（爱快只接受 1400–1500）"
	}
	crypto := ikuaiSection{Key: "crypto", Title: "⑤ 加密、压缩与 MTU", Rows: []ikuaiRow{
		{Key: "cipher", Label: "加密算法", Value: cipher, Kind: "choice", Required: true, Emphasis: !inDropdown, Note: cipherNote},
		{Key: "lzo", Label: "LZO 压缩", Value: lzoValue, Kind: "choice", Required: true, Note: lzoNote},
		{Key: "mtu", Label: "MTU", Value: mtuValue, Kind: "text", Note: mtuNote},
	}}

	// ---- ⑥ 附加配置与路由推送 ----
	routing := ikuaiSection{Key: "routing", Title: "⑥ 附加配置与路由推送", Rows: []ikuaiRow{
		{Key: "extra_config", Label: "附加配置", Value: "cipher " + cipher, Kind: "text", Required: !inDropdown, Copy: true, Note: extraNote},
		{Key: "accept_push_route", Label: "服务器路由推送", Value: "勾选", Kind: "toggle", Required: true, Emphasis: true,
			Note: "爱快默认是关闭的！不勾拿不到隧道 IP，也不接受服务端推送的 DNS / 路由"},
		{Key: "route", Label: "添加路由", Value: ikuaiOpenVPNTunnelCIDR, Kind: "text", Required: true, Copy: true,
			Note: "至少填隧道网段；游戏分流按需加 CIDR；不要填 0.0.0.0/0"},
	}}

	// ---- ⑦ 定时重拨与线路检测 ----
	detect := ikuaiSection{Key: "detect", Title: "⑦ 定时重拨与线路检测", Rows: []ikuaiRow{
		{Key: "redial", Label: "定时重拨", Value: "不设置", Kind: "toggle",
			Note: "官方支持按周期或按周几时段重拨；本项目建议不设置，避免隧道被主动重连"},
		{Key: "link_check", Label: "线路检测", Value: "建议关闭", Kind: "toggle",
			Note: "爱快默认「HTTP + 网关」、检测域名 captive.apple.com；检测失败会主动断链（本项目 L2TP 曾因此 2.2 分钟自断）"},
		{Key: "remark", Label: "备注", Value: "RouterVPN-" + in.User.Username, Kind: "text", Copy: true,
			Note: "可选，仅用于在爱快列表里识别这条隧道；上限 64 字符"},
	}}

	g.Sections = []ikuaiSection{conn, auth, certs, protoSec, crypto, routing, detect}

	// ---- 附加告警（与兼容判定独立）----
	for _, r := range adv.PushRoutes {
		if strings.TrimSpace(r) == "0.0.0.0/0" {
			g.Warnings = append(g.Warnings, "服务端推送路由含 0.0.0.0/0：爱快接受后全部流量进隧道，且与其它隧道（如 L2TP）冲突，建议在「高级配置 → 推送路由」里删除。")
			break
		}
	}
	if adv.Proto == "tcp" {
		g.Warnings = append(g.Warnings, "服务端为 TCP：爱快隧道协议必须选 TCP（本项目实测爱快 TCP 容易被 reset，仅作提示）。")
	}
	if !in.LZO {
		g.Warnings = append(g.Warnings, "服务端已关闭 LZO 兼容（allow-compression no）：爱快客户端请关闭 LZO 压缩。")
	}
	if staticKey && strings.TrimSpace(in.TAKey) == "" {
		g.Warnings = append(g.Warnings, "服务端缺少 ta.key，静态密钥无法下发；请在服务端重新生成静态密钥。")
	}
	if strings.TrimSpace(in.User.OVPNClientCert) == "" || strings.TrimSpace(in.User.OVPNClientKey) == "" {
		g.Warnings = append(g.Warnings, "该用户没有客户端证书 / 私钥：静态密钥模式与证书校验模式下都连不上，请重新签发客户端证书。")
	}

	// ---- 认证方式那句人话指引（写进 Text）----
	switch {
	case staticKey && certOnly:
		g.instruction = fmt.Sprintf("认证方式选「静态密钥(%s)」：CA/客户端证书/客户端私钥/静态密钥四项全填，无需账号密码（服务端按证书 CN 识别用户）。\n", adv.TLSMode)
	case staticKey:
		g.instruction = fmt.Sprintf("认证方式选「静态密钥(%s)」：四项全填。注意：爱快静态密钥模式不发送账号密码，而当前服务端要求账号密码认证，爱快将连不上；请把「高级配置 → 客户端认证方式」改为「仅客户端证书」。\n", adv.TLSMode)
	default:
		g.instruction = "认证方式选「账号认证」：填 CA + 用户名/密码即可（客户端证书/私钥可选）。\n"
	}

	g.Text = ikuaiGuideText(g)
	return g
}

// ikuaiGuideText 由同一份 sections 生成纯文本，保证「复制接入信息」与向导一致。
func ikuaiGuideText(g ikuaiGuide) string {
	var b strings.Builder
	proto := "UDP"
	if g.Server.Proto == "tcp" {
		proto = "TCP"
	}
	fmt.Fprintf(&b, "【OpenVPN 爱快填写项】在爱快 OpenVPN 客户端逐字段填写：\n服务器：%s\n端口：%d\n协议：%s\n",
		g.Server.Host, g.Server.Port, proto)
	b.WriteString(g.instruction)
	for _, sec := range g.Sections {
		for _, row := range sec.Rows {
			switch row.Kind {
			case "pem":
				req := "必填"
				if !row.Required {
					req = "可选"
				}
				fmt.Fprintf(&b, "%s（%s，粘贴整段）：\n%s\n", row.Label, req, strings.TrimSpace(row.Value))
			case "blank":
				fmt.Fprintf(&b, "%s：留空（%s）\n", row.Label, row.Note)
			case "toggle":
				fmt.Fprintf(&b, "%s：%s（%s）\n", row.Label, row.Value, row.Note)
			default:
				if row.Note != "" {
					fmt.Fprintf(&b, "%s：%s（%s）\n", row.Label, row.Value, row.Note)
				} else {
					fmt.Fprintf(&b, "%s：%s\n", row.Label, row.Value)
				}
			}
		}
	}
	return b.String()
}

// ikuaiGuideRow 便于测试与前端兜底：按 key 找行。
func ikuaiGuideRow(g ikuaiGuide, key string) (ikuaiRow, bool) {
	for _, sec := range g.Sections {
		for _, row := range sec.Rows {
			if row.Key == key {
				return row, true
			}
		}
	}
	return ikuaiRow{}, false
}

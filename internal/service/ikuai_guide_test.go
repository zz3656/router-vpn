package service

import (
	"encoding/json"
	"strings"
	"testing"

	"router-vpn/internal/domain"
)

func ikuaiTestUser() domain.User {
	return domain.User{
		Username: "ik", Password: "pw", Enabled: true,
		AllowedServices: []string{"openvpn"},
		OVPNCACert:      "USERCA",
		OVPNClientCert:  "-----BEGIN CERTIFICATE-----\nCLIENT\n-----END CERTIFICATE-----",
		OVPNClientKey:   "-----BEGIN PRIVATE KEY-----\nKEY\n-----END PRIVATE KEY-----",
	}
}

func ikuaiTestGuide(adv domain.OpenVPNAdvanced, lzo bool) IKuaiGuide {
	return IKuaiOpenVPNGuide(IKuaiGuideInput{
		Host:     "vpn.example.com",
		Port:     47941,
		User:     ikuaiTestUser(),
		Adv:      adv,
		DNS:      []string{"223.5.5.5"},
		TAKey:    "-----BEGIN OpenVPN Static key V1-----\nTAKEY\n-----END OpenVPN Static key V1-----",
		GlobalCA: "-----BEGIN CERTIFICATE-----\nGLOBALCA\n-----END CERTIFICATE-----",
		LZO:      lzo,
	})
}

func TestIKuaiCompatMatrix(t *testing.T) {
	cases := []struct {
		name  string
		adv   domain.OpenVPNAdvanced
		level string
		title string
	}{
		{"tls-crypt + cert-only 推荐", domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only"}, "ok", "静态密钥(tls-crypt)"},
		{"tls-auth + cert-only 可用但防封弱", domain.OpenVPNAdvanced{TLSMode: "tls-auth", AuthMode: "cert-only"}, "warn", "tls-auth"},
		{"静态密钥 + 账号密码 必连不上", domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "user-pass"}, "error", "连不上"},
		{"off + user-pass + none 明文可用", domain.OpenVPNAdvanced{TLSMode: "off", AuthMode: "user-pass", VerifyClientCert: "none"}, "warn", "账号认证"},
		{"off + user-pass + require 待实测", domain.OpenVPNAdvanced{TLSMode: "off", AuthMode: "user-pass", VerifyClientCert: "require"}, "warn", "待实测"},
		{"off + cert-only 待实测", domain.OpenVPNAdvanced{TLSMode: "off", AuthMode: "cert-only"}, "warn", "待实测"},
	}
	for _, tc := range cases {
		g := ikuaiTestGuide(tc.adv, true)
		if g.Compat.Level != tc.level {
			t.Errorf("%s: level = %q, want %q", tc.name, g.Compat.Level, tc.level)
		}
		if !strings.Contains(g.Compat.Title, tc.title) {
			t.Errorf("%s: title = %q, want contains %q", tc.name, g.Compat.Title, tc.title)
		}
	}
}

func TestIKuaiCompatErrorOffersCertOnlyFix(t *testing.T) {
	g := ikuaiTestGuide(domain.OpenVPNAdvanced{
		TLSMode:     "tls-crypt",
		AuthMode:    "user-pass",
		DataCiphers: []string{"AES-128-GCM"},
		PushRoutes:  []string{"192.168.10.0/24"},
		TUNMTU:      1400,
	}, true)
	if g.Compat.Fix == nil {
		t.Fatal("error level must offer a fix")
	}
	if g.Compat.Fix.Method != "PUT" || g.Compat.Fix.Path != "/api/services/openvpn/advanced" {
		t.Errorf("fix target = %s %s", g.Compat.Fix.Method, g.Compat.Fix.Path)
	}
	raw, err := json.Marshal(g.Compat.Fix.Body)
	if err != nil {
		t.Fatalf("marshal fix body: %v", err)
	}
	var body struct {
		Advanced domain.OpenVPNAdvanced `json:"advanced"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal fix body: %v", err)
	}
	if body.Advanced.AuthMode != "cert-only" || body.Advanced.VerifyClientCert != "require" {
		t.Errorf("fix must switch to cert-only/require, got %+v", body.Advanced)
	}
	// 只传 auth_mode 会把其它字段重置成默认值，所以 fix 必须带上完整当前参数。
	if body.Advanced.TLSMode != "tls-crypt" || body.Advanced.TUNMTU != 1400 {
		t.Errorf("fix must preserve current settings, got %+v", body.Advanced)
	}
	if len(body.Advanced.DataCiphers) != 1 || body.Advanced.DataCiphers[0] != "AES-128-GCM" {
		t.Errorf("fix must preserve data_ciphers, got %v", body.Advanced.DataCiphers)
	}
	if len(body.Advanced.PushRoutes) != 1 || body.Advanced.PushRoutes[0] != "192.168.10.0/24" {
		t.Errorf("fix must preserve push_routes, got %v", body.Advanced.PushRoutes)
	}
	// fix 不应带端口 / 地址池 / 自启 / LZO —— 留空即不改动。
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	for _, k := range []string{"port", "pool_start", "pool_end", "autostart", "lzo"} {
		if _, ok := m[k]; ok {
			t.Errorf("fix body must not carry %q (would rewrite unrelated settings)", k)
		}
	}
}

func TestIKuaiRowsStaticKeyCertOnly(t *testing.T) {
	g := ikuaiTestGuide(domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only"}, true)

	// 认证方式必须与 TLS 模式一致，且标记为最易错项。
	method, ok := IKuaiGuideRow(g, "method")
	if !ok || method.Value != "静态密钥(tls-crypt)" || !method.Emphasis || !method.Required {
		t.Errorf("method row = %+v (ok=%v)", method, ok)
	}

	// 四项证书/密钥全部必填，私钥为 secret。
	for _, key := range []string{"ca", "cert", "key", "tls_auth"} {
		row, ok := IKuaiGuideRow(g, key)
		if !ok {
			t.Fatalf("missing row %q", key)
		}
		if row.Kind != "pem" || !row.Required || !row.Copy {
			t.Errorf("row %q = %+v, want pem/required/copy", key, row)
		}
	}
	if key, _ := IKuaiGuideRow(g, "key"); !key.Secret {
		t.Error("client private key row must be secret")
	}
	if ca, _ := IKuaiGuideRow(g, "ca"); strings.Contains(ca.Value, "USERCA") || !strings.Contains(ca.Value, "GLOBALCA") {
		t.Error("CA row must carry the global server CA, not the user CA")
	}

	// 静态密钥模式下用户名/密码必须留空且非必填。
	for _, key := range []string{"username", "password"} {
		row, ok := IKuaiGuideRow(g, key)
		if !ok {
			t.Fatalf("missing row %q", key)
		}
		if row.Kind != "blank" || row.Required || row.Value != "" {
			t.Errorf("row %q = %+v, want blank/not-required/empty", key, row)
		}
	}

	// 必勾项：服务器路由推送 + 隧道网段。
	push, ok := IKuaiGuideRow(g, "accept_push_route")
	if !ok || !push.Required || push.Value != "勾选" {
		t.Errorf("accept_push_route row = %+v (ok=%v)", push, ok)
	}
	route, _ := IKuaiGuideRow(g, "route")
	if route.Value != "10.8.0.0/24" {
		t.Errorf("route row = %q, want tunnel CIDR 10.8.0.0/24", route.Value)
	}
	if g.Server.TunnelCIDR != "10.8.0.0/24" {
		t.Errorf("server tunnel_cidr = %q", g.Server.TunnelCIDR)
	}
}

func TestIKuaiRowsTLSOff(t *testing.T) {
	g := ikuaiTestGuide(domain.OpenVPNAdvanced{TLSMode: "off", AuthMode: "user-pass", VerifyClientCert: "none"}, false)

	if _, ok := IKuaiGuideRow(g, "tls_auth"); ok {
		t.Error("tls_mode=off must hide the static key row (iKuai has no such field)")
	}
	method, _ := IKuaiGuideRow(g, "method")
	if method.Value != "账号认证" {
		t.Errorf("method = %q, want 账号认证", method.Value)
	}
	// 账号认证模式下用户名/密码必填；客户端证书/私钥可选。
	for _, key := range []string{"username", "password"} {
		row, ok := IKuaiGuideRow(g, key)
		if !ok || !row.Required || row.Kind == "blank" {
			t.Errorf("row %q = %+v (ok=%v), want required credential", key, row, ok)
		}
	}
	if cert, _ := IKuaiGuideRow(g, "cert"); cert.Required {
		t.Error("verify_client_cert=none must make the client cert optional")
	}
	if ca, _ := IKuaiGuideRow(g, "ca"); !ca.Required {
		t.Error("CA must stay required in account-auth mode")
	}
	// LZO 关闭要反映到行与告警。
	lzo, _ := IKuaiGuideRow(g, "lzo")
	if lzo.Value != "关闭" {
		t.Errorf("lzo row = %q, want 关闭", lzo.Value)
	}
	if !strings.Contains(strings.Join(g.Warnings, "\n"), "LZO") {
		t.Error("lzo off must raise a warning")
	}
}

func TestIKuaiDerivedValuesAndWarnings(t *testing.T) {
	g := ikuaiTestGuide(domain.OpenVPNAdvanced{
		Proto:       "tcp",
		TLSMode:     "tls-crypt",
		AuthMode:    "cert-only",
		DataCiphers: []string{"AES-128-GCM", "AES-256-GCM"},
		TUNMTU:      1450,
		PushDNS:     []string{"1.1.1.1"},
		PushRoutes:  []string{"0.0.0.0/0", "192.168.10.0/24"},
	}, true)

	if g.Server.Cipher != "AES-128-GCM" {
		t.Errorf("cipher = %q, want first data cipher", g.Server.Cipher)
	}
	if extra, _ := IKuaiGuideRow(g, "extra_config"); extra.Value != "cipher AES-128-GCM" {
		t.Errorf("extra_config = %q", extra.Value)
	}
	if mtu, _ := IKuaiGuideRow(g, "mtu"); mtu.Value != "1450" {
		t.Errorf("mtu = %q, want 1450", mtu.Value)
	}
	if proto, _ := IKuaiGuideRow(g, "proto"); proto.Value != "TCP" {
		t.Errorf("proto = %q, want TCP", proto.Value)
	}
	if len(g.Server.PushDNS) != 1 || g.Server.PushDNS[0] != "1.1.1.1" {
		t.Errorf("push_dns = %v", g.Server.PushDNS)
	}
	joined := strings.Join(g.Warnings, "\n")
	if !strings.Contains(joined, "0.0.0.0/0") {
		t.Error("push_routes with 0.0.0.0/0 must raise a warning")
	}
	if !strings.Contains(joined, "TCP") {
		t.Error("proto=tcp must raise a warning")
	}
}

func TestIKuaiTextMatchesSections(t *testing.T) {
	g := ikuaiTestGuide(domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only"}, true)
	if !strings.Contains(g.Text, "【OpenVPN 爱快填写项】") ||
		!strings.Contains(g.Text, "服务器：vpn.example.com") ||
		!strings.Contains(g.Text, "端口：47941") ||
		!strings.Contains(g.Text, "协议：UDP") {
		t.Errorf("text header missing fields:\n%s", g.Text)
	}
	// 同源：每个非空行的标签与值都必须出现在文本里。
	for _, sec := range g.Sections {
		for _, row := range sec.Rows {
			if !strings.Contains(g.Text, row.Label) {
				t.Errorf("text missing label %q", row.Label)
			}
			if row.Kind == "blank" || row.Value == "" {
				continue
			}
			if !strings.Contains(g.Text, strings.TrimSpace(row.Value)) {
				t.Errorf("text missing value of %q", row.Key)
			}
		}
	}
	if !strings.Contains(g.Text, "静态密钥(tls-crypt)") || !strings.Contains(g.Text, "无需账号密码") {
		t.Errorf("cert-only instruction missing:\n%s", g.Text)
	}
	// 静态密钥模式绝不能出现「账号认证」指引。
	if strings.Contains(g.Text, "账号认证」：填 CA") {
		t.Error("static-key text must not instruct account-auth mode")
	}
}

func TestIKuaiGuideJSONShape(t *testing.T) {
	g := ikuaiTestGuide(domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only"}, true)
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatalf("marshal guide: %v", err)
	}
	t.Logf("guide json: %s", raw)
	var payload struct {
		Server struct {
			Host       string `json:"host"`
			Port       int    `json:"port"`
			TunnelCIDR string `json:"tunnel_cidr"`
		} `json:"server"`
		Compat struct {
			Level string `json:"level"`
			Fix   *struct {
				Label string `json:"label"`
			} `json:"fix"`
		} `json:"compat"`
		Sections []struct {
			Key   string `json:"key"`
			Title string `json:"title"`
			Rows  []struct {
				Key    string `json:"key"`
				Kind   string `json:"kind"`
				Secret bool   `json:"secret"`
				Value  string `json:"value"`
			} `json:"rows"`
		} `json:"sections"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal guide: %v", err)
	}
	if payload.Server.Host != "vpn.example.com" || payload.Server.Port != 47941 || payload.Server.TunnelCIDR != "10.8.0.0/24" {
		t.Errorf("server block = %+v", payload.Server)
	}
	if payload.Compat.Level != "ok" || payload.Compat.Fix != nil {
		t.Errorf("compat block = %+v", payload.Compat)
	}
	if len(payload.Sections) != 7 {
		t.Fatalf("sections = %d, want 7（官方表单七段）", len(payload.Sections))
	}
	keys := make([]string, 0, len(payload.Sections))
	for _, sec := range payload.Sections {
		keys = append(keys, sec.Key)
	}
	want := []string{"conn", "auth", "certs", "proto_type", "crypto", "routing", "detect"}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Errorf("section keys = %v, want %v（顺序须与爱快表单一致）", keys, want)
	}
	// secret 行仍要带值（前端只给「复制」），否则复制按钮没内容可复制。
	foundSecret := false
	for _, sec := range payload.Sections {
		for _, row := range sec.Rows {
			if row.Secret {
				foundSecret = true
				if row.Value == "" {
					t.Errorf("secret row %q must still carry a value for copying", row.Key)
				}
			}
		}
	}
	if !foundSecret {
		t.Error("expected at least one secret row (client private key)")
	}
	if payload.Text == "" {
		t.Error("text must not be empty")
	}
}

func TestIKuaiMissingMaterialWarns(t *testing.T) {
	user := ikuaiTestUser()
	user.OVPNClientCert = ""
	user.OVPNClientKey = ""
	g := IKuaiOpenVPNGuide(IKuaiGuideInput{
		Host: "h", Port: 1194, User: user,
		Adv:      domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only"},
		TAKey:    "",
		GlobalCA: "GLOBALCA",
		LZO:      true,
	})
	joined := strings.Join(g.Warnings, "\n")
	if !strings.Contains(joined, "ta.key") {
		t.Error("missing ta.key must raise a warning")
	}
	if !strings.Contains(joined, "客户端证书") {
		t.Error("missing client cert/key must raise a warning")
	}
}

// TestIKuaiOfficialDocFacts 依据爱快 V4 官方帮助文档（OpenVPN 客户端 / 服务端页）
// 核对向导文案，防止回退到「按经验猜」的旧写法。
func TestIKuaiOfficialDocFacts(t *testing.T) {
	g := ikuaiTestGuide(domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only"}, true)

	// 认证方式：三种方式 + 选错会让下方字段整套更换。
	method, ok := IKuaiGuideRow(g, "method")
	if !ok || !method.Emphasis {
		t.Fatalf("method row = %+v (ok=%v)", method, ok)
	}
	for _, want := range []string{"账号认证", "静态密钥(tls-auth)", "静态密钥(tls-crypt)", "整套更换"} {
		if !strings.Contains(method.Note, want) {
			t.Errorf("method note must mention %q, got %q", want, method.Note)
		}
	}

	// 静态密钥模式下爱快不显示账号字段（不是「必须留空」而是「不会出现」）。
	for _, key := range []string{"username", "password"} {
		row, ok := IKuaiGuideRow(g, key)
		if !ok || row.Kind != "blank" || row.Required || row.Value != "" {
			t.Fatalf("row %q = %+v (ok=%v), want blank", key, row, ok)
		}
		if !strings.Contains(row.Note, "不显示账号字段") && !strings.Contains(row.Note, "无需填写") {
			t.Errorf("row %q note must say the field is not shown, got %q", key, row.Note)
		}
	}

	// CA 证书三种认证方式下都必填。
	if ca, _ := IKuaiGuideRow(g, "ca"); !ca.Required || !strings.Contains(ca.Note, "必填") {
		t.Errorf("ca row = %+v", ca)
	}

	// 加密算法：下拉实测含 AES-256-GCM → 直接选服务端首选；老算法 / none 不能选。
	cipher, ok := IKuaiGuideRow(g, "cipher")
	if !ok || cipher.Value != "AES-256-GCM" || cipher.Emphasis {
		t.Fatalf("cipher row = %+v (ok=%v)", cipher, ok)
	}
	for _, want := range []string{"下拉里直接选", "不要选", "none"} {
		if !strings.Contains(cipher.Note, want) {
			t.Errorf("cipher note must mention %q, got %q", want, cipher.Note)
		}
	}
	// 下拉能选到时「附加配置」不必填。
	if extra, _ := IKuaiGuideRow(g, "extra_config"); extra.Required || !strings.Contains(extra.Note, "一般不用填") {
		t.Errorf("extra_config row = %+v", extra)
	}

	// 服务器路由推送官方默认关闭，必须勾。
	push, _ := IKuaiGuideRow(g, "accept_push_route")
	if !push.Required || !push.Emphasis || !strings.Contains(push.Note, "默认是关闭") {
		t.Errorf("accept_push_route row = %+v", push)
	}

	// MTU 官方硬性范围 1400–1500。
	if mtu, _ := IKuaiGuideRow(g, "mtu"); !strings.Contains(mtu.Note, "1400–1500") {
		t.Errorf("mtu note must mention 1400–1500, got %q", mtu.Note)
	}

	// 定时重拨 / 线路检测 / 备注 各自单列。
	if redial, ok := IKuaiGuideRow(g, "redial"); !ok || redial.Value != "不设置" {
		t.Errorf("redial row = %+v (ok=%v)", redial, ok)
	}
	if link, ok := IKuaiGuideRow(g, "link_check"); !ok || !strings.Contains(link.Note, "captive.apple.com") {
		t.Errorf("link_check row = %+v (ok=%v)", link, ok)
	}
	if remark, ok := IKuaiGuideRow(g, "remark"); !ok || !strings.Contains(remark.Note, "64") {
		t.Errorf("remark row = %+v (ok=%v)", remark, ok)
	}
}

// TestIKuaiCipherDropdown 按 2026-12-26 爱快 V4 客户端「加密算法」下拉的实测截图
// （逐屏枚举）判定：下拉里有就直接选，没有才用「附加配置」兜底。
// 回归点：官方帮助文档只列十种老算法，据此曾误判「下拉里没有 AES」。
func TestIKuaiCipherDropdown(t *testing.T) {
	for _, c := range []string{"AES-256-GCM", "aes-256-gcm", " AES-128-CBC ", "AES-256-CBC", "AES-192-CFB8", "SEED-CBC", "none"} {
		if !IKuaiCipherInDropdown(c) {
			t.Errorf("cipher %q must be treated as present in the iKuai dropdown", c)
		}
	}
	for _, c := range []string{"AES-128-GCM", "CHACHA20-POLY1305", "", "BOGUS"} {
		if IKuaiCipherInDropdown(c) {
			t.Errorf("cipher %q must not be assumed present (not seen in screenshots)", c)
		}
	}

	// 下拉里有 → 直接选，不加粗，附加配置不必填。
	g := ikuaiTestGuide(domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only", DataCiphers: []string{"AES-256-CBC"}}, true)
	row, _ := IKuaiGuideRow(g, "cipher")
	if row.Value != "AES-256-CBC" || row.Emphasis || !strings.Contains(row.Note, "下拉里直接选") {
		t.Errorf("cipher row = %+v", row)
	}
	if extra, _ := IKuaiGuideRow(g, "extra_config"); extra.Required || extra.Value != "cipher AES-256-CBC" {
		t.Errorf("extra_config row = %+v", extra)
	}

	// 下拉里没有 → 加粗告警 + 附加配置必填。
	g2 := ikuaiTestGuide(domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only", DataCiphers: []string{"AES-128-GCM"}}, true)
	row2, _ := IKuaiGuideRow(g2, "cipher")
	if !row2.Emphasis || !strings.Contains(row2.Note, "附加配置") {
		t.Errorf("cipher row (missing from dropdown) = %+v", row2)
	}
	extra2, _ := IKuaiGuideRow(g2, "extra_config")
	if !extra2.Required || extra2.Value != "cipher AES-128-GCM" {
		t.Errorf("extra_config row (missing from dropdown) = %+v", extra2)
	}
}

func TestIKuaiGuideStripsStaticKeyCommentHeader(t *testing.T) {
	raw := "#\n# 2048 bit OpenVPN static key\n#\n-----BEGIN OpenVPN Static key V1-----\nabcd\n-----END OpenVPN Static key V1-----\n"
	g := IKuaiOpenVPNGuide(IKuaiGuideInput{
		Host: "vpn.example.com", Port: 47941, User: ikuaiTestUser(),
		Adv:   domain.OpenVPNAdvanced{TLSMode: "tls-crypt", AuthMode: "cert-only"},
		TAKey: raw, GlobalCA: "GLOBALCA",
	})
	row, ok := IKuaiGuideRow(g, "tls_auth")
	if !ok {
		t.Fatal("tls_auth row missing")
	}
	want := "-----BEGIN OpenVPN Static key V1-----\nabcd\n-----END OpenVPN Static key V1-----"
	if row.Value != want {
		t.Errorf("tls_auth value = %q, want comment header stripped: %q", row.Value, want)
	}
	if strings.Contains(g.Text, "2048 bit") || strings.Contains(g.Text, "\n#\n") {
		t.Errorf("guide text must not carry OpenVPN comment header lines:\n%s", g.Text)
	}
	if !strings.Contains(g.Text, want) {
		t.Errorf("guide text missing stripped static key block")
	}
}

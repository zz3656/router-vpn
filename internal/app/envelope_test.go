package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// 成功信封契约
//
// /api/ 的成功 JSON 响应一律是 {"data": <载荷>}，顶层只有 data 一个字段；
// 错误信封（error + code）、204 空体、text/plain 配置与 PEM 不参与。
//
// decodeData 是测试里解包成功响应的唯一入口，它同时断言信封形状，所以任何
// handler 漏改（还在裸写 writeJSON）或多包一层都会先在这里失败，而不是等到
// 页面上出现 undefined。

func decodeData(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("响应不是 JSON：%v body=%s", err, rec.Body.String())
	}
	if len(raw) != 1 {
		t.Fatalf("成功信封顶层字段数 = %d，want 1（只有 data）：%s", len(raw), rec.Body.String())
	}
	payload, ok := raw["data"]
	if !ok {
		t.Fatalf("成功响应缺少 data 字段：%s", rec.Body.String())
	}
	if dst == nil {
		return
	}
	if err := json.Unmarshal(payload, dst); err != nil {
		t.Fatalf("data 不是预期形状：%v body=%s", err, rec.Body.String())
	}
}

// TestSuccessResponsesAreWrapped 覆盖每个返回 JSON 的 handler 家族：版本、状态、
// 设置、按需凭据、列表、详情、接入信息、事件、计费、用量、登录。
func TestSuccessResponsesAreWrapped(t *testing.T) {
	a := newContractApp(t)
	cases := []struct {
		name   string
		h      http.HandlerFunc
		method string
		path   string
		body   string
	}{
		{"版本", a.handleVersion, http.MethodGet, "/api/version", ""},
		{"状态", a.handleStatus, http.MethodGet, "/api/status", ""},
		{"设置", a.handleSettings, http.MethodGet, "/api/settings", ""},
		{"全局 PSK", a.handleSettingsPSK, http.MethodGet, "/api/settings/l2tp-psk", ""},
		{"用户列表", a.handleUsers, http.MethodGet, "/api/users", ""},
		{"用户凭据", a.handleUserSub, http.MethodGet, "/api/users/solo/credentials", ""},
		{"接入信息", a.handleUserSub, http.MethodGet, "/api/users/solo/authinfo", ""},
		{"改备注", a.handleUserSub, http.MethodPatch, "/api/users/solo", `{"note":"备注"}`},
		{"充值", a.handleUserSub, http.MethodPost, "/api/users/solo/recharge", `{"amount_cents":1000,"note":"充值"}`},
		{"事件", a.handleEvents, http.MethodGet, "/api/events?limit=10", ""},
		{"计费规则", a.handleBillingRules, http.MethodGet, "/api/billing/rules", ""},
		{"用量", a.handleUsage, http.MethodGet, "/api/usage", ""},
		{"两步验证绑定", a.handleTOTPSetup, http.MethodPost, "/api/auth/totp/setup", `{"password":"pass1234"}`},
		{"登录", a.handleLogin, http.MethodPost, "/api/auth/login", `{"username":"admin","password":"pass1234"}`},
		{"生成单次登录令牌", a.handleLoginTokenCreate, http.MethodPost, "/api/auth/login-token", `{"password":"pass1234"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := call(t, c.h, c.method, c.path, c.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("Content-Type = %q，want application/json", ct)
			}
			decodeData(t, rec, nil)
		})
	}
}

// 错误信封必须保持顶层 error + code：前端 api() 靠顶层 error 弹提示，包进 data
// 会让所有错误提示变成 undefined。
func TestErrorResponsesAreNotWrapped(t *testing.T) {
	a := newContractApp(t)
	rec := call(t, a.handleUsers, http.MethodPost, "/api/users", `{"username":"a","password":"pass1234"}`)
	assertErr(t, rec, http.StatusBadRequest, "user.invalid_username")

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("响应不是 JSON：%v", err)
	}
	if _, ok := raw["data"]; ok {
		t.Fatalf("错误响应被包进了 data：%s", rec.Body.String())
	}
}

// 文本类响应（OpenVPN / WireGuard 配置）与 204 空体不参与信封：前端 api() 遇到
// 204 返回 null，下载类响应由浏览器直接保存。这里用 WireGuard 配置做样本——
// OpenVPN 那条要从 /etc/router-vpn/openvpn 读 ca.crt / ta.key（openVPNDir 是
// 常量，测试改不了），形状与 Content-Type 相同。
func TestNonJSONResponsesStayUnwrapped(t *testing.T) {
	a := newRedactionApp(t)

	rec := call(t, a.handleUserSub, http.MethodGet, "/api/users/full/wireguard", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("openvpn 配置 status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q，want text/plain", ct)
	}
	if strings.HasPrefix(strings.TrimSpace(rec.Body.String()), `{"data"`) {
		t.Fatalf("配置文件被包进了信封：%s", rec.Body.String())
	}

	// 204：建一条没人用的规则再删掉，响应必须没有正文。
	rec = call(t, a.handleBillingRules, http.MethodPost, "/api/billing/rules", `{"name":"临时规则","cycle_mode":"none"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("建规则 status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		Rule struct {
			ID string `json:"id"`
		} `json:"rule"`
	}
	decodeData(t, rec, &created)
	if created.Rule.ID == "" {
		t.Fatalf("建规则没返回 id：%s", rec.Body.String())
	}
	rec = call(t, a.handleBillingRules, http.MethodDelete, "/api/billing/rules/"+created.Rule.ID, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("删规则 status = %d，want 204 body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "" {
		t.Fatalf("204 不该有正文：%q", body)
	}
}

// TestNoBareSuccessWriteJSON 守住「成功响应一律走 api.WriteData」：根包 handler
// 里不允许直接调用 api.WriteJSON（成功）或绕过 api.WriteData / api.WriteErr
// 自己拼信封。新增接口忘了包信封时，这里会先失败。
func TestNoBareSuccessWriteJSON(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("读取包目录失败：%v", err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("读取 %s 失败：%v", name, err)
		}
		if strings.Contains(string(src), "api.WriteJSON(") {
			t.Errorf("%s 直接调用了 api.WriteJSON：成功走 api.WriteData，错误走 api.WriteErr / api.WriteAPIError", name)
		}
	}
}

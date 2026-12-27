package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"router-vpn/internal/auth"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/usage"
)

// decodeEnvelope 解析错误信封，并断言它只有 error 与 code 两个字段、且都是
// 非空字符串。契约一旦被破坏（多出字段、error 变成对象、code 缺失），这里
// 会先失败，而不是等到前端读不到提示才暴露。
func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("响应不是 JSON：%v body=%q", err, rec.Body.String())
	}
	if len(raw) != 2 {
		t.Fatalf("错误信封字段数 = %d，want 2（error + code）：%s", len(raw), rec.Body.String())
	}
	var msg, code string
	if err := json.Unmarshal(raw["error"], &msg); err != nil {
		t.Fatalf("error 不是字符串：%v body=%s", err, rec.Body.String())
	}
	if err := json.Unmarshal(raw["code"], &code); err != nil {
		t.Fatalf("code 不是字符串：%v body=%s", err, rec.Body.String())
	}
	if msg == "" || code == "" {
		t.Fatalf("error/code 不能为空：%s", rec.Body.String())
	}
	return msg, code
}

// assertErr 断言状态码与机器码，消息只要求非空（文案会随迭代变化，契约靠 code）。
func assertErr(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d，want %d body=%s", rec.Code, status, rec.Body.String())
	}
	if _, got := decodeEnvelope(t, rec); got != code {
		t.Fatalf("code = %q，want %q body=%s", got, code, rec.Body.String())
	}
}

func call(t *testing.T, h http.HandlerFunc, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	rec := httptest.NewRecorder()
	h(rec, r)
	return rec
}

// newContractApp 造一个不碰系统配置（skipApplyFiles）的面板实例：两个用户、
// 一条计费规则，状态与事件都落在临时目录。
func newContractApp(t *testing.T) *App {
	t.Helper()
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	t.Cleanup(func() { statePath, eventsPath = oldState, oldEvents })
	a := &App{
		State: domain.State{
			Schema:            11,
			SetupDone:         true,
			PublicHost:        "vpn.example.com",
			DNS:               []string{"1.1.1.1"},
			AdminUser:         "admin",
			AdminPasswordHash: auth.HashPassword("pass1234"),
			OpenVPNPort:       1194,
			L2TPPort:          1701,
			WireGuardPort:     51820,
			PanelPort:         8443,
			BillingRules:      []domain.BillingRule{{ID: "r_1", Name: "标准 100G", CycleMode: "none", QuotaBytes: 100 * domain.BytesPerGiB}},
			Users: []domain.User{
				{Username: "dup", Password: "pass1234", Enabled: true, AllowedServices: []string{"l2tp"}, L2TPPSK: "psk12345", BillingRuleID: "r_1"},
				{Username: "solo", Password: "pass1234", Enabled: true, AllowedServices: []string{"l2tp"}, L2TPPSK: "psk12345"},
			},
		},
		sessions:       map[string]*adminSession{},
		skipApplyFiles: true,
	}
	a.usage = usage.Load(filepath.Join(tmp, "usage.json"))
	return a
}

func TestWriteErrEnvelope(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
		msg    string
	}{
		{"400", api.BadRequest("user.pool", "地址池格式错误"), http.StatusBadRequest, "user.pool", "地址池格式错误"},
		{"404", api.NotFound("user.not_found", "用户不存在"), http.StatusNotFound, "user.not_found", "用户不存在"},
		{"409", api.Conflict("user.exists", "用户名已存在"), http.StatusConflict, "user.exists", "用户名已存在"},
		{"403", api.Forbidden("user.service_disabled", "未开通"), http.StatusForbidden, "user.service_disabled", "未开通"},
		{"500 保留原因文案", api.Internal("user.save", errors.New("磁盘已满")), http.StatusInternalServerError, "user.save", "磁盘已满"},
		{"裸错误落到 500", errors.New("boom"), http.StatusInternalServerError, "internal", "boom"},
		{"被包装的定型错误保持状态码", fmt.Errorf("保存失败：%w", api.BadRequest("user.pool", "地址池格式错误")), http.StatusBadRequest, "user.pool", "地址池格式错误"},
		{"缺 code 时按状态码推导", &api.Error{Status: http.StatusTooManyRequests, Message: "太频繁"}, http.StatusTooManyRequests, "rate_limited", "太频繁"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			api.WriteErr(rec, c.err)
			if rec.Code != c.status {
				t.Fatalf("status = %d，want %d", rec.Code, c.status)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("Content-Type = %q，want application/json", ct)
			}
			msg, code := decodeEnvelope(t, rec)
			if code != c.code {
				t.Fatalf("code = %q，want %q", code, c.code)
			}
			if msg != c.msg {
				t.Fatalf("error = %q，want %q", msg, c.msg)
			}
		})
	}
}

// 消息是普通字符串：里面的百分号必须原样回到客户端，不能被当成格式串。
func TestErrorMessageIsNotAFormatString(t *testing.T) {
	rec := httptest.NewRecorder()
	api.WriteErr(rec, api.BadRequest("settings.dns", "DNS 服务器格式不正确：100%"))
	if msg, _ := decodeEnvelope(t, rec); msg != "DNS 服务器格式不正确：100%" {
		t.Fatalf("error = %q，百分号被吃掉了", msg)
	}

	rec = httptest.NewRecorder()
	api.WriteJSONErr(rec, http.StatusBadRequest, "包含 %s 与 %d 的文案")
	if msg, _ := decodeEnvelope(t, rec); msg != "包含 %s 与 %d 的文案" {
		t.Fatalf("error = %q，被当成格式串解释了", msg)
	}
}

func TestAsWrappers(t *testing.T) {
	if err := api.AsBadRequest("x", nil); err != nil {
		t.Fatalf("api.AsBadRequest(nil) = %v，want nil", err)
	}
	if err := api.AsInternal("x", nil); err != nil {
		t.Fatalf("api.AsInternal(nil) = %v，want nil", err)
	}

	typed := api.NotFound("user.not_found", "用户不存在")
	if got := api.AsBadRequest("user.pool", typed); got != error(typed) {
		t.Fatalf("asBadRequest 覆盖了已有的定型错误：%v", got)
	}
	if got := api.AsInternal("user.save", typed); got != error(typed) {
		t.Fatalf("asInternal 覆盖了已有的定型错误：%v", got)
	}

	plain := errors.New("地址池格式错误")
	var ae *api.Error
	if err := api.AsBadRequest("service.pool", plain); !errors.As(err, &ae) || ae.Status != http.StatusBadRequest || ae.Code != "service.pool" {
		t.Fatalf("asBadRequest = %#v", err)
	}
	wrapped := api.AsInternal("service.save", plain)
	if !errors.As(wrapped, &ae) || ae.Status != http.StatusInternalServerError || ae.Code != "service.save" {
		t.Fatalf("asInternal = %#v", wrapped)
	}
	if !errors.Is(wrapped, plain) {
		t.Fatal("asInternal 丢失了原始错误，journal 里查不到原因")
	}
}

func TestDefaultCodeForStatus(t *testing.T) {
	cases := map[int]string{
		http.StatusBadRequest:          "bad_request",
		http.StatusUnauthorized:        "unauthenticated",
		http.StatusForbidden:           "forbidden",
		http.StatusNotFound:            "not_found",
		http.StatusMethodNotAllowed:    "method_not_allowed",
		http.StatusConflict:            "conflict",
		http.StatusTooManyRequests:     "rate_limited",
		http.StatusBadGateway:          "bad_gateway",
		http.StatusServiceUnavailable:  "unavailable",
		http.StatusInternalServerError: "internal",
		http.StatusTeapot:              "internal",
	}
	for status, want := range cases {
		if got := api.DefaultCodeForStatus(status); got != want {
			t.Errorf("api.DefaultCodeForStatus(%d) = %q，want %q", status, got, want)
		}
	}
}

func TestWriteMethodNotAllowed(t *testing.T) {
	rec := httptest.NewRecorder()
	api.WriteMethodNotAllowed(rec, http.MethodGet, http.MethodPost)
	assertErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "GET, POST" {
		t.Fatalf("Allow = %q，want %q", got, "GET, POST")
	}

	rec = httptest.NewRecorder()
	api.WriteMethodNotAllowed(rec)
	assertErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "" {
		t.Fatalf("Allow = %q，没给方法列表时不该设置", got)
	}
}

func TestDecodeJSONBody(t *testing.T) {
	var dst struct {
		Name string `json:"name"`
	}

	rec := httptest.NewRecorder()
	err := api.DecodeJSONBody(rec, httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(`{"name":`)), &dst)
	var ae *api.Error
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest || ae.Code != "bad_json" {
		t.Fatalf("坏 JSON 应得 400/bad_json，实际 %#v", err)
	}
	if ae.Message != "请求格式错误" || strings.Contains(ae.Message, "invalid character") {
		t.Fatalf("解码器原文不该回显给客户端：%q", ae.Message)
	}

	rec = httptest.NewRecorder()
	if err := api.DecodeJSONBody(rec, httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(`{"name":"ok"}`)), &dst); err != nil {
		t.Fatalf("合法 JSON 不该报错：%v", err)
	}
	if dst.Name != "ok" {
		t.Fatalf("dst.Name = %q", dst.Name)
	}

	// 超过 1 MiB 的请求体必须被拒绝，而不是读完再算。
	big := `{"name":"` + strings.Repeat("x", (1<<20)+16) + `"}`
	rec = httptest.NewRecorder()
	if err := api.DecodeJSONBody(rec, httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(big)), &dst); !errors.As(err, &ae) || ae.Code != "bad_json" {
		t.Fatalf("超大请求体应得 bad_json，实际 %#v", err)
	}
}

func TestUserErrorContract(t *testing.T) {
	a := newContractApp(t)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		status int
		code   string
	}{
		{"用户名不合法", http.MethodPost, "/api/users", `{"username":"a","password":"pass1234"}`, http.StatusBadRequest, "user.invalid_username"},
		{"密码不合法", http.MethodPost, "/api/users", `{"username":"alice","password":"ab"}`, http.StatusBadRequest, "user.invalid_password"},
		{"L2TP 缺 PSK", http.MethodPost, "/api/users", `{"username":"alice","password":"pass1234","allowed_services":["l2tp"]}`, http.StatusBadRequest, "user.l2tp_psk_required"},
		{"备注超长", http.MethodPost, "/api/users", `{"username":"alice","password":"pass1234","note":"` + strings.Repeat("备", 101) + `"}`, http.StatusBadRequest, "user.note"},
		{"用户名重复", http.MethodPost, "/api/users", `{"username":"dup","password":"pass1234","allowed_services":["openvpn"]}`, http.StatusConflict, "user.exists"},
		{"未知计费规则", http.MethodPatch, "/api/users/solo", `{"billing_rule_id":"r_missing"}`, http.StatusBadRequest, "user.billing_rule"},
		{"请求体坏了", http.MethodPost, "/api/users", `{"username":`, http.StatusBadRequest, "bad_json"},
		{"空 PATCH", http.MethodPatch, "/api/users/solo", `{}`, http.StatusBadRequest, "user.empty_patch"},
		{"PATCH 未知用户", http.MethodPatch, "/api/users/ghost", `{"enabled":false}`, http.StatusNotFound, "user.not_found"},
		{"DELETE 未知用户", http.MethodDelete, "/api/users/ghost", "", http.StatusNotFound, "user.not_found"},
		{"充值金额为 0", http.MethodPost, "/api/users/solo/recharge", `{"amount_cents":0}`, http.StatusBadRequest, "billing.amount"},
		{"扣减缺备注", http.MethodPost, "/api/users/solo/recharge", `{"amount_cents":-100}`, http.StatusBadRequest, "billing.note"},
		{"余额不足", http.MethodPost, "/api/users/solo/recharge", `{"amount_cents":-100,"note":"调整"}`, http.StatusConflict, "billing.insufficient_balance"},
		{"充值未知用户", http.MethodPost, "/api/users/ghost/recharge", `{"amount_cents":100}`, http.StatusNotFound, "user.not_found"},
		{"未开通 OpenVPN", http.MethodGet, "/api/users/solo/openvpn", "", http.StatusForbidden, "user.service_disabled"},
		{"未开通 WireGuard", http.MethodGet, "/api/users/solo/wireguard", "", http.StatusForbidden, "user.service_disabled"},
		{"未知用户的配置", http.MethodGet, "/api/users/ghost/openvpn", "", http.StatusNotFound, "user.not_found"},
		{"未知子路径", http.MethodGet, "/api/users/solo/nope", "", http.StatusNotFound, "not_found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := a.handleUsers
			if strings.HasPrefix(c.path, "/api/users/") {
				h = a.handleUserSub
			}
			assertErr(t, call(t, h, c.method, c.path, c.body), c.status, c.code)
		})
	}

	// 405 必须带 Allow，前端与脚本才知道该用哪个方法。
	rec := call(t, a.handleUsers, http.MethodPut, "/api/users", "")
	assertErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "GET, POST" {
		t.Fatalf("/api/users Allow = %q，want %q", got, "GET, POST")
	}
	rec = call(t, a.handleUserSub, http.MethodPost, "/api/users/solo", `{}`)
	assertErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "DELETE, PATCH" {
		t.Fatalf("/api/users/{name} Allow = %q，want %q", got, "DELETE, PATCH")
	}
}

func TestBillingRuleErrorContract(t *testing.T) {
	a := newContractApp(t)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		status int
		code   string
	}{
		{"名称重复", http.MethodPost, "/api/billing/rules", `{"name":"标准 100G"}`, http.StatusConflict, "billing_rule.exists"},
		{"名称为空", http.MethodPost, "/api/billing/rules", `{"name":""}`, http.StatusBadRequest, "billing_rule.invalid"},
		{"自定义周期缺天数", http.MethodPost, "/api/billing/rules", `{"name":"新规则","cycle_mode":"custom","cycle_days":0}`, http.StatusBadRequest, "billing_rule.invalid"},
		{"请求体坏了", http.MethodPost, "/api/billing/rules", `{`, http.StatusBadRequest, "bad_json"},
		{"查询未知规则", http.MethodGet, "/api/billing/rules/r_missing", "", http.StatusNotFound, "billing_rule.not_found"},
		{"更新未知规则", http.MethodPut, "/api/billing/rules/r_missing", `{"name":"新规则"}`, http.StatusNotFound, "billing_rule.not_found"},
		{"删除未知规则", http.MethodDelete, "/api/billing/rules/r_missing", "", http.StatusNotFound, "billing_rule.not_found"},
		{"删除在用规则", http.MethodDelete, "/api/billing/rules/r_1", "", http.StatusConflict, "billing_rule.in_use"},
		{"未知子路径", http.MethodGet, "/api/billing/rules/r_1/extra", "", http.StatusNotFound, "not_found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertErr(t, call(t, a.handleBillingRules, c.method, c.path, c.body), c.status, c.code)
		})
	}

	rec := call(t, a.handleBillingRules, http.MethodPatch, "/api/billing/rules", "")
	assertErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "GET, POST" {
		t.Fatalf("/api/billing/rules Allow = %q，want %q", got, "GET, POST")
	}
}

func TestServiceErrorContract(t *testing.T) {
	a := newContractApp(t)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		status int
		code   string
	}{
		{"未知服务", http.MethodPost, "/api/services/zzz", `{"action":"start"}`, http.StatusNotFound, "service.not_found"},
		{"动作不合法", http.MethodPost, "/api/services/openvpn", `{"action":"bogus"}`, http.StatusBadRequest, "service.invalid_action"},
		{"缺动作", http.MethodPost, "/api/services/openvpn", `{}`, http.StatusBadRequest, "service.missing_action"},
		{"地址池不合法", http.MethodPost, "/api/services/openvpn", `{"action":"pool","pool_start":"nope","pool_end":"nope"}`, http.StatusBadRequest, "service.pool"},
		{"端口被 IPsec 占用", http.MethodPost, "/api/services/openvpn", `{"action":"port","port":500}`, http.StatusBadRequest, "service.port"},
		{"LZO 缺 enabled", http.MethodPost, "/api/services/openvpn", `{"action":"lzo"}`, http.StatusBadRequest, "service.missing_enabled"},
		{"LZO 仅 OpenVPN", http.MethodPost, "/api/services/l2tp", `{"action":"lzo","enabled":true}`, http.StatusBadRequest, "service.lzo_unsupported"},
		{"开机启动缺 enabled", http.MethodPost, "/api/services/l2tp", `{"action":"autostart"}`, http.StatusBadRequest, "service.missing_enabled"},
		{"请求体坏了", http.MethodPost, "/api/services/openvpn", `{`, http.StatusBadRequest, "bad_json"},
		{"高级配置未知服务", http.MethodGet, "/api/services/zzz/advanced", "", http.StatusNotFound, "service.not_found"},
		{"高级配置方法不对", http.MethodPost, "/api/services/openvpn/advanced", `{}`, http.StatusMethodNotAllowed, "method_not_allowed"},
		{"轮换密钥方法不对", http.MethodGet, "/api/services/wireguard/rotate-key", "", http.StatusMethodNotAllowed, "method_not_allowed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertErr(t, call(t, a.handleServices, c.method, c.path, c.body), c.status, c.code)
		})
	}

	rec := call(t, a.handleServices, http.MethodGet, "/api/services/openvpn", "")
	assertErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "POST" {
		t.Fatalf("/api/services/{name} Allow = %q，want %q", got, "POST")
	}
	rec = call(t, a.handleServices, http.MethodDelete, "/api/services/openvpn/advanced", "")
	assertErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "GET, PUT" {
		t.Fatalf("/api/services/{name}/advanced Allow = %q，want %q", got, "GET, PUT")
	}
}

func TestSettingsErrorContract(t *testing.T) {
	a := newContractApp(t)

	cases := []struct {
		name   string
		method string
		body   string
		status int
		code   string
	}{
		{"公网地址不合法", http.MethodPut, `{"public_host":"bad host"}`, http.StatusBadRequest, "settings.invalid_host"},
		{"DNS 不合法", http.MethodPut, `{"public_host":"vpn.example.com","dns":["nope"]}`, http.StatusBadRequest, "settings.dns"},
		{"DNS 为空", http.MethodPut, `{"public_host":"vpn.example.com","dns":[]}`, http.StatusBadRequest, "settings.dns"},
		{"端口被 IPsec 占用", http.MethodPut, `{"public_host":"vpn.example.com","dns":["1.1.1.1"],"openvpn_port":500}`, http.StatusBadRequest, "settings.invalid_port"},
		{"服务端口撞车", http.MethodPut, `{"public_host":"vpn.example.com","dns":["1.1.1.1"],"openvpn_port":1701}`, http.StatusBadRequest, "settings.invalid_port"},
		{"请求体坏了", http.MethodPut, `{`, http.StatusBadRequest, "bad_json"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertErr(t, call(t, a.handleSettings, c.method, "/api/settings", c.body), c.status, c.code)
		})
	}

	rec := call(t, a.handleSettings, http.MethodDelete, "/api/settings", "")
	assertErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "GET, PUT" {
		t.Fatalf("/api/settings Allow = %q，want %q", got, "GET, PUT")
	}
}

func TestAuthErrorContract(t *testing.T) {
	a := newContractApp(t)
	session := &adminSession{Token: "tok", Username: "admin", CSRF: "csrf", Expires: time.Now().Add(time.Hour)}
	a.sessions[session.Token] = session

	ok := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }

	// 未登录
	assertErr(t, call(t, a.withSession(ok), http.MethodGet, "/api/users", ""), http.StatusUnauthorized, "auth.unauthenticated")

	// 登录了但没带 CSRF
	req := httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(`{}`))
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "tok"})
	rec := httptest.NewRecorder()
	a.withSession(ok)(rec, req)
	assertErr(t, rec, http.StatusForbidden, "auth.csrf")

	// 向导未完成时，非向导接口一律 409
	a.State.SetupDone = false
	req = httptest.NewRequest(http.MethodPost, "/api/services/openvpn", strings.NewReader(`{"action":"start"}`))
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "tok"})
	req.Header.Set("X-CSRF-Token", "csrf")
	rec = httptest.NewRecorder()
	a.withSession(ok)(rec, req)
	assertErr(t, rec, http.StatusConflict, "auth.setup_pending")
	a.State.SetupDone = true

	// 登录失败与 405
	assertErr(t, call(t, a.handleLogin, http.MethodPost, "/api/auth/login", `{"username":"admin","password":"wrong"}`),
		http.StatusUnauthorized, "auth.invalid_credentials")
	rec = call(t, a.handleLogin, http.MethodGet, "/api/auth/login", "")
	assertErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "POST" {
		t.Fatalf("/api/auth/login Allow = %q，want %q", got, "POST")
	}

	// 会话接口与改密码
	assertErr(t, call(t, a.handleMe, http.MethodGet, "/api/auth/me", ""), http.StatusUnauthorized, "auth.unauthenticated")
	assertErr(t, call(t, a.handleAdminPassword, http.MethodPost, "/api/auth/password", `{`),
		http.StatusBadRequest, "auth.bad_json")
}

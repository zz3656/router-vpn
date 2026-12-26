package main

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
)

// 脱敏契约
//
// 列表与详情响应里不许出现任何秘密；凭据只能从按需端点取，且每次读取都要留下
// audit 事件。这些断言是「不变量」而不是「当前实现」：以后有人往 DTO 里加字段，
// 或者把 User 直接塞回响应，这里会先失败。

func newRedactionApp(t *testing.T) *App {
	t.Helper()
	a := newContractApp(t)
	a.State.L2TPPSK = "globalpsk123"
	a.State.Users = append(a.State.Users,
		User{
			Username: "full", Password: "secretpw1", L2TPPSK: "personalpsk1", Enabled: true,
			WGPrivateKey: "wgprivkey1", WGPublicKey: "wgpubkey1", WGPreSharedKey: "wgpsk1", WGAddress: "10.66.0.5",
			OVPNCACert: "cacert1", OVPNCAKey: "cakey1", OVPNClientCert: "clientcert1", OVPNClientKey: "clientkey1",
			AllowedServices: []string{"openvpn", "l2tp", "wireguard"},
			ChargedCents:    map[string]int64{"2026-12": 100},
		},
		User{Username: "legacy", Password: "secretpw2", Enabled: true, AllowedServices: []string{"l2tp"}},
	)
	return a
}

// forbiddenUserKeys 是 User 上不允许出现在任何列表/详情响应里的字段。
var forbiddenUserKeys = []string{
	"password", "l2tp_psk", "wg_private_key", "wg_preshared_key",
	"ovpn_ca_key", "ovpn_client_key", "ovpn_ca_cert", "ovpn_client_cert", "charged_cents",
}

// secretValues 是本测试造进去的秘密明文；除了凭据端点，哪儿都不许出现。
var secretValues = []string{
	"secretpw1", "secretpw2", "pass1234", "personalpsk1", "psk12345", "globalpsk123",
	"wgprivkey1", "wgpsk1", "cakey1", "clientkey1", "cacert1", "clientcert1",
}

func assertNoSecrets(t *testing.T, body string) {
	t.Helper()
	for _, v := range secretValues {
		if strings.Contains(body, v) {
			t.Fatalf("响应里出现了秘密 %q：%s", v, body)
		}
	}
}

func assertUserShape(t *testing.T, raw map[string]json.RawMessage, label string) {
	t.Helper()
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range forbiddenUserKeys {
		if _, ok := raw[k]; ok {
			t.Fatalf("%s 出现了被禁字段 %q（字段：%v）", label, k, keys)
		}
	}
	for _, k := range []string{"username", "enabled", "wg_public_key", "has_l2tp_psk"} {
		if _, ok := raw[k]; !ok {
			t.Fatalf("%s 缺少字段 %q（字段：%v）", label, k, keys)
		}
	}
}

func auditEvents(a *App) []Event {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Event, 0, len(a.events))
	for _, e := range a.events {
		if e.Category == "audit" {
			out = append(out, e)
		}
	}
	return out
}

func assertAuditClean(t *testing.T, events []Event) {
	t.Helper()
	for _, e := range events {
		text := e.Message + " " + e.Details
		for _, v := range secretValues {
			if strings.Contains(text, v) {
				t.Fatalf("审计事件里出现了秘密 %q：%s", v, text)
			}
		}
	}
}

func TestUserListIsRedacted(t *testing.T) {
	a := newRedactionApp(t)
	rec := call(t, a.handleUsers, http.MethodGet, "/api/users", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	assertNoSecrets(t, rec.Body.String())
	var payload struct {
		Users []map[string]json.RawMessage `json:"users"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("响应不是 JSON：%v body=%s", err, rec.Body.String())
	}
	if len(payload.Users) != len(a.State.Users) {
		t.Fatalf("用户数 = %d，want %d", len(payload.Users), len(a.State.Users))
	}
	hasPSK := map[string]bool{}
	for _, u := range payload.Users {
		assertUserShape(t, u, "列表项")
		var name string
		if err := json.Unmarshal(u["username"], &name); err != nil {
			t.Fatalf("username 不是字符串：%v", err)
		}
		var flag bool
		if err := json.Unmarshal(u["has_l2tp_psk"], &flag); err != nil {
			t.Fatalf("has_l2tp_psk 不是布尔：%v", err)
		}
		hasPSK[name] = flag
	}
	if !hasPSK["full"] {
		t.Error("full 有个人 PSK，has_l2tp_psk 应为 true")
	}
	if hasPSK["legacy"] {
		t.Error("legacy 没有个人 PSK，has_l2tp_psk 应为 false（全局 PSK 不许再被填进列表）")
	}
}

func TestUserDetailResponsesAreRedacted(t *testing.T) {
	cases := []struct {
		name, method, path, body string
	}{
		{"PATCH 备注", http.MethodPatch, "/api/users/full", `{"note":"改备注"}`},
		{"充值", http.MethodPost, "/api/users/full/recharge", `{"amount_cents":1000,"note":"充值"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := newRedactionApp(t)
			rec := call(t, a.handleUserSub, c.method, c.path, c.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			assertNoSecrets(t, rec.Body.String())
			var payload struct {
				User map[string]json.RawMessage `json:"user"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("响应不是 JSON：%v body=%s", err, rec.Body.String())
			}
			assertUserShape(t, payload.User, "详情响应")
		})
	}
}

func TestCredentialsEndpoint(t *testing.T) {
	a := newRedactionApp(t)

	rec := call(t, a.handleUserSub, http.MethodGet, "/api/users/full/credentials", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var got userCredentials
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是 JSON：%v body=%s", err, rec.Body.String())
	}
	if got.Username != "full" || got.Password != "secretpw1" || got.L2TPPSK != "personalpsk1" || got.L2TPPSKSource != "user" {
		t.Fatalf("个人 PSK 账号凭据不对：%+v", got)
	}

	// 老账号没有个人 PSK：回落到全局兼容 PSK，并说明来源。
	rec = call(t, a.handleUserSub, http.MethodGet, "/api/users/legacy/credentials", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	got = userCredentials{}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是 JSON：%v body=%s", err, rec.Body.String())
	}
	if got.Password != "secretpw2" || got.L2TPPSK != "globalpsk123" || got.L2TPPSKSource != "global" {
		t.Fatalf("老账号凭据不对：%+v", got)
	}

	// 两次读取各留一条审计，且审计里不许带秘密本身。
	events := auditEvents(a)
	if len(events) != 2 {
		t.Fatalf("审计事件数 = %d，want 2：%+v", len(events), events)
	}
	assertAuditClean(t, events)

	// 全局 PSK 也没有时，来源是 none。
	a.State.L2TPPSK = ""
	rec = call(t, a.handleUserSub, http.MethodGet, "/api/users/legacy/credentials", "")
	got = userCredentials{}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是 JSON：%v body=%s", err, rec.Body.String())
	}
	if got.L2TPPSK != "" || got.L2TPPSKSource != "none" {
		t.Fatalf("无 PSK 时来源应为 none：%+v", got)
	}

	assertErr(t, call(t, a.handleUserSub, http.MethodGet, "/api/users/ghost/credentials", ""), http.StatusNotFound, "user.not_found")
	rec = call(t, a.handleUserSub, http.MethodPost, "/api/users/full/credentials", `{}`)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("POST credentials：status = %d Allow = %q，want 405 + GET", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestStatusAndSettingsOmitGlobalPSK(t *testing.T) {
	a := newRedactionApp(t)
	cases := []struct {
		name string
		h    http.HandlerFunc
	}{
		{"/api/status", a.handleStatus},
		{"/api/settings", a.handleSettings},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := call(t, c.h, http.MethodGet, c.name, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if strings.Contains(body, "globalpsk123") {
				t.Fatalf("%s 仍然下发全局 PSK：%s", c.name, body)
			}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatalf("响应不是 JSON：%v body=%s", err, body)
			}
			if _, ok := raw["l2tp_psk"]; ok {
				t.Fatalf("%s 仍然带 l2tp_psk 字段", c.name)
			}
		})
	}
}

func TestSettingsPSKEndpoint(t *testing.T) {
	a := newRedactionApp(t)
	rec := call(t, a.handleSettingsPSK, http.MethodGet, "/api/settings/l2tp-psk", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		L2TPPSK string `json:"l2tp_psk"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("响应不是 JSON：%v body=%s", err, rec.Body.String())
	}
	if payload.L2TPPSK != "globalpsk123" {
		t.Fatalf("l2tp_psk = %q，want globalpsk123", payload.L2TPPSK)
	}
	events := auditEvents(a)
	if len(events) != 1 {
		t.Fatalf("审计事件数 = %d，want 1：%+v", len(events), events)
	}
	assertAuditClean(t, events)

	rec = call(t, a.handleSettingsPSK, http.MethodPost, "/api/settings/l2tp-psk", `{}`)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("POST l2tp-psk：status = %d Allow = %q，want 405 + GET", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestSensitiveGetsAreAudited(t *testing.T) {
	a := newRedactionApp(t)

	// authinfo 成功 → 一条审计。
	rec := call(t, a.handleUserSub, http.MethodGet, "/api/users/solo/authinfo", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("authinfo status = %d body=%s", rec.Code, rec.Body.String())
	}
	if n := len(auditEvents(a)); n != 1 {
		t.Fatalf("authinfo 之后审计事件数 = %d，want 1", n)
	}
	assertAuditClean(t, auditEvents(a))

	// 未开通的协议被拒绝：不导出，也就不该留审计。
	rec = call(t, a.handleUserSub, http.MethodGet, "/api/users/solo/openvpn", "")
	assertErr(t, rec, http.StatusForbidden, "user.service_disabled")
	if n := len(auditEvents(a)); n != 1 {
		t.Fatalf("被拒绝的请求不该写审计：事件数 = %d，want 1", n)
	}
}

func TestAuditCategorySurvivesAndFilters(t *testing.T) {
	if got := normalizeEventCategory("audit"); got != "audit" {
		t.Fatalf("normalizeEventCategory(audit) = %q，want audit", got)
	}
	a := newRedactionApp(t)
	call(t, a.handleUserSub, http.MethodGet, "/api/users/full/credentials", "")
	rec := call(t, a.handleEvents, http.MethodGet, "/api/events?category=audit", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Events []Event `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("响应不是 JSON：%v body=%s", err, rec.Body.String())
	}
	if len(payload.Events) != 1 || payload.Events[0].Category != "audit" {
		t.Fatalf("按 audit 过滤应只剩一条审计事件：%+v", payload.Events)
	}
}

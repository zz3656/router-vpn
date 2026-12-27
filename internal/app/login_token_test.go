package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/auth"
	"router-vpn/internal/throttle"
)

type loginTokenCreated struct {
	Token      string `json:"token"`
	ExpiresAt  string `json:"expires_at"`
	TTLSeconds int    `json:"ttl_seconds"`
}

func loginTokenRequest(t *testing.T, h http.HandlerFunc, method, body, sessionToken, csrf string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, "/api/auth/login-token", nil)
	} else {
		r = httptest.NewRequest(method, "/api/auth/login-token", strings.NewReader(body))
	}
	r.RemoteAddr = "192.0.2.10:34567"
	if sessionToken != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: sessionToken})
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	rec := httptest.NewRecorder()
	h(rec, r)
	return rec
}

func createLoginToken(t *testing.T, h http.HandlerFunc, sessionToken, csrf, password string) loginTokenCreated {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"password": password})
	rec := loginTokenRequest(t, h, http.MethodPost, string(body), sessionToken, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("生成单次登录令牌失败: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out loginTokenCreated
	decodeData(t, rec, &out)
	return out
}

func assertSessionCookie(t *testing.T, rec *httptest.ResponseRecorder, wantNonEmpty bool) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name != sessionCookie {
			continue
		}
		if wantNonEmpty && c.Value == "" {
			t.Fatal("rv_session cookie is empty")
		}
		if !c.HttpOnly || c.Path != "/" || c.SameSite != http.SameSiteLaxMode || c.MaxAge != int(adminSessionTTL/time.Second) {
			t.Fatalf("unexpected session cookie flags: %+v", c)
		}
		return c.Value
	}
	t.Fatalf("response missing %s cookie", sessionCookie)
	return ""
}

func TestLoginTokenLifecycle(t *testing.T) {
	a := newContractApp(t)
	defer a.flushEventsNow()
	a.limiter = throttle.NewLimiter("")
	totpTestAddSession(a, "tok1", "csrf1")

	create := a.withSession(a.handleLoginTokenCreate)
	consume := a.handleLoginTokenConsume

	// 生成端点：方法、CSRF、坏 JSON、错误密码。
	assertErr(t, loginTokenRequest(t, create, http.MethodGet, "", "tok1", ""), http.StatusMethodNotAllowed, "method_not_allowed")
	assertErr(t, loginTokenRequest(t, create, http.MethodPost, `{"password":"pass1234"}`, "tok1", ""), http.StatusForbidden, "auth.csrf")
	assertErr(t, loginTokenRequest(t, create, http.MethodPost, `{`, "tok1", "csrf1"), http.StatusBadRequest, "bad_json")
	assertErr(t, loginTokenRequest(t, create, http.MethodPost, `{"password":"wrong"}`, "tok1", "csrf1"), http.StatusBadRequest, "auth.wrong_password")
	a.mu.Lock()
	if a.loginTokenHash != "" {
		t.Fatal("密码错误不应留下单次登录令牌")
	}
	a.mu.Unlock()

	// 正常生成：不落盘、事件不含明文令牌、只保存摘要。
	body, _ := json.Marshal(map[string]string{"password": "pass1234"})
	rec := loginTokenRequest(t, create, http.MethodPost, string(body), "tok1", "csrf1")
	if rec.Code != http.StatusOK {
		t.Fatalf("生成令牌 status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var first loginTokenCreated
	decodeData(t, rec, &first)
	if len(first.Token) < 32 || first.TTLSeconds != int(loginTokenTTL/time.Second) {
		t.Fatalf("unexpected token response: %+v", first)
	}
	exp, err := time.Parse(time.RFC3339, first.ExpiresAt)
	if err != nil || exp.Before(time.Now().Add(loginTokenTTL-time.Minute)) || exp.After(time.Now().Add(loginTokenTTL+time.Minute)) {
		t.Fatalf("expires_at = %q (%v)", first.ExpiresAt, err)
	}
	a.mu.Lock()
	storedHash := a.loginTokenHash
	eventsDump := fmt.Sprintf("%+v", a.events)
	a.mu.Unlock()
	if storedHash != loginTokenDigest(first.Token) || storedHash == first.Token {
		t.Fatal("服务端应只保存令牌的 SHA-256 摘要")
	}
	if strings.Contains(eventsDump, first.Token) {
		t.Fatal("事件日志不得包含单次登录令牌明文")
	}
	if raw, err := os.ReadFile(statePath); err == nil && strings.Contains(string(raw), first.Token) {
		t.Fatal("state.json 不得包含单次登录令牌")
	}

	// 重新生成会覆盖旧令牌。
	second := createLoginToken(t, create, "tok1", "csrf1", "pass1234")
	if second.Token == first.Token {
		t.Fatal("重新生成的令牌不应与旧令牌相同")
	}
	bad1, _ := json.Marshal(map[string]string{"token": first.Token})
	assertErr(t, loginTokenRequest(t, consume, http.MethodPost, string(bad1), "", ""), http.StatusUnauthorized, "auth.invalid_token")
	good, _ := json.Marshal(map[string]string{"token": second.Token})
	okRec := loginTokenRequest(t, consume, http.MethodPost, string(good), "", "")
	if okRec.Code != http.StatusOK {
		t.Fatalf("兑换令牌 status=%d body=%s", okRec.Code, okRec.Body.String())
	}
	if got := okRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("兑换令牌 Cache-Control = %q, want no-store", got)
	}
	var loginData struct {
		User           string `json:"user"`
		CSRF           string `json:"csrf"`
		SetupCompleted bool   `json:"setup_completed"`
	}
	decodeData(t, okRec, &loginData)
	if loginData.User != "admin" || loginData.CSRF == "" || !loginData.SetupCompleted {
		t.Fatalf("token login data = %+v", loginData)
	}
	newToken := assertSessionCookie(t, okRec, true)
	a.mu.Lock()
	_, sessionExists := a.sessions[newToken]
	tokenCleared := a.loginTokenHash == ""
	eventsDump = fmt.Sprintf("%+v", a.events)
	a.mu.Unlock()
	if !sessionExists || !tokenCleared {
		t.Fatalf("sessionExists=%t tokenCleared=%t", sessionExists, tokenCleared)
	}
	if strings.Contains(eventsDump, second.Token) {
		t.Fatal("事件日志不得包含单次登录令牌明文")
	}

	// 单次使用：同一令牌第二次兑换失败。
	assertErr(t, loginTokenRequest(t, consume, http.MethodPost, string(good), "", ""), http.StatusUnauthorized, "auth.invalid_token")

	// 端点方法与坏 JSON 校验。
	assertErr(t, loginTokenRequest(t, consume, http.MethodGet, "", "", ""), http.StatusMethodNotAllowed, "method_not_allowed")
	assertErr(t, loginTokenRequest(t, consume, http.MethodPost, `{`, "", ""), http.StatusBadRequest, "bad_json")
}

func TestLoginTokenExpiryAndRevocations(t *testing.T) {
	a := newContractApp(t)
	defer a.flushEventsNow()
	a.limiter = throttle.NewLimiter("")
	totpTestAddSession(a, "tok1", "csrf1")
	create := a.withSession(a.handleLoginTokenCreate)
	consume := a.handleLoginTokenConsume

	// 过期令牌被拒绝并清理。
	expired := createLoginToken(t, create, "tok1", "csrf1", "pass1234")
	a.mu.Lock()
	a.loginTokenExp = time.Now().Add(-time.Second)
	a.mu.Unlock()
	body, _ := json.Marshal(map[string]string{"token": expired.Token})
	assertErr(t, loginTokenRequest(t, consume, http.MethodPost, string(body), "", ""), http.StatusUnauthorized, "auth.invalid_token")
	a.mu.Lock()
	if a.loginTokenHash != "" {
		t.Fatal("过期令牌应被清理")
	}
	a.mu.Unlock()

	// 退出登录作废待使用的令牌。
	pending := createLoginToken(t, create, "tok1", "csrf1", "pass1234")
	logout := a.withSession(a.handleLogout)
	if rec := loginTokenRequest(t, logout, http.MethodPost, "", "tok1", "csrf1"); rec.Code != http.StatusOK {
		t.Fatalf("logout status=%d body=%s", rec.Code, rec.Body.String())
	}
	body, _ = json.Marshal(map[string]string{"token": pending.Token})
	assertErr(t, loginTokenRequest(t, consume, http.MethodPost, string(body), "", ""), http.StatusUnauthorized, "auth.invalid_token")

	// 修改密码作废待使用的令牌。
	totpTestAddSession(a, "tok1", "csrf1")
	pending = createLoginToken(t, create, "tok1", "csrf1", "pass1234")
	changePw := a.withSession(a.handleAdminPassword)
	pwBody := `{"old_password":"pass1234","new_password":"pass5678"}`
	if rec := loginTokenRequest(t, changePw, http.MethodPost, pwBody, "tok1", "csrf1"); rec.Code != http.StatusOK {
		t.Fatalf("change password status=%d body=%s", rec.Code, rec.Body.String())
	}
	body, _ = json.Marshal(map[string]string{"token": pending.Token})
	assertErr(t, loginTokenRequest(t, consume, http.MethodPost, string(body), "", ""), http.StatusUnauthorized, "auth.invalid_token")

	// 修改用户名作废待使用的令牌。
	pending = createLoginToken(t, create, "tok1", "csrf1", "pass5678")
	changeUser := a.withSession(a.handleAdminUsername)
	userBody := `{"username":"rootadmin","password":"pass5678"}`
	if rec := loginTokenRequest(t, changeUser, http.MethodPost, userBody, "tok1", "csrf1"); rec.Code != http.StatusOK {
		t.Fatalf("change username status=%d body=%s", rec.Code, rec.Body.String())
	}
	body, _ = json.Marshal(map[string]string{"token": pending.Token})
	assertErr(t, loginTokenRequest(t, consume, http.MethodPost, string(body), "", ""), http.StatusUnauthorized, "auth.invalid_token")
}

func TestLoginTokenRateLimit(t *testing.T) {
	a := newContractApp(t)
	defer a.flushEventsNow()
	a.limiter = throttle.NewLimiter("")
	consume := a.handleLoginTokenConsume
	body := `{"token":"not-a-valid-token"}`
	for i := 1; i <= throttle.LoginFailureLimit; i++ {
		rec := loginTokenRequest(t, consume, http.MethodPost, body, "", "")
		if i < throttle.LoginFailureLimit {
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d status=%d want 401 body=%s", i, rec.Code, rec.Body.String())
			}
			continue
		}
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("attempt %d status=%d want 429 body=%s", i, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") == "" {
			t.Fatal("429 response missing Retry-After")
		}
	}
	rec := loginTokenRequest(t, consume, http.MethodPost, body, "", "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("locked attempt status=%d want 429 body=%s", rec.Code, rec.Body.String())
	}
	// 令牌限速不能把普通密码登录的 IP 维度一起锁住。
	if allowed, _ := a.loginLimits().Allow(throttle.IPKey("192.0.2.10"), time.Now()); !allowed {
		t.Fatal("令牌失败不应锁住密码登录的 IP 维度")
	}
}

func TestLoginTokenInvalidatedByTOTPChanges(t *testing.T) {
	a := newContractApp(t)
	defer a.flushEventsNow()
	a.limiter = throttle.NewLimiter("")
	totpTestAddSession(a, "tok1", "csrf1")
	create := a.withSession(a.handleLoginTokenCreate)
	setup := a.withSession(a.handleTOTPSetup)
	enable := a.withSession(a.handleTOTPEnable)
	disable := a.withSession(a.handleTOTPDisable)

	createLoginToken(t, create, "tok1", "csrf1", "pass1234")
	rec := totpTestDo(t, setup, http.MethodPost, `{"password":"pass1234"}`, "tok1", "csrf1")
	if rec.Code != http.StatusOK {
		t.Fatalf("totp setup status=%d body=%s", rec.Code, rec.Body.String())
	}
	var setupData struct {
		Secret string `json:"secret"`
	}
	decodeData(t, rec, &setupData)
	step := time.Now().Unix() / 30
	code, err := auth.CodeAt(setupData.Secret, step)
	if err != nil {
		t.Fatal(err)
	}
	rec = totpTestDo(t, enable, http.MethodPost, fmt.Sprintf(`{"code":%q}`, code), "tok1", "csrf1")
	if rec.Code != http.StatusOK {
		t.Fatalf("totp enable status=%d body=%s", rec.Code, rec.Body.String())
	}
	a.mu.Lock()
	clearedOnEnable := a.loginTokenHash == ""
	a.mu.Unlock()
	if !clearedOnEnable {
		t.Fatal("开启 2FA 后应作废待使用的单次登录令牌")
	}

	createLoginToken(t, create, "tok1", "csrf1", "pass1234")
	rec = totpTestDo(t, disable, http.MethodPost, fmt.Sprintf(`{"password":"pass1234","code":%q}`, code), "tok1", "csrf1")
	if rec.Code != http.StatusOK {
		t.Fatalf("totp disable status=%d body=%s", rec.Code, rec.Body.String())
	}
	a.mu.Lock()
	clearedOnDisable := a.loginTokenHash == ""
	a.mu.Unlock()
	if !clearedOnDisable {
		t.Fatal("关闭 2FA 后应作废待使用的单次登录令牌")
	}
}

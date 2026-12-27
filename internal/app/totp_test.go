package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"router-vpn/internal/auth"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/domain"
)

func totpTestSecret(t *testing.T) string {
	t.Helper()
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("auth.GenerateTOTPSecret: %v", err)
	}
	return secret
}

// totpTestWrongCode 返回一个在当前 ±1 步窗口内肯定不会碰巧命中的 6 位码。
func totpTestWrongCode(secret string, now time.Time) string {
	step := now.Unix() / 30
	candidate := "000000"
	for i := 0; i < 10; i++ {
		clash := false
		for d := int64(-1); d <= 1; d++ {
			if c, err := auth.CodeAt(secret, step+d); err == nil && c == candidate {
				clash = true
				break
			}
		}
		if !clash {
			return candidate
		}
		candidate = fmt.Sprintf("%06d", i+1)
	}
	return candidate
}

func totpTestDo(t *testing.T, h http.HandlerFunc, method, body, token, csrf string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, "/api/auth/totp", nil)
	} else {
		r = httptest.NewRequest(method, "/api/auth/totp", strings.NewReader(body))
	}
	if token != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	rec := httptest.NewRecorder()
	h(rec, r)
	return rec
}

func totpTestAddSession(a *App, token, csrf string) {
	a.mu.Lock()
	if a.sessions == nil {
		a.sessions = make(map[string]*adminSession)
	}
	a.sessions[token] = &adminSession{Token: token, Username: "admin", CSRF: csrf, Expires: time.Now().Add(time.Hour)}
	a.mu.Unlock()
}

// TestTOTPRFC6238Vectors 用 RFC 6238 附录 B 的 SHA1 测试向量校验 8 位 HOTP/TOTP
// 截断算法，同时确认 6 位码取的是同一个动态截断值模 10^6。
func TestTOTPEnableFlow(t *testing.T) {
	a := newContractApp(t)
	defer a.flushEventsNow()
	totpTestAddSession(a, "tok1", "csrf1")
	totpTestAddSession(a, "tok2", "csrf2")

	setup := a.withSession(a.handleTOTPSetup)
	enable := a.withSession(a.handleTOTPEnable)

	// 方法限制、CSRF 与错误密码。
	assertErr(t, totpTestDo(t, setup, http.MethodGet, "", "tok1", ""), http.StatusMethodNotAllowed, "method_not_allowed")
	assertErr(t, totpTestDo(t, setup, http.MethodPost, `{"password":"pass1234"}`, "tok1", ""), http.StatusForbidden, "auth.csrf")
	assertErr(t, totpTestDo(t, setup, http.MethodPost, `{"password":"wrong"}`, "tok1", "csrf1"), http.StatusBadRequest, "auth.wrong_password")
	assertErr(t, totpTestDo(t, setup, http.MethodPost, `{`, "tok1", "csrf1"), http.StatusBadRequest, "bad_json")

	rec := totpTestDo(t, setup, http.MethodPost, `{"password":"pass1234"}`, "tok1", "csrf1")
	if rec.Code != http.StatusOK {
		t.Fatalf("setup status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("setup Cache-Control = %q, want no-store", got)
	}
	var setupData struct {
		Secret     string `json:"secret"`
		OTPAuthURI string `json:"otpauth_uri"`
		Account    string `json:"account"`
		Issuer     string `json:"issuer"`
		Period     int    `json:"period"`
		Digits     int    `json:"digits"`
	}
	decodeData(t, rec, &setupData)
	if setupData.Secret == "" || !strings.Contains(setupData.OTPAuthURI, "secret="+setupData.Secret) ||
		setupData.Account != "admin" || setupData.Issuer != "RouterVPN" || setupData.Period != 30 || setupData.Digits != 6 {
		t.Fatalf("setup data = %+v", setupData)
	}

	// 绑定密钥只存在内存里，事件日志不得泄露。
	a.mu.Lock()
	pendingSecret := a.totpPendingSecret
	eventsDump := fmt.Sprintf("%+v", a.events)
	a.mu.Unlock()
	if pendingSecret != setupData.Secret {
		t.Fatalf("pending secret = %q, want %q", pendingSecret, setupData.Secret)
	}
	if strings.Contains(eventsDump, setupData.Secret) {
		t.Fatal("事件日志不应包含 TOTP secret")
	}

	// 其它会话不能完成绑定，也不应清掉真正绑定会话的 pending。
	wrongCode := totpTestWrongCode(pendingSecret, time.Now())
	assertErr(t, totpTestDo(t, enable, http.MethodPost, fmt.Sprintf(`{"code":%q}`, wrongCode), "tok2", "csrf2"),
		http.StatusConflict, "auth.totp_setup_expired")

	// 连续 4 次错误码仍保留 pending，第 5 次后作废。
	for i := 0; i < totpPendingMaxFailures-1; i++ {
		assertErr(t, totpTestDo(t, enable, http.MethodPost, fmt.Sprintf(`{"code":%q}`, wrongCode), "tok1", "csrf1"),
			http.StatusBadRequest, "auth.invalid_totp")
	}
	a.mu.Lock()
	if a.totpPendingSecret == "" {
		a.mu.Unlock()
		t.Fatal("未达到上限前不应清掉 pending")
	}
	a.mu.Unlock()
	assertErr(t, totpTestDo(t, enable, http.MethodPost, fmt.Sprintf(`{"code":%q}`, wrongCode), "tok1", "csrf1"),
		http.StatusBadRequest, "auth.totp_setup_failed")
	a.mu.Lock()
	if a.totpPendingSecret != "" {
		a.mu.Unlock()
		t.Fatal("错误次数达到上限后 pending 应清空")
	}
	a.mu.Unlock()
	assertErr(t, totpTestDo(t, enable, http.MethodPost, fmt.Sprintf(`{"code":%q}`, wrongCode), "tok1", "csrf1"),
		http.StatusConflict, "auth.totp_setup_expired")

	// 重新生成并成功开启。
	rec = totpTestDo(t, setup, http.MethodPost, `{"password":"pass1234"}`, "tok1", "csrf1")
	if rec.Code != http.StatusOK {
		t.Fatalf("second setup status = %d body=%s", rec.Code, rec.Body.String())
	}
	setupData = struct {
		Secret     string `json:"secret"`
		OTPAuthURI string `json:"otpauth_uri"`
		Account    string `json:"account"`
		Issuer     string `json:"issuer"`
		Period     int    `json:"period"`
		Digits     int    `json:"digits"`
	}{}
	decodeData(t, rec, &setupData)
	code, err := auth.CodeAt(setupData.Secret, time.Now().Unix()/30)
	if err != nil {
		t.Fatal(err)
	}
	rec = totpTestDo(t, enable, http.MethodPost, fmt.Sprintf(`{"code":%q}`, code), "tok1", "csrf1")
	if rec.Code != http.StatusOK {
		t.Fatalf("enable status = %d body=%s", rec.Code, rec.Body.String())
	}
	var enableData struct {
		OK          bool `json:"ok"`
		TOTPEnabled bool `json:"totp_enabled"`
	}
	decodeData(t, rec, &enableData)
	if !enableData.OK || !enableData.TOTPEnabled {
		t.Fatalf("enable data = %+v", enableData)
	}
	// 状态已落盘且可以解密读回。
	plain, err := decodeStateFile()
	if err != nil {
		t.Fatalf("decodeStateFile: %v", err)
	}
	var st domain.State
	if err := json.Unmarshal(plain, &st); err != nil {
		t.Fatal(err)
	}
	if st.AdminTOTPSecret != setupData.Secret || st.AdminTOTPLastStep <= 0 {
		t.Fatalf("state 未保存 TOTP：secretMatch=%v lastStep=%d", st.AdminTOTPSecret == setupData.Secret, st.AdminTOTPLastStep)
	}
	// 其它会话被踢出，当前会话保留。
	a.mu.Lock()
	_, hasCurrent := a.sessions["tok1"]
	_, hasOther := a.sessions["tok2"]
	eventsDump = fmt.Sprintf("%+v", a.events)
	a.mu.Unlock()
	if !hasCurrent || hasOther {
		t.Fatalf("sessions current=%v other=%v，want current 保留、other 踢出", hasCurrent, hasOther)
	}
	if strings.Contains(eventsDump, setupData.Secret) {
		t.Fatal("开启后事件日志仍不应包含 TOTP secret")
	}
	// /api/status 暴露 totp_enabled 供设置页渲染。
	rec = call(t, a.handleStatus, http.MethodGet, "/api/status", "")
	var status map[string]interface{}
	decodeData(t, rec, &status)
	if status["totp_enabled"] != true {
		t.Fatalf("status.totp_enabled = %v，want true", status["totp_enabled"])
	}
	// 已开启后不能重复绑定。
	assertErr(t, totpTestDo(t, setup, http.MethodPost, `{"password":"pass1234"}`, "tok1", "csrf1"),
		http.StatusConflict, "auth.totp_already_enabled")
}

func TestTOTPDisableFlow(t *testing.T) {
	a := newContractApp(t)
	defer a.flushEventsNow()
	secret := totpTestSecret(t)
	step := time.Now().Unix() / 30
	code, err := auth.CodeAt(secret, step)
	if err != nil {
		t.Fatal(err)
	}
	a.State.AdminTOTPSecret = secret
	a.State.AdminTOTPLastStep = step // 模拟刚用当前验证码登录过
	totpTestAddSession(a, "tok1", "csrf1")
	totpTestAddSession(a, "tok2", "csrf2")
	disable := a.withSession(a.handleTOTPDisable)

	wrongCode := totpTestWrongCode(secret, time.Now())
	assertErr(t, totpTestDo(t, disable, http.MethodGet, "", "tok1", ""), http.StatusMethodNotAllowed, "method_not_allowed")
	assertErr(t, totpTestDo(t, disable, http.MethodPost, `{"password":"wrong","code":"`+code+`"}`, "tok1", "csrf1"),
		http.StatusBadRequest, "auth.wrong_password")
	assertErr(t, totpTestDo(t, disable, http.MethodPost, `{"password":"pass1234","code":"`+wrongCode+`"}`, "tok1", "csrf1"),
		http.StatusBadRequest, "auth.invalid_totp")

	// 允许使用刚登录过的当前验证码（仍必须同时验证密码）。
	rec := totpTestDo(t, disable, http.MethodPost, `{"password":"pass1234","code":"`+code+`"}`, "tok1", "csrf1")
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d body=%s", rec.Code, rec.Body.String())
	}
	var data struct {
		OK          bool `json:"ok"`
		TOTPEnabled bool `json:"totp_enabled"`
	}
	decodeData(t, rec, &data)
	if !data.OK || data.TOTPEnabled {
		t.Fatalf("disable data = %+v", data)
	}
	a.mu.Lock()
	_, hasCurrent := a.sessions["tok1"]
	_, hasOther := a.sessions["tok2"]
	a.mu.Unlock()
	if !hasCurrent || hasOther {
		t.Fatalf("sessions current=%v other=%v，want current 保留、other 踢出", hasCurrent, hasOther)
	}
	plain, err := decodeStateFile()
	if err != nil {
		t.Fatal(err)
	}
	var st domain.State
	if err := json.Unmarshal(plain, &st); err != nil {
		t.Fatal(err)
	}
	if st.AdminTOTPSecret != "" || st.AdminTOTPLastStep != 0 {
		t.Fatalf("关闭后 state 仍残留 TOTP：%+v", st)
	}
	assertErr(t, totpTestDo(t, disable, http.MethodPost, `{"password":"pass1234","code":"`+code+`"}`, "tok1", "csrf1"),
		http.StatusConflict, "auth.totp_not_enabled")
}

func TestLoginWithTOTP(t *testing.T) {
	oldLock := loginLockPath
	loginLockPath = filepath.Join(t.TempDir(), "login-lock.json")
	defer func() { loginLockPath = oldLock }()

	a := newContractApp(t)
	defer a.flushEventsNow()
	secret := totpTestSecret(t)
	step := time.Now().Unix() / 30
	a.State.AdminTOTPSecret = secret
	a.State.AdminTOTPLastStep = 0
	if err := a.saveLocked(); err != nil {
		t.Fatal(err)
	}
	body := func(extra string) string {
		return `{"username":"admin","password":"pass1234"` + extra + `}`
	}
	// 缺验证码：401 totp_required，不计失败、不建会话。
	assertErr(t, call(t, a.handleLogin, http.MethodPost, "/api/auth/login", body("")),
		http.StatusUnauthorized, "auth.totp_required")
	assertErr(t, call(t, a.handleLogin, http.MethodPost, "/api/auth/login", body(`,"totp_code":"  "`)),
		http.StatusUnauthorized, "auth.totp_required")
	a.mu.Lock()
	if len(a.sessions) != 0 || a.State.AdminTOTPLastStep != 0 {
		a.mu.Unlock()
		t.Fatalf("缺验证码不应创建会话或推进 lastStep：sessions=%d last=%d", len(a.sessions), a.State.AdminTOTPLastStep)
	}
	a.mu.Unlock()

	// 错误验证码：401 invalid_totp，计失败次数。
	wrongCode := totpTestWrongCode(secret, time.Now())
	assertErr(t, call(t, a.handleLogin, http.MethodPost, "/api/auth/login", body(fmt.Sprintf(`,"totp_code":%q`, wrongCode))),
		http.StatusUnauthorized, "auth.invalid_totp")

	// 正确验证码：登录成功、落盘 lastStep。
	code, err := auth.CodeAt(secret, step)
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, a.handleLogin, http.MethodPost, "/api/auth/login", body(fmt.Sprintf(`,"totp_code":%q`, code)))
	if rec.Code != http.StatusOK {
		t.Fatalf("login with totp status = %d body=%s", rec.Code, rec.Body.String())
	}
	var loginData struct {
		User string `json:"user"`
		CSRF string `json:"csrf"`
	}
	decodeData(t, rec, &loginData)
	if loginData.User != "admin" || loginData.CSRF == "" {
		t.Fatalf("login data = %+v", loginData)
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Fatal("登录成功应设置会话 cookie")
	}
	a.mu.Lock()
	last := a.State.AdminTOTPLastStep
	a.mu.Unlock()
	if last != step {
		t.Fatalf("lastStep = %d, want %d", last, step)
	}
	plain, err := decodeStateFile()
	if err != nil {
		t.Fatal(err)
	}
	var st domain.State
	if err := json.Unmarshal(plain, &st); err != nil {
		t.Fatal(err)
	}
	if st.AdminTOTPLastStep != step {
		t.Fatalf("lastStep 未落盘：%d", st.AdminTOTPLastStep)
	}

	// 同一验证码重放必须失败。
	assertErr(t, call(t, a.handleLogin, http.MethodPost, "/api/auth/login", body(fmt.Sprintf(`,"totp_code":%q`, code))),
		http.StatusUnauthorized, "auth.invalid_totp")

	// 下一步的新验证码可以登录（验证 ±1 窗口与 lastStep 推进）。
	nextCode, err := auth.CodeAt(secret, step+1)
	if err != nil {
		t.Fatal(err)
	}
	rec = call(t, a.handleLogin, http.MethodPost, "/api/auth/login", body(fmt.Sprintf(`,"totp_code":%q`, nextCode)))
	if rec.Code != http.StatusOK {
		t.Fatalf("next step login status = %d body=%s", rec.Code, rec.Body.String())
	}
	a.mu.Lock()
	if a.State.AdminTOTPLastStep != step+1 {
		a.mu.Unlock()
		t.Fatalf("lastStep = %d, want %d", a.State.AdminTOTPLastStep, step+1)
	}
	a.mu.Unlock()
}

func TestResetAdminTOTP(t *testing.T) {
	dir := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath, eventsPath = filepath.Join(dir, "state.json"), filepath.Join(dir, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()

	a := &App{State: domain.State{
		Schema: 11, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("old-pass-123"),
		SetupDone: true, AdminTOTPSecret: totpTestSecret(t), AdminTOTPLastStep: 12345,
	}}
	if err := a.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if err := resetAdminTOTP(); err != nil {
		t.Fatalf("resetAdminTOTP: %v", err)
	}
	plain, err := decodeStateFile()
	if err != nil {
		t.Fatal(err)
	}
	var st domain.State
	if err := json.Unmarshal(plain, &st); err != nil {
		t.Fatal(err)
	}
	if st.AdminTOTPSecret != "" || st.AdminTOTPLastStep != 0 {
		t.Fatalf("resetAdminTOTP 未清空字段：%+v", st)
	}
	if !adminPasswordMatches(st, "old-pass-123") {
		t.Fatal("resetAdminTOTP 不应改动管理员密码")
	}
	if err := resetAdminTOTP(); err == nil {
		t.Fatal("未开启两步验证时 resetAdminTOTP 应报错")
	}
}

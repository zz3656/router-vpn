package auth

import (
	"encoding/base32"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestTOTPRFC6238Vectors 用 RFC 6238 附录 B 的 SHA1 测试向量校验 8 位 HOTP/TOTP
// 截断算法，同时确认 6 位码取的是同一个动态截断值模 10^6。
func TestTOTPRFC6238Vectors(t *testing.T) {
	key := []byte("12345678901234567890")
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(key)
	if secret != "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" {
		t.Fatalf("RFC 6238 SHA1 secret = %q", secret)
	}
	// 使用 RFC 6238 附录 B 的 SHA1 列（8 位）。
	rfc := []struct {
		unix int64
		want string
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
		{20000000000, "65353130"},
	}
	for _, v := range rfc {
		counter := uint64(v.unix / Period)
		got, err := hotpCodeDigits(key, counter, 8)
		if err != nil {
			t.Fatalf("hotpCodeDigits(%d): %v", v.unix, err)
		}
		if got != v.want {
			t.Errorf("TOTP(%d) = %s, want %s", v.unix, got, v.want)
		}
	}
	got, err := CodeAt(secret, 1)
	if err != nil {
		t.Fatalf("CodeAt: %v", err)
	}
	if got != "287082" {
		t.Fatalf("6 位 TOTP(59s) = %q, want 287082", got)
	}
	// 用户手动输入带空格 / 连字符 / 尾部 padding / 小写，都应可校验。
	for _, candidate := range []string{secret, strings.ToLower(secret), secret + "=", "gezd gnbv gy3t qojq gezd gnbv gy3t qojq"} {
		if _, ok := VerifyTOTP(candidate, "287082", time.Unix(59, 0), 0); !ok {
			t.Errorf("secret %q 应能校验 287082", candidate)
		}
	}
}

func TestTOTPVerifyWindowAndReplay(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	const step = int64(1000)
	now := time.Unix(step*30+5, 0)

	codeAt := func(s int64) string {
		code, err := CodeAt(secret, s)
		if err != nil {
			t.Fatalf("CodeAt(%d): %v", s, err)
		}
		return code
	}
	if matched, ok := VerifyTOTP(secret, codeAt(step), now, 0); !ok || matched != step {
		t.Fatalf("当前步验证失败：matched=%d ok=%v", matched, ok)
	}
	if matched, ok := VerifyTOTP(secret, codeAt(step-1), now, 0); !ok || matched != step-1 {
		t.Fatalf("上一步应被接受：matched=%d ok=%v", matched, ok)
	}
	if matched, ok := VerifyTOTP(secret, codeAt(step+1), now, 0); !ok || matched != step+1 {
		t.Fatalf("下一步应被接受：matched=%d ok=%v", matched, ok)
	}
	if _, ok := VerifyTOTP(secret, codeAt(step-2), now, 0); ok {
		t.Fatal("±1 步窗口之外的验证码不应被接受")
	}
	// 防重放：matched <= lastStep 必须拒绝。
	if _, ok := VerifyTOTP(secret, codeAt(step), now, step); ok {
		t.Fatal("同一时间步的验证码不应被重放")
	}
	if _, ok := VerifyTOTP(secret, codeAt(step-1), now, step-1); ok {
		t.Fatal("已用过的更早时间步不应被接受")
	}
	if matched, ok := VerifyTOTP(secret, codeAt(step+1), now, step); !ok || matched != step+1 {
		t.Fatal("新的时间步应被接受")
	}
	// 输入格式容错与拒绝。
	if _, ok := VerifyTOTP(secret, " "+codeAt(step)[:3]+" "+codeAt(step)[3:]+" ", now, 0); !ok {
		t.Fatal("带空格的验证码应被接受")
	}
	if _, ok := VerifyTOTP(secret, "abc123", now, 0); ok {
		t.Fatal("非数字验证码应被拒绝")
	}
	if _, ok := VerifyTOTP(secret, "12345", now, 0); ok {
		t.Fatal("长度不足的验证码应被拒绝")
	}
	if _, ok := VerifyTOTP("not-base32-secret!", codeAt(step), now, 0); ok {
		t.Fatal("非法 secret 不应通过")
	}
}

func TestTOTPProvisioningURI(t *testing.T) {
	uri := ProvisioningURI("admin", "JBSWY3DPEHPK3PXP")
	u, err := url.Parse(uri)
	if err != nil {
		t.Fatalf("parse uri: %v", err)
	}
	if u.Scheme != "otpauth" || u.Host != "totp" {
		t.Fatalf("uri = %q", uri)
	}
	if u.Path != "/RouterVPN:admin" {
		t.Fatalf("path = %q, want /RouterVPN:admin", u.Path)
	}
	q := u.Query()
	if q.Get("secret") != "JBSWY3DPEHPK3PXP" || q.Get("issuer") != "RouterVPN" ||
		q.Get("algorithm") != "SHA1" || q.Get("digits") != "6" || q.Get("period") != "30" {
		t.Fatalf("query = %v", q)
	}
}

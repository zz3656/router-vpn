package auth

// totp.go：管理员两步验证的 TOTP 原语（RFC 6238 / RFC 4226）。
// 只使用标准库（HMAC-SHA1 + Base32），6 位验证码、30 秒步长、±1 步时钟容差；
// 同一时间步的重放由调用方记录的 lastStep 拒绝。

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	Issuer    = "RouterVPN"
	Digits    = 6
	Period    = 30 // 秒
	secretLen = 20 // 字节（160 位，RFC 4226 推荐）
)

var totpBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret 生成 20 字节随机密钥，编码为无 padding 的 Base32。
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, secretLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return totpBase32.EncodeToString(buf), nil
}

// normalizeTOTPSecret 容忍用户手动输入时带空格、连字符或尾随 '='。
func normalizeTOTPSecret(secret string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(secret)) {
		switch {
		case r == '=' || r == '-' || unicode.IsSpace(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func decodeTOTPSecret(secret string) ([]byte, error) {
	s := normalizeTOTPSecret(secret)
	if s == "" || len(s) > 128 {
		return nil, errors.New("invalid TOTP secret")
	}
	key, err := totpBase32.DecodeString(s)
	if err != nil || len(key) == 0 {
		return nil, errors.New("invalid TOTP secret")
	}
	return key, nil
}

// hotpCodeDigits 实现 RFC 4226 §5.3 的动态截断，digits 取 6-8。
func hotpCodeDigits(key []byte, counter uint64, digits int) (string, error) {
	if len(key) == 0 || digits < 6 || digits > 8 {
		return "", errors.New("invalid HOTP parameters")
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	if int(off)+4 > len(sum) {
		return "", errors.New("invalid HOTP offset")
	}
	bin := uint64(binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff)
	var mod uint64 = 1
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, bin%mod), nil
}

// CodeAt 返回指定时间步的 6 位验证码（测试与诊断用）。
func CodeAt(secret string, step int64) (string, error) {
	if step < 0 {
		return "", errors.New("negative TOTP step")
	}
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", err
	}
	return hotpCodeDigits(key, uint64(step), Digits)
}

// normalizeTOTPCode 去掉空格/连字符并校验为 6 位 ASCII 数字。
func normalizeTOTPCode(input string) string {
	if len(input) > 64 {
		return ""
	}
	var b strings.Builder
	for _, r := range strings.TrimSpace(input) {
		if unicode.IsSpace(r) || r == '-' {
			continue
		}
		if r < '0' || r > '9' {
			return ""
		}
		b.WriteRune(r)
	}
	s := b.String()
	if len(s) != Digits {
		return ""
	}
	return s
}

// VerifyTOTP 以 now 为中心校验前/当前/后共 3 个时间步，匹配步骤必须严格大于
// lastStep 才能通过（防重放）。调用方在需要允许复用时传入 lastStep-1。
func VerifyTOTP(secret, code string, now time.Time, lastStep int64) (int64, bool) {
	normalized := normalizeTOTPCode(code)
	if normalized == "" {
		return 0, false
	}
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return 0, false
	}
	step := now.Unix() / int64(Period)
	matched := int64(-1)
	for delta := int64(-1); delta <= 1; delta++ {
		candidate := step + delta
		if candidate < 0 {
			continue
		}
		expected, err := hotpCodeDigits(key, uint64(candidate), Digits)
		if err != nil {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(expected), []byte(normalized)) == 1 && candidate > matched {
			matched = candidate
		}
	}
	if matched < 0 || matched <= lastStep {
		return 0, false
	}
	return matched, true
}

// ProvisioningURI 生成身份验证器 App 可识别的 otpauth:// 绑定 URI。
func ProvisioningURI(account, secret string) string {
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", Issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", strconv.Itoa(Digits))
	q.Set("period", strconv.Itoa(Period))
	label := url.PathEscape(Issuer + ":" + account)
	return "otpauth://totp/" + label + "?" + q.Encode()
}

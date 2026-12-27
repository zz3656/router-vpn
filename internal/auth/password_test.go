package auth

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestPasswordHashFormatAndVerify(t *testing.T) {
	h1 := HashPassword("s3cret-pass")
	h2 := HashPassword("s3cret-pass")
	if !strings.HasPrefix(h1, "pbkdf2-sha256$210000$") || strings.Count(h1, "$") != 3 {
		t.Fatalf("hash format unexpected: %q", h1)
	}
	if h1 == h2 {
		t.Error("hashes of the same password must use different salts")
	}
	if !VerifyPassword("s3cret-pass", h1) || !VerifyPassword("s3cret-pass", h2) {
		t.Error("verify failed for matching password")
	}
	if VerifyPassword("wrong", h1) {
		t.Error("verify accepted a wrong password")
	}
	for _, bad := range []string{"", "plain", "sha256$aa", "md5$00$00", "sha256$zz$zz", "sha256$" + strings.Repeat("00", 16) + "$abcd"} {
		if VerifyPassword("s3cret-pass", bad) {
			t.Errorf("malformed stored hash %q should not verify", bad)
		}
	}
}

// The hash format produced by the reset-password helper must verify here.
func TestPasswordLegacyHashCompatible(t *testing.T) {
	const stored = "sha256$00112233445566778899aabbccddeeff$fed6a792c1801346dd9c85a197c75f22077a1f64657a0b870ef66cfd16c15e8a"
	if !VerifyPassword("resetpass99", stored) {
		t.Errorf("reset-password helper hash format not accepted: %s", stored)
	}
	if VerifyPassword("wrong", stored) {
		t.Error("legacy hash accepted wrong password")
	}
}

// PBKDF2-HMAC-SHA256 测试向量（RFC 7914 §11 / 常见参考实现）——自己实现的 KDF
// 必须与标准一致，否则所有已落盘的口令都会失效。
func TestPBKDF2SHA256Vectors(t *testing.T) {
	cases := []struct {
		pw, salt string
		iter     int
		want     string
	}{
		{"password", "salt", 1, "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"},
		{"password", "salt", 2, "ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43"},
		{"password", "salt", 4096, "c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a"},
		{"passwd", "salt", 1, "55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc"},
	}
	for _, c := range cases {
		got := hex.EncodeToString(pbkdf2SHA256([]byte(c.pw), []byte(c.salt), c.iter, 32))
		if got != c.want {
			t.Errorf("pbkdf2(%q,%q,%d) = %s, want %s", c.pw, c.salt, c.iter, got, c.want)
		}
	}
}

func TestPasswordNeedsUpgrade(t *testing.T) {
	if !PasswordNeedsUpgrade("sha256$00$00") {
		t.Error("legacy sha256 hash should need upgrade")
	}
	if !PasswordNeedsUpgrade("pbkdf2-sha256$1000$00$00") {
		t.Error("lower-iteration pbkdf2 hash should need upgrade")
	}
	if !PasswordNeedsUpgrade("") || !PasswordNeedsUpgrade("garbage") {
		t.Error("unknown format should need upgrade")
	}
	if PasswordNeedsUpgrade(HashPassword("ok-password")) {
		t.Error("fresh hash must not need upgrade")
	}
}

// 迭代次数越高校验越慢：上限保护（防止被塞一个 10 亿次迭代的哈希拖死登录）。
func TestPasswordVerifyRejectsAbsurdIterations(t *testing.T) {
	stored := "pbkdf2-sha256$9999999999$" + strings.Repeat("00", 16) + "$" + strings.Repeat("00", 32)
	if VerifyPassword("anything", stored) {
		t.Fatal("absurd iteration count must be rejected")
	}
}

package main

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"router-vpn/internal/domain"
)

func TestAdminPasswordHashHelpers(t *testing.T) {
	h1 := hashAdminPassword("s3cret-pass")
	h2 := hashAdminPassword("s3cret-pass")
	if !strings.HasPrefix(h1, "pbkdf2-sha256$210000$") || strings.Count(h1, "$") != 3 {
		t.Fatalf("hash format unexpected: %q", h1)
	}
	if h1 == h2 {
		t.Error("hashes of the same password must use different salts")
	}
	if !verifyAdminPasswordHash("s3cret-pass", h1) || !verifyAdminPasswordHash("s3cret-pass", h2) {
		t.Error("verify failed for matching password")
	}
	if verifyAdminPasswordHash("wrong", h1) {
		t.Error("verify accepted a wrong password")
	}
	for _, bad := range []string{"", "plain", "sha256$aa", "md5$00$00", "sha256$zz$zz", "sha256$" + strings.Repeat("00", 16) + "$abcd"} {
		if verifyAdminPasswordHash("s3cret-pass", bad) {
			t.Errorf("malformed stored hash %q should not verify", bad)
		}
	}
	st := domain.State{AdminPasswordHash: h1}
	if !adminPasswordMatches(st, "s3cret-pass") || adminPasswordMatches(st, "nope") {
		t.Error("adminPasswordMatches hash branch wrong")
	}
	// Phase 4c：不再接受明文回退，明文只在 normalizeState 里迁移。
	legacy := domain.State{AdminPassword: "legacy-plain"}
	if adminPasswordMatches(legacy, "legacy-plain") || adminPasswordMatches(legacy, "nope") {
		t.Error("adminPasswordMatches must not accept a plaintext password")
	}
	if adminPasswordMatches(domain.State{}, "") {
		t.Error("empty state must never match")
	}
	setAdminPassword(&st, "new-one")
	if st.AdminPassword != "" || !adminPasswordMatches(st, "new-one") || adminPasswordMatches(st, "s3cret-pass") {
		t.Errorf("setAdminPassword failed: %+v", st)
	}
}

func TestNormalizeStateHashesLegacyAdminPassword(t *testing.T) {
	st := domain.State{Schema: 10, AdminUser: "admin", AdminPassword: "OldPlainPass9", SetupDone: true}
	if !normalizeState(&st) {
		t.Fatal("expected migration to change the state")
	}
	if st.Schema != 11 {
		t.Fatalf("schema = %d, want 11", st.Schema)
	}
	if st.AdminPassword != "" {
		t.Errorf("plaintext password should be cleared, got %q", st.AdminPassword)
	}
	if st.AdminPasswordHash == "" || !adminPasswordMatches(st, "OldPlainPass9") || adminPasswordMatches(st, "wrong") {
		t.Errorf("hash not set or mismatched: %+v", st)
	}
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), "OldPlainPass9") {
		t.Error("serialized state must not contain the plaintext password")
	}
	if normalizeState(&st) {
		t.Error("second normalize should be stable")
	}
	// Hash-only state from schema 11 keeps its hash untouched.
	h := hashAdminPassword("keep-me")
	st2 := domain.State{Schema: 11, AdminUser: "admin", AdminPasswordHash: h, DNS: []string{"1.1.1.1"},
		OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820,
		OpenVPNPoolStart: "10.8.0.2", OpenVPNPoolEnd: "10.8.0.253",
		L2TPPoolStart: "10.77.0.2", L2TPPoolEnd: "10.77.0.254",
		WGPoolStart: "10.66.0.2", WGPoolEnd: "10.66.0.254"}
	if normalizeState(&st2) {
		t.Error("schema 11 state should not report changes")
	}
	if st2.AdminPasswordHash != h || !adminPasswordMatches(st2, "keep-me") {
		t.Error("existing hash must be preserved")
	}
}

// The hash format produced by the reset-password helper must verify here.
func TestAdminPasswordHashCompatibleWithResetScript(t *testing.T) {
	const stored = "sha256$00112233445566778899aabbccddeeff$fed6a792c1801346dd9c85a197c75f22077a1f64657a0b870ef66cfd16c15e8a"
	if !verifyAdminPasswordHash("resetpass99", stored) {
		t.Errorf("reset-password helper hash format not accepted: %s", stored)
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

func TestAdminPasswordNeedsUpgrade(t *testing.T) {
	if !adminPasswordNeedsUpgrade("sha256$00$00") {
		t.Error("legacy sha256 hash should need upgrade")
	}
	if !adminPasswordNeedsUpgrade("pbkdf2-sha256$1000$00$00") {
		t.Error("lower-iteration pbkdf2 hash should need upgrade")
	}
	if !adminPasswordNeedsUpgrade("") || !adminPasswordNeedsUpgrade("garbage") {
		t.Error("unknown format should need upgrade")
	}
	if adminPasswordNeedsUpgrade(hashAdminPassword("ok-password")) {
		t.Error("fresh hash must not need upgrade")
	}
}

// 迭代次数越高校验越慢：上限保护（防止被塞一个 10 亿次迭代的哈希拖死登录）。
func TestVerifyRejectsAbsurdIterations(t *testing.T) {
	stored := "pbkdf2-sha256$9999999999$" + strings.Repeat("00", 16) + "$" + strings.Repeat("00", 32)
	if verifyAdminPasswordHash("anything", stored) {
		t.Fatal("absurd iteration count must be rejected")
	}
}

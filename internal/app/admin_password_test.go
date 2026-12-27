package app

import (
	"encoding/json"
	"router-vpn/internal/auth"
	"strings"
	"testing"

	"router-vpn/internal/domain"
)

func TestAdminPasswordHashHelpers(t *testing.T) {
	h1 := auth.HashPassword("s3cret-pass")
	h2 := auth.HashPassword("s3cret-pass")
	if !strings.HasPrefix(h1, "pbkdf2-sha256$210000$") || strings.Count(h1, "$") != 3 {
		t.Fatalf("hash format unexpected: %q", h1)
	}
	if h1 == h2 {
		t.Error("hashes of the same password must use different salts")
	}
	if !auth.VerifyPassword("s3cret-pass", h1) || !auth.VerifyPassword("s3cret-pass", h2) {
		t.Error("verify failed for matching password")
	}
	if auth.VerifyPassword("wrong", h1) {
		t.Error("verify accepted a wrong password")
	}
	for _, bad := range []string{"", "plain", "sha256$aa", "md5$00$00", "sha256$zz$zz", "sha256$" + strings.Repeat("00", 16) + "$abcd"} {
		if auth.VerifyPassword("s3cret-pass", bad) {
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
	h := auth.HashPassword("keep-me")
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
// PBKDF2-HMAC-SHA256 测试向量（RFC 7914 §11 / 常见参考实现）——自己实现的 KDF
// 必须与标准一致，否则所有已落盘的口令都会失效。
// 迭代次数越高校验越慢：上限保护（防止被塞一个 10 亿次迭代的哈希拖死登录）。

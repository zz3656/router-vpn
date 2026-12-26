package main

import (
	"encoding/json"
	"strings"
	"testing"

	"router-vpn/internal/domain"
)

func TestAdminPasswordHashHelpers(t *testing.T) {
	h1 := hashAdminPassword("s3cret-pass")
	h2 := hashAdminPassword("s3cret-pass")
	if !strings.HasPrefix(h1, "sha256$") || strings.Count(h1, "$") != 2 {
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
	legacy := domain.State{AdminPassword: "legacy-plain"}
	if !adminPasswordMatches(legacy, "legacy-plain") || adminPasswordMatches(legacy, "nope") {
		t.Error("adminPasswordMatches legacy branch wrong")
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

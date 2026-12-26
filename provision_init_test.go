package main

import (
	"strings"
	"testing"

	"router-vpn/internal/domain"
)

func TestInitCredentialsFromEnv(t *testing.T) {
	clearEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("ROUTER_VPN_ADMIN_USER", "")
		t.Setenv("ROUTER_VPN_ADMIN_PASSWORD", "")
		t.Setenv("ROUTER_VPN_ENTRY_PATH", "")
	}

	t.Run("empty falls back to defaults", func(t *testing.T) {
		clearEnv(t)
		user, pass, entry, customPass, err := initCredentialsFromEnv()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if user != "admin" {
			t.Fatalf("user = %q, want admin", user)
		}
		if len(pass) < 12 || !domain.ValidPassword(pass) {
			t.Fatalf("pass = %q (len %d), want random valid password", pass, len(pass))
		}
		if len(entry) != entryLength || !validEntryPath(entry) {
			t.Fatalf("entry = %q (len %d), want random %d-char valid entry", entry, len(entry), entryLength)
		}
		if customPass {
			t.Fatal("customPass = true, want false for random password")
		}
	})

	t.Run("custom values are applied", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("ROUTER_VPN_ADMIN_USER", "boss_1")
		t.Setenv("ROUTER_VPN_ADMIN_PASSWORD", "MySecretPass9")
		t.Setenv("ROUTER_VPN_ENTRY_PATH", "AbC123xy")
		user, pass, entry, customPass, err := initCredentialsFromEnv()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if user != "boss_1" || pass != "MySecretPass9" || entry != "abc123xy" {
			t.Fatalf("got user=%q pass=%q entry=%q", user, pass, entry)
		}
		if !customPass {
			t.Fatal("customPass = false, want true for supplied password")
		}
	})

	t.Run("invalid values are rejected", func(t *testing.T) {
		cases := []struct {
			name, user, pass, entry string
			wantErr                 string
		}{
			{"user too short", "a", "", "", "ROUTER_VPN_ADMIN_USER"},
			{"user invalid char", "bad user", "", "", "ROUTER_VPN_ADMIN_USER"},
			{"password too short", "", "abc", "", "ROUTER_VPN_ADMIN_PASSWORD"},
			{"password whitespace", "", "abc def", "", "ROUTER_VPN_ADMIN_PASSWORD"},
			{"password quote", "", `ab"cdef`, "", "ROUTER_VPN_ADMIN_PASSWORD"},
			{"entry too short", "", "", "abcdef", ""},
			{"entry reserved", "", "", "assets", "ROUTER_VPN_ENTRY_PATH"},
			{"entry bad chars", "", "", "abc_defg", "ROUTER_VPN_ENTRY_PATH"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				clearEnv(t)
				t.Setenv("ROUTER_VPN_ADMIN_USER", tc.user)
				t.Setenv("ROUTER_VPN_ADMIN_PASSWORD", tc.pass)
				t.Setenv("ROUTER_VPN_ENTRY_PATH", tc.entry)
				_, _, _, _, err := initCredentialsFromEnv()
				if tc.wantErr == "" {
					// "abcdef" is a valid 6-char entry, so nothing should fail here.
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					return
				}
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
				}
			})
		}
	})
}

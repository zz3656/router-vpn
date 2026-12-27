package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"router-vpn/internal/auth"
	"router-vpn/internal/store"
	"strings"
	"testing"
)

func TestSanitizeStateForBackupHashesPlaintextPassword(t *testing.T) {
	legacy := []byte(`{
  "schema": 8,
  "admin_user": "admin",
  "admin_password": "hunter2-legacy",
  "users": [{"username": "u1", "password": "pw1"}]
}`)
	out := sanitizeStateForBackup(legacy)
	if strings.Contains(string(out), "admin_password\"") || strings.Contains(string(out), "hunter2-legacy") {
		t.Fatalf("plaintext password leaked: %s", out)
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("sanitized output is not JSON: %v", err)
	}
	var hash string
	if err := json.Unmarshal(parsed["admin_password_hash"], &hash); err != nil || hash == "" {
		t.Fatalf("missing admin_password_hash: %s", out)
	}
	if !auth.VerifyPassword("hunter2-legacy", hash) {
		t.Fatalf("hash does not match original password")
	}
	// other fields must be kept verbatim
	var users []map[string]string
	if err := json.Unmarshal(parsed["users"], &users); err != nil || len(users) != 1 || users[0]["password"] != "pw1" {
		t.Fatalf("users field altered: %s", parsed["users"])
	}
}

func TestSanitizeStateForBackupKeepsModernStateUntouched(t *testing.T) {
	modern := []byte(`{"schema":11,"admin_user":"admin","admin_password_hash":"sha256$aa$bb"}`)
	if out := sanitizeStateForBackup(modern); string(out) != string(modern) {
		t.Fatalf("modern state should be returned unchanged, got %s", out)
	}
	// already has a hash: drop plaintext but keep the existing hash
	both := []byte(`{"admin_password":"old-plain","admin_password_hash":"sha256$keep$me"}`)
	out := sanitizeStateForBackup(both)
	if strings.Contains(string(out), "old-plain") || !strings.Contains(string(out), "sha256$keep$me") {
		t.Fatalf("unexpected result: %s", out)
	}
}

func TestSanitizeBackupFilesScrubsExistingSnapshots(t *testing.T) {
	tmp := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath = filepath.Join(tmp, "state.json")
	eventsPath = filepath.Join(tmp, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()

	if err := os.MkdirAll(filepath.Join(tmp, "backup"), 0700); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(tmp, "backup", "state-20261224.json")
	legacy := `{"schema":8,"admin_user":"admin","admin_password":"snap-pass"}`
	for _, p := range []string{statePath + ".bak", snap} {
		if err := os.WriteFile(p, []byte(legacy), 0600); err != nil {
			t.Fatal(err)
		}
	}
	sanitizeBackupFiles()
	for _, p := range []string{statePath + ".bak", snap} {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "snap-pass") || strings.Contains(string(raw), `"admin_password"`) {
			t.Fatalf("%s still has plaintext", p)
		}
		if !bytes.HasPrefix(raw, []byte(store.StateCipherMagic)) {
			t.Fatalf("%s should be encrypted after sanitize: %q", p, raw[:min(len(raw), 16)])
		}
		plain, err := decodeStateBytes(raw)
		if err != nil {
			t.Fatalf("%s decrypt: %v", p, err)
		}
		var parsed map[string]json.RawMessage
		if err := json.Unmarshal(plain, &parsed); err != nil {
			t.Fatalf("%s invalid JSON: %v", p, err)
		}
		var gotHash string
		if err := json.Unmarshal(parsed["admin_password_hash"], &gotHash); err != nil || !auth.VerifyPassword("snap-pass", gotHash) {
			t.Fatalf("%s hash wrong: %s", p, plain)
		}
	}
	// running twice must not rehash
	again, _ := os.ReadFile(snap)
	sanitizeBackupFiles()
	after, _ := os.ReadFile(snap)
	if string(again) != string(after) {
		t.Fatalf("second run changed snapshot")
	}
}

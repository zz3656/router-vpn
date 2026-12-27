package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"router-vpn/internal/auth"
	"router-vpn/internal/store"
	"testing"

	"router-vpn/internal/domain"
)

// TestStateAtRestIsEncrypted：state.json 落盘必须是密文，明文里不出现任何秘密；
// 密钥文件 0600；换密钥后解不开（Phase 4h）。
func TestStateAtRestIsEncrypted(t *testing.T) {
	dir := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath, eventsPath = filepath.Join(dir, "state.json"), filepath.Join(dir, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()

	a := &App{State: domain.State{
		Schema: 11, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("pw-123456"),
		L2TPPSK: "GLOBAL-SECRET-PSK",
		Users:   []domain.User{{Username: "u1", Password: "USER-SECRET-PW", Enabled: true}},
	}}
	if err := a.saveLocked(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte(store.StateCipherMagic)) {
		t.Fatal("state.json should be encrypted at rest")
	}
	for _, secret := range []string{"GLOBAL-SECRET-PSK", "USER-SECRET-PW"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("state.json leaks %q in plaintext", secret)
		}
	}
	keyPath := filepath.Join(dir, "state.key")
	fi, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("state.key not created next to state.json: %v", err)
	}
	if fi.Mode().Perm() != 0600 || fi.Size() != 32 {
		t.Fatalf("state.key mode=%v size=%d, want 0600 / 32", fi.Mode().Perm(), fi.Size())
	}
	plain, err := decodeStateFile()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var st domain.State
	if err := json.Unmarshal(plain, &st); err != nil {
		t.Fatal(err)
	}
	if st.L2TPPSK != "GLOBAL-SECRET-PSK" || len(st.Users) != 1 || st.Users[0].Password != "USER-SECRET-PW" {
		t.Fatalf("roundtrip lost data: %+v", st)
	}
	// 换一把密钥：同一份密文必须解不开（防换 key 后静默读错）。
	if err := os.WriteFile(keyPath, bytes.Repeat([]byte{7}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeStateFile(); err == nil {
		t.Fatal("decrypt with the wrong key must fail")
	}
}

// TestLoadAppMigratesPlaintextStateToEncrypted：旧版明文 state 启动时自动迁移成
// 加密存储，数据不丢。
func TestLoadAppMigratesPlaintextStateToEncrypted(t *testing.T) {
	dir := t.TempDir()
	oldState, oldEvents, oldHistory := statePath, eventsPath, historyPath
	statePath = filepath.Join(dir, "state.json")
	eventsPath = filepath.Join(dir, "events.json")
	historyPath = filepath.Join(dir, "history.json")
	defer func() { statePath, eventsPath, historyPath = oldState, oldEvents, oldHistory }()

	st := domain.State{
		Schema: 11, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("pw-123456"),
		SetupDone: true, DNS: []string{"1.1.1.1"},
		OpenVPNPort: 1194, L2TPPort: 1701, WireGuardPort: 51820, PanelPort: 8080,
		OpenVPNPoolStart: "10.8.0.2", OpenVPNPoolEnd: "10.8.0.253",
		L2TPPoolStart: "10.77.0.2", L2TPPoolEnd: "10.77.0.254",
		WGPoolStart: "10.66.0.2", WGPoolEnd: "10.66.0.254",
		Users: []domain.User{{Username: "u1", Password: "USER-SECRET-PW", Enabled: true}},
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	a, err := loadApp()
	if err != nil {
		t.Fatalf("loadApp on legacy plaintext state: %v", err)
	}
	if a.State.AdminUser != "admin" || len(a.State.Users) != 1 {
		t.Fatalf("legacy state not loaded: %+v", a.State)
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte(store.StateCipherMagic)) {
		t.Fatal("legacy plaintext state should be migrated to encrypted on load")
	}
	if bytes.Contains(raw, []byte("USER-SECRET-PW")) {
		t.Fatal("migrated state.json still contains plaintext secrets")
	}
}

// TestResetAdminPasswordWorksOnEncryptedState：加密之后离线重设口令走 CLI 子命令。
func TestResetAdminPasswordWorksOnEncryptedState(t *testing.T) {
	dir := t.TempDir()
	oldState, oldEvents := statePath, eventsPath
	statePath, eventsPath = filepath.Join(dir, "state.json"), filepath.Join(dir, "events.json")
	defer func() { statePath, eventsPath = oldState, oldEvents }()

	a := &App{State: domain.State{Schema: 11, AdminUser: "admin", AdminPasswordHash: auth.HashPassword("old-pass-123"), SetupDone: true}}
	if err := a.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if err := resetAdminPassword("NewPass#2026"); err != nil {
		t.Fatalf("resetAdminPassword: %v", err)
	}
	plain, err := decodeStateFile()
	if err != nil {
		t.Fatal(err)
	}
	var st domain.State
	if err := json.Unmarshal(plain, &st); err != nil {
		t.Fatal(err)
	}
	if !adminPasswordMatches(st, "NewPass#2026") || adminPasswordMatches(st, "old-pass-123") {
		t.Fatal("resetAdminPassword did not update the stored hash")
	}
	if err := resetAdminPassword("bad pass with space"); err == nil {
		t.Fatal("invalid password should be rejected")
	}
}

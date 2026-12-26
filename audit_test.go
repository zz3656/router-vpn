package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"router-vpn/internal/domain"
)

func TestParseSystemdShow(t *testing.T) {
	out := `Id=router-vpn-openvpn.service
LoadState=loaded
ActiveState=active
UnitFileState=enabled

Id=wg-quick@wg0.service
LoadState=loaded
ActiveState=failed
UnitFileState=disabled

Id=xl2tpd.service
LoadState=not-found
ActiveState=inactive
UnitFileState=static

Id=router-vpn.service
LoadState=loaded
ActiveState=activating
UnitFileState=generated
`
	got := parseSystemdShow(out)
	if len(got) != 4 {
		t.Fatalf("parsed %d units, want 4: %+v", len(got), got)
	}
	if st := got["router-vpn-openvpn.service"]; !st.active || !st.enabled || st.failed {
		t.Errorf("openvpn state wrong: %+v", st)
	}
	if st := got["wg-quick@wg0.service"]; st.active || st.enabled || !st.failed {
		t.Errorf("wg state wrong: %+v", st)
	}
	if st := got["xl2tpd.service"]; st.active || !st.enabled || st.failed {
		t.Errorf("xl2tpd state wrong (static counts as enabled): %+v", st)
	}
	if st := got["router-vpn.service"]; !st.active || !st.enabled || st.failed {
		t.Errorf("activating/generated state wrong: %+v", st)
	}
	if len(parseSystemdShow("")) != 0 {
		t.Error("empty output should yield no units")
	}
}

func TestServiceHealthFrom(t *testing.T) {
	states := map[string]unitState{
		"a.service": {active: true, enabled: true},
		"b.service": {active: true, enabled: true},
		"c.service": {active: false, enabled: true, failed: true},
	}
	if active, enabled, failed := serviceHealthFrom(states, "a.service", "b.service"); !active || !enabled || failed {
		t.Errorf("healthy group = active:%v enabled:%v failed:%v", active, enabled, failed)
	}
	if active, enabled, failed := serviceHealthFrom(states, "a.service", "c.service"); active || !enabled || !failed {
		t.Errorf("one-down group = active:%v enabled:%v failed:%v", active, enabled, failed)
	}
	// 缺失的 unit 视为未 active/未 enabled（与旧 serviceHealth 的零值语义一致）。
	if active, enabled, _ := serviceHealthFrom(states, "missing.service"); active || enabled {
		t.Errorf("missing unit should not be active/enabled: active:%v enabled:%v", active, enabled)
	}
}

func TestSaveLockedWritesBackupAndDailySnapshot(t *testing.T) {
	old := statePath
	dir := t.TempDir()
	statePath = filepath.Join(dir, "state.json")
	defer func() { statePath = old }()

	app := &App{State: domain.State{Schema: 10, AdminUser: "admin", AdminPassword: "pw1"}, sessions: map[string]*adminSession{}}
	if err := app.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(statePath + ".bak"); !os.IsNotExist(err) {
		t.Errorf("first save should not create .bak yet: %v", err)
	}
	app.State.AdminPassword = "pw2"
	if err := app.saveLocked(); err != nil {
		t.Fatal(err)
	}
	bak, err := os.ReadFile(statePath + ".bak")
	if err != nil {
		t.Fatalf(".bak missing after second save: %v", err)
	}
	if strings.Contains(string(bak), `"pw1"`) {
		t.Errorf(".bak must not keep a plaintext admin password")
	}
	// Phase 4h：.bak 与 state.json 都是加密存储，秘密不出现在明文里。
	if !bytes.HasPrefix(bak, []byte(stateCipherMagic)) {
		t.Fatalf(".bak should be encrypted, got %q", bak[:min(len(bak), 16)])
	}
	bakPlain, err := decodeStateBytes(bak)
	if err != nil {
		t.Fatalf("decrypt .bak: %v", err)
	}
	var bakState map[string]json.RawMessage
	if err := json.Unmarshal(bakPlain, &bakState); err != nil {
		t.Fatalf(".bak should decrypt to valid JSON: %v", err)
	}
	var bakHash string
	if err := json.Unmarshal(bakState["admin_password_hash"], &bakHash); err != nil || !verifyAdminPasswordHash("pw1", bakHash) {
		t.Errorf(".bak should hold the hashed previous password: %s", bakPlain)
	}
	cur, _ := os.ReadFile(statePath)
	if !bytes.HasPrefix(cur, []byte(stateCipherMagic)) {
		t.Fatal("state.json should be encrypted at rest")
	}
	if strings.Contains(string(cur), "pw2") || strings.Contains(string(cur), "pw1") {
		t.Fatal("state.json must not contain plaintext passwords")
	}
	curPlain, err := decodeStateBytes(cur)
	if err != nil || !strings.Contains(string(curPlain), `"pw2"`) {
		t.Errorf("decrypted state.json should hold the new state: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "backup"))
	snapshots := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "state-") && strings.HasSuffix(e.Name(), ".json") {
			snapshots++
		}
	}
	if snapshots != 1 {
		t.Errorf("daily snapshots = %d, want 1 (entries=%v)", snapshots, entries)
	}
	if fi, err := os.Stat(statePath); err == nil && fi.Mode().Perm() != 0600 {
		t.Errorf("state.json perms = %v, want 0600", fi.Mode().Perm())
	}
}

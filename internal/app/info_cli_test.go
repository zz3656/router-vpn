package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"router-vpn/internal/store"
	"strings"
	"testing"

	"router-vpn/internal/domain"
)

func TestStateInfoEncrypted(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	t.Setenv("ROUTER_VPN_STATE_KEY", "")

	st := domain.State{
		Schema:            11,
		AdminUser:         "admin",
		AdminPasswordHash: "hash",
		PanelPort:         28473,
		OpenVPNPort:       23456,
		L2TPPort:          34567,
		WireGuardPort:     45678,
		EntryEnabled:      true,
		EntryPath:         "abc12345",
		EnabledServices:   map[string]bool{"openvpn": true, "l2tp": false, "wireguard": true},
	}
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := encryptStateBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(enc, []byte(store.StateCipherMagic)) {
		t.Fatal("encryptStateBytes did not produce the RVENC1 envelope")
	}
	if err := os.WriteFile(statePath, enc, 0600); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := stateInfo(&buf); err != nil {
		t.Fatalf("stateInfo: %v", err)
	}
	want := strings.Join([]string{
		"panel_port=28473",
		"openvpn_port=23456",
		"l2tp_port=34567",
		"wireguard_port=45678",
		"entry_enabled=1",
		"entry_path=abc12345",
		"enabled_openvpn=1",
		"enabled_l2tp=0",
		"enabled_wireguard=1",
	}, "\n") + "\n"
	if buf.String() != want {
		t.Fatalf("stateInfo output:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestStateInfoLegacyPlaintextKeepsLegacySemantics(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	t.Setenv("ROUTER_VPN_STATE_KEY", "")

	// 旧版明文 state：没有 enabled_services 映射时所有协议视为启用。
	plain := `{"admin_user":"admin","admin_password":"pw","panel_port":28473,"entry_enabled":true,"entry_path":"abcdef12"}`
	if err := os.WriteFile(statePath, []byte(plain), 0600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := stateInfo(&buf); err != nil {
		t.Fatalf("stateInfo: %v", err)
	}
	for _, line := range []string{
		"panel_port=28473",
		"openvpn_port=1194",
		"l2tp_port=1701",
		"wireguard_port=51820",
		"entry_enabled=1",
		"entry_path=abcdef12",
		"enabled_openvpn=1",
		"enabled_l2tp=1",
		"enabled_wireguard=1",
	} {
		if !strings.Contains(buf.String(), line+"\n") {
			t.Fatalf("stateInfo output missing %q:\n%s", line, buf.String())
		}
	}
	// 只读：不迁移、不改写明文 state，也不凭空生成 state.key。
	if got, err := os.ReadFile(statePath); err != nil || string(got) != plain {
		t.Fatalf("stateInfo modified state.json: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "state.key")); !os.IsNotExist(err) {
		t.Fatalf("stateInfo created state.key (err=%v)", err)
	}
}

func TestStateInfoEncryptedMissingKeyDoesNotCreateKey(t *testing.T) {
	srcDir := t.TempDir()
	withDataPaths(t, srcDir)
	t.Setenv("ROUTER_VPN_STATE_KEY", "")
	enc, err := encryptStateBytes([]byte(`{"admin_user":"admin","admin_password":"pw"}`))
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := os.WriteFile(statePath, enc, 0600); err != nil {
		t.Fatal(err)
	}
	if err := stateInfo(&bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "密钥") {
		t.Fatalf("stateInfo error = %v, want a missing-key error", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "state.key")); !os.IsNotExist(err) {
		t.Fatalf("stateInfo created state.key on a read-only call (err=%v)", err)
	}
}

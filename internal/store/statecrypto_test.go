package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestStateCipherRoundTrip(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "state.key")
	c := StateCipher{KeyPath: keyPath}
	plain := []byte(`{"admin_user":"admin","l2tp_psk":"secret"}`)
	enc, err := c.Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if !bytes.HasPrefix(enc, []byte(StateCipherMagic)) {
		t.Fatal("encrypted output missing RVENC1 envelope")
	}
	if bytes.Contains(enc, []byte("secret")) {
		t.Fatal("ciphertext leaks plaintext")
	}
	fi, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("state.key not created: %v", err)
	}
	if fi.Mode().Perm() != 0600 || fi.Size() != 32 {
		t.Fatalf("state.key mode=%v size=%d, want 0600 / 32", fi.Mode().Perm(), fi.Size())
	}
	// 相同明文两次加密 nonce 不同。
	enc2, err := c.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(enc, enc2) {
		t.Fatal("two encryptions of the same plaintext must differ (random nonce)")
	}
	got, encrypted, err := c.Decrypt(enc)
	if err != nil || !encrypted || !bytes.Equal(got, plain) {
		t.Fatalf("Decrypt = %q, %v, %v", got, encrypted, err)
	}
	// 换一把密钥同一份密文必须解不开。
	if err := os.WriteFile(keyPath, bytes.Repeat([]byte{7}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Decrypt(enc); err == nil {
		t.Fatal("decrypt with the wrong key must fail")
	}
}

func TestStateCipherPlaintextPassthroughAndErrors(t *testing.T) {
	c := StateCipher{KeyPath: filepath.Join(t.TempDir(), "state.key")}
	plain, encrypted, err := c.Decrypt([]byte(`{"legacy":true}`))
	if err != nil || encrypted || string(plain) != `{"legacy":true}` {
		t.Fatalf("legacy passthrough = %q, %v, %v", plain, encrypted, err)
	}
	if _, _, err := c.Decrypt([]byte(StateCipherMagic + "short")); err == nil {
		t.Fatal("truncated ciphertext must be rejected")
	}
	bad := append([]byte(StateCipherMagic), bytes.Repeat([]byte{1}, 64)...)
	if _, _, err := c.Decrypt(bad); err == nil {
		t.Fatal("corrupt ciphertext must be rejected")
	}
	// 密钥文件长度不对必须报错。
	if err := os.WriteFile(c.KeyPath, []byte("short"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Encrypt([]byte("x")); err == nil {
		t.Fatal("malformed key file must be rejected")
	}
}

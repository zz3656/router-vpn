package app

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"router-vpn/internal/auth"
	"strings"
	"time"

	"router-vpn/internal/store"
)

func (a *App) saveLocked() error {
	if a.frozen.Load() {
		return errPersistenceFrozen
	}
	data, err := json.MarshalIndent(a.State, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(statePath), 0700); err != nil {
		return err
	}
	enc, err := encryptStateBytes(append(data, '\n'))
	if err != nil {
		return err
	}
	// Keep the previous state.json as state.json.bak so a bad write (or a
	// migration) can always be rolled back, and keep one snapshot per day.
	// This happens before the new file is published, so .bak always holds the
	// last state that was actually on disk. 备份同样只写密文（Phase 4h）。
	if old, err := os.ReadFile(statePath); err == nil && len(old) > 0 {
		if safeOld := secureBackupBytes(old); len(safeOld) > 0 {
			writeStateFile(statePath+".bak", safeOld)
			rotateStateSnapshots(safeOld)
		}
	}
	return store.WriteFileAtomic(statePath, enc, store.FilePerm)
}

// secureBackupBytes 把一份 state 备份内容处理成安全形态：旧版明文先脱敏
// （admin_password 转哈希）再加密；已经是密文的原样返回；解密不了（换了密钥的
// 旧备份）返回 nil，调用方跳过重写。宁可不写备份，也不把明文秘密落到 .bak 与
// 每日快照里。
func secureBackupBytes(raw []byte) []byte {
	plain, encrypted, err := decryptStateBytes(raw)
	if err != nil {
		return nil
	}
	safe := sanitizeStateForBackup(plain)
	if encrypted && bytes.Equal(safe, plain) {
		return raw
	}
	enc, err := encryptStateBytes(safe)
	if err != nil {
		return nil
	}
	return enc
}

// writeStateFile writes data atomically (tmp + fsync + rename) with 0600.
func writeStateFile(path string, data []byte) {
	if err := store.WriteFileAtomic(path, data, store.FilePerm); err != nil {
		log.Printf("write state file %s warning: %v", path, err)
	}
}

// rotateStateSnapshots keeps one copy of state.json per day under
// <state dir>/backup/state-YYYYMMDD.json and prunes snapshots older than 7
// days (by filename date).
func rotateStateSnapshots(data []byte) {
	dir := filepath.Join(filepath.Dir(statePath), "backup")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	now := time.Now()
	day := now.Format("20060102")
	target := filepath.Join(dir, "state-"+day+".json")
	if _, err := os.Stat(target); err == nil {
		return // already snapshotted today
	}
	writeStateFile(target, data)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := now.AddDate(0, 0, -7).Format("20060102")
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "state-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		dayPart := strings.TrimSuffix(strings.TrimPrefix(name, "state-"), ".json")
		if len(dayPart) == 8 && dayPart < cutoff {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// sanitizeStateForBackup rewrites a legacy plaintext admin_password field into
// the salted hash form (keeping every other field's raw JSON untouched) so
// pre-migration states never keep a readable admin password in backups.
func sanitizeStateForBackup(raw []byte) []byte {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return raw
	}
	pwRaw, hasPw := fields["admin_password"]
	if !hasPw {
		return raw
	}
	var plain string
	if err := json.Unmarshal(pwRaw, &plain); err != nil {
		return raw
	}
	if plain == "" {
		delete(fields, "admin_password")
	} else {
		var existing string
		if hRaw, ok := fields["admin_password_hash"]; ok {
			_ = json.Unmarshal(hRaw, &existing)
		}
		if existing == "" {
			hashRaw, err := json.Marshal(auth.HashPassword(plain))
			if err != nil {
				return raw
			}
			fields["admin_password_hash"] = hashRaw
		}
		delete(fields, "admin_password")
	}
	out, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return raw
	}
	return out
}

// sanitizeBackupFiles 把旧版本留下的明文备份（.bak 与每日快照）改成安全形态：
// 脱敏 admin_password 后再加密（Phase 4h）。已加密的备份原样保留。
func sanitizeBackupFiles() {
	dir := filepath.Dir(statePath)
	paths := []string{statePath + ".bak"}
	if entries, err := os.ReadDir(filepath.Join(dir, "backup")); err == nil {
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() && strings.HasPrefix(name, "state-") && strings.HasSuffix(name, ".json") {
				paths = append(paths, filepath.Join(dir, "backup", name))
			}
		}
	}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil || len(raw) == 0 {
			continue
		}
		if safe := secureBackupBytes(raw); len(safe) > 0 && !bytes.Equal(safe, raw) {
			writeStateFile(p, safe)
		}
	}
}

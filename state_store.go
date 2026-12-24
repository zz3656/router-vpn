package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (a *App) saveLocked() error {
	data, err := json.MarshalIndent(a.State, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(statePath), 0700); err != nil {
		return err
	}
	tmp := statePath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_ = f.Chmod(0600)
	if _, err := f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	// Flush the file and its directory entry before returning so a crash or
	// power loss cannot leave a truncated state.json with lost credentials.
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// Keep the previous state.json as state.json.bak so a bad write (or a
	// migration) can always be rolled back, and keep one snapshot per day.
	if old, err := os.ReadFile(statePath); err == nil && len(old) > 0 {
		// Sanitize before persisting so a legacy state carrying a plaintext
		// admin_password never leaks into .bak or the daily snapshot.
		safeOld := sanitizeStateForBackup(old)
		writeStateFile(statePath+".bak", safeOld)
		rotateStateSnapshots(safeOld)
	}
	if err := os.Rename(tmp, statePath); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(statePath)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

// writeStateFile writes data atomically (tmp + fsync + rename) with 0600.
func writeStateFile(path string, data []byte) {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return
	}
	_ = f.Chmod(0600)
	if _, err := f.Write(append(append([]byte(nil), data...), '\n')); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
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
			hashRaw, err := json.Marshal(hashAdminPassword(plain))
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

// sanitizeBackupFiles scrubs plaintext admin passwords from existing backups
// (.bak and daily snapshots) left behind by versions before the hash migration.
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
		if err != nil || !bytes.Contains(raw, []byte(`"admin_password"`)) {
			continue
		}
		safe := sanitizeStateForBackup(raw)
		if !bytes.Equal(safe, raw) {
			writeStateFile(p, safe)
		}
	}
}

// Package store holds the persistence primitives every RouterVPN data file
// goes through: atomic writes that survive power loss, a single-writer lock on
// the data directory, corruption quarantine, and bundle snapshots with a
// checksummed manifest.
//
// Standard library only — the panel ships as a single binary with no
// third-party Go dependencies. Nothing in this package knows about panel
// domain types; callers own their schemas and migrations.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

var (
	// ErrNotExist reports a missing data file, as opposed to a broken one.
	ErrNotExist = errors.New("store: file does not exist")
	// ErrCorrupt reports a file that exists but cannot be parsed.
	ErrCorrupt = errors.New("store: file is corrupt")
	// ErrLocked reports that another process holds the data directory lock.
	ErrLocked = errors.New("store: data directory is locked by another process")
)

const (
	// FilePerm is the mode every data file must have: these files hold
	// credentials and private keys.
	FilePerm os.FileMode = 0600
	// DirPerm is the mode of the data directory and of snapshot directories.
	DirPerm os.FileMode = 0700
)

// WriteFileAtomic writes data to path so that a crash or power loss can never
// leave a truncated file behind: the payload goes to a temporary file in the
// same directory, is fsynced, then renamed over the target, and finally the
// directory entry itself is synced. perm is applied before the rename, so the
// target never exists with looser permissions than requested.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, DirPerm); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	discard := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(perm); err != nil {
		discard()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		discard()
		return err
	}
	if err := tmp.Sync(); err != nil {
		discard()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	syncDir(dir)
	return nil
}

// syncDir flushes a directory entry. Best effort: some filesystems reject
// fsync on a directory, and the rename above is already atomic.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// WriteJSON marshals v as compact JSON (plus a trailing newline) and writes it
// atomically.
func WriteJSON(path string, v any, perm os.FileMode) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(data, '\n'), perm)
}

// WriteJSONIndent is WriteJSON with two-space indentation, for files operators
// read by hand (state.json).
func WriteJSONIndent(path string, v any, perm os.FileMode) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(data, '\n'), perm)
}

// ReadJSON reads path into v. A missing file yields an error wrapping
// ErrNotExist; an unparsable file yields an error wrapping ErrCorrupt, so
// callers can tell "first run" from "the ledger is broken" instead of silently
// starting from empty.
func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %s", ErrNotExist, path)
		}
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrCorrupt, path, err)
	}
	return nil
}

// Quarantine moves a corrupt file aside so the next write cannot destroy the
// only copy of the data, and returns the quarantine path. Callers that decide
// to continue with empty state must say so explicitly; nothing here does it for
// them.
func Quarantine(path string) (string, error) {
	target := fmt.Sprintf("%s.corrupt-%d", path, time.Now().UnixNano())
	if err := os.Rename(path, target); err != nil {
		return "", err
	}
	return target, nil
}

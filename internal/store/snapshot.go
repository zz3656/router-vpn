package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// BackupDirName is the directory (inside the data directory) that holds
	// snapshots.
	BackupDirName = "backup"
	manifestName  = "manifest.json"
	// ManifestVersion is bumped when the manifest layout changes; Restore
	// refuses manifests it does not understand.
	ManifestVersion = 1
	snapshotPrefix  = "snapshot-"
	lockName        = ".lock"
)

// DirLock is an exclusive advisory lock over a data directory. It keeps a
// second writer (a `repair` run next to a live panel, a second panel instance)
// from clobbering the files. Readers such as the OpenVPN auth helper do not
// need it: every write is an atomic rename, so a reader always sees a whole
// file.
type DirLock struct {
	file *os.File
}

// LockDir takes the lock without blocking. It returns an error wrapping
// ErrLocked when another process already holds it.
func LockDir(dir string) (*DirLock, error) {
	if err := os.MkdirAll(dir, DirPerm); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, FilePerm)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		if errors.Is(err, ErrLocked) {
			return nil, fmt.Errorf("%w: %s", ErrLocked, dir)
		}
		return nil, err
	}
	return &DirLock{file: f}, nil
}

// Unlock releases the lock. Safe to call on a nil or already-released lock.
func (l *DirLock) Unlock() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := unlockFile(l.file)
	_ = l.file.Close()
	l.file = nil
	return err
}

// FileEntry describes one file inside a snapshot.
type FileEntry struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest records what a snapshot contains so a restore can refuse a
// truncated or tampered copy instead of writing it back.
type Manifest struct {
	Version   int         `json:"version"`
	CreatedAt time.Time   `json:"created_at"`
	Files     []FileEntry `json:"files"`
}

// SnapshotInfo pairs a snapshot directory with its manifest.
type SnapshotInfo struct {
	Dir      string
	Manifest Manifest
}

// Snapshot copies the named files (relative to dir) into a new timestamped
// directory under <dir>/backup, each with a size and SHA-256 recorded in
// manifest.json. Names that do not exist are skipped, so a first run simply
// produces a smaller snapshot. keep prunes older snapshots; keep <= 0 keeps
// everything.
//
// No directory lock is taken: every writer publishes files with an atomic
// rename, so a snapshot always captures whole files, just possibly one write
// old. It returns the snapshot directory.
func Snapshot(dir string, names []string, keep int) (string, error) {
	base := filepath.Join(dir, BackupDirName)
	if err := os.MkdirAll(base, DirPerm); err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format("20060102-150405.000000000")
	final := filepath.Join(base, snapshotPrefix+stamp)
	tmp := filepath.Join(base, "."+snapshotPrefix+stamp+".tmp")
	if err := os.MkdirAll(tmp, DirPerm); err != nil {
		return "", err
	}
	manifest := Manifest{Version: ManifestVersion, CreatedAt: time.Now().UTC()}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			_ = os.RemoveAll(tmp)
			return "", err
		}
		if err := WriteFileAtomic(filepath.Join(tmp, name), data, FilePerm); err != nil {
			_ = os.RemoveAll(tmp)
			return "", err
		}
		manifest.Files = append(manifest.Files, FileEntry{
			Name:   name,
			Size:   int64(len(data)),
			SHA256: sha256Hex(data),
		})
	}
	// The manifest goes last: a snapshot without a complete manifest is
	// treated as incomplete by Restore.
	if err := WriteJSON(filepath.Join(tmp, manifestName), manifest, FilePerm); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	syncDir(base)
	pruneSnapshots(base, keep)
	return final, nil
}

// ReadManifest returns the manifest of a snapshot directory, rejecting
// manifests this build does not understand. Callers that restore into a live
// data directory use it to check the file list before touching anything.
func ReadManifest(snapshotDir string) (Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(snapshotDir, manifestName))
	if err != nil {
		return Manifest{}, fmt.Errorf("snapshot manifest: %w", err)
	}
	var manifest Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("snapshot manifest: %w", ErrCorrupt)
	}
	if manifest.Version != ManifestVersion {
		return Manifest{}, fmt.Errorf("snapshot manifest version %d is not supported", manifest.Version)
	}
	return manifest, nil
}

// Restore verifies snapshotDir against its manifest and then atomically writes
// every file back into dir. The current contents are snapshotted first, so a
// restore can itself be undone. Nothing is written unless every checksum
// matches.
func Restore(dir, snapshotDir string) error {
	manifest, err := ReadManifest(snapshotDir)
	if err != nil {
		return err
	}
	if len(manifest.Files) == 0 {
		return errors.New("snapshot contains no files")
	}
	type payload struct {
		entry FileEntry
		data  []byte
	}
	payloads := make([]payload, 0, len(manifest.Files))
	for _, entry := range manifest.Files {
		if entry.Name == "" || filepath.Base(entry.Name) != entry.Name {
			return fmt.Errorf("snapshot manifest holds an unsafe file name %q", entry.Name)
		}
		data, err := os.ReadFile(filepath.Join(snapshotDir, entry.Name))
		if err != nil {
			return fmt.Errorf("snapshot file %s: %w", entry.Name, err)
		}
		if int64(len(data)) != entry.Size || sha256Hex(data) != entry.SHA256 {
			return fmt.Errorf("snapshot file %s does not match its manifest checksum", entry.Name)
		}
		payloads = append(payloads, payload{entry: entry, data: data})
	}
	names := make([]string, 0, len(payloads))
	for _, p := range payloads {
		names = append(names, p.entry.Name)
	}
	if _, err := Snapshot(dir, names, 0); err != nil {
		return fmt.Errorf("pre-restore snapshot: %w", err)
	}
	for _, p := range payloads {
		if err := WriteFileAtomic(filepath.Join(dir, p.entry.Name), p.data, FilePerm); err != nil {
			return err
		}
	}
	return nil
}

// ListSnapshots returns the snapshots under <dir>/backup, newest first.
// Incomplete snapshots (no readable manifest) are skipped.
func ListSnapshots(dir string) ([]SnapshotInfo, error) {
	base := filepath.Join(dir, BackupDirName)
	entries, err := os.ReadDir(base)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := []SnapshotInfo{}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), snapshotPrefix) {
			continue
		}
		path := filepath.Join(base, e.Name())
		raw, err := os.ReadFile(filepath.Join(path, manifestName))
		if err != nil {
			continue
		}
		var m Manifest
		if err := json.Unmarshal(raw, &m); err != nil || m.Version != ManifestVersion {
			continue
		}
		out = append(out, SnapshotInfo{Dir: path, Manifest: m})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dir > out[j].Dir })
	return out, nil
}

func pruneSnapshots(base string, keep int) {
	if keep <= 0 {
		return
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), snapshotPrefix) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names[:max(0, len(names)-keep)] {
		_ = os.RemoveAll(filepath.Join(base, name))
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

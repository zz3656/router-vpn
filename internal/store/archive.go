package store

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// 导出/导入容器的上限：一份完整备份只有几个受管文件，超过这些上限的归档
// 一律拒绝，避免解压轰炸把磁盘或内存撑爆。
const (
	// ArchiveMaxFiles 是一次导入允许的文件数上限。
	ArchiveMaxFiles = 64
	// ArchiveMaxFileBytes 是单个受管文件的大小上限。
	ArchiveMaxFileBytes = 32 << 20
	// ArchiveMaxTotalBytes 是全部受管文件的总大小上限。
	ArchiveMaxTotalBytes = 64 << 20
	// ArchiveMaxBytes 是整个 .zip 容器的上传大小上限（留 1 MiB 给清单与压缩开销）。
	ArchiveMaxBytes = ArchiveMaxTotalBytes + (1 << 20)
)

const manifestMaxBytes = 1 << 20

// validateSnapshotName 只接受数据目录里的普通文件名（扁平、不可隐藏为控制文件）。
func validateSnapshotName(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("snapshot holds an unsafe file name %q", name)
	}
	if filepath.Base(name) != name || filepath.IsAbs(name) || containsPathSeparator(name) {
		return fmt.Errorf("snapshot holds an unsafe file name %q", name)
	}
	switch name {
	case manifestName, lockName, BackupDirName:
		return fmt.Errorf("snapshot holds a reserved file name %q", name)
	}
	return nil
}

func containsPathSeparator(name string) bool {
	for i := 0; i < len(name); i++ {
		if name[i] == '/' || name[i] == '\\' || name[i] == 0 {
			return true
		}
	}
	return false
}

type snapshotPayload struct {
	entry FileEntry
	data  []byte
}

// loadVerifiedSnapshot reads the manifest and every listed file, refusing any
// mismatch before a caller writes or exports anything.
func loadVerifiedSnapshot(snapshotDir string) (Manifest, []snapshotPayload, error) {
	manifest, err := ReadManifest(snapshotDir)
	if err != nil {
		return Manifest{}, nil, err
	}
	if len(manifest.Files) == 0 {
		return Manifest{}, nil, errors.New("snapshot contains no files")
	}
	seen := make(map[string]bool, len(manifest.Files))
	payloads := make([]snapshotPayload, 0, len(manifest.Files))
	for _, entry := range manifest.Files {
		if err := validateSnapshotName(entry.Name); err != nil {
			return Manifest{}, nil, err
		}
		if seen[entry.Name] {
			return Manifest{}, nil, fmt.Errorf("snapshot manifest lists %q twice", entry.Name)
		}
		seen[entry.Name] = true
		if entry.Size < 0 {
			return Manifest{}, nil, fmt.Errorf("snapshot file %s has a negative size", entry.Name)
		}
		data, err := os.ReadFile(filepath.Join(snapshotDir, entry.Name))
		if err != nil {
			return Manifest{}, nil, fmt.Errorf("snapshot file %s: %w", entry.Name, err)
		}
		if int64(len(data)) != entry.Size || sha256Hex(data) != entry.SHA256 {
			return Manifest{}, nil, fmt.Errorf("snapshot file %s does not match its manifest checksum", entry.Name)
		}
		payloads = append(payloads, snapshotPayload{entry: entry, data: data})
	}
	return manifest, payloads, nil
}

// RestoreOptions scopes a restore: Managed is the current list of files the
// caller owns in dir (files in Managed missing from the snapshot are removed,
// so the restored directory matches the snapshot exactly), and Preserve lists
// files that are never deleted even when the snapshot predates them (such as
// state.key when restoring an archive captured before it existed).
type RestoreOptions struct {
	Managed  []string
	Preserve []string
}

// RestoreResult reports what RestoreManaged changed. When Changed is false the
// target already matched the snapshot and nothing (not even a pre-restore
// snapshot) was touched, so restoring the same snapshot twice is a no-op.
type RestoreResult struct {
	Changed     bool
	Written     []string
	Removed     []string
	Unchanged   []string
	PreSnapshot string
}

// RestoreManaged verifies snapshotDir against its manifest and makes dir match
// it. Files whose content already matches are left alone; differing or missing
// files are written atomically; managed files absent from the snapshot are
// removed. If anything will change, the current state of every managed file is
// snapshotted first so the restore itself can be undone.
func RestoreManaged(dir, snapshotDir string, opts RestoreOptions) (RestoreResult, error) {
	_, payloads, err := loadVerifiedSnapshot(snapshotDir)
	if err != nil {
		return RestoreResult{}, err
	}
	managed := make(map[string]bool, len(opts.Managed))
	for _, name := range opts.Managed {
		managed[name] = true
	}
	preserve := make(map[string]bool, len(opts.Preserve))
	for _, name := range opts.Preserve {
		preserve[name] = true
	}
	inSnapshot := make(map[string]bool, len(payloads))
	var res RestoreResult
	type pendingWrite struct {
		name string
		data []byte
	}
	var writes []pendingWrite
	for _, p := range payloads {
		inSnapshot[p.entry.Name] = true
		existing, readErr := os.ReadFile(filepath.Join(dir, p.entry.Name))
		if readErr == nil && bytes.Equal(existing, p.data) {
			res.Unchanged = append(res.Unchanged, p.entry.Name)
			continue
		}
		res.Written = append(res.Written, p.entry.Name)
		writes = append(writes, pendingWrite{name: p.entry.Name, data: p.data})
	}
	inSnapshot[manifestName] = true
	for _, name := range opts.Managed {
		if inSnapshot[name] || preserve[name] {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			res.Removed = append(res.Removed, name)
		}
	}
	if len(writes) == 0 && len(res.Removed) == 0 {
		return res, nil
	}
	preNames := make([]string, 0, len(opts.Managed)+len(payloads))
	seenPre := make(map[string]bool, len(opts.Managed)+len(payloads))
	for _, name := range opts.Managed {
		if !seenPre[name] {
			seenPre[name] = true
			preNames = append(preNames, name)
		}
	}
	for _, p := range payloads {
		if !seenPre[p.entry.Name] {
			seenPre[p.entry.Name] = true
			preNames = append(preNames, p.entry.Name)
		}
	}
	pre, err := Snapshot(dir, preNames, 0)
	if err != nil {
		return RestoreResult{}, fmt.Errorf("pre-restore snapshot: %w", err)
	}
	for _, w := range writes {
		if err := WriteFileAtomic(filepath.Join(dir, w.name), w.data, FilePerm); err != nil {
			res.PreSnapshot = pre
			return res, err
		}
	}
	for _, name := range res.Removed {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			res.PreSnapshot = pre
			return res, err
		}
	}
	if len(res.Removed) > 0 {
		syncDir(dir)
	}
	res.Changed = true
	res.PreSnapshot = pre
	return res, nil
}

// WriteArchive packs a verified snapshot directory into a zip container: the
// manifest first, then every listed file. The archive can be imported on
// another machine via ImportArchive.
func WriteArchive(w io.Writer, snapshotDir string) (Manifest, error) {
	manifest, payloads, err := loadVerifiedSnapshot(snapshotDir)
	if err != nil {
		return Manifest{}, err
	}
	zw := zip.NewWriter(w)
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Manifest{}, err
	}
	raw = append(raw, '\n')
	if err := writeZipFile(zw, manifestName, raw, manifest.CreatedAt); err != nil {
		return Manifest{}, err
	}
	for _, p := range payloads {
		if err := writeZipFile(zw, p.entry.Name, p.data, manifest.CreatedAt); err != nil {
			return Manifest{}, err
		}
	}
	if err := zw.Close(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func writeZipFile(zw *zip.Writer, name string, data []byte, modified time.Time) error {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: modified}
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// ExtractArchive validates a .zip backup and unpacks it into a fresh snapshot
// directory at destDir. Every entry must be a regular file listed in the
// manifest with matching size and SHA-256; unknown or missing entries, path
// separators, symlinks, duplicate names and oversized payloads are refused, and
// a failed extraction removes whatever was written.
func ExtractArchive(r io.ReaderAt, size int64, destDir string) (Manifest, error) {
	if size <= 0 {
		return Manifest{}, errors.New("backup archive is empty")
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return Manifest{}, fmt.Errorf("backup archive is not a zip file: %w", err)
	}
	entries := make(map[string]*zip.File, len(zr.File))
	var manifestFile *zip.File
	for _, f := range zr.File {
		name := f.Name
		if name != manifestName {
			if err := validateSnapshotName(name); err != nil {
				return Manifest{}, err
			}
		}
		if f.Flags&0x1 != 0 {
			return Manifest{}, fmt.Errorf("backup archive entry %q is encrypted", name)
		}
		mode := f.FileInfo().Mode()
		if mode.IsDir() || !mode.IsRegular() {
			return Manifest{}, fmt.Errorf("backup archive entry %q is not a regular file", name)
		}
		if _, dup := entries[name]; dup {
			return Manifest{}, fmt.Errorf("backup archive lists %q twice", name)
		}
		if f.UncompressedSize64 > ArchiveMaxFileBytes {
			return Manifest{}, fmt.Errorf("backup archive entry %q is too large", name)
		}
		entries[name] = f
		if name == manifestName {
			manifestFile = f
		}
	}
	if manifestFile == nil {
		return Manifest{}, errors.New("backup archive has no manifest")
	}
	rc, err := manifestFile.Open()
	if err != nil {
		return Manifest{}, fmt.Errorf("backup archive manifest: %w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(rc, manifestMaxBytes+1))
	_ = rc.Close()
	if err != nil {
		return Manifest{}, fmt.Errorf("backup archive manifest: %w", err)
	}
	if len(raw) > manifestMaxBytes {
		return Manifest{}, errors.New("backup archive manifest is too large")
	}
	var manifest Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("backup archive manifest: %w", ErrCorrupt)
	}
	if manifest.Version != ManifestVersion {
		return Manifest{}, fmt.Errorf("snapshot manifest version %d is not supported", manifest.Version)
	}
	if len(manifest.Files) == 0 {
		return Manifest{}, errors.New("snapshot contains no files")
	}
	if len(manifest.Files) > ArchiveMaxFiles {
		return Manifest{}, fmt.Errorf("backup archive holds too many files (%d)", len(manifest.Files))
	}
	listed := make(map[string]FileEntry, len(manifest.Files))
	var total int64
	for _, entry := range manifest.Files {
		if err := validateSnapshotName(entry.Name); err != nil {
			return Manifest{}, err
		}
		if _, dup := listed[entry.Name]; dup {
			return Manifest{}, fmt.Errorf("snapshot manifest lists %q twice", entry.Name)
		}
		if entry.Size < 0 || entry.Size > ArchiveMaxFileBytes {
			return Manifest{}, fmt.Errorf("backup archive entry %q has an invalid size", entry.Name)
		}
		total += entry.Size
		if total > ArchiveMaxTotalBytes {
			return Manifest{}, errors.New("backup archive is too large")
		}
		listed[entry.Name] = entry
	}
	for name := range entries {
		if name == manifestName {
			continue
		}
		if _, ok := listed[name]; !ok {
			return Manifest{}, fmt.Errorf("backup archive holds an unexpected file %q", name)
		}
	}
	for name := range listed {
		if _, ok := entries[name]; !ok {
			return Manifest{}, fmt.Errorf("backup archive is missing file %q", name)
		}
	}
	if err := os.Mkdir(destDir, DirPerm); err != nil {
		return Manifest{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(destDir)
		}
	}()
	for _, entry := range manifest.Files {
		f := entries[entry.Name]
		if f.UncompressedSize64 != uint64(entry.Size) {
			return Manifest{}, fmt.Errorf("backup archive entry %q size does not match its manifest", entry.Name)
		}
		fr, err := f.Open()
		if err != nil {
			return Manifest{}, fmt.Errorf("backup archive entry %q: %w", entry.Name, err)
		}
		data, err := io.ReadAll(io.LimitReader(fr, entry.Size+1))
		_ = fr.Close()
		if err != nil {
			return Manifest{}, fmt.Errorf("backup archive entry %q: %w", entry.Name, err)
		}
		if int64(len(data)) != entry.Size {
			return Manifest{}, fmt.Errorf("backup archive entry %q is truncated", entry.Name)
		}
		if sha256Hex(data) != entry.SHA256 {
			return Manifest{}, fmt.Errorf("backup archive entry %q does not match its manifest checksum", entry.Name)
		}
		if err := WriteFileAtomic(filepath.Join(destDir, entry.Name), data, FilePerm); err != nil {
			return Manifest{}, err
		}
	}
	if err := WriteJSON(filepath.Join(destDir, manifestName), manifest, FilePerm); err != nil {
		return Manifest{}, err
	}
	ok = true
	return manifest, nil
}

// ImportArchive validates an uploaded backup archive and stores it as a new
// snapshot under <dir>/backup so it can be restored (immediately or later via
// the CLI). The snapshot is only published after full verification.
func ImportArchive(dir string, r io.ReaderAt, size int64, keep int) (string, Manifest, error) {
	if size <= 0 {
		return "", Manifest{}, errors.New("backup archive is empty")
	}
	if size > ArchiveMaxBytes {
		return "", Manifest{}, errors.New("backup archive is too large")
	}
	base := filepath.Join(dir, BackupDirName)
	if err := os.MkdirAll(base, DirPerm); err != nil {
		return "", Manifest{}, err
	}
	stamp := time.Now().UTC().Format("20060102-150405.000000000")
	final := filepath.Join(base, snapshotPrefix+stamp)
	tmp := filepath.Join(base, "."+snapshotPrefix+stamp+".tmp")
	manifest, err := ExtractArchive(r, size, tmp)
	if err != nil {
		return "", Manifest{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.RemoveAll(tmp)
		return "", Manifest{}, err
	}
	syncDir(base)
	pruneSnapshots(base, keep)
	return final, manifest, nil
}

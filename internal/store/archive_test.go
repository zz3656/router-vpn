package store

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSnapshotFixture(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	names := make([]string, 0, len(files))
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	snap, err := Snapshot(dir, names, 0)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func archiveOf(t *testing.T, snapshotDir string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := WriteArchive(&buf, snapshotDir); err != nil {
		t.Fatalf("WriteArchive: %v", err)
	}
	return buf.Bytes()
}

func zipWith(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		if e.dir {
			if _, err := zw.Create(e.name + "/"); err != nil {
				t.Fatal(err)
			}
			continue
		}
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.symlink {
			h.SetMode(os.ModeSymlink | 0777)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type zipEntry struct {
	name    string
	body    string
	dir     bool
	symlink bool
}

func manifestJSON(t *testing.T, m Manifest) string {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestArchiveRoundTripAndImport(t *testing.T) {
	src := t.TempDir()
	snap := writeSnapshotFixture(t, src, map[string]string{
		"state.json": "enc-state",
		"state.key":  strings.Repeat("k", 32),
		"usage.json": `{"version":2}`,
	})
	raw := archiveOf(t, snap)

	// Extract into a fresh directory and compare every file + manifest.
	dest := filepath.Join(t.TempDir(), "extracted")
	if _, err := ExtractArchive(bytes.NewReader(raw), int64(len(raw)), dest); err != nil {
		t.Fatalf("ExtractArchive: %v", err)
	}
	for name, want := range map[string]string{
		"state.json": "enc-state",
		"state.key":  strings.Repeat("k", 32),
		"usage.json": `{"version":2}`,
	} {
		if got := readFile(t, filepath.Join(dest, name)); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	if _, err := ReadManifest(dest); err != nil {
		t.Fatalf("extracted manifest: %v", err)
	}

	// ImportArchive stores the archive as a restorable snapshot.
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "state.json"), []byte("current"), 0600); err != nil {
		t.Fatal(err)
	}
	imported, manifest, err := ImportArchive(target, bytes.NewReader(raw), int64(len(raw)), 0)
	if err != nil {
		t.Fatalf("ImportArchive: %v", err)
	}
	if len(manifest.Files) != 3 {
		t.Fatalf("manifest files = %d, want 3", len(manifest.Files))
	}
	snaps, err := ListSnapshots(target)
	if err != nil || len(snaps) != 1 {
		t.Fatalf("ListSnapshots = %v, %v", snaps, err)
	}
	res, err := RestoreManaged(target, imported, RestoreOptions{Managed: []string{"state.json", "state.key", "usage.json"}, Preserve: []string{"state.key"}})
	if err != nil {
		t.Fatalf("RestoreManaged: %v", err)
	}
	if !res.Changed || len(res.Written) != 3 {
		t.Fatalf("restore result = %+v", res)
	}
	if got := readFile(t, filepath.Join(target, "state.json")); got != "enc-state" {
		t.Fatalf("restored state = %q", got)
	}
	if got := readFile(t, filepath.Join(target, "state.key")); got != strings.Repeat("k", 32) {
		t.Fatalf("restored key = %q", got)
	}
}

func TestImportArchiveRejectsOversizedAndKeepsNothing(t *testing.T) {
	target := t.TempDir()
	raw := []byte("not a zip")
	if _, _, err := ImportArchive(target, bytes.NewReader(raw), ArchiveMaxBytes+1, 0); err == nil {
		t.Fatal("ImportArchive accepted an oversized archive")
	}
	if _, _, err := ImportArchive(target, bytes.NewReader(raw), int64(len(raw)), 0); err == nil {
		t.Fatal("ImportArchive accepted a non-zip payload")
	}
	snaps, err := ListSnapshots(target)
	if err != nil || len(snaps) != 0 {
		t.Fatalf("failed import left snapshots: %v %v", snaps, err)
	}
	entries, _ := os.ReadDir(filepath.Join(target, BackupDirName))
	for _, e := range entries {
		t.Fatalf("failed import left temporary file %s", e.Name())
	}
}

func TestRestoreManagedIsIdempotentAndRemovesManagedExtras(t *testing.T) {
	dir := t.TempDir()
	snap := writeSnapshotFixture(t, dir, map[string]string{
		"state.json": "v1",
		"usage.json": "usage-v1",
	})
	// Diverge: state changed, usage broken, an extra managed file appears.
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte("v2"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "history.json"), []byte("hist"), 0600); err != nil {
		t.Fatal(err)
	}
	// A file outside the managed list must be left alone, as must Preserve.
	if err := os.WriteFile(filepath.Join(dir, "state.key"), []byte("keep-me"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs.txt"), []byte("unmanaged"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := RestoreOptions{
		Managed:  []string{"state.json", "usage.json", "history.json", "state.key"},
		Preserve: []string{"state.key"},
	}
	res, err := RestoreManaged(dir, snap, opts)
	if err != nil {
		t.Fatalf("RestoreManaged: %v", err)
	}
	if !res.Changed || strings.Join(res.Written, ",") != "state.json" || strings.Join(res.Unchanged, ",") != "usage.json" || strings.Join(res.Removed, ",") != "history.json" {
		t.Fatalf("first restore = %+v", res)
	}
	if res.PreSnapshot == "" {
		t.Fatal("first restore did not take a pre-restore snapshot")
	}
	if _, err := os.Stat(filepath.Join(dir, "history.json")); !os.IsNotExist(err) {
		t.Fatalf("managed file absent from snapshot survived restore: %v", err)
	}
	if got := readFile(t, filepath.Join(dir, "state.key")); got != "keep-me" {
		t.Fatalf("preserved file = %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "docs.txt")); got != "unmanaged" {
		t.Fatalf("unmanaged file = %q", got)
	}
	// The pre-restore snapshot must hold the old values so the restore can be undone.
	pre := readFile(t, filepath.Join(res.PreSnapshot, "state.json"))
	if pre != "v2" {
		t.Fatalf("pre-restore state = %q, want v2", pre)
	}
	if got := readFile(t, filepath.Join(res.PreSnapshot, "history.json")); got != "hist" {
		t.Fatalf("pre-restore history = %q, want hist", got)
	}
	// Second identical restore must be a pure no-op: no writes, no new snapshot.
	before, _ := ListSnapshots(dir)
	res2, err := RestoreManaged(dir, snap, opts)
	if err != nil {
		t.Fatalf("second RestoreManaged: %v", err)
	}
	if res2.Changed || len(res2.Written) != 0 || len(res2.Removed) != 0 || res2.PreSnapshot != "" {
		t.Fatalf("second restore was not a no-op: %+v", res2)
	}
	after, _ := ListSnapshots(dir)
	if len(after) != len(before) {
		t.Fatalf("no-op restore took a snapshot: %d -> %d", len(before), len(after))
	}
}

func TestRestoreManagedKeepsAbsentPreserveFile(t *testing.T) {
	dir := t.TempDir()
	// Old snapshot captured before state.key existed.
	snap := writeSnapshotFixture(t, dir, map[string]string{"state.json": "v1"})
	if err := os.WriteFile(filepath.Join(dir, "state.key"), []byte("existing-key"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte("v2"), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := RestoreManaged(dir, snap, RestoreOptions{Managed: []string{"state.json", "state.key"}, Preserve: []string{"state.key"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 0 {
		t.Fatalf("preserved file removed: %+v", res)
	}
	if got := readFile(t, filepath.Join(dir, "state.key")); got != "existing-key" {
		t.Fatalf("existing key changed: %q", got)
	}
}

func TestExtractArchiveRejectsMaliciousArchives(t *testing.T) {
	good := Manifest{Version: ManifestVersion, CreatedAt: time.Now().UTC(), Files: []FileEntry{{
		Name: "state.json", Size: 2, SHA256: sha256Hex([]byte("ok")),
	}}}
	goodManifest := manifestJSON(t, good)
	cases := []struct {
		name    string
		entries []zipEntry
		want    string
	}{
		{
			name:    "missing manifest",
			entries: []zipEntry{{name: "state.json", body: "ok"}},
			want:    "no manifest",
		},
		{
			name: "path traversal",
			entries: []zipEntry{
				{name: "../escape.json", body: "ok"},
				{name: "manifest.json", body: goodManifest},
			},
			want: "unsafe file name",
		},
		{
			name: "nested path",
			entries: []zipEntry{
				{name: "sub/state.json", body: "ok"},
				{name: "manifest.json", body: goodManifest},
			},
			want: "unsafe file name",
		},
		{
			name: "duplicate entry",
			entries: []zipEntry{
				{name: "manifest.json", body: goodManifest},
				{name: "state.json", body: "ok"},
				{name: "state.json", body: "ok"},
			},
			want: "twice",
		},
		{
			name: "unexpected file",
			entries: []zipEntry{
				{name: "manifest.json", body: goodManifest},
				{name: "state.json", body: "ok"},
				{name: "rogue.json", body: "{}"},
			},
			want: "unexpected file",
		},
		{
			name: "missing listed file",
			entries: []zipEntry{
				{name: "manifest.json", body: goodManifest},
			},
			want: "missing file",
		},
		{
			name: "checksum mismatch",
			entries: []zipEntry{
				{name: "manifest.json", body: goodManifest},
				{name: "state.json", body: "no"},
			},
			want: "checksum",
		},
		{
			name: "symlink entry",
			entries: []zipEntry{
				{name: "manifest.json", body: goodManifest},
				{name: "state.json", body: "/etc/passwd", symlink: true},
			},
			want: "not a regular file",
		},
		{
			name: "directory entry",
			entries: []zipEntry{
				{name: "manifest.json", body: goodManifest},
				{name: "state.json", dir: true},
			},
			want: "unsafe file name",
		},
		{
			name: "empty manifest",
			entries: []zipEntry{
				{name: "manifest.json", body: `{"version":1,"files":[]}`},
			},
			want: "no files",
		},
		{
			name: "bad version",
			entries: []zipEntry{
				{name: "manifest.json", body: `{"version":99,"files":[{"name":"state.json","size":2,"sha256":"x"}]}`},
				{name: "state.json", body: "ok"},
			},
			want: "version",
		},
		{
			name: "manifest unsafe name",
			entries: []zipEntry{
				{name: "manifest.json", body: `{"version":1,"files":[{"name":"../x","size":0,"sha256":"x"}]}`},
			},
			want: "unsafe file name",
		},
		{
			name: "declared size mismatch",
			entries: []zipEntry{
				{name: "manifest.json", body: manifestJSON(t, Manifest{Version: 1, Files: []FileEntry{{Name: "state.json", Size: 5, SHA256: sha256Hex([]byte("ok"))}}})},
				{name: "state.json", body: "ok"},
			},
			want: "size",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := zipWith(t, tc.entries)
			dest := filepath.Join(t.TempDir(), "out")
			_, err := ExtractArchive(bytes.NewReader(raw), int64(len(raw)), dest)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExtractArchive error = %v, want %q", err, tc.want)
			}
			if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
				t.Fatalf("failed extraction left %s behind", dest)
			}
		})
	}
}

func TestExtractArchiveRejectsTooManyFilesAndOversizedEntry(t *testing.T) {
	files := make([]FileEntry, 0, ArchiveMaxFiles+1)
	entries := make([]zipEntry, 0, ArchiveMaxFiles+1)
	for i := 0; i <= ArchiveMaxFiles; i++ {
		name := fmt.Sprintf("f%03d.json", i)
		files = append(files, FileEntry{Name: name, Size: 2, SHA256: sha256Hex([]byte("ok"))})
		entries = append(entries, zipEntry{name: name, body: "ok"})
	}
	// The cap is checked before individual entries, so the manifest itself is enough.
	raw := zipWith(t, append([]zipEntry{{name: "manifest.json", body: manifestJSON(t, Manifest{Version: 1, Files: files})}}, entries...))
	if _, err := ExtractArchive(bytes.NewReader(raw), int64(len(raw)), filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("ExtractArchive error = %v, want too many", err)
	}

	// Declared size above the per-file cap.
	raw = zipWith(t, []zipEntry{
		{name: "manifest.json", body: manifestJSON(t, Manifest{Version: 1, Files: []FileEntry{{Name: "state.json", Size: ArchiveMaxFileBytes + 1, SHA256: "x"}}})},
		{name: "state.json", body: "ok"},
	})
	if _, err := ExtractArchive(bytes.NewReader(raw), int64(len(raw)), filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "invalid size") {
		t.Fatalf("ExtractArchive error = %v, want invalid size", err)
	}
}

func TestDecryptStateWithKey(t *testing.T) {
	dir := t.TempDir()
	c := StateCipher{KeyPath: filepath.Join(dir, "state.key")}
	enc, err := c.Encrypt([]byte(`{"v":1}`))
	if err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(c.KeyPath)
	if err != nil {
		t.Fatal(err)
	}
	plain, encrypted, err := DecryptStateWithKey(enc, key)
	if err != nil || !encrypted || string(plain) != `{"v":1}` {
		t.Fatalf("DecryptStateWithKey = %q %v %v", plain, encrypted, err)
	}
	if _, _, err := DecryptStateWithKey(enc, []byte("short")); err == nil {
		t.Fatal("accepted a short key")
	}
	wrong := make([]byte, stateKeyLen)
	if _, encrypted, err := DecryptStateWithKey(enc, wrong); err == nil || !encrypted {
		t.Fatalf("wrong key: encrypted=%v err=%v", encrypted, err)
	}
	plain, encrypted, err = DecryptStateWithKey([]byte(`{"v":1}`), nil)
	if err != nil || encrypted || string(plain) != `{"v":1}` {
		t.Fatalf("plaintext state = %q %v %v", plain, encrypted, err)
	}
}

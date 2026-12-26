package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestWriteFileAtomicReplacesWholeFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "state.json")
	if err := WriteFileAtomic(path, []byte("one\n"), FilePerm); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := WriteFileAtomic(path, []byte("two\n"), FilePerm); err != nil {
		t.Fatalf("second write: %v", err)
	}
	if got := readFile(t, path); got != "two\n" {
		t.Fatalf("content = %q, want %q", got, "two\n")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != FilePerm {
		t.Fatalf("perm = %v, want %v", info.Mode().Perm(), FilePerm)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("temporary files left behind: %v", names)
	}
}

func TestWriteJSONAndIndent(t *testing.T) {
	dir := t.TempDir()
	type doc struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	compact := filepath.Join(dir, "compact.json")
	if err := WriteJSON(compact, doc{Name: "a", Count: 2}, FilePerm); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, compact); got != "{\"name\":\"a\",\"count\":2}\n" {
		t.Fatalf("compact = %q", got)
	}
	pretty := filepath.Join(dir, "pretty.json")
	if err := WriteJSONIndent(pretty, doc{Name: "a", Count: 2}, FilePerm); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, pretty); !strings.Contains(got, "\n  \"name\": \"a\"") {
		t.Fatalf("indent = %q", got)
	}
}

func TestReadJSONDistinguishesMissingFromCorrupt(t *testing.T) {
	dir := t.TempDir()
	var v struct {
		Name string `json:"name"`
	}
	if err := ReadJSON(filepath.Join(dir, "missing.json"), &v); !errors.Is(err, ErrNotExist) {
		t.Fatalf("missing file error = %v, want ErrNotExist", err)
	}
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(broken, &v); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt file error = %v, want ErrCorrupt", err)
	}
	good := filepath.Join(dir, "good.json")
	if err := os.WriteFile(good, []byte(`{"name":"ok"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(good, &v); err != nil || v.Name != "ok" {
		t.Fatalf("valid file: v=%+v err=%v", v, err)
	}
}

func TestQuarantinePreservesCorruptFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "usage.json")
	if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	moved, err := Quarantine(path)
	if err != nil {
		t.Fatalf("quarantine: %v", err)
	}
	if !strings.Contains(filepath.Base(moved), ".corrupt-") {
		t.Fatalf("quarantine path = %s", moved)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("original still present: %v", err)
	}
	if got := readFile(t, moved); got != "{broken" {
		t.Fatalf("quarantined content = %q", got)
	}
}

func TestLockDirAllowsOneWriter(t *testing.T) {
	dir := t.TempDir()
	first, err := LockDir(dir)
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}
	if _, err := LockDir(dir); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock error = %v, want ErrLocked", err)
	}
	if err := first.Unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	second, err := LockDir(dir)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	if err := second.Unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if err := second.Unlock(); err != nil {
		t.Fatalf("second unlock must be a no-op, got %v", err)
	}
}

func TestSnapshotThenRestore(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"v":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "usage.json"), []byte(`{"v":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := Snapshot(dir, []string{"state.json", "usage.json", "absent.json"}, 0)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	snaps, err := ListSnapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 1 || len(snaps[0].Manifest.Files) != 2 {
		t.Fatalf("snapshots = %+v", snaps)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"v":99}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(dir, snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := readFile(t, filepath.Join(dir, "state.json")); got != `{"v":1}` {
		t.Fatalf("restored state = %q", got)
	}
	// Restore takes its own snapshot first, so it can be undone.
	snaps, err = ListSnapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 2 {
		t.Fatalf("expected the pre-restore snapshot, got %d snapshots", len(snaps))
	}
}

func TestRestoreRefusesTamperedSnapshot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"v":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := Snapshot(dir, []string{"state.json"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(snap, "state.json"), []byte(`{"v":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(dir, snap); err == nil {
		t.Fatal("restore accepted a snapshot that does not match its manifest")
	}
	if got := readFile(t, filepath.Join(dir, "state.json")); got != `{"v":1}` {
		t.Fatalf("target changed despite failed restore: %q", got)
	}
}

func TestRestoreRefusesUnusableManifest(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"v":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := Snapshot(dir, []string{"state.json"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(snap, manifestName)
	if err := os.Remove(manifestPath); err != nil {
		t.Fatal(err)
	}
	if err := Restore(dir, snap); err == nil {
		t.Fatal("restore accepted a snapshot without a manifest")
	}
	if err := os.WriteFile(manifestPath, []byte(`{"version":99,"files":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(dir, snap); err == nil {
		t.Fatal("restore accepted an unknown manifest version")
	}
	if err := os.WriteFile(manifestPath, []byte(`{"version":1,"files":[{"name":"../escape.json","size":1,"sha256":"x"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(dir, snap); err == nil {
		t.Fatal("restore accepted a manifest with an unsafe file name")
	}
}

func TestSnapshotRetention(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"v":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := Snapshot(dir, []string{"state.json"}, 2); err != nil {
			t.Fatalf("snapshot %d: %v", i, err)
		}
	}
	snaps, err := ListSnapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 2 {
		t.Fatalf("kept %d snapshots, want 2", len(snaps))
	}
}

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"router-vpn/internal/store"
)

// withDataPaths points every managed data file at a temporary directory and
// restores the package variables afterwards.
func withDataPaths(t *testing.T, dir string) {
	t.Helper()
	origState, origUsage, origEvents, origHistory, origUpdate := statePath, usagePath, eventsPath, historyPath, updateCache
	t.Cleanup(func() {
		statePath, usagePath, eventsPath, historyPath, updateCache = origState, origUsage, origEvents, origHistory, origUpdate
	})
	statePath = filepath.Join(dir, "state.json")
	usagePath = filepath.Join(dir, "usage.json")
	eventsPath = filepath.Join(dir, "events.json")
	historyPath = filepath.Join(dir, "history.json")
	updateCache = filepath.Join(dir, "update.json")
}

func TestSnapshotNamesCoversManagedFilesInDataDir(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	got := snapshotNames(dir)
	want := []string{"state.json", "usage.json", "events.json", "history.json", "update.json"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("snapshotNames = %v, want %v", got, want)
	}
	// A file redirected outside the data directory must be left out rather
	// than written into the snapshot under the wrong name.
	usagePath = filepath.Join(t.TempDir(), "usage.json")
	if got := snapshotNames(dir); len(got) != 4 {
		t.Fatalf("snapshotNames with an outside file = %v, want 4 entries", got)
	}
}

func TestRestoreDataRefusesUnknownFiles(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := os.WriteFile(statePath, []byte(`{"v":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rogue.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Snapshot(dir, []string{"state.json", "rogue.json"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = restoreData(snap)
	if err == nil || !strings.Contains(err.Error(), "rogue.json") {
		t.Fatalf("restoreData error = %v, want a refusal naming rogue.json", err)
	}
}

func TestRestoreDataRefusesWhilePanelHoldsTheLock(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := os.WriteFile(statePath, []byte(`{"v":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Snapshot(dir, []string{"state.json"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.LockDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Unlock()
	if err := restoreData(snap); err == nil {
		t.Fatal("restoreData succeeded while another writer held the data directory")
	}
	// The live file must be untouched by the refused restore.
	data, err := os.ReadFile(statePath)
	if err != nil || string(data) != `{"v":1}` {
		t.Fatalf("state changed after a refused restore: %q %v", data, err)
	}
}

func TestSnapshotDataWritesEveryManagedFile(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := os.WriteFile(statePath, []byte(`{"v":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := snapshotData(); err != nil {
		t.Fatalf("snapshotData: %v", err)
	}
	snaps, err := store.ListSnapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(snaps))
	}
	// Only files that exist are recorded; usage/events/history/update were
	// never created in this test.
	if len(snaps[0].Manifest.Files) != 1 || snaps[0].Manifest.Files[0].Name != "state.json" {
		t.Fatalf("manifest files = %+v", snaps[0].Manifest.Files)
	}
}

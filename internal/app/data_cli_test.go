package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"router-vpn/internal/store"
	"router-vpn/internal/usage"
)

const validStateFixture = `{"v":1,"admin_user":"admin","admin_password_hash":"hash"}`

// withDataPaths points every managed data file at a temporary directory and
// restores the package variables afterwards.
func withDataPaths(t *testing.T, dir string) {
	t.Helper()
	origState, origUsage, origEvents, origHistory, origUpdate := statePath, usagePath, eventsPath, historyPath, updateCache
	t.Cleanup(func() {
		statePath, usagePath, eventsPath, historyPath, updateCache = origState, origUsage, origEvents, origHistory, origUpdate
	})
	t.Setenv("ROUTER_VPN_STATE_KEY", "")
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
	want := []string{"state.json", "state.key", "usage.json", "events.json", "history.json", "update.json"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("snapshotNames = %v, want %v", got, want)
	}
	// A file redirected outside the data directory must be left out rather
	// than written into the snapshot under the wrong name.
	usagePath = filepath.Join(t.TempDir(), "usage.json")
	if got := snapshotNames(dir); len(got) != 5 {
		t.Fatalf("snapshotNames with an outside file = %v, want 5 entries", got)
	}
}

func TestRestoreDataRefusesUnknownFiles(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := os.WriteFile(statePath, []byte(validStateFixture), 0600); err != nil {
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
	if err := os.WriteFile(statePath, []byte(validStateFixture), 0600); err != nil {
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
	if err != nil || string(data) != validStateFixture {
		t.Fatalf("state changed after a refused restore: %q %v", data, err)
	}
}

func TestSnapshotDataWritesEveryManagedFile(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := os.WriteFile(statePath, []byte(validStateFixture), 0600); err != nil {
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

func TestResetLedgerRequiresMarkerAndKeepsTheBrokenFile(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := resetLedger(); err == nil {
		t.Fatal("resetLedger must refuse when the ledger was never marked untrusted")
	}
	if err := os.WriteFile(usagePath, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usage.MarkerPath(usagePath), []byte(`{"reason":"测试"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := resetLedger(); err != nil {
		t.Fatalf("resetLedger: %v", err)
	}
	if _, err := os.Stat(usage.MarkerPath(usagePath)); !os.IsNotExist(err) {
		t.Fatalf("marker survived the reset: %v", err)
	}
	m := usage.Load(usagePath)
	if ok, reason := m.Trusted(); !ok {
		t.Fatalf("ledger still untrusted after reset: %s", reason)
	}
	data, err := os.ReadFile(usagePath)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Version int                        `json:"version"`
		Periods map[string]json.RawMessage `json:"periods"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if raw.Version != usage.SchemaVersion || len(raw.Periods) != 0 {
		t.Fatalf("fresh ledger = version %d, %d periods", raw.Version, len(raw.Periods))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	kept := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "usage.json.corrupt-") {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("broken ledger was not kept for inspection: %+v", entries)
	}
}

func TestRestoreClearsTheUntrustedMarker(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := os.WriteFile(statePath, []byte(validStateFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usagePath, []byte(`{"version":2,"periods":{},"cursors":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Snapshot(dir, []string{"state.json", "usage.json"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usagePath, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usage.MarkerPath(usagePath), []byte(`{"reason":"测试"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := restoreData(snap); err != nil {
		t.Fatalf("restoreData: %v", err)
	}
	if _, err := os.Stat(usage.MarkerPath(usagePath)); !os.IsNotExist(err) {
		t.Fatalf("a restored ledger must clear the marker: %v", err)
	}
	if ok, reason := usage.Load(usagePath).Trusted(); !ok {
		t.Fatalf("restored ledger still untrusted: %s", reason)
	}
}

func TestRestoreDataRefusesSnapshotWithoutState(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := os.WriteFile(usagePath, []byte(`{"version":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Snapshot(dir, []string{"usage.json"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := restoreData(snap); err == nil || !strings.Contains(err.Error(), "state.json") {
		t.Fatalf("restoreData error = %v, want refusal naming state.json", err)
	}
}

func TestRestoreDataRefusesUnusableState(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := os.WriteFile(statePath, []byte(validStateFixture), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Snapshot(dir, []string{"state.json"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Replace the snapshot's state with a syntactically valid JSON that has no
	// panel credentials and update its manifest so checksums still match.
	bad := []byte(`{"admin_user":""}`)
	if err := os.WriteFile(filepath.Join(snap, "state.json"), bad, 0600); err != nil {
		t.Fatal(err)
	}
	manifest, err := store.ReadManifest(snap)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Files[0].Size = int64(len(bad))
	manifest.Files[0].SHA256 = sha256HexOf(bad)
	if err := store.WriteJSON(filepath.Join(snap, "manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	if err := restoreData(snap); err == nil || !strings.Contains(err.Error(), "凭据") {
		t.Fatalf("restoreData error = %v, want credential refusal", err)
	}
	// Refused before writing anything.
	if got, _ := os.ReadFile(statePath); string(got) != validStateFixture {
		t.Fatalf("state changed after refused restore: %q", got)
	}
}

func TestRestoreDataRemovesManagedFilesAbsentFromSnapshot(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	if err := os.WriteFile(statePath, []byte(validStateFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usagePath, []byte(`{"version":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Snapshot(dir, []string{"state.json", "usage.json"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(historyPath, []byte(`{"points":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := restoreData(snap); err != nil {
		t.Fatalf("restoreData: %v", err)
	}
	if _, err := os.Stat(historyPath); !os.IsNotExist(err) {
		t.Fatalf("managed history.json absent from snapshot survived: %v", err)
	}
	// Repeat restore is a no-op and must not add another pre-restore snapshot.
	snapsBefore, err := store.ListSnapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := restoreData(snap); err != nil {
		t.Fatalf("second restoreData: %v", err)
	}
	snapsAfter, err := store.ListSnapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapsAfter) != len(snapsBefore) {
		t.Fatalf("idempotent restore took a snapshot: %d -> %d", len(snapsBefore), len(snapsAfter))
	}
}

func TestRestoreDataBundlesAndPreservesStateKey(t *testing.T) {
	dir := t.TempDir()
	withDataPaths(t, dir)
	keyPath := stateKeyFile()
	keyA := []byte(strings.Repeat("A", 32))
	if err := os.WriteFile(keyPath, keyA, 0600); err != nil {
		t.Fatal(err)
	}
	enc, err := stateCipher().Encrypt([]byte(validStateFixture))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, enc, 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Snapshot(dir, []string{"state.json", "state.key"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate moving to another machine: new key, new state.
	keyB := []byte(strings.Repeat("B", 32))
	if err := os.WriteFile(keyPath, keyB, 0600); err != nil {
		t.Fatal(err)
	}
	other, err := stateCipher().Encrypt([]byte(validStateFixture))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, other, 0600); err != nil {
		t.Fatal(err)
	}
	if err := restoreData(snap); err != nil {
		t.Fatalf("restoreData: %v", err)
	}
	if got, _ := os.ReadFile(keyPath); string(got) != string(keyA) {
		t.Fatalf("state.key not restored from snapshot: %q", got)
	}
	plain, encrypted, err := stateCipher().Decrypt(enc)
	if err != nil || !encrypted || string(plain) != validStateFixture {
		t.Fatalf("restored state does not decrypt with restored key: %v %q", err, plain)
	}

	// Legacy snapshot without state.key: the live key must be preserved so an
	// encrypted state captured before state.key was bundled stays readable.
	legacy, err := store.Snapshot(dir, []string{"state.json"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte(validStateFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if err := restoreData(legacy); err != nil {
		t.Fatalf("legacy restoreData: %v", err)
	}
	if got, _ := os.ReadFile(keyPath); string(got) != string(keyA) {
		t.Fatalf("legacy restore replaced state.key: %q", got)
	}
	if got, _ := os.ReadFile(statePath); string(got) != string(enc) {
		t.Fatalf("legacy restore state = %q, want encrypted snapshot", got)
	}
}

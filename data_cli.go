package main

import (
	"fmt"
	"path/filepath"

	"router-vpn/internal/store"
)

// snapshotKeep is how many bundle snapshots are retained under
// <data dir>/backup. Snapshots are small (a few hundred KB) and are the only
// way back from a bad migration or a corrupted ledger, so keep a decent
// history.
const snapshotKeep = 10

// dataFilePaths lists every JSON file the panel owns.
func dataFilePaths() []string {
	return []string{statePath, usagePath, eventsPath, historyPath, updateCache}
}

// snapshotNames returns the base names of the managed data files that live in
// dir. Environment overrides may point a file somewhere else; such a file is
// left out of snapshots rather than silently written to the wrong place.
func snapshotNames(dir string) []string {
	paths := dataFilePaths()
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		if filepath.Dir(p) == dir {
			names = append(names, filepath.Base(p))
		}
	}
	return names
}

// snapshotData writes a checksummed snapshot of every managed data file. It
// takes no lock on purpose: every writer publishes files with an atomic
// rename, so a snapshot always captures whole files — at worst one write old.
func snapshotData() error {
	dir := filepath.Dir(statePath)
	names := snapshotNames(dir)
	if len(names) == 0 {
		return fmt.Errorf("no managed data file lives in %s", dir)
	}
	path, err := store.Snapshot(dir, names, snapshotKeep)
	if err != nil {
		return err
	}
	fmt.Printf("snapshot written: %s (%d files)\n", path, len(names))
	return nil
}

// restoreData writes a snapshot back over the live data directory. It refuses
// to run while another writer holds the directory lock (the panel must be
// stopped), and refuses snapshots containing files it does not manage.
func restoreData(snapshotDir string) error {
	dir := filepath.Dir(statePath)
	known := map[string]bool{}
	for _, name := range snapshotNames(dir) {
		known[name] = true
	}
	manifest, err := store.ReadManifest(snapshotDir)
	if err != nil {
		return err
	}
	for _, f := range manifest.Files {
		if !known[f.Name] {
			return fmt.Errorf("snapshot holds unknown file %q; refusing to restore", f.Name)
		}
	}
	lock, err := store.LockDir(dir)
	if err != nil {
		return fmt.Errorf("stop the panel before restoring: %w", err)
	}
	defer lock.Unlock()
	if err := store.Restore(dir, snapshotDir); err != nil {
		return err
	}
	fmt.Printf("restored %d files from %s; start the panel to load them\n", len(manifest.Files), snapshotDir)
	return nil
}

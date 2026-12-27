package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"router-vpn/internal/domain"
	"router-vpn/internal/store"
	"router-vpn/internal/usage"
)

// snapshotKeep is how many bundle snapshots are retained under
// <data dir>/backup. Snapshots are small (a few hundred KB) and are the only
// way back from a bad migration or a corrupted ledger, so keep a decent
// history.
const snapshotKeep = 10

// dataFilePaths lists every file the panel owns in the data directory: the
// JSON state files plus state.key, the master key that decrypts state.json. The
// key travels with a snapshot/export so a backup can be restored on another
// machine (and is skipped automatically when it lives outside the data dir).
func dataFilePaths() []string {
	return []string{statePath, stateKeyFile(), usagePath, eventsPath, historyPath, updateCache}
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
	if !manifestHasFile(manifest, filepath.Base(statePath)) {
		return fmt.Errorf("snapshot does not contain %s; refusing to restore", filepath.Base(statePath))
	}
	// Validate the state before touching anything: it must decrypt with the
	// key travelling with the snapshot (or the current key for old snapshots
	// captured before state.key was included) and still carry panel credentials.
	if _, err := decodeSnapshotState(snapshotDir, manifest); err != nil {
		return fmt.Errorf("snapshot state is unusable: %w", err)
	}
	lock, err := store.LockDir(dir)
	if err != nil {
		return fmt.Errorf("stop the panel before restoring: %w", err)
	}
	defer lock.Unlock()
	res, err := store.RestoreManaged(dir, snapshotDir, store.RestoreOptions{
		Managed:  snapshotNames(dir),
		Preserve: []string{filepath.Base(stateKeyFile())},
	})
	if err != nil {
		return err
	}
	// A restored, checksummed ledger is trustworthy again. If the snapshot had
	// no usage.json the file was removed, so the panel starts a fresh ledger;
	// either way the old marker must not survive. Only touch the marker when the
	// ledger in the data directory (or a file the snapshot actually carried)
	// was restored.
	if filepath.Dir(usagePath) == dir || manifestHasFile(manifest, filepath.Base(usagePath)) {
		usage.RemoveMarker(usagePath)
	}
	if !res.Changed {
		fmt.Printf("data already matches %s; nothing to restore\n", snapshotDir)
		return nil
	}
	fmt.Printf("restored %d files from %s (%d unchanged, %d removed); pre-restore snapshot: %s\n", len(res.Written), snapshotDir, len(res.Unchanged), len(res.Removed), res.PreSnapshot)
	fmt.Println("start the panel to load them")
	return nil
}

// manifestHasFile reports whether the snapshot manifest lists name.
func manifestHasFile(m store.Manifest, name string) bool {
	for _, f := range m.Files {
		if f.Name == name {
			return true
		}
	}
	return false
}

func manifestFile(m store.Manifest, name string) (store.FileEntry, bool) {
	for _, f := range m.Files {
		if f.Name == name {
			return f, true
		}
	}
	return store.FileEntry{}, false
}

// snapshotStateKey returns the key that decrypts the snapshot's state.json: the
// state.key inside the snapshot when present, otherwise the live data
// directory's key (snapshots taken before state.key was bundled). A missing
// live key is returned as nil so a legacy plaintext state still validates.
func snapshotStateKey(snapshotDir string, manifest store.Manifest) ([]byte, error) {
	keyName := filepath.Base(stateKeyFile())
	if entry, ok := manifestFile(manifest, keyName); ok {
		data, err := os.ReadFile(filepath.Join(snapshotDir, entry.Name))
		if err != nil {
			return nil, fmt.Errorf("备份中的 state.key 无法读取：%w", err)
		}
		if int64(len(data)) != entry.Size || sha256HexOf(data) != entry.SHA256 {
			return nil, errors.New("备份中的 state.key 与清单校验和不符")
		}
		return data, nil
	}
	data, err := os.ReadFile(stateKeyFile())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return data, nil
}

// decodeSnapshotState verifies and parses the snapshot's state.json without
// writing anything, using the key bundled with the snapshot when it has one.
func decodeSnapshotState(snapshotDir string, manifest store.Manifest) (domain.State, error) {
	var st domain.State
	entry, ok := manifestFile(manifest, filepath.Base(statePath))
	if !ok {
		return st, fmt.Errorf("备份中缺少 %s", filepath.Base(statePath))
	}
	data, err := os.ReadFile(filepath.Join(snapshotDir, entry.Name))
	if err != nil {
		return st, fmt.Errorf("无法读取备份中的 %s：%w", entry.Name, err)
	}
	if int64(len(data)) != entry.Size || sha256HexOf(data) != entry.SHA256 {
		return st, fmt.Errorf("备份中的 %s 与清单校验和不符", entry.Name)
	}
	key, err := snapshotStateKey(snapshotDir, manifest)
	if err != nil {
		return st, err
	}
	plain, _, err := store.DecryptStateWithKey(data, key)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(plain, &st); err != nil {
		return st, fmt.Errorf("state.json 不是有效的 JSON：%w", err)
	}
	if st.AdminUser == "" || (st.AdminPassword == "" && st.AdminPasswordHash == "") {
		return st, errors.New("state.json 缺少管理员凭据")
	}
	return st, nil
}

func sha256HexOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// resetLedger is the explicit way out of the "ledger untrusted" state. It only
// runs when the marker is present, so a healthy ledger can never be wiped by
// accident, and it keeps the broken file for inspection.
func resetLedger() error {
	dir := filepath.Dir(statePath)
	if _, err := os.Stat(usage.MarkerPath(usagePath)); err != nil {
		if os.IsNotExist(err) {
			return errors.New("账本没有不可信标记，无需重置；若要恢复历史请用 restore <snapshot-dir>")
		}
		return err
	}
	lock, err := store.LockDir(dir)
	if err != nil {
		return fmt.Errorf("stop the panel before resetting the ledger: %w", err)
	}
	defer lock.Unlock()
	moved := ""
	if _, err := os.Stat(usagePath); err == nil {
		if moved, err = store.Quarantine(usagePath); err != nil {
			return fmt.Errorf("无法保留损坏的账本文件：%w", err)
		}
	}
	fresh := usage.New(usagePath)
	if err = fresh.Save(); err != nil {
		return err
	}
	usage.RemoveMarker(usagePath)
	if moved != "" {
		fmt.Printf("损坏的账本已保留为 %s\n", moved)
	}
	fmt.Printf("已写入空账本 %s 并清除不可信标记；历史流量与扣费记录从此刻重新开始\n", usagePath)
	return nil
}

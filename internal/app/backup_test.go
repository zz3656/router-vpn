package app

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/auth"
	"router-vpn/internal/domain"
	"router-vpn/internal/store"
	"router-vpn/internal/system"
	"router-vpn/internal/usage"
)

func newBackupTestApp(t *testing.T) (*App, string) {
	t.Helper()
	t.Setenv("ROUTER_VPN_PREVIEW", "1")
	dir := t.TempDir()
	withDataPaths(t, dir)
	t.Setenv("ROUTER_VPN_STATE_KEY", "")
	a := &App{
		State: domain.State{
			Schema:            11,
			SetupDone:         true,
			PublicHost:        "vpn.example.com",
			DNS:               []string{"1.1.1.1"},
			AdminUser:         "admin",
			AdminPasswordHash: auth.HashPassword("pass1234"),
			Users: []domain.User{
				{Username: "alice", Password: "pass1234", Enabled: true, AllowedServices: []string{"l2tp"}, L2TPPSK: "psk12345"},
			},
		},
		sessions:       map[string]*adminSession{},
		skipApplyFiles: true,
	}
	a.usage = usage.Load(usagePath)
	a.system = system.NewSamplerWithHistory(historyPath)
	if err := a.saveLocked(); err != nil {
		t.Fatalf("save initial state: %v", err)
	}
	if err := a.usage.Save(); err != nil {
		t.Fatalf("save initial usage: %v", err)
	}
	return a, dir
}

func exportBackup(t *testing.T, a *App) []byte {
	t.Helper()
	rec := call(t, a.handleBackupExport, http.MethodGet, "/api/backup/export", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export status = %d body=%s", rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func multipartRequest(t *testing.T, fields map[string]string, file []byte, filename string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if filename != "" {
		fw, err := mw.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(file); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/backup/import", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func importBackup(t *testing.T, a *App, zipBytes []byte, password string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	a.handleBackupImport(rec, multipartRequest(t, map[string]string{"password": password}, zipBytes, "backup.zip"))
	return rec
}

func envelopeData(t *testing.T, rec *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var env struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("response is not JSON: %v body=%s", err, rec.Body.String())
	}
	return env.Data
}

func buildArchiveFromFiles(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	src := t.TempDir()
	names := make([]string, 0, len(files))
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(src, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	snap, err := store.Snapshot(src, names, 0)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := store.WriteArchive(&buf, snap); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBackupExportProducesVerifiedArchiveWithoutLeavingSnapshot(t *testing.T) {
	a, dir := newBackupTestApp(t)
	rec := call(t, a.handleBackupExport, http.MethodGet, "/api/backup/export", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("Content-Type = %q", ct)
	}
	cd := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, `attachment; filename="router-vpn-backup-`) || !strings.HasSuffix(cd, `.zip"`) {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	body := rec.Body.Bytes()
	dest := filepath.Join(t.TempDir(), "extracted")
	manifest, err := store.ExtractArchive(bytes.NewReader(body), int64(len(body)), dest)
	if err != nil {
		t.Fatalf("exported archive failed verification: %v", err)
	}
	got := map[string]bool{}
	for _, f := range manifest.Files {
		got[f.Name] = true
	}
	for _, want := range []string{"state.json", "state.key", "usage.json", "history.json"} {
		if !got[want] {
			t.Errorf("exported archive missing %s (files=%v)", want, manifest.Files)
		}
	}
	// The exported state must still be ciphertext, with the key bundled alongside.
	raw, err := os.ReadFile(filepath.Join(dest, "state.json"))
	if err != nil || !bytes.HasPrefix(raw, []byte(store.StateCipherMagic)) {
		t.Fatalf("exported state.json should be encrypted: %v %q", err, raw)
	}
	key, _ := os.ReadFile(filepath.Join(dest, "state.key"))
	if len(key) != 32 {
		t.Fatalf("exported state.key len = %d", len(key))
	}
	// Export must not leave a snapshot behind or prune history.
	snaps, err := store.ListSnapshots(dir)
	if err != nil || len(snaps) != 0 {
		t.Fatalf("export left snapshots: %v %v", snaps, err)
	}
	events := auditEvents(a)
	if len(events) == 0 || !strings.Contains(events[len(events)-1].Message, "导出数据备份") {
		t.Fatalf("export audit event missing: %+v", events)
	}
	if strings.Contains(events[len(events)-1].Details, string(key)) {
		t.Fatal("export audit event leaked state.key")
	}
}

func TestBackupExportRejectsWrongMethod(t *testing.T) {
	a, _ := newBackupTestApp(t)
	assertErr(t, call(t, a.handleBackupExport, http.MethodPost, "/api/backup/export", ""), http.StatusMethodNotAllowed, "method_not_allowed")
	assertErr(t, call(t, a.handleBackupImport, http.MethodGet, "/api/backup/import", ""), http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestBackupImportRestoresAndFreezes(t *testing.T) {
	a, dir := newBackupTestApp(t)
	origKey, err := os.ReadFile(stateKeyFile())
	if err != nil {
		t.Fatal(err)
	}
	// Archive deliberately omits history.json (managed file absent from snapshot).
	zipBytes := buildArchiveFromFiles(t, map[string][]byte{
		"state.json": mustRead(t, statePath),
		"state.key":  origKey,
		"usage.json": mustRead(t, usagePath),
	})
	// Diverge the live data after the export.
	a.State.PublicHost = "mutated.example"
	a.State.AdminUser = "mutated-admin"
	if err := a.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usagePath, []byte(`{"version":999}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usage.MarkerPath(usagePath), []byte(`{"reason":"测试"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(historyPath, []byte(`{"points":[1]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(eventsPath, []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}

	rec := importBackup(t, a, zipBytes, "pass1234")
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d body=%s", rec.Code, rec.Body.String())
	}
	data := envelopeData(t, rec)
	if data["ok"] != true || data["restarting"] != false {
		t.Fatalf("import data = %+v", data)
	}
	if data["files"].(float64) != 3 || data["removed"].(float64) != 2 {
		t.Fatalf("import counts = %+v", data)
	}
	// State restored and still decryptable with the original key.
	if got, _ := os.ReadFile(stateKeyFile()); !bytes.Equal(got, origKey) {
		t.Fatal("state.key changed by restore")
	}
	plain, _, err := stateCipher().Decrypt(mustRead(t, statePath))
	if err != nil {
		t.Fatalf("decrypt restored state: %v", err)
	}
	var st domain.State
	if err := json.Unmarshal(plain, &st); err != nil {
		t.Fatal(err)
	}
	if st.PublicHost != "vpn.example.com" || st.AdminUser != "admin" || len(st.Users) != 1 {
		t.Fatalf("restored state = %+v", st)
	}
	if _, err := os.Stat(historyPath); !os.IsNotExist(err) {
		t.Fatalf("managed history.json absent from snapshot survived import: %v", err)
	}
	if _, err := os.Stat(eventsPath); err != nil {
		t.Fatalf("import audit should recreate events.json: %v", err)
	}
	if _, err := os.Stat(usage.MarkerPath(usagePath)); !os.IsNotExist(err) {
		t.Fatalf("untrusted marker survived import: %v", err)
	}
	if ok, reason := usage.Load(usagePath).Trusted(); !ok {
		t.Fatalf("restored ledger untrusted: %s", reason)
	}
	// The import event lands in the restored events file (not overwritten by old memory).
	evRaw, err := os.ReadFile(eventsPath)
	if err != nil {
		t.Fatal(err)
	}
	var events []domain.Event
	if err := json.Unmarshal(evRaw, &events); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Message != "导入数据备份" || events[0].Category != "audit" {
		t.Fatalf("events after import = %+v", events)
	}
	if strings.Contains(events[0].Details, "pass1234") || strings.Contains(events[0].Details, string(origKey)) {
		t.Fatalf("import audit event leaked secrets: %s", events[0].Details)
	}
	// Persistence is frozen: further state writes fail, in-memory events cannot flush.
	if !a.frozen.Load() {
		t.Fatal("import did not freeze persistence")
	}
	if err := a.saveLocked(); !errors.Is(err, errPersistenceFrozen) {
		t.Fatalf("saveLocked after import = %v, want errPersistenceFrozen", err)
	}
	a.system.FlushHistory()
	if _, err := os.Stat(historyPath); !os.IsNotExist(err) {
		t.Fatalf("frozen sampler wrote history.json: %v", err)
	}
	// Further imports and exports are refused until restart.
	assertErr(t, importBackup(t, a, zipBytes, "pass1234"), http.StatusConflict, "backup.restart_required")
	assertErr(t, call(t, a.handleBackupExport, http.MethodGet, "/api/backup/export", ""), http.StatusConflict, "backup.restart_required")
	// The imported snapshot stays in backup history for CLI restore/rollback,
	// alongside the pre-restore snapshot taken by RestoreManaged.
	snaps, err := store.ListSnapshots(dir)
	if err != nil || len(snaps) != 2 {
		t.Fatalf("snapshots after import = %v %v, want 2", snaps, err)
	}
}

func TestBackupImportRequiresCurrentPassword(t *testing.T) {
	a, dir := newBackupTestApp(t)
	zipBytes := exportBackup(t, a)
	before := mustRead(t, statePath)
	rec := importBackup(t, a, zipBytes, "wrong-password")
	assertErr(t, rec, http.StatusBadRequest, "auth.wrong_password")
	if a.frozen.Load() {
		t.Fatal("failed password import froze persistence")
	}
	if !bytes.Equal(before, mustRead(t, statePath)) {
		t.Fatal("state changed after wrong password")
	}
	snaps, _ := store.ListSnapshots(dir)
	if len(snaps) != 0 {
		t.Fatalf("rejected import left snapshots: %+v", snaps)
	}
}

func TestBackupImportRejectsMalformedUploads(t *testing.T) {
	a, _ := newBackupTestApp(t)
	rec := importBackup(t, a, []byte("not a zip"), "pass1234")
	assertErr(t, rec, http.StatusBadRequest, "backup.invalid_archive")

	// Missing file part.
	rec = httptest.NewRecorder()
	a.handleBackupImport(rec, multipartRequest(t, map[string]string{"password": "pass1234"}, nil, ""))
	assertErr(t, rec, http.StatusBadRequest, "backup.missing_file")

	// Not multipart at all.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/backup/import", strings.NewReader("raw"))
	req.Header.Set("Content-Type", "text/plain")
	a.handleBackupImport(rec, req)
	assertErr(t, rec, http.StatusBadRequest, "backup.bad_upload")

	// Empty file part.
	rec = httptest.NewRecorder()
	a.handleBackupImport(rec, multipartRequest(t, map[string]string{"password": "pass1234"}, []byte{}, "empty.zip"))
	assertErr(t, rec, http.StatusBadRequest, "backup.invalid_archive")
	if a.frozen.Load() {
		t.Fatal("malformed uploads froze persistence")
	}
}

func TestBackupImportRejectsUnsafeOrUnusableContents(t *testing.T) {
	validState := []byte(`{"admin_user":"other","admin_password_hash":"x"}`)
	cases := []struct {
		name  string
		files map[string][]byte
		msg   string
	}{
		{
			name:  "unknown file",
			files: map[string][]byte{"state.json": validState, "rogue.json": []byte(`{}`)},
			msg:   "rogue.json",
		},
		{
			name:  "missing state",
			files: map[string][]byte{"usage.json": []byte(`{"version":2}`)},
			msg:   "缺少",
		},
		{
			name:  "state without credentials",
			files: map[string][]byte{"state.json": []byte(`{"admin_user":""}`)},
			msg:   "凭据",
		},
		{
			name:  "state not json",
			files: map[string][]byte{"state.json": []byte(`{broken`)},
			msg:   "JSON",
		},
		{
			name:  "state ciphertext without key",
			files: map[string][]byte{"state.json": append([]byte(store.StateCipherMagic), bytes.Repeat([]byte{1}, 40)...)},
			msg:   "state.key",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, dir := newBackupTestApp(t)
			before := mustRead(t, statePath)
			zipBytes := buildArchiveFromFiles(t, tc.files)
			rec := importBackup(t, a, zipBytes, "pass1234")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			_, code := decodeEnvelope(t, rec)
			if code != "backup.invalid_archive" || !strings.Contains(rec.Body.String(), tc.msg) {
				t.Fatalf("body = %s, want invalid_archive mentioning %q", rec.Body.String(), tc.msg)
			}
			if a.frozen.Load() {
				t.Fatal("rejected import froze persistence")
			}
			if !bytes.Equal(before, mustRead(t, statePath)) {
				t.Fatal("rejected import changed state.json")
			}
			snaps, _ := store.ListSnapshots(dir)
			if len(snaps) != 0 {
				t.Fatalf("rejected import left snapshots: %+v", snaps)
			}
		})
	}
}

func TestBackupImportApplyFailureStaysFrozen(t *testing.T) {
	a, _ := newBackupTestApp(t)
	zipBytes := exportBackup(t, a)
	before := mustRead(t, statePath)
	// Replace a managed file with a directory so taking the pre-restore
	// snapshot fails; the handler must report failure and keep writes frozen.
	if err := os.Remove(usagePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(usagePath, 0700); err != nil {
		t.Fatal(err)
	}
	rec := importBackup(t, a, zipBytes, "pass1234")
	assertErr(t, rec, http.StatusInternalServerError, "backup.apply_failed")
	if !a.frozen.Load() {
		t.Fatal("failed apply did not stay frozen")
	}
	if !bytes.Equal(before, mustRead(t, statePath)) {
		t.Fatal("failed apply changed state.json")
	}
}

func TestBackupImportWithStateKeyFromAnotherMachine(t *testing.T) {
	src := t.TempDir()
	srcKey := bytes.Repeat([]byte("K"), 32)
	if err := os.WriteFile(filepath.Join(src, "state.key"), srcKey, 0600); err != nil {
		t.Fatal(err)
	}
	enc, err := store.StateCipher{KeyPath: filepath.Join(src, "state.key")}.Encrypt([]byte(`{"admin_user":"imported","admin_password_hash":"hash"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "state.json"), enc, 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Snapshot(src, []string{"state.json", "state.key"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := store.WriteArchive(&buf, snap); err != nil {
		t.Fatal(err)
	}

	a, dir := newBackupTestApp(t)
	if err := os.WriteFile(filepath.Join(dir, "state.json.bak"), []byte("bak"), 0600); err != nil {
		t.Fatal(err)
	}
	rec := importBackup(t, a, buf.Bytes(), "pass1234")
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got, _ := os.ReadFile(stateKeyFile()); !bytes.Equal(got, srcKey) {
		t.Fatal("imported state.key not written")
	}
	plain, _, err := stateCipher().Decrypt(mustRead(t, statePath))
	if err != nil || !strings.Contains(string(plain), `"imported"`) {
		t.Fatalf("state not restored/decryptable: %v %q", err, plain)
	}
}

func TestBackupArchiveManifestCoversEveryEntry(t *testing.T) {
	a, _ := newBackupTestApp(t)
	zipBytes := exportBackup(t, a)
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatal(err)
	}
	var manifest store.Manifest
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
		if f.Name == "manifest.json" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if _, err := buf.ReadFrom(rc); err != nil {
				t.Fatal(err)
			}
			rc.Close()
			if err := json.Unmarshal(buf.Bytes(), &manifest); err != nil {
				t.Fatal(err)
			}
		}
	}
	if manifest.Version != store.ManifestVersion || len(manifest.Files) == 0 {
		t.Fatalf("manifest = %+v", manifest)
	}
	if len(names) != len(manifest.Files)+1 {
		t.Fatalf("zip entries = %v, manifest files = %+v", names, manifest.Files)
	}
	for _, entry := range manifest.Files {
		if !names[entry.Name] {
			t.Fatalf("manifest file %s missing from archive", entry.Name)
		}
		sum := sha256.Sum256([]byte("not-used"))
		if entry.SHA256 == hex.EncodeToString(sum[:]) {
			t.Fatal("unexpected hash collision placeholder")
		}
	}
	_ = time.Second
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func TestBackupRoutesRequireSessionAndCSRF(t *testing.T) {
	a, _ := newBackupTestApp(t)
	a.sessions["tok"] = &adminSession{Token: "tok", Username: "admin", CSRF: "csrf", Expires: time.Now().Add(time.Hour)}
	h := a.routes()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/backup/export", nil))
	assertErr(t, rec, http.StatusUnauthorized, "auth.unauthenticated")

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/backup/export", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "tok"})
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("authenticated export status=%d ct=%q body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/backup/import", strings.NewReader("x"))
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "tok"})
	h.ServeHTTP(rec, req)
	assertErr(t, rec, http.StatusForbidden, "auth.csrf")
}

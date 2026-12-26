package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"router-vpn/internal/api"
)

func TestHandleCA(t *testing.T) {
	old := caCertPath
	t.Cleanup(func() { caCertPath = old })
	app := &App{}

	rec := httptest.NewRecorder()
	app.handleCA(rec, httptest.NewRequest(http.MethodPost, "/api/ca", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != http.MethodGet {
		t.Errorf("Allow = %q, want GET", got)
	}

	dir := t.TempDir()
	caCertPath = filepath.Join(dir, "missing.crt")
	rec = httptest.NewRecorder()
	app.handleCA(rec, httptest.NewRequest(http.MethodGet, "/api/ca", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("missing CA status = %d, want 500", rec.Code)
	}
	var payload api.ErrorPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error payload: %v", err)
	}
	if payload.Code != "ca.missing" {
		t.Errorf("error code = %q, want ca.missing", payload.Code)
	}

	caCertPath = filepath.Join(dir, "ca.crt")
	pem := "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	if err := os.WriteFile(caCertPath, []byte(pem), 0600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	app.handleCA(rec, httptest.NewRequest(http.MethodGet, "/api/ca", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET CA status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != pem {
		t.Fatalf("body = %q, want PEM", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/x-pem-file" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "router-vpn-ca.crt") {
		t.Errorf("Content-Disposition = %q", cd)
	}
}

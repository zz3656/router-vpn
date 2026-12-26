package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func captureLogOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	return &buf
}

func TestWithAccessLogSkipsRoutineGETAndLogsMutationsAnd5xx(t *testing.T) {
	buf := captureLogOutput(t)
	h := withAccessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/boom":
			writeAPIError(w, http.StatusInternalServerError, "boom", "boom")
		case "/api/users":
			w.WriteHeader(http.StatusCreated)
		}
	}))
	do := func(method, target string) {
		req := httptest.NewRequest(method, target, nil)
		req.RemoteAddr = "192.0.2.10:4567"
		h.ServeHTTP(httptest.NewRecorder(), req)
	}

	do(http.MethodGet, "/api/status")
	if buf.Len() != 0 {
		t.Fatalf("routine GET must not log: %q", buf.String())
	}

	do(http.MethodPost, "/api/users?next=1")
	line := buf.String()
	for _, want := range []string{
		"access[api]:", "status=201", "method=POST", "path=/api/users",
		"remote=192.0.2.10", "query=next=1",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("mutation log missing %q: %q", want, line)
		}
	}

	buf.Reset()
	do(http.MethodGet, "/api/boom")
	if !strings.Contains(buf.String(), "status=500") || !strings.Contains(buf.String(), "method=GET") {
		t.Fatalf("5xx GET must be logged: %q", buf.String())
	}

	buf.Reset()
	do(http.MethodPost, "/not-api")
	if buf.Len() != 0 {
		t.Fatalf("non-API requests must not log: %q", buf.String())
	}
}

func TestStatusRecorderDefaultsAndWriteHeader(t *testing.T) {
	rec := httptest.NewRecorder()
	sr := &statusRecorder{ResponseWriter: rec}
	if _, err := sr.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	if sr.status != http.StatusOK {
		t.Fatalf("Write without WriteHeader recorded status %d, want 200", sr.status)
	}

	rec2 := httptest.NewRecorder()
	sr2 := &statusRecorder{ResponseWriter: rec2}
	sr2.WriteHeader(http.StatusNoContent)
	if sr2.status != http.StatusNoContent {
		t.Fatalf("WriteHeader recorded status %d, want 204", sr2.status)
	}
}

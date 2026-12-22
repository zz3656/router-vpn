package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestEventLogPersistsAndTrims(t *testing.T) {
	old := eventsPath
	eventsPath = filepath.Join(t.TempDir(), "events.json")
	defer func() { eventsPath = old }()

	app := &App{}
	for i := 0; i < maxEventLog+5; i++ {
		app.appendEventLockedC("info", "auth", fmt.Sprintf("msg-%d", i), "remote=192.0.2.10")
	}
	info, err := os.Stat(eventsPath)
	if err != nil {
		t.Fatalf("events file missing: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("events file mode = %o, want 600", perm)
	}
	loaded := loadEventsFile(eventsPath)
	if len(loaded) != maxEventLog {
		t.Fatalf("loaded %d events, want %d", len(loaded), maxEventLog)
	}
	if loaded[0].Message != "msg-5" || loaded[len(loaded)-1].Message != fmt.Sprintf("msg-%d", maxEventLog+4) {
		t.Errorf("unexpected persisted range: first=%q last=%q", loaded[0].Message, loaded[len(loaded)-1].Message)
	}
	if loaded[0].Time == "" || loaded[0].Level != "info" {
		t.Errorf("persisted event missing fields: %+v", loaded[0])
	}
	if loaded[0].Category != "auth" || loaded[0].Details != "remote=192.0.2.10" {
		t.Errorf("persisted event missing category/details: %+v", loaded[0])
	}
}

func TestLoadEventsInvalidFileIsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.json")
	if err := os.WriteFile(path, []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if events := loadEventsFile(path); len(events) != 0 {
		t.Fatalf("corrupt event log should load empty, got %+v", events)
	}
	if events := loadEventsFile(filepath.Join(t.TempDir(), "missing.json")); len(events) != 0 {
		t.Fatalf("missing event log should load empty, got %+v", events)
	}
}

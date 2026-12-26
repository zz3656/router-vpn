package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEventLogPersistsAndTrims(t *testing.T) {
	old := eventsPath
	eventsPath = filepath.Join(t.TempDir(), "events.json")
	defer func() { eventsPath = old }()

	app := &App{}
	for i := 0; i < maxEventLog+5; i++ {
		app.appendEventC("info", "auth", fmt.Sprintf("msg-%d", i), "remote=192.0.2.10")
	}
	app.flushEventsNow()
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
	dir := t.TempDir()
	path := filepath.Join(dir, "events.json")
	if err := os.WriteFile(path, []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if events := loadEventsFile(path); len(events) != 0 {
		t.Fatalf("corrupt event log should load empty, got %+v", events)
	}
	// The broken file must be kept: the next event write would otherwise
	// overwrite the only copy of the log.
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("corrupt event log should be moved aside, got %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	kept := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "events.json.corrupt-") {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("no quarantined copy of the event log: %+v", entries)
	}
	if events := loadEventsFile(filepath.Join(t.TempDir(), "missing.json")); len(events) != 0 {
		t.Fatalf("missing event log should load empty, got %+v", events)
	}
}

func TestEventLogCoalescedFlush(t *testing.T) {
	oldPath, oldDelay := eventsPath, eventsFlushDelay
	eventsPath = filepath.Join(t.TempDir(), "events.json")
	eventsFlushDelay = 20 * time.Millisecond
	defer func() { eventsPath, eventsFlushDelay = oldPath, oldDelay }()

	app := &App{}
	for i := 0; i < 50; i++ {
		app.appendEventC("info", "client", fmt.Sprintf("burst-%d", i), "")
	}
	// 突发事件只在内存累积，随后由合并写盘一次落盘，顺序与数量不能丢。
	deadline := time.Now().Add(3 * time.Second)
	for {
		loaded := loadEventsFile(eventsPath)
		if len(loaded) == 50 {
			if loaded[0].Message != "burst-0" || loaded[49].Message != "burst-49" {
				t.Fatalf("unexpected persisted range: first=%q last=%q", loaded[0].Message, loaded[49].Message)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("debounced flush did not persist events, got %d", len(loaded))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

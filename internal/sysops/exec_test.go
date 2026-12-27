package sysops

import (
	"strings"
	"testing"
	"time"
)

func TestExecTimeout(t *testing.T) {
	// 卡住的子进程必须被超时杀掉，而不是一直挂住调用方。
	start := time.Now()
	if _, err := Output(150*time.Millisecond, "sh", "-c", "sleep 5"); err == nil {
		t.Fatal("expected timeout error for sleeping command")
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("timeout took %v, want ~150ms+WaitDelay", elapsed)
	}
	// 正常命令与 Stdin 管道不受影响。
	out, err := Output(TimeoutProbe, "sh", "-c", "printf ok")
	if err != nil || string(out) != "ok" {
		t.Fatalf("Output ok = %q, %v", out, err)
	}
	cmd, cancel := Command(TimeoutProbe, "sh", "-c", "cat")
	defer cancel()
	cmd.Stdin = strings.NewReader("hello")
	out, err = cmd.Output()
	if err != nil || string(out) != "hello" {
		t.Fatalf("piped command = %q, %v", out, err)
	}
	if err := RunTimeout(TimeoutProbe, "sh", "-c", "exit 0"); err != nil {
		t.Fatalf("RunTimeout exit 0: %v", err)
	}
	if err := RunTimeout(TimeoutProbe, "sh", "-c", "exit 3"); err == nil {
		t.Fatal("RunTimeout should return non-zero exit error")
	}
	if _, err := CombinedOutput(TimeoutProbe, "sh", "-c", "printf err >&2; exit 1"); err == nil {
		t.Fatal("CombinedOutput should return error")
	}
}

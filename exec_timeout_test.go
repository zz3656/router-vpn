package main

import (
	"strings"
	"testing"
	"time"
)

func TestExecTimeout(t *testing.T) {
	// 卡住的子进程必须被超时杀掉，而不是一直挂住调用方。
	start := time.Now()
	if _, err := outputTimeout(150*time.Millisecond, "sh", "-c", "sleep 5"); err == nil {
		t.Fatal("expected timeout error for sleeping command")
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("timeout took %v, want ~150ms+WaitDelay", elapsed)
	}
	// 正常命令与 Stdin 管道不受影响。
	out, err := outputTimeout(cmdTimeoutProbe, "sh", "-c", "printf ok")
	if err != nil || string(out) != "ok" {
		t.Fatalf("outputTimeout ok = %q, %v", out, err)
	}
	cmd, cancel := commandTimeout(cmdTimeoutProbe, "sh", "-c", "cat")
	defer cancel()
	cmd.Stdin = strings.NewReader("hello")
	out, err = cmd.Output()
	if err != nil || string(out) != "hello" {
		t.Fatalf("piped command = %q, %v", out, err)
	}
	if err := runTimeout(cmdTimeoutProbe, "sh", "-c", "exit 0"); err != nil {
		t.Fatalf("runTimeout exit 0: %v", err)
	}
	if err := runTimeout(cmdTimeoutProbe, "sh", "-c", "exit 3"); err == nil {
		t.Fatal("runTimeout should return non-zero exit error")
	}
	if _, err := combinedOutputTimeout(cmdTimeoutProbe, "sh", "-c", "printf err >&2; exit 1"); err == nil {
		t.Fatal("combinedOutputTimeout should return error")
	}
}

package domain

import (
	"os"
	"strings"
	"testing"
)

// TestNoSystemAccess 守住 internal/domain 的边界：这个包只做纯计算，不能碰文件、
// 进程或网络；等，唯一允许的 os 调用是读环境变量（BillingLocation 取计费时区
// ROUTER_VPN_BILLING_TZ）。net 只用来 net.ParseIP 校验地址，不许 Dial / Listen。
func TestNoSystemAccess(t *testing.T) {
	forbiddenImports := []string{`"os/exec"`, `"net/http"`, `"syscall"`, `"io"`, `"io/fs"`, `"path/filepath"`, `"database/sql"`}
	forbiddenCalls := []string{
		"os.ReadFile(", "os.WriteFile(", "os.Open(", "os.OpenFile(", "os.Create(",
		"os.Mkdir", "os.Remove", "os.Rename(", "os.Stat(", "os.Lstat(", "os.ReadDir(",
		"net.Dial", "net.Listen", "exec.Command", "http.",
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		src := string(raw)
		checked++
		for _, bad := range forbiddenImports {
			if strings.Contains(src, bad) {
				t.Errorf("%s 导入了禁止的包 %s：domain 必须零系统副作用", name, bad)
			}
		}
		for _, bad := range forbiddenCalls {
			if strings.Contains(src, bad) {
				t.Errorf("%s 调用了 %s：domain 必须零系统副作用", name, bad)
			}
		}
	}
	if checked == 0 {
		t.Fatal("没有读到任何 domain 源文件，测试没测到东西")
	}
}

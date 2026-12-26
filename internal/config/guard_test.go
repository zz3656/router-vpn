package config

import (
	"os"
	"strings"
	"testing"
)

// TestNoSystemAccess 守住 internal/config 的边界：这里只拼文本，不写文件、不执行
// 命令、不读环境变量，也不碰网络。
func TestNoSystemAccess(t *testing.T) {
	forbiddenImports := []string{`"os"`, `"os/exec"`, `"net"`, `"net/http"`, `"syscall"`, `"io"`, `"io/fs"`, `"path/filepath"`, `"database/sql"`}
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
				t.Errorf("%s 导入了禁止的包 %s：config 只做文本渲染", name, bad)
			}
		}
	}
	if checked == 0 {
		t.Fatal("没有读到任何 config 源文件，测试没测到东西")
	}
}

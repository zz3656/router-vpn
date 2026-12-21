package main

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shortUnixSocketPath returns a socket path short enough for macOS's 104-byte
// sun_path limit; t.TempDir() under /var/folders is too long there.
func shortUnixSocketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rvsock")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "mgmt.sock")
}

func TestOpenVPNManagementCommand(t *testing.T) {
	sock := shortUnixSocketPath(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	old := openVPNManagementSocket
	openVPNManagementSocket = sock
	defer func() { openVPNManagementSocket = old }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte(">INFO:OpenVPN Management Interface Version 5 -- type 'help' for more info\r\n"))
		line, _ := bufio.NewReader(conn).ReadString('\n')
		if strings.TrimSpace(line) == "client-kill 7" {
			_, _ = conn.Write([]byte("SUCCESS: client-kill command succeeded\r\n"))
		} else {
			_, _ = conn.Write([]byte("ERROR: client not found\r\n"))
		}
	}()
	if err := terminateOpenVPNSession("7", "alice"); err != nil {
		t.Fatalf("terminate: %v", err)
	}
	<-done
}

func TestOpenVPNManagementCommandError(t *testing.T) {
	sock := shortUnixSocketPath(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	old := openVPNManagementSocket
	openVPNManagementSocket = sock
	defer func() { openVPNManagementSocket = old }()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte(">INFO:OpenVPN Management Interface Version 5 -- type 'help' for more info\r\n"))
		_, _ = bufio.NewReader(conn).ReadString('\n')
		_, _ = conn.Write([]byte("ERROR: client not found\r\n"))
	}()
	if err := terminateOpenVPNSession("99", "alice"); err == nil {
		t.Fatal("expected management error")
	}
	if err := terminateOpenVPNSession("bad id", "alice"); err == nil {
		t.Fatal("expected invalid client id error")
	}
	if err := terminateOpenVPNSession("", "../alice"); err == nil {
		t.Fatal("expected invalid username error")
	}
}

package app

// cli.go：子命令分发（serve / init / repair / snapshot / restore / auth-file / info / ledger-reset / reset-password / reset-2fa）；进程入口在 cmd/router-vpn/main.go。

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"router-vpn/internal/store"
	"router-vpn/internal/sysops"
)

// Main runs the CLI using os.Args.
func Main() {
	log.SetFlags(log.LstdFlags)
	// sysops 里尽力而为的步骤（NAT 重载）失败时只记日志，接到标准日志上。
	sysops.Logf = log.Printf
	if len(os.Args) < 2 {
		lock := mustLockDataDir()
		defer lock.Unlock()
		serve()
		return
	}
	switch os.Args[1] {
	case "init":
		runLocked("init", initInstall)
	case "repair":
		runLocked("repair", repairInstall)
	case "serve":
		lock := mustLockDataDir()
		defer lock.Unlock()
		serve()
	case "auth-file":
		// Read-only, and called by OpenVPN for every authentication: no lock.
		// Writers publish files with an atomic rename, so a reader always sees
		// a whole file.
		if len(os.Args) < 3 || !authFile(os.Args[2]) {
			os.Exit(1)
		}
	case "info":
		if err := stateInfo(os.Stdout); err != nil {
			log.Fatalf("info failed: %v", err)
		}
	case "snapshot":
		if err := snapshotData(); err != nil {
			log.Fatalf("snapshot failed: %v", err)
		}
	case "restore":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: router-vpn restore <snapshot-dir>")
			os.Exit(2)
		}
		if err := restoreData(os.Args[2]); err != nil {
			log.Fatalf("restore failed: %v", err)
		}
	case "ledger-reset":
		if err := resetLedger(); err != nil {
			log.Fatalf("ledger reset failed: %v", err)
		}
	case "reset-password":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: router-vpn reset-password <new-password>")
			os.Exit(2)
		}
		runLocked("reset-password", func() error { return resetAdminPassword(os.Args[2]) })
		fmt.Println("管理员口令已重设；请重启 panel 后使用新口令登录")
	case "reset-2fa":
		runLocked("reset-2fa", resetAdminTOTP)
		fmt.Println("管理员两步验证已关闭；请重启 panel 后使用密码登录")
	default:
		fmt.Fprintln(os.Stderr, "usage: router-vpn [init|repair|serve|auth-file <file>|info|snapshot|restore <snapshot-dir>|ledger-reset|reset-password <new-password>|reset-2fa]")
		os.Exit(2)
	}
}

// mustLockDataDir takes the single-writer lock on the data directory. Two
// writers (a `repair` next to a live panel, a second panel instance) used to
// overwrite each other's state.json; the lock makes the second one fail loudly
// instead.
func mustLockDataDir() *store.DirLock {
	lock, err := store.LockDir(filepath.Dir(statePath))
	if err != nil {
		log.Fatalf("data directory lock: %v", err)
	}
	return lock
}
func runLocked(label string, fn func() error) {
	lock := mustLockDataDir()
	err := fn()
	_ = lock.Unlock()
	if err != nil {
		log.Fatalf("%s failed: %v", label, err)
	}
}

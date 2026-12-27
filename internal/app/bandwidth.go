package app

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"strings"

	"router-vpn/internal/bandwidth"
	"router-vpn/internal/domain"
	"router-vpn/internal/session"
	"router-vpn/internal/sysops"
)

var bandwidthScriptPath = envOrDefault("ROUTER_VPN_BANDWIDTH_SCRIPT", "/opt/router-vpn/bandwidth.sh")

// syncBandwidth is called from the session watcher. It only rewrites/runs tc
// when the desired rule set changes, avoiding a qdisc reset every 2 seconds.
func (a *App) syncBandwidth(sessions []session.VPNSession) {
	if bandwidthScriptPath == "" {
		return
	}
	a.mu.Lock()
	users := append([]domain.User(nil), a.State.Users...)
	a.mu.Unlock()
	rules := bandwidth.CollectRules(users, sessions)
	script := bandwidth.BuildScript(rules)
	sum := sha256.Sum256([]byte(script))
	sig := hex.EncodeToString(sum[:])
	a.bandwidthMu.Lock()
	if sig == a.bandwidthSig {
		a.bandwidthMu.Unlock()
		return
	}
	a.bandwidthMu.Unlock()
	if os.Geteuid() != 0 {
		return
	}
	if err := writeExecutableAtomic(bandwidthScriptPath, []byte(script)); err != nil {
		log.Printf("bandwidth script write failed: %v", err)
		return
	}
	out, err := sysops.CombinedOutput(sysops.TimeoutAction, "/bin/sh", bandwidthScriptPath)
	if err != nil {
		log.Printf("bandwidth script failed: %v: %s", err, strings.TrimSpace(string(out)))
		return
	}
	a.bandwidthMu.Lock()
	a.bandwidthSig = sig
	a.bandwidthMu.Unlock()
}

// writeExecutableAtomic 原子地替换可执行脚本（临时文件 + fsync + rename），
// 避免 /bin/sh 读到写了一半的限速脚本。
func writeExecutableAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return sysops.WriteConfig(path, data, 0755)
}

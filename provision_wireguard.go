package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"router-vpn/internal/config"
	"router-vpn/internal/domain"
	"router-vpn/internal/sysops"
)

func writeWireGuardConfig(st domain.State) error {
	if err := os.MkdirAll("/etc/wireguard", 0700); err != nil {
		return err
	}
	return sysops.WriteConfig(wireGuardConf, []byte(config.WireGuardConfigText(st)), 0600)
}

func syncWireGuard() error {
	if err := runTimeout(cmdTimeoutProbe, "wg", "show", "wg0"); err != nil {
		return nil
	}
	data, err := outputTimeout(cmdTimeoutProbe, "wg-quick", "strip", "wg0")
	if err != nil {
		return fmt.Errorf("wg-quick strip wg0: %v", err)
	}
	cmd, cancel := commandTimeout(cmdTimeoutAction, "wg", "syncconf", "wg0", "/dev/stdin")
	defer cancel()
	cmd.Stdin = bytes.NewReader(data)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("wg syncconf wg0: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func terminateWireGuardSession(publicKey string) error {
	key := strings.TrimSpace(publicKey)
	if decoded, err := base64.StdEncoding.DecodeString(key); err != nil || len(decoded) != 32 {
		return fmt.Errorf("WireGuard 公钥格式错误")
	}
	out, err := outputTimeout(cmdTimeoutProbe, "wg", "show", "wg0", "dump")
	if err != nil {
		return fmt.Errorf("无法读取 WireGuard 状态：%v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	found := false
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == key {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("会话不存在或已断开")
	}
	if o, err := combinedOutputTimeout(cmdTimeoutAction, "wg", "set", "wg0", "peer", key, "remove"); err != nil {
		return fmt.Errorf("wg set remove: %v: %s", err, strings.TrimSpace(string(o)))
	}
	scheduleWireGuardKickRestore(key)
	return nil
}

// wireGuardKickCooldown is how long a kicked WireGuard peer stays removed
// before the managed config is re-synced into the running interface. The
// peer entry stays in wg0.conf, so the client reconnects on its next
// handshake once the peer is restored.
const wireGuardKickCooldown = 15 * time.Second

var (
	wireGuardKickMu sync.Mutex
	wireGuardKicks  = map[string]bool{}
)

func scheduleWireGuardKickRestore(publicKey string) {
	wireGuardKickMu.Lock()
	defer wireGuardKickMu.Unlock()
	if wireGuardKicks[publicKey] {
		return
	}
	wireGuardKicks[publicKey] = true
	time.AfterFunc(wireGuardKickCooldown, func() {
		wireGuardKickMu.Lock()
		delete(wireGuardKicks, publicKey)
		wireGuardKickMu.Unlock()
		_ = syncWireGuard()
	})
}

func wireGuardClientConfig(publicHost string, port int, serverPub string, user domain.User, dns []string, adv domain.WireGuardAdvanced) string {
	if port < 1 || port > 65535 {
		port = domain.DefaultWireGuardPort
	}
	adv = adv.Effective()
	var b strings.Builder
	b.WriteString("[Interface]\n")
	fmt.Fprintf(&b, "PrivateKey = %s\n", user.WGPrivateKey)
	fmt.Fprintf(&b, "Address = %s/24\n", user.WGAddress)
	fmt.Fprintf(&b, "MTU = %d\n", adv.MTU)
	if len(dns) == 0 {
		dns = domain.DefaultDNS
	}
	fmt.Fprintf(&b, "DNS = %s\n\n", strings.Join(dns, ", "))
	b.WriteString("[Peer]\n")
	fmt.Fprintf(&b, "PublicKey = %s\n", serverPub)
	if user.WGPreSharedKey != "" && !adv.DisablePSK {
		fmt.Fprintf(&b, "PresharedKey = %s\n", user.WGPreSharedKey)
	}
	fmt.Fprintf(&b, "Endpoint = %s:%d\n", publicHost, port)
	fmt.Fprintf(&b, "AllowedIPs = %s\n", adv.AllowedIPsText())
	if adv.Keepalive > 0 {
		fmt.Fprintf(&b, "PersistentKeepalive = %d\n", adv.Keepalive)
	}
	return b.String()
}

func wgGenKey() (string, error) {
	return execute("wg", "genkey")
}

func wgPubKey(privateKey string) (string, error) {
	cmd, cancel := commandTimeout(cmdTimeoutProbe, "wg", "pubkey")
	defer cancel()
	cmd.Stdin = strings.NewReader(privateKey + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("wg pubkey: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func wgGenPSK() (string, error) {
	return execute("wg", "genpsk")
}

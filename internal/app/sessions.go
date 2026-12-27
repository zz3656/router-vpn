package app

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"router-vpn/internal/session"
	"router-vpn/internal/sysops"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/probe"
)

var openVPNStatusPath = envOrDefault("ROUTER_VPN_OPENVPN_STATUS", "/var/lib/router-vpn/openvpn-status.txt")

var l2tpUserMapDir = envOrDefault("ROUTER_VPN_L2TP_MAP_DIR", "/run/router-vpn-l2tp")

func (a *App) handleSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	sessions := a.collectSessionsCached()
	if sessions == nil {
		sessions = []session.VPNSession{}
	}
	a.enrichSessionUsage(sessions, time.Now())
	api.WriteData(w, http.StatusOK, map[string]interface{}{"sessions": sessions})
}

func (a *App) handleSessionClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	var req struct {
		Protocol    string `json:"protocol"`
		Interface   string `json:"interface"`
		ClientID    string `json:"client_id"`
		WGPublicKey string `json:"wg_public_key"`
		Username    string `json:"username"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		api.WriteAPIError(w, http.StatusBadRequest, "session.bad_json", "请求格式错误")
		return
	}
	protocol := strings.ToLower(strings.TrimSpace(req.Protocol))
	if protocol == "" {
		if strings.TrimSpace(req.ClientID) != "" {
			protocol = "openvpn"
		} else {
			protocol = "l2tp"
		}
	}
	switch protocol {
	case "l2tp":
		iface := strings.TrimSpace(req.Interface)
		if !session.IsPPPInterface(iface) {
			api.WriteAPIError(w, http.StatusBadRequest, "session.not_ppp", "只能关闭 ppp 接口的 L2TP 会话")
			return
		}
		if !terminateL2TPSession(iface) {
			api.WriteAPIError(w, http.StatusConflict, "session.not_found", "无法断开会话：接口不存在或会话已结束")
			return
		}
		a.appendEvent("info", "手动断开 L2TP 会话："+iface)
		a.invalidateSessionCache()
		api.WriteData(w, http.StatusOK, map[string]bool{"ok": true})
	case "openvpn":
		clientID := strings.TrimSpace(req.ClientID)
		username := strings.TrimSpace(req.Username)
		if clientID == "" && username == "" {
			api.WriteAPIError(w, http.StatusBadRequest, "session.missing_id", "缺少 OpenVPN 会话标识")
			return
		}
		if clientID != "" && !openVPNClientIDRE.MatchString(clientID) {
			api.WriteAPIError(w, http.StatusBadRequest, "session.invalid_id", "OpenVPN 会话 ID 格式错误")
			return
		}
		if err := terminateOpenVPNSession(clientID, username); err != nil {
			api.WriteAPIError(w, http.StatusConflict, "session.terminate_failed", "无法断开 OpenVPN 会话："+err.Error())
			return
		}
		label := username
		if label == "" {
			label = "client " + clientID
		}
		a.appendEvent("info", "手动断开 OpenVPN 会话："+label)
		a.invalidateSessionCache()
		api.WriteData(w, http.StatusOK, map[string]bool{"ok": true})
	case "wireguard":
		key := strings.TrimSpace(req.WGPublicKey)
		if key == "" {
			api.WriteAPIError(w, http.StatusBadRequest, "session.missing_key", "缺少 WireGuard 公钥")
			return
		}
		if err := terminateWireGuardSession(key); err != nil {
			api.WriteAPIError(w, http.StatusConflict, "session.terminate_failed", "无法断开 WireGuard 会话："+err.Error())
			return
		}
		label := strings.TrimSpace(req.Username)
		if label == "" {
			label = key
		}
		a.appendEvent("info", "手动断开 WireGuard 会话："+label+"（15 秒后自动恢复，客户端可重连）")
		a.invalidateSessionCache()
		api.WriteData(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		api.WriteAPIError(w, http.StatusBadRequest, "session.unsupported_protocol", "不支持的会话协议")
	}
}

func (a *App) collectSessions() []session.VPNSession {
	a.mu.Lock()
	users := append([]domain.User(nil), a.State.Users...)
	a.mu.Unlock()
	sessions := append(openVPNSessions(), wireGuardSessions(users)...)
	sessions = append(sessions, l2tpSessions(users)...)
	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].Protocol != sessions[j].Protocol {
			return sessions[i].Protocol < sessions[j].Protocol
		}
		return sessions[i].Username < sessions[j].Username
	})
	now := time.Now()
	for i := range sessions {
		sessions[i].RemoteIP, sessions[i].RemotePort = session.SplitRemoteIPPort(sessions[i].Remote)
		sessions[i].OnlineSeconds = session.OnlineSeconds(sessions[i], now)
	}
	now2 := time.Now()
	a.applySessionRates(sessions, now2)
	probe.Apply(sessions, now2)
	return sessions
}

const sessionsCacheTTL = time.Second

// collectSessionsCached 让同一时间窗内的只读轮询共享一次 collectSessions 的结果。
// 调用方拿到的是独立副本，可随意附加每请求的数据（例如 enrichSessionUsage）。
// 会话监视线程用 collectSessions() 保持每次新鲜，不走这里。
func (a *App) collectSessionsCached() []session.VPNSession {
	a.sessionCacheMu.Lock()
	if a.sessionCache != nil && time.Since(a.sessionCacheAt) < sessionsCacheTTL {
		out := append([]session.VPNSession(nil), a.sessionCache...)
		a.sessionCacheMu.Unlock()
		return out
	}
	a.sessionCacheMu.Unlock()
	sessions := a.collectSessions()
	a.sessionCacheMu.Lock()
	a.sessionCache = append([]session.VPNSession(nil), sessions...)
	a.sessionCacheAt = time.Now()
	a.sessionCacheMu.Unlock()
	return sessions
}

func openVPNSessions() []session.VPNSession {
	f, err := os.Open(openVPNStatusPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	return session.ParseOpenVPN(f)
}

func wireGuardSessions(users []domain.User) []session.VPNSession {
	out, err := sysops.Output(sysops.TimeoutProbe, "wg", "show", "wg0", "dump")
	if err != nil {
		return nil
	}
	byKey := make(map[string]domain.User, len(users))
	for _, u := range users {
		byKey[u.WGPublicKey] = u
	}
	now := time.Now().Unix()
	seen := make(map[string]bool)
	var sessions []session.VPNSession
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < 7 {
			continue
		}
		latest, _ := strconv.ParseInt(fields[4], 10, 64)
		if latest == 0 || now-latest > 180 {
			continue
		}
		rx, _ := strconv.ParseInt(fields[5], 10, 64)
		tx, _ := strconv.ParseInt(fields[6], 10, 64)
		username := ""
		if u, ok := byKey[fields[0]]; ok {
			username = u.Username
		}
		tunnelIP := ""
		if u, ok := byKey[fields[0]]; ok {
			tunnelIP = u.WGAddress
		}
		endpoint := fields[2]
		if endpoint == "(none)" {
			endpoint = ""
		}
		seen[fields[0]] = true
		started := session.WireGuardSessionSince(fields[0], time.Now())
		sessions = append(sessions, session.VPNSession{
			Protocol:      "wireguard",
			WGPublicKey:   fields[0],
			Username:      username,
			TunnelIP:      tunnelIP,
			Remote:        endpoint,
			Since:         started.UTC().Format(time.RFC3339),
			BytesRx:       rx,
			BytesTx:       tx,
			Online:        true,
			LastHandshake: latest,
		})
	}
	session.WireGuardSessionsPrune(seen)
	return sessions
}

func l2tpSessions(users []domain.User) []session.VPNSession {
	out, err := sysops.Output(sysops.TimeoutProbe, "ip", "-4", "-o", "addr", "show")
	if err != nil {
		return nil
	}
	sessions := session.ParseL2TP(string(out), users, l2tpRemoteEndpoints(), l2tpUsersByInterface())
	for i := range sessions {
		iface := sessions[i].Interface
		if data, err := os.ReadFile("/sys/class/net/" + iface + "/statistics/rx_bytes"); err == nil {
			sessions[i].BytesRx, _ = strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
		}
		if data, err := os.ReadFile("/sys/class/net/" + iface + "/statistics/tx_bytes"); err == nil {
			sessions[i].BytesTx, _ = strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
		}
		if path := pppPidFile(iface); path != "" {
			if info, err := os.Stat(path); err == nil {
				sessions[i].Since = info.ModTime().Format(time.RFC3339)
			}
		}
	}
	return sessions
}

// l2tpUsersByInterface reads the pppd ip-up hook records under
// /run/router-vpn-l2tp. With the L2TP pool assigned dynamically, this is the
// authoritative username mapping for each ppp interface.
func l2tpUsersByInterface() map[string]string {
	result := make(map[string]string)
	entries, err := os.ReadDir(l2tpUserMapDir)
	if err != nil {
		return result
	}
	for _, entry := range entries {
		if entry.IsDir() || !session.IsPPPInterface(entry.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(l2tpUserMapDir, entry.Name()))
		if err != nil {
			continue
		}
		fields := strings.Fields(string(data))
		if len(fields) == 0 || !domain.UsernameRE.MatchString(fields[0]) {
			continue
		}
		result[entry.Name()] = fields[0]
	}
	return result
}

// l2tpRemoteEndpoints maps ppp interface names to the public IP of the L2TP
// peer. It first tries the kernel `ip l2tp` session/tunnel tables; when
// xl2tpd runs with `force userspace = yes` those tables are empty, so it maps
// /run/pppN.pid to the most recent xl2tpd "Call established with IP, PID: N"
// journal line for the same boot. The mapping is best-effort: when neither
// source is readable, the session is still reported without a remote address.
func l2tpRemoteEndpoints() map[string]string {
	result := make(map[string]string)
	sessionOut, err := sysops.Output(sysops.TimeoutProbe, "ip", "l2tp", "show", "session")
	if err == nil && len(sessionOut) > 0 {
		tunnelOut, tunnelErr := sysops.Output(sysops.TimeoutProbe, "ip", "l2tp", "show", "tunnel")
		if tunnelErr == nil && len(tunnelOut) > 0 {
			remotes := session.ParseL2TPTunnelRemotes(string(tunnelOut))
			for iface, tunnelID := range session.ParseL2TPSessionIfaces(string(sessionOut)) {
				if remote := remotes[tunnelID]; remote != "" {
					result[iface] = remote
				}
			}
		}
	}
	for iface, remote := range l2tpUserspaceRemotes() {
		if result[iface] == "" {
			result[iface] = remote
		}
	}
	return result
}

var (
	l2tpCallCache = struct {
		sync.Mutex
		byPID     map[string]string
		lastQuery time.Time
	}{byPID: make(map[string]string)}
)

// pppPidInterfaces returns active ppp interface names mapped to their pppd
// PID using the pid files pppd writes under /run or /var/run.
func pppPidInterfaces() map[string]string {
	result := make(map[string]string)
	var paths []string
	for _, pattern := range []string{"/run/ppp*.pid", "/run/ppp-*.pid"} {
		if matches, err := filepath.Glob(pattern); err == nil {
			paths = append(paths, matches...)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		base := filepath.Base(path)
		if !strings.HasSuffix(base, ".pid") {
			continue
		}
		iface := strings.TrimSuffix(base, ".pid")
		iface = strings.TrimPrefix(iface, "ppp-")
		if !session.IsPPPInterface(iface) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		fields := strings.Fields(string(data))
		if len(fields) == 0 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 1 {
			continue
		}
		if _, err := os.Stat("/proc/" + strconv.Itoa(pid) + "/cmdline"); err != nil {
			continue // stale pid file from a dead pppd
		}
		result[iface] = strconv.Itoa(pid)
	}
	return result
}

// l2tpUserspaceRemotes resolves ppp interfaces created by xl2tpd's userspace
// pty mode. A short cache avoids running journalctl on every 2-second poll.
func l2tpUserspaceRemotes() map[string]string {
	interfaces := pppPidInterfaces()
	if len(interfaces) == 0 {
		return nil
	}
	l2tpCallCache.Lock()
	defer l2tpCallCache.Unlock()
	needQuery := false
	for _, pid := range interfaces {
		if l2tpCallCache.byPID[pid] == "" {
			needQuery = true
			break
		}
	}
	if needQuery && (l2tpCallCache.lastQuery.IsZero() || time.Since(l2tpCallCache.lastQuery) >= 2*time.Second) {
		l2tpCallCache.lastQuery = time.Now()
		out, err := sysops.Output(sysops.TimeoutProbe, "journalctl", "-u", "xl2tpd", "-b", "--no-pager", "-o", "cat")
		if err == nil && len(out) > 0 {
			for pid, ip := range session.ParseL2TPCallPIDs(string(out)) {
				l2tpCallCache.byPID[pid] = ip
			}
		}
	}
	result := make(map[string]string, len(interfaces))
	for iface, pid := range interfaces {
		if ip := l2tpCallCache.byPID[pid]; ip != "" {
			result[iface] = ip
		}
	}
	return result
}

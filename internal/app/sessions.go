package app

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"router-vpn/internal/sysops"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
)

var openVPNStatusPath = envOrDefault("ROUTER_VPN_OPENVPN_STATUS", "/var/lib/router-vpn/openvpn-status.txt")

var l2tpUserMapDir = envOrDefault("ROUTER_VPN_L2TP_MAP_DIR", "/run/router-vpn-l2tp")

type VPNSession struct {
	Protocol      string  `json:"protocol"`
	Interface     string  `json:"interface,omitempty"`
	ClientID      string  `json:"client_id,omitempty"`
	WGPublicKey   string  `json:"wg_public_key,omitempty"`
	Username      string  `json:"username"`
	TunnelIP      string  `json:"tunnel_ip"`
	RemoteIP      string  `json:"remote_ip,omitempty"`
	RemotePort    string  `json:"remote_port,omitempty"`
	OnlineSeconds int64   `json:"online_seconds"`
	Remote        string  `json:"remote"`
	Since         string  `json:"since"`
	BytesRx       int64   `json:"bytes_rx"`
	BytesTx       int64   `json:"bytes_tx"`
	RxRate        float64 `json:"rx_rate"`
	TxRate        float64 `json:"tx_rate"`
	Online        bool    `json:"online"`
	LastHandshake int64   `json:"last_handshake,omitempty"`

	// Per-account billing-period cumulative counters, enriched by the API
	// from the durable usage ledger. BytesRx/BytesTx above remain the
	// counters for this individual connection/session.
	PeriodRxBytes    int64  `json:"period_rx_bytes,omitempty"`
	PeriodTxBytes    int64  `json:"period_tx_bytes,omitempty"`
	PeriodTotalBytes int64  `json:"period_total_bytes,omitempty"`
	QuotaBytes       int64  `json:"quota_bytes,omitempty"`
	PeriodKey        string `json:"period_key,omitempty"`

	// Active probe (server pings the tunnel IP every few seconds).
	ProbeSamples int     `json:"probe_samples,omitempty"`
	ProbeFails   int     `json:"probe_fails,omitempty"`
	ProbeLossPct float64 `json:"probe_loss_pct,omitempty"`
	ProbeRttMs   float64 `json:"probe_rtt_ms,omitempty"`
}

func sessionOnlineSeconds(s VPNSession, now time.Time) int64 {
	started := sessionStartedAt(s)
	if started.IsZero() {
		return 0
	}
	secs := int64(now.Sub(started).Seconds())
	if secs < 0 {
		return 0
	}
	return secs
}

func splitRemoteIPPort(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	// OpenVPN reports "udp4:1.2.3.4:51820" or "udp6:[2001:db8::1]:51820";
	// WireGuard reports "1.2.3.4:51820" or "[2001:db8::1]:51820".
	if idx := strings.IndexByte(s, ':'); idx > 0 {
		prefix := strings.ToLower(s[:idx])
		switch prefix {
		case "udp4", "udp6", "tcp4", "tcp6":
			s = s[idx+1:]
		}
	}
	if host, port, err := net.SplitHostPort(s); err == nil {
		host = strings.Trim(strings.TrimSpace(host), "[]")
		if host == "" {
			return "", ""
		}
		return host, port
	}
	// L2TP peers are reported as a bare IP (xl2tpd userspace logs do not
	// include the UDP source port); return the IP and leave the port empty.
	if ip := net.ParseIP(strings.Trim(s, "[]")); ip != nil {
		return ip.String(), ""
	}
	return s, ""
}

func (a *App) handleSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.WriteMethodNotAllowed(w, http.MethodGet)
		return
	}
	sessions := a.collectSessionsCached()
	if sessions == nil {
		sessions = []VPNSession{}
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
		if !pppInterfaceRE.MatchString(iface) {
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

func (a *App) collectSessions() []VPNSession {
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
		sessions[i].RemoteIP, sessions[i].RemotePort = splitRemoteIPPort(sessions[i].Remote)
		sessions[i].OnlineSeconds = sessionOnlineSeconds(sessions[i], now)
	}
	now2 := time.Now()
	a.applySessionRates(sessions, now2)
	applySessionProbes(sessions, now2)
	return sessions
}

const sessionsCacheTTL = time.Second

// collectSessionsCached 让同一时间窗内的只读轮询共享一次 collectSessions 的结果。
// 调用方拿到的是独立副本，可随意附加每请求的数据（例如 enrichSessionUsage）。
// 会话监视线程用 collectSessions() 保持每次新鲜，不走这里。
func (a *App) collectSessionsCached() []VPNSession {
	a.sessionCacheMu.Lock()
	if a.sessionCache != nil && time.Since(a.sessionCacheAt) < sessionsCacheTTL {
		out := append([]VPNSession(nil), a.sessionCache...)
		a.sessionCacheMu.Unlock()
		return out
	}
	a.sessionCacheMu.Unlock()
	sessions := a.collectSessions()
	a.sessionCacheMu.Lock()
	a.sessionCache = append([]VPNSession(nil), sessions...)
	a.sessionCacheAt = time.Now()
	a.sessionCacheMu.Unlock()
	return sessions
}

func openVPNSessions() []VPNSession {
	f, err := os.Open(openVPNStatusPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	return parseOpenVPNSessions(f)
}

// parseOpenVPNSessions reads OpenVPN status files in the traditional
// status-version 1 format (comma separated, no row prefix) as well as
// status-version 2 (comma separated, HEADER/CLIENT_LIST prefixes) and 3 (tab
// separated, same prefixes). Columns are resolved by header name so extra
// fields added by newer OpenVPN releases do not break parsing.
func parseOpenVPNSessions(r io.Reader) []VPNSession {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var out []VPNSession
	var routes []openVPNRoute
	var clientCols, routeCols []string
	clientSep, routeSep := "", ""
	inRouting := false
	parseClient := func(fields []string, delim string) {
		if clientCols == nil || delim != clientSep || len(fields) != len(clientCols) {
			return
		}
		if s, ok := openVPNSessionFromRow(clientCols, fields); ok {
			out = append(out, s)
		}
	}
	parseRoute := func(fields []string, delim string) {
		if routeCols == nil || delim != routeSep || len(fields) != len(routeCols) {
			return
		}
		if rt, ok := openVPNRouteFromRow(routeCols, fields); ok {
			routes = append(routes, rt)
		}
	}
	isHeader := func(fields []string, name string) bool {
		return len(fields) > 0 && strings.EqualFold(strings.TrimSpace(fields[0]), name)
	}
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimRight(scanner.Text(), "\r"))
		if line == "" {
			continue
		}
		delim := ","
		if strings.Contains(line, "	") {
			delim = "	"
		}
		if line == "OpenVPN CLIENT LIST" {
			inRouting = false
			continue
		}
		if strings.HasPrefix(line, "Updated"+delim) {
			continue
		}
		if line == "ROUTING TABLE" {
			inRouting = true
			continue
		}
		if line == "GLOBAL STATS" || line == "END" ||
			strings.HasPrefix(line, "GLOBAL_STATS"+delim) || strings.HasPrefix(line, "GLOBAL STATS"+delim) {
			break
		}
		if rest, ok := strings.CutPrefix(line, "HEADER"+delim); ok {
			switch {
			case strings.HasPrefix(rest, "CLIENT_LIST"+delim):
				clientCols = strings.Split(strings.TrimPrefix(rest, "CLIENT_LIST"+delim), delim)
				clientSep = delim
				inRouting = false
			case strings.HasPrefix(rest, "ROUTING_TABLE"+delim):
				routeCols = strings.Split(strings.TrimPrefix(rest, "ROUTING_TABLE"+delim), delim)
				routeSep = delim
				inRouting = true
			}
			continue
		}
		if strings.HasPrefix(line, "TITLE"+delim) || strings.HasPrefix(line, "TIME"+delim) {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "CLIENT_LIST"+delim); ok {
			fields := strings.Split(rest, delim)
			if isHeader(fields, "Common Name") {
				clientCols, clientSep = fields, delim
				inRouting = false
			} else {
				parseClient(fields, delim)
			}
			continue
		}
		if rest, ok := strings.CutPrefix(line, "ROUTING_TABLE"+delim); ok {
			fields := strings.Split(rest, delim)
			if isHeader(fields, "Virtual Address") {
				routeCols, routeSep = fields, delim
				inRouting = true
			} else {
				parseRoute(fields, delim)
			}
			continue
		}
		fields := strings.Split(line, delim)
		if isHeader(fields, "Common Name") {
			clientCols, clientSep = fields, delim
			inRouting = false
			continue
		}
		if isHeader(fields, "Virtual Address") {
			routeCols, routeSep = fields, delim
			inRouting = true
			continue
		}
		if inRouting {
			parseRoute(fields, delim)
		} else {
			parseClient(fields, delim)
		}
	}
	fillOpenVPNTunnelIPs(out, routes)
	return out
}

type openVPNRoute struct {
	VirtualAddress string
	CommonName     string
	RealAddress    string
}

func openVPNRouteFromRow(columns, fields []string) (openVPNRoute, bool) {
	col := func(name string) string {
		for i, c := range columns {
			if i < len(fields) && strings.EqualFold(strings.TrimSpace(c), name) {
				return strings.TrimSpace(fields[i])
			}
		}
		return ""
	}
	rt := openVPNRoute{
		VirtualAddress: col("Virtual Address"),
		CommonName:     col("Common Name"),
		RealAddress:    col("Real Address"),
	}
	return rt, rt.VirtualAddress != "" && (rt.CommonName != "" || rt.RealAddress != "")
}

// fillOpenVPNTunnelIPs backfills Virtual Address from the ROUTING TABLE for
// legacy status-version 1 files (whose CLIENT LIST has no virtual IP column),
// and repairs status files that temporarily omit the virtual address field.
func fillOpenVPNTunnelIPs(sessions []VPNSession, routes []openVPNRoute) {
	if len(sessions) == 0 || len(routes) == 0 {
		return
	}
	byName := make(map[string]string, len(routes))
	byPair := make(map[string]string, len(routes))
	byReal := make(map[string]string, len(routes))
	for _, rt := range routes {
		if rt.VirtualAddress == "" {
			continue
		}
		if rt.CommonName != "" {
			if byName[rt.CommonName] == "" {
				byName[rt.CommonName] = rt.VirtualAddress
			}
			if rt.RealAddress != "" {
				byPair[rt.CommonName+"|"+rt.RealAddress] = rt.VirtualAddress
			}
		}
		if rt.RealAddress != "" && byReal[rt.RealAddress] == "" {
			byReal[rt.RealAddress] = rt.VirtualAddress
		}
	}
	for i := range sessions {
		if sessions[i].TunnelIP != "" {
			continue
		}
		name := sessions[i].Username
		if ip := byPair[name+"|"+sessions[i].Remote]; ip != "" {
			sessions[i].TunnelIP = ip
			continue
		}
		if ip := byName[name]; ip != "" {
			sessions[i].TunnelIP = ip
			continue
		}
		if ip := byReal[sessions[i].Remote]; ip != "" {
			sessions[i].TunnelIP = ip
		}
	}
}

func openVPNSessionFromRow(columns, fields []string) (VPNSession, bool) {
	col := func(name string) string {
		for i, c := range columns {
			if i < len(fields) && strings.EqualFold(strings.TrimSpace(c), name) {
				return strings.TrimSpace(fields[i])
			}
		}
		return ""
	}
	commonName := col("Common Name")
	username := col("Username")
	// OpenVPN writes the literal placeholder "UNDEF" into both fields while a
	// client is still authenticating (username-as-common-name not resolved
	// yet). Such rows carry no identity, so treat them as unknown instead of
	// grouping unrelated in-progress handshakes under one "UNDEF" user where
	// duplicate-session cleanup would kill them in a reconnect loop.
	if strings.EqualFold(commonName, "UNDEF") {
		commonName = ""
	}
	if strings.EqualFold(username, "UNDEF") {
		username = ""
	}
	if username == "" {
		username = commonName
	}
	if commonName == "" && username == "" {
		return VPNSession{}, false
	}
	rx, _ := strconv.ParseInt(col("Bytes Received"), 10, 64)
	tx, _ := strconv.ParseInt(col("Bytes Sent"), 10, 64)
	since := col("Connected Since")
	if ts, err := strconv.ParseInt(col("Connected Since (time_t)"), 10, 64); err == nil && ts > 0 {
		since = time.Unix(ts, 0).Format(time.RFC3339)
	} else if parsed, err := time.ParseInLocation("Mon Jan _2 15:04:05 2006", since, time.Local); err == nil {
		// OpenVPN writes "Connected Since" in server local time (no zone).
		since = parsed.Format(time.RFC3339)
	}
	return VPNSession{
		Protocol: "openvpn",
		ClientID: col("Client ID"),
		Username: username,
		Remote:   col("Real Address"),
		TunnelIP: col("Virtual Address"),
		Since:    since,
		BytesRx:  rx,
		BytesTx:  tx,
		Online:   true,
	}, true
}

// WireGuard has no connection state of its own: a "session" is derived from
// the peer's latest handshake, which WireGuard refreshes every ~2 minutes.
// Using that handshake timestamp as Since made the panel's online time reset
// on every rekey, with no connect/disconnect event ever emitted. Track the
// first time each peer was seen instead and drop the entry once the peer's
// handshake goes stale (it then disappears from the active list).
var wireGuardSinceTracker = struct {
	mu    sync.Mutex
	since map[string]time.Time
}{since: map[string]time.Time{}}

func wireGuardSessionSince(pubkey string, now time.Time) time.Time {
	wireGuardSinceTracker.mu.Lock()
	defer wireGuardSinceTracker.mu.Unlock()
	if t, ok := wireGuardSinceTracker.since[pubkey]; ok {
		return t
	}
	wireGuardSinceTracker.since[pubkey] = now
	return now
}

func wireGuardSessionsPrune(seen map[string]bool) {
	wireGuardSinceTracker.mu.Lock()
	defer wireGuardSinceTracker.mu.Unlock()
	for k := range wireGuardSinceTracker.since {
		if !seen[k] {
			delete(wireGuardSinceTracker.since, k)
		}
	}
}

func wireGuardSessions(users []domain.User) []VPNSession {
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
	var sessions []VPNSession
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
		started := wireGuardSessionSince(fields[0], time.Now())
		sessions = append(sessions, VPNSession{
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
	wireGuardSessionsPrune(seen)
	return sessions
}

var (
	l2tpTunnelHeaderRE  = regexp.MustCompile(`^Tunnel (\d+)`)
	l2tpTunnelFromRE    = regexp.MustCompile(`From\s+(\S+)\s+to\s+(\S+)`)
	l2tpSessionHeaderRE = regexp.MustCompile(`^Session (\d+)`)
	l2tpInTunnelRE      = regexp.MustCompile(`in tunnel (\d+)`)
	l2tpInterfaceRE     = regexp.MustCompile(`interface name: (\S+)`)
)

func l2tpSessions(users []domain.User) []VPNSession {
	out, err := sysops.Output(sysops.TimeoutProbe, "ip", "-4", "-o", "addr", "show")
	if err != nil {
		return nil
	}
	sessions := parseL2TPSessions(string(out), users, l2tpRemoteEndpoints(), l2tpUsersByInterface())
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

// parseL2TPSessions turns `ip -4 -o addr show` output into sessions. On a
// ppp interface the local address is the server's tunnel address (10.77.0.1)
// and the peer address is the address assigned to the user, so the peer is
// reported as the tunnel IP.
func parseL2TPSessions(out string, users []domain.User, remoteByInterface, userByInterface map[string]string) []VPNSession {
	byAddress := make(map[string]string, len(users))
	for _, u := range users {
		if u.L2TPAddress != "" {
			byAddress[u.L2TPAddress] = u.Username
		}
	}
	var sessions []VPNSession
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || !strings.HasPrefix(fields[1], "ppp") {
			continue
		}
		local, peer := "", ""
		for i := 2; i < len(fields); i++ {
			if fields[i] == "inet" && i+1 < len(fields) {
				local = strings.SplitN(fields[i+1], "/", 2)[0]
			}
			if fields[i] == "peer" && i+1 < len(fields) {
				peer = strings.TrimSuffix(strings.TrimSuffix(fields[i+1], "/32"), "\\")
			}
		}
		if local == "" && peer == "" {
			continue
		}
		clientIP := peer
		if clientIP == "" {
			clientIP = local
		}
		if _, ok := byAddress[local]; ok {
			// Defensive: tolerate kernels/configs that print the user
			// address as local and the server address as peer.
			clientIP = local
		}
		iface := fields[1]
		username := userByInterface[iface]
		if username == "" {
			username = byAddress[clientIP]
		}
		sessions = append(sessions, VPNSession{
			Protocol:  "l2tp",
			Interface: iface,
			Username:  username,
			TunnelIP:  clientIP,
			Remote:    remoteByInterface[iface],
			Online:    true,
		})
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
		if entry.IsDir() || !pppInterfaceRE.MatchString(entry.Name()) {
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
			remotes := parseL2TPTunnelRemotes(string(tunnelOut))
			for iface, tunnelID := range parseL2TPSessionIfaces(string(sessionOut)) {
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
	l2tpCallEstablishedRE = regexp.MustCompile(`Call established with ([0-9A-Fa-f:.]+), PID: ([0-9]+)`)
	l2tpCallCache         = struct {
		sync.Mutex
		byPID     map[string]string
		lastQuery time.Time
	}{byPID: make(map[string]string)}
)

// parseL2TPCallPIDs extracts PID -> client public IP from xl2tpd log lines.
func parseL2TPCallPIDs(logText string) map[string]string {
	result := make(map[string]string)
	for _, line := range strings.Split(logText, "\n") {
		if m := l2tpCallEstablishedRE.FindStringSubmatch(line); m != nil {
			// Later lines win if a PID appears more than once in the boot log.
			result[m[2]] = m[1]
		}
	}
	return result
}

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
		if !pppInterfaceRE.MatchString(iface) {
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
			for pid, ip := range parseL2TPCallPIDs(string(out)) {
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

// parseL2TPTunnelRemotes parses `ip l2tp show tunnel` blocks such as:
//
//	Tunnel 39012, encap UDP
//	  From 172.16.0.2 to 203.0.113.5
//	  Peer tunnel 51837
//	  UDP source / dest ports: 1701/1701
func parseL2TPTunnelRemotes(out string) map[string]string {
	result := make(map[string]string)
	current := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if m := l2tpTunnelHeaderRE.FindStringSubmatch(line); m != nil {
			current = m[1]
			continue
		}
		if current == "" {
			continue
		}
		if m := l2tpTunnelFromRE.FindStringSubmatch(line); m != nil {
			result[current] = m[2]
		}
	}
	return result
}

// parseL2TPSessionIfaces parses `ip l2tp show session` blocks such as:
//
//	Session 18832
//	 in tunnel 39012
//	  Peer session 4981, tunnel 51837
//	  interface name: ppp1
func parseL2TPSessionIfaces(out string) map[string]string {
	result := make(map[string]string)
	session, tunnel := "", ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if m := l2tpSessionHeaderRE.FindStringSubmatch(line); m != nil {
			session, tunnel = m[1], ""
			continue
		}
		if session == "" {
			continue
		}
		if m := l2tpInTunnelRE.FindStringSubmatch(line); m != nil {
			tunnel = m[1]
			continue
		}
		if m := l2tpInterfaceRE.FindStringSubmatch(line); m != nil && tunnel != "" {
			result[m[1]] = tunnel
		}
	}
	return result
}

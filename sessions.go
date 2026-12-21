package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var openVPNStatusPath = envOrDefault("ROUTER_VPN_OPENVPN_STATUS", "/var/lib/router-vpn/openvpn-status.txt")

type VPNSession struct {
	Protocol      string  `json:"protocol"`
	Interface     string  `json:"interface,omitempty"`
	ClientID      string  `json:"client_id,omitempty"`
	Username      string  `json:"username"`
	TunnelIP      string  `json:"tunnel_ip"`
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
}

func serviceHealth(units ...string) (active, enabled, failed bool) {
	active = true
	enabled = true
	for _, unit := range units {
		if !isActive(unit) {
			active = false
		}
		if !isEnabled(unit) {
			enabled = false
		}
		if isFailed(unit) {
			failed = true
		}
	}
	return
}

func serviceState(active, failed bool) string {
	if active {
		return "running"
	}
	if failed {
		return "failed"
	}
	return "stopped"
}

func serviceLabel(name string) string {
	switch name {
	case "openvpn":
		return "OpenVPN"
	case "l2tp":
		return "L2TP/IPsec"
	case "wireguard":
		return "WireGuard"
	default:
		return name
	}
}

func isEnabled(unit string) bool {
	return exec.Command("systemctl", "is-enabled", "--quiet", unit).Run() == nil
}

func isFailed(unit string) bool {
	return exec.Command("systemctl", "is-failed", "--quiet", unit).Run() == nil
}

func (a *App) handleSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	sessions := a.collectSessions()
	if sessions == nil {
		sessions = []VPNSession{}
	}
	a.enrichSessionUsage(sessions, time.Now())
	writeJSON(w, http.StatusOK, map[string]interface{}{"sessions": sessions})
}

func (a *App) handleSessionClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		Protocol  string `json:"protocol"`
		Interface string `json:"interface"`
		ClientID  string `json:"client_id"`
		Username  string `json:"username"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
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
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "只能关闭 ppp 接口的 L2TP 会话"})
			return
		}
		if !terminateL2TPSession(iface) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "无法断开会话：接口不存在或会话已结束"})
			return
		}
		a.appendEvent("info", "手动断开 L2TP 会话："+iface)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "openvpn":
		clientID := strings.TrimSpace(req.ClientID)
		username := strings.TrimSpace(req.Username)
		if clientID == "" && username == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 OpenVPN 会话标识"})
			return
		}
		if clientID != "" && !openVPNClientIDRE.MatchString(clientID) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "OpenVPN 会话 ID 格式错误"})
			return
		}
		if err := terminateOpenVPNSession(clientID, username); err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "无法断开 OpenVPN 会话：" + err.Error()})
			return
		}
		label := username
		if label == "" {
			label = "client " + clientID
		}
		a.appendEvent("info", "手动断开 OpenVPN 会话："+label)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "不支持的会话协议"})
	}
}

func (a *App) collectSessions() []VPNSession {
	a.mu.Lock()
	users := append([]User(nil), a.State.Users...)
	a.mu.Unlock()
	sessions := append(openVPNSessions(), wireGuardSessions(users)...)
	sessions = append(sessions, l2tpSessions(users)...)
	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].Protocol != sessions[j].Protocol {
			return sessions[i].Protocol < sessions[j].Protocol
		}
		return sessions[i].Username < sessions[j].Username
	})
	a.applySessionRates(sessions, time.Now())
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
	var out []VPNSession
	var columns []string
	var sep string
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimRight(scanner.Text(), "\r"))
		if line == "" {
			continue
		}
		delim := ","
		if strings.Contains(line, "	") {
			delim = "	"
		}
		body := line
		// status-version 2/3 uses typed rows: HEADER<delim>CLIENT_LIST<delim>...
		// and CLIENT_LIST<delim>...; TITLE and TIME are metadata rows.
		if rest, ok := strings.CutPrefix(body, "HEADER"+delim); ok {
			body = rest
		}
		if strings.HasPrefix(body, "TITLE"+delim) || strings.HasPrefix(body, "TIME"+delim) {
			continue
		}
		if strings.HasPrefix(body, "ROUTING TABLE") || strings.HasPrefix(body, "ROUTING_TABLE") ||
			strings.HasPrefix(body, "GLOBAL STATS") || strings.HasPrefix(body, "GLOBAL_STATS") ||
			body == "END" {
			break
		}
		if rest, ok := strings.CutPrefix(body, "CLIENT_LIST"+delim); ok {
			body = rest
		}
		fields := strings.Split(body, delim)
		if strings.EqualFold(strings.TrimSpace(fields[0]), "Common Name") {
			columns = fields
			sep = delim
			continue
		}
		if columns == nil || delim != sep || len(fields) != len(columns) {
			continue
		}
		if s, ok := openVPNSessionFromRow(columns, fields); ok {
			out = append(out, s)
		}
	}
	return out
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

func wireGuardSessions(users []User) []VPNSession {
	out, err := exec.Command("wg", "show", "wg0", "dump").Output()
	if err != nil {
		return nil
	}
	byKey := make(map[string]User, len(users))
	for _, u := range users {
		byKey[u.WGPublicKey] = u
	}
	now := time.Now().Unix()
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
		sessions = append(sessions, VPNSession{
			Protocol:      "wireguard",
			Username:      username,
			TunnelIP:      tunnelIP,
			Remote:        endpoint,
			Since:         time.Unix(latest, 0).Format(time.RFC3339),
			BytesRx:       rx,
			BytesTx:       tx,
			Online:        true,
			LastHandshake: latest,
		})
	}
	return sessions
}

var (
	l2tpTunnelHeaderRE  = regexp.MustCompile(`^Tunnel (\d+)`)
	l2tpTunnelFromRE    = regexp.MustCompile(`From\s+(\S+)\s+to\s+(\S+)`)
	l2tpSessionHeaderRE = regexp.MustCompile(`^Session (\d+)`)
	l2tpInTunnelRE      = regexp.MustCompile(`in tunnel (\d+)`)
	l2tpInterfaceRE     = regexp.MustCompile(`interface name: (\S+)`)
)

func l2tpSessions(users []User) []VPNSession {
	out, err := exec.Command("ip", "-4", "-o", "addr", "show").Output()
	if err != nil {
		return nil
	}
	sessions := parseL2TPSessions(string(out), users, l2tpRemoteEndpoints())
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
func parseL2TPSessions(out string, users []User, remoteByInterface map[string]string) []VPNSession {
	byAddress := make(map[string]string, len(users))
	for _, u := range users {
		byAddress[u.L2TPAddress] = u.Username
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
		sessions = append(sessions, VPNSession{
			Protocol:  "l2tp",
			Interface: iface,
			Username:  byAddress[clientIP],
			TunnelIP:  clientIP,
			Remote:    remoteByInterface[iface],
			Online:    true,
		})
	}
	return sessions
}

// l2tpRemoteEndpoints maps ppp interface names to the public IP of the L2TP
// peer by combining `ip l2tp show session` and `ip l2tp show tunnel`. Both
// commands need root (the panel runs as root) and the mapping is best-effort:
// when unavailable, the session is still reported without a remote address.
func l2tpRemoteEndpoints() map[string]string {
	result := make(map[string]string)
	sessionOut, err := exec.Command("ip", "l2tp", "show", "session").Output()
	if err != nil || len(sessionOut) == 0 {
		return result
	}
	tunnelOut, err := exec.Command("ip", "l2tp", "show", "tunnel").Output()
	if err != nil || len(tunnelOut) == 0 {
		return result
	}
	remotes := parseL2TPTunnelRemotes(string(tunnelOut))
	for iface, tunnelID := range parseL2TPSessionIfaces(string(sessionOut)) {
		if remote := remotes[tunnelID]; remote != "" {
			result[iface] = remote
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

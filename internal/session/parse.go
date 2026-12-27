package session

import (
	"bufio"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"router-vpn/internal/domain"
)

// ParseOpenVPN reads OpenVPN status files in the traditional
// status-version 1 format (comma separated, no row prefix) as well as
// status-version 2 (comma separated, HEADER/CLIENT_LIST prefixes) and 3 (tab
// separated, same prefixes). Columns are resolved by header name so extra
// fields added by newer OpenVPN releases do not break parsing.
func ParseOpenVPN(r io.Reader) []VPNSession {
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

var (
	l2tpTunnelHeaderRE  = regexp.MustCompile(`^Tunnel (\d+)`)
	l2tpTunnelFromRE    = regexp.MustCompile(`From\s+(\S+)\s+to\s+(\S+)`)
	l2tpSessionHeaderRE = regexp.MustCompile(`^Session (\d+)`)
	l2tpInTunnelRE      = regexp.MustCompile(`in tunnel (\d+)`)
	l2tpInterfaceRE     = regexp.MustCompile(`interface name: (\S+)`)
)

// ParseL2TP turns `ip -4 -o addr show` output into sessions. On a
// ppp interface the local address is the server's tunnel address (10.77.0.1)
// and the peer address is the address assigned to the user, so the peer is
// reported as the tunnel IP.
func ParseL2TP(out string, users []domain.User, remoteByInterface, userByInterface map[string]string) []VPNSession {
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

var l2tpCallEstablishedRE = regexp.MustCompile(`Call established with ([0-9A-Fa-f:.]+), PID: ([0-9]+)`)

// ParseL2TPCallPIDs extracts PID -> client public IP from xl2tpd log lines.
func ParseL2TPCallPIDs(logText string) map[string]string {
	result := make(map[string]string)
	for _, line := range strings.Split(logText, "\n") {
		if m := l2tpCallEstablishedRE.FindStringSubmatch(line); m != nil {
			// Later lines win if a PID appears more than once in the boot log.
			result[m[2]] = m[1]
		}
	}
	return result
}

// ParseL2TPTunnelRemotes parses `ip l2tp show tunnel` blocks such as:
//
//	Tunnel 39012, encap UDP
//	  From 172.16.0.2 to 203.0.113.5
//	  Peer tunnel 51837
//	  UDP source / dest ports: 1701/1701
func ParseL2TPTunnelRemotes(out string) map[string]string {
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

// ParseL2TPSessionIfaces parses `ip l2tp show session` blocks such as:
//
//	Session 18832
//	 in tunnel 39012
//	  Peer session 4981, tunnel 51837
//	  interface name: ppp1
func ParseL2TPSessionIfaces(out string) map[string]string {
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

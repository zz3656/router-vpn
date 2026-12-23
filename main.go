package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	baseDir              = "/opt/router-vpn"
	dataDir              = "/var/lib/router-vpn"
	etcDir               = "/etc/router-vpn"
	openVPNPort          = 1194
	defaultOpenVPNPort   = 1194
	wireGuardPort        = 51820
	defaultWireGuardPort = 51820
	l2tpPort             = 1701
	defaultL2TPPort      = 1701
)

func openVPNPortOf(st State) int {
	if st.OpenVPNPort >= 1 && st.OpenVPNPort <= 65535 {
		return st.OpenVPNPort
	}
	return defaultOpenVPNPort
}

func l2tpPortOf(st State) int {
	if st.L2TPPort >= 1 && st.L2TPPort <= 65535 {
		return st.L2TPPort
	}
	return defaultL2TPPort
}

func openVPNLZOOf(st State) bool {
	if st.OpenVPNLZO == nil {
		return true
	}
	return *st.OpenVPNLZO
}

func wireGuardPortOf(st State) int {
	if st.WireGuardPort >= 1 && st.WireGuardPort <= 65535 {
		return st.WireGuardPort
	}
	return defaultWireGuardPort
}

func panelPortOf(st State) int {
	if st.PanelPort >= 1 && st.PanelPort <= 65535 {
		return st.PanelPort
	}
	return 8080
}

// statePath and panelListen default to the systemd deployment paths; the
// environment overrides exist so a development instance can run as an
// unprivileged user without touching /var/lib/router-vpn or port 8080.
var (
	statePath   = envOrDefault("ROUTER_VPN_STATE", dataDir+"/state.json")
	historyPath = envOrDefault("ROUTER_VPN_HISTORY", filepath.Join(filepath.Dir(statePath), "history.json"))
	panelListen = envOrDefault("ROUTER_VPN_LISTEN", "")
	eventsPath  = envOrDefault("ROUTER_VPN_EVENTS", filepath.Dir(statePath)+"/events.json")
)

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

//go:embed web
var webFS embed.FS

var usernameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]{2,32}$`)

// VPN services are enforced per account in provisioning (L2TP/IPsec, WireGuard
// peer configs), OpenVPN authentication, and config downloads.
var vpnServices = []string{"openvpn", "l2tp", "wireguard"}

const maxSessionsLimit = 100

func validateAllowedServices(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, errors.New("至少需要开通一个服务（OpenVPN / L2TP / WireGuard）")
	}
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		valid := false
		for _, svc := range vpnServices {
			if name == svc {
				valid = true
				break
			}
		}
		if !valid {
			return nil, fmt.Errorf("未知服务：%s（可用：openvpn、l2tp、wireguard）", raw)
		}
		seen[name] = true
	}
	if len(seen) == 0 {
		return nil, errors.New("至少需要开通一个服务（OpenVPN / L2TP / WireGuard）")
	}
	out := make([]string, 0, len(seen))
	for _, svc := range vpnServices {
		if seen[svc] {
			out = append(out, svc)
		}
	}
	return out, nil
}

// allowsService treats a legacy account without an explicit service list as
// enabled for every protocol (pre-existing users keep working unchanged).
func (u User) allowsService(name string) bool {
	if len(u.AllowedServices) == 0 {
		return true
	}
	for _, svc := range u.AllowedServices {
		if svc == name {
			return true
		}
	}
	return false
}

func (u User) effectiveServices() []string {
	if len(u.AllowedServices) == 0 {
		return append([]string(nil), vpnServices...)
	}
	return append([]string(nil), u.AllowedServices...)
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type User struct {
	Username       string `json:"username"`
	Password       string `json:"password"`
	L2TPPSK        string `json:"l2tp_psk,omitempty"`
	Note           string `json:"note,omitempty"`
	Enabled        bool   `json:"enabled"`
	WGPrivateKey   string `json:"wg_private_key"`
	WGPublicKey    string `json:"wg_public_key"`
	WGPreSharedKey string `json:"wg_preshared_key"`
	WGAddress      string `json:"wg_address"`
	L2TPAddress    string `json:"l2tp_address"`
	CreatedAt      string `json:"created_at"`

	// Billing / traffic policy. Zero values keep existing users unlimited:
	// quota 0 = no cycle cap, upload/download 0 = no rate cap, price 0 = no
	// prepaid monetary billing. BalanceCents is maintained by admin recharge
	// and usage cost settlement; DisabledReason distinguishes automatic
	// billing suspension from a manual admin disable.
	QuotaBytes      int64  `json:"quota_bytes,omitempty"`
	CycleMode       string `json:"cycle_mode,omitempty"` // "month" (default) or "custom"
	CycleDays       int    `json:"cycle_days,omitempty"`
	CycleAnchor     string `json:"cycle_anchor,omitempty"` // YYYY-MM-DD local date
	UploadKbps      int    `json:"upload_kbps,omitempty"`
	DownloadKbps    int    `json:"download_kbps,omitempty"`
	PricePerGBCents int64  `json:"price_per_gb_cents,omitempty"`
	BalanceCents    int64  `json:"balance_cents,omitempty"`
	DisabledReason  string `json:"disabled_reason,omitempty"` // "quota" or "balance"
	BillingRuleID   string `json:"billing_rule_id,omitempty"`

	// AllowedServices restricts which VPN protocols this account may use.
	// Empty means all services for legacy users; new accounts must choose at
	// least one. MaxSessions caps concurrent OpenVPN + L2TP dial sessions
	// (0 = legacy behaviour / no aggregate cap).
	AllowedServices []string `json:"allowed_services,omitempty"`
	MaxSessions     int      `json:"max_sessions,omitempty"`
}

// BillingRule is a named reusable policy assigned to users when they are
// created or explicitly switched to it. Applying a rule copies its fields
// into the user; editing a rule later re-syncs all users still referencing it.
type BillingRule struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	QuotaBytes      int64  `json:"quota_bytes,omitempty"`
	CycleMode       string `json:"cycle_mode,omitempty"` // "month" or "custom"
	CycleDays       int    `json:"cycle_days,omitempty"`
	UploadKbps      int    `json:"upload_kbps,omitempty"`
	DownloadKbps    int    `json:"download_kbps,omitempty"`
	PricePerGBCents int64  `json:"price_per_gb_cents,omitempty"`
	CreatedAt       string `json:"created_at,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

type State struct {
	Schema             int           `json:"schema"`
	AdminUser          string        `json:"admin_user"`
	AdminPassword      string        `json:"admin_password"`
	PublicHost         string        `json:"public_host"`
	OpenVPNPort        int           `json:"openvpn_port,omitempty"`
	L2TPPort           int           `json:"l2tp_port,omitempty"`
	WireGuardPort      int           `json:"wireguard_port,omitempty"`
	PanelPort          int           `json:"panel_port,omitempty"`
	OpenVPNLZO         *bool         `json:"openvpn_lzo,omitempty"`
	DNS                []string      `json:"dns"`
	L2TPPSK            string        `json:"l2tp_psk"`
	WGServerPrivateKey string        `json:"wg_server_private_key"`
	WGServerPublicKey  string        `json:"wg_server_public_key"`
	WGNextIP           int           `json:"wg_next_ip"`
	L2TPNextIP         int           `json:"l2tp_next_ip"`
	OpenVPNPoolStart   string        `json:"openvpn_pool_start,omitempty"`
	OpenVPNPoolEnd     string        `json:"openvpn_pool_end,omitempty"`
	L2TPPoolStart      string        `json:"l2tp_pool_start,omitempty"`
	L2TPPoolEnd        string        `json:"l2tp_pool_end,omitempty"`
	WGPoolStart        string        `json:"wg_pool_start,omitempty"`
	WGPoolEnd          string        `json:"wg_pool_end,omitempty"`
	Users              []User        `json:"users"`
	BillingRules       []BillingRule `json:"billing_rules,omitempty"`
}

type App struct {
	mu       sync.Mutex
	State    State
	sessions map[string]*adminSession
	events   []Event
	system   *SystemSampler

	limiter     *loginLimiter
	limiterOnce sync.Once

	rates     *sessionRateCache
	ratesOnce sync.Once

	usage          *UsageManager
	bandwidthMu    sync.Mutex
	bandwidthSig   string
	skipApplyFiles bool // tests only: avoid writing system VPN configs

	updateMu sync.Mutex
	update   UpdateStatus
}

func main() {
	log.SetFlags(log.LstdFlags)
	if len(os.Args) < 2 {
		serve()
		return
	}
	switch os.Args[1] {
	case "init":
		if err := initInstall(); err != nil {
			log.Fatalf("init failed: %v", err)
		}
	case "serve":
		serve()
	case "auth-file":
		if len(os.Args) < 3 || !authFile(os.Args[2]) {
			os.Exit(1)
		}
	default:
		fmt.Fprintln(os.Stderr, "usage: router-vpn [init|serve|auth-file <file>]")
		os.Exit(2)
	}
}

func serve() {
	a, err := loadApp()
	if err != nil {
		log.Fatalf("load state: %v", err)
	}
	listenAddr := panelListen
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("0.0.0.0:%d", panelPortOf(a.State))
	}
	a.appendEvent("info", "面板启动")
	if os.Geteuid() == 0 {
		// Rewriting managed daemon configs on every start keeps template fixes
		// (for example the L2TP ppp options) in sync on existing installs.
		// The VPN daemons are not restarted here; pppd reads its options file
		// per new L2TP session and the ip-up hook is picked up dynamically.
		if err := writeOpenVPNServerConfig(a.State); err != nil {
			log.Printf("sync OpenVPN config warning: %v", err)
		}
		if err := writeL2TPConfigs(a.State); err != nil {
			log.Printf("sync L2TP config warning: %v", err)
		}
		if err := writeWireGuardConfig(a.State); err != nil {
			log.Printf("sync WireGuard config warning: %v", err)
		}
		if err := writeNATScript(a.State); err != nil {
			log.Printf("sync NAT script warning: %v", err)
		}
	}
	a.usage = loadUsageManager(usagePath)
	a.system = newSystemSamplerWithHistory(historyPath)
	if cached := loadUpdateCache(); cached.CheckedAt != "" || cached.LatestVersion != "" {
		a.update = UpdateStatus{
			LatestVersion: cached.LatestVersion,
			LatestTag:     cached.LatestTag,
			ReleaseNotes:  cached.ReleaseNotes,
			ReleaseURL:    cached.ReleaseURL,
			PublishedAt:   cached.PublishedAt,
			CheckedAt:     cached.CheckedAt,
			Error:         cached.Error,
		}
	}
	go a.system.run()
	go a.runL2TPReaper()
	go a.runSessionWatcher()
	a.startUpdateScheduler()
	_ = runSystemctl("restart", "router-vpn-nat.service")
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", a.handleLogin)
	mux.HandleFunc("/api/auth/logout", a.withSession(a.handleLogout))
	mux.HandleFunc("/api/auth/password", a.withSession(a.handleAdminPassword))
	mux.HandleFunc("/api/version", a.handleVersion)
	mux.HandleFunc("/api/update", a.withSession(a.handleUpdate))
	mux.HandleFunc("/api/update/check", a.withSession(a.handleUpdateCheck))
	mux.HandleFunc("/api/update/apply", a.withSession(a.handleUpdateApply))
	mux.HandleFunc("/api/me", a.withSession(a.handleMe))
	mux.HandleFunc("/api/status", a.withSession(a.handleStatus))
	mux.HandleFunc("/api/system", a.withSession(a.handleSystem))
	mux.HandleFunc("/api/system/history", a.withSession(a.handleSystemHistory))
	mux.HandleFunc("/api/problems", a.withSession(a.handleProblems))
	mux.HandleFunc("/api/sessions", a.withSession(a.handleSessions))
	mux.HandleFunc("/api/sessions/close", a.withSession(a.handleSessionClose))
	mux.HandleFunc("/api/events", a.withSession(a.handleEvents))
	mux.HandleFunc("/api/settings", a.withSession(a.handleSettings))
	mux.HandleFunc("/api/users", a.withSession(a.handleUsers))
	mux.HandleFunc("/api/users/", a.withSession(a.handleUserSub))
	mux.HandleFunc("/api/usage", a.withSession(a.handleUsage))
	mux.HandleFunc("/api/billing/rules", a.withSession(a.handleBillingRules))
	mux.HandleFunc("/api/billing/rules/", a.withSession(a.handleBillingRules))
	mux.HandleFunc("/api/services/", a.withSession(a.handleServices))
	mux.HandleFunc("/api/ca", a.withSession(a.handleCA))
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/", a.handleIndex)
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           withAccessLog(withSecurityHeaders(mux)),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Printf("RouterVPN panel listening on %s", listenAddr)
		errCh <- srv.ListenAndServe()
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	case sig := <-stop:
		log.Printf("received %s, shutting down", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("shutdown warning: %v", err)
		}
		if a.system != nil {
			a.system.flushHistory()
		}
		a.appendEvent("info", "面板停止")
	}
}

func loadApp() (*App, error) {
	data, err := os.ReadFile(statePath)
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	if st.AdminUser == "" || st.AdminPassword == "" {
		return nil, errors.New("state is missing panel credentials")
	}
	changed := normalizeState(&st)
	a := &App{State: st, sessions: make(map[string]*adminSession), events: loadEventsFile(eventsPath)}
	if changed {
		if err := a.saveLocked(); err != nil {
			log.Printf("state migration save warning: %v", err)
		}
		if err := writeOpenVPNServerConfig(st); err != nil {
			log.Printf("state migration OpenVPN config warning: %v", err)
		}
		if err := writeL2TPConfigs(st); err != nil {
			log.Printf("state migration L2TP config warning: %v", err)
		}
		if err := writeWireGuardConfig(st); err != nil {
			log.Printf("state migration WireGuard config warning: %v", err)
		}
	}
	return a, nil
}

func (a *App) saveLocked() error {
	data, err := json.MarshalIndent(a.State, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(statePath), 0700); err != nil {
		return err
	}
	tmp := statePath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_ = f.Chmod(0600)
	if _, err := f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	// Flush the file and its directory entry before returning so a crash or
	// power loss cannot leave a truncated state.json with lost credentials.
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, statePath); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(statePath)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func (a *App) handleIndex(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/assets/") {
		rel := strings.TrimPrefix(r.URL.Path, "/")
		if strings.Contains(rel, "..") {
			http.NotFound(w, r)
			return
		}
		data, err := webFS.ReadFile("web/" + rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ctype := "application/octet-stream"
		switch filepath.Ext(rel) {
		case ".css":
			ctype = "text/css; charset=utf-8"
		case ".js":
			ctype = "application/javascript; charset=utf-8"
		case ".svg":
			ctype = "image/svg+xml"
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
		return
	}
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	data, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "ui missing", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

// withSecurityHeaders adds defensive response headers shared by the panel
// and API. API responses contain credentials and keys, so they are never
// stored by browsers or intermediate caches.
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		if isHTTPSRequest(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

type serviceView struct {
	Active    bool   `json:"active"`
	Enabled   bool   `json:"enabled"`
	Failed    bool   `json:"failed"`
	State     string `json:"state"`
	Port      int    `json:"port"`
	Protocol  string `json:"protocol"`
	Unit      string `json:"unit"`
	PoolStart string `json:"pool_start,omitempty"`
	PoolEnd   string `json:"pool_end,omitempty"`
}

func (a *App) handleVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"version": version})
}

func (a *App) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.mu.Lock()
	publicHost := a.State.PublicHost
	dns := append([]string(nil), a.State.DNS...)
	psk := a.State.L2TPPSK
	wgPub := a.State.WGServerPublicKey
	userCount := len(a.State.Users)
	ovpnPort := openVPNPortOf(a.State)
	l2tpPort := l2tpPortOf(a.State)
	wgPort := wireGuardPortOf(a.State)
	ovpnLZO := openVPNLZOOf(a.State)
	panelPort := panelPortOf(a.State)
	a.mu.Unlock()
	status := map[string]interface{}{
		"version":              version,
		"public_host":          publicHost,
		"openvpn_port":         ovpnPort,
		"openvpn_lzo":          ovpnLZO,
		"l2tp_port":            l2tpPort,
		"wireguard_port":       wgPort,
		"panel_port":           panelPort,
		"dns":                  dns,
		"l2tp_psk":             psk,
		"wg_server_public_key": wgPub,
		"openvpn_ca":           openVPNCA(),
		"user_count":           userCount,
		"services":             a.serviceViews(),
	}
	writeJSON(w, http.StatusOK, status)
}

// serviceViews reports systemd health for the three VPN protocols.
func (a *App) serviceViews() map[string]serviceView {
	a.mu.Lock()
	ovpnPort := openVPNPortOf(a.State)
	l2tpPort := l2tpPortOf(a.State)
	wgPort := wireGuardPortOf(a.State)
	ovpnPoolStart, ovpnPoolEnd := poolForService(a.State, "openvpn")
	l2tpPoolStart, l2tpPoolEnd := poolForService(a.State, "l2tp")
	wgPoolStart, wgPoolEnd := poolForService(a.State, "wireguard")
	a.mu.Unlock()
	openActive, openEnabled, openFailed := serviceHealth("router-vpn-openvpn.service")
	l2tpActive, l2tpEnabled, l2tpFailed := serviceHealth("strongswan-starter.service", "xl2tpd.service")
	wgActive, wgEnabled, wgFailed := serviceHealth("wg-quick@wg0.service")
	return map[string]serviceView{
		"openvpn":   {Active: openActive, Enabled: openEnabled, Failed: openFailed, State: serviceState(openActive, openFailed), Port: ovpnPort, Protocol: "udp", Unit: "router-vpn-openvpn.service", PoolStart: ovpnPoolStart, PoolEnd: ovpnPoolEnd},
		"l2tp":      {Active: l2tpActive, Enabled: l2tpEnabled, Failed: l2tpFailed, State: serviceState(l2tpActive, l2tpFailed), Port: l2tpPort, Protocol: "udp", Unit: "strongswan-starter.service + xl2tpd.service", PoolStart: l2tpPoolStart, PoolEnd: l2tpPoolEnd},
		"wireguard": {Active: wgActive, Enabled: wgEnabled, Failed: wgFailed, State: serviceState(wgActive, wgFailed), Port: wgPort, Protocol: "udp", Unit: "wg-quick@wg0.service", PoolStart: wgPoolStart, PoolEnd: wgPoolEnd},
	}
}

func (a *App) handleCA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := os.ReadFile(filepath.Join(etcDir, "openvpn", "ca.crt"))
	if err != nil {
		http.Error(w, "ca missing", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="router-vpn-ca.crt"`)
	_, _ = w.Write(data)
}

func (a *App) handleServices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/services/")
	if name != "openvpn" && name != "l2tp" && name != "wireguard" {
		http.Error(w, "unknown service", http.StatusNotFound)
		return
	}
	var req struct {
		Action    string `json:"action"`
		Enabled   *bool  `json:"enabled"`
		Port      int    `json:"port"`
		PoolStart string `json:"pool_start"`
		PoolEnd   string `json:"pool_end"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.Action == "pool" {
		if err := a.setServicePool(name, req.PoolStart, req.PoolEnd); err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 地址池更新失败: %v", serviceLabel(name), err), fmt.Sprintf("service=%s start=%s end=%s remote=%s", name, req.PoolStart, req.PoolEnd, clientIP(r)))
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		start, end := poolForService(a.State, name)
		a.appendEventC("info", "service", fmt.Sprintf("服务 %s 地址池更新为 %s - %s", serviceLabel(name), start, end), fmt.Sprintf("service=%s pool_start=%s pool_end=%s remote=%s", name, start, end, clientIP(r)))
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "pool_start": start, "pool_end": end})
		return
	}
	if req.Action == "port" {
		if err := a.setServicePort(name, req.Port); err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 端口更新失败: %v", serviceLabel(name), err), fmt.Sprintf("service=%s port=%d remote=%s", name, req.Port, clientIP(r)))
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		a.appendEventC("info", "service", fmt.Sprintf("服务 %s 端口更新为 %d", serviceLabel(name), req.Port), fmt.Sprintf("service=%s port=%d remote=%s", name, req.Port, clientIP(r)))
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "port": req.Port})
		return
	}
	if req.Action == "lzo" {
		if req.Enabled == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 enabled"})
			return
		}
		if name != "openvpn" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "只有 OpenVPN 支持 LZO 压缩开关"})
			return
		}
		if err := a.setOpenVPNLZO(*req.Enabled); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		a.appendEventC("info", "service", fmt.Sprintf("OpenVPN LZO 压缩%s", map[bool]string{true: "已启用", false: "已关闭"}[*req.Enabled]), fmt.Sprintf("enabled=%t remote=%s", *req.Enabled, clientIP(r)))
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "enabled": *req.Enabled})
		return
	}
	if req.Action == "autostart" {
		if req.Enabled == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 enabled"})
			return
		}
		if err := a.setServiceAutostart(name, *req.Enabled); err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 开机启动设置失败: %v", serviceLabel(name), err), fmt.Sprintf("service=%s enabled=%t remote=%s", name, *req.Enabled, clientIP(r)))
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		a.appendEventC("info", "service", fmt.Sprintf("服务 %s 开机启动%s", serviceLabel(name), map[bool]string{true: "已启用", false: "已关闭"}[*req.Enabled]), fmt.Sprintf("service=%s enabled=%t remote=%s", name, *req.Enabled, clientIP(r)))
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "enabled": *req.Enabled})
		return
	}
	if req.Action == "" {
		if req.Enabled == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 action 或 enabled"})
			return
		}
		if *req.Enabled {
			req.Action = "start"
		} else {
			req.Action = "stop"
		}
	}
	if req.Action != "start" && req.Action != "stop" && req.Action != "restart" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action 只能是 start/stop/restart"})
		return
	}
	if err := a.setService(name, req.Action != "stop"); err != nil {
		a.appendEventC("error", "service", fmt.Sprintf("服务 %s %s 失败: %v", serviceLabel(name), req.Action, err), "service="+name+" action="+req.Action+" remote="+clientIP(r))
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	a.appendEventC("info", "service", fmt.Sprintf("服务 %s %s", serviceLabel(name), req.Action), "service="+name+" action="+req.Action+" remote="+clientIP(r))
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

func (a *App) handleUsers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.mu.Lock()
		users := make([]User, len(a.State.Users))
		copy(users, a.State.Users)
		for i := range users {
			if users[i].L2TPPSK == "" {
				users[i].L2TPPSK = a.State.L2TPPSK
			}
		}
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]interface{}{"users": users})
	case http.MethodPost:
		var req struct {
			Username        string   `json:"username"`
			Password        string   `json:"password"`
			L2TPPSK         string   `json:"l2tp_psk"`
			Note            string   `json:"note"`
			BillingRuleID   string   `json:"billing_rule_id"`
			AllowedServices []string `json:"allowed_services"`
			MaxSessions     *int     `json:"max_sessions"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		req.Username = strings.TrimSpace(req.Username)
		if !usernameRE.MatchString(req.Username) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "用户名只能是 2-32 位字母、数字、下划线、点或横线"})
			return
		}
		if !validPassword(req.Password) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "密码需要 4-64 位，且不能包含空白或引号"})
			return
		}
		note, err := normalizeUserNote(req.Note)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		l2tpPSK, err := normalizeL2TPPSK(req.L2TPPSK)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if requestedL2TP(req.AllowedServices) && l2tpPSK == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "勾选 L2TP 时必须填写预共享密钥"})
			return
		}
		maxSessions := 1
		if req.MaxSessions != nil {
			maxSessions = *req.MaxSessions
		}
		user, err := a.addUser(req.Username, req.Password, req.BillingRuleID, req.AllowedServices, maxSessions, note, l2tpPSK)
		if err != nil {
			status := http.StatusConflict
			if strings.Contains(err.Error(), "规则") || strings.Contains(err.Error(), "服务") || strings.Contains(err.Error(), "拨号") || strings.Contains(err.Error(), "需要") {
				status = http.StatusBadRequest
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"user": user})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *App) handleUserSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/users/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	name := parts[0]
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodDelete:
			if err := a.removeUser(name); err != nil {
				writeJSON(w, userErrorStatus(err), map[string]string{"error": err.Error()})
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		case http.MethodPatch:
			var req struct {
				Enabled         *bool     `json:"enabled"`
				Password        *string   `json:"password"`
				L2TPPSK         *string   `json:"l2tp_psk"`
				Note            *string   `json:"note"`
				QuotaBytes      *int64    `json:"quota_bytes"`
				CycleMode       *string   `json:"cycle_mode"`
				CycleDays       *int      `json:"cycle_days"`
				CycleAnchor     *string   `json:"cycle_anchor"`
				UploadKbps      *int      `json:"upload_kbps"`
				DownloadKbps    *int      `json:"download_kbps"`
				PricePerGBCents *int64    `json:"price_per_gb_cents"`
				BillingRuleID   *string   `json:"billing_rule_id"`
				AllowedServices *[]string `json:"allowed_services"`
				MaxSessions     *int      `json:"max_sessions"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
				return
			}
			if req.Enabled == nil && req.Password == nil && req.L2TPPSK == nil && req.Note == nil && req.QuotaBytes == nil && req.CycleMode == nil &&
				req.CycleDays == nil && req.CycleAnchor == nil && req.UploadKbps == nil && req.DownloadKbps == nil && req.PricePerGBCents == nil && req.BillingRuleID == nil &&
				req.AllowedServices == nil && req.MaxSessions == nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "至少需要 enabled、password、L2TP PSK、备注、计费或服务权限字段"})
				return
			}
			if req.Password != nil && !validPassword(*req.Password) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "密码需要 4-64 位，且不能包含空白或引号"})
				return
			}
			if req.L2TPPSK != nil {
				psk, err := normalizeL2TPPSK(*req.L2TPPSK)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				req.L2TPPSK = &psk
			}
			if req.Note != nil {
				note, err := normalizeUserNote(*req.Note)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				req.Note = &note
			}
			user, err := a.updateUser(name, userUpdate{
				Enabled: req.Enabled, Password: req.Password, L2TPPSK: req.L2TPPSK, Note: req.Note,
				QuotaBytes: req.QuotaBytes, CycleMode: req.CycleMode, CycleDays: req.CycleDays, CycleAnchor: req.CycleAnchor,
				UploadKbps: req.UploadKbps, DownloadKbps: req.DownloadKbps, PricePerGBCents: req.PricePerGBCents,
				BillingRuleID: req.BillingRuleID, AllowedServices: req.AllowedServices, MaxSessions: req.MaxSessions,
			})
			if err != nil {
				status := userErrorStatus(err)
				if strings.Contains(err.Error(), "格式") || strings.Contains(err.Error(), "需要") || strings.Contains(err.Error(), "只能") || strings.Contains(err.Error(), "必须") || strings.Contains(err.Error(), "不能") || strings.Contains(err.Error(), "服务") || strings.Contains(err.Error(), "拨号") || strings.Contains(err.Error(), "备注") {
					status = http.StatusBadRequest
				}
				writeJSON(w, status, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"user": user})
			return
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
	}
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost && parts[1] == "recharge" {
		var req struct {
			AmountCents int64  `json:"amount_cents"`
			Note        string `json:"note"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
			return
		}
		user, err := a.rechargeUser(name, req.AmountCents, req.Note)
		if err != nil {
			status := userErrorStatus(err)
			if strings.Contains(err.Error(), "金额") || strings.Contains(err.Error(), "余额") || strings.Contains(err.Error(), "备注") {
				status = http.StatusBadRequest
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"user": user})
		return
	}
	if r.Method == http.MethodPost && parts[1] == "reset-wireguard" {
		user, err := a.resetUserWG(name)
		if err != nil {
			writeJSON(w, userErrorStatus(err), map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"user": user})
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.mu.Lock()
	var user *User
	for i := range a.State.Users {
		if a.State.Users[i].Username == name {
			u := a.State.Users[i]
			user = &u
			break
		}
	}
	publicHost := a.State.PublicHost
	ovpnPort := openVPNPortOf(a.State)
	wgPort := wireGuardPortOf(a.State)
	serverWGPublic := a.State.WGServerPublicKey
	dns := append([]string(nil), a.State.DNS...)
	a.mu.Unlock()
	if user == nil {
		http.NotFound(w, r)
		return
	}
	switch parts[1] {
	case "openvpn":
		if !user.allowsService("openvpn") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "该账号未开通 OpenVPN 服务"})
			return
		}
		cfg, err := openVPNClientConfig(publicHost, ovpnPort, *user)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.ovpn"`, name))
		_, _ = io.WriteString(w, cfg)
	case "wireguard":
		if !user.allowsService("wireguard") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "该账号未开通 WireGuard 服务"})
			return
		}
		cfg := wireGuardClientConfig(publicHost, wgPort, serverWGPublic, *user, dns)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.conf"`, name))
		_, _ = io.WriteString(w, cfg)
	default:
		http.NotFound(w, r)
	}
}

func normalizeUserNote(raw string) (string, error) {
	note := strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(raw))
	if utf8.RuneCountInString(note) > 100 {
		return "", errors.New("备注最多 100 个字符")
	}
	for _, r := range note {
		if unicode.IsControl(r) {
			return "", errors.New("备注不能包含控制字符")
		}
	}
	return note, nil
}

func requestedL2TP(services []string) bool {
	for _, s := range services {
		if strings.EqualFold(strings.TrimSpace(s), "l2tp") {
			return true
		}
	}
	return false
}

func normalizeL2TPPSK(raw string) (string, error) {
	psk := strings.TrimSpace(raw)
	if psk == "" {
		return "", nil
	}
	if len(psk) < 8 || len(psk) > 64 {
		return "", errors.New("L2TP 预共享密钥需要 8-64 位")
	}
	for _, r := range psk {
		if r < 33 || r > 126 || r == '"' || r == '\\' {
			return "", errors.New("L2TP 预共享密钥不能包含空白、引号或反斜杠")
		}
	}
	return psk, nil
}

func userL2TPPSK(u User, st State) string {
	if psk := strings.TrimSpace(u.L2TPPSK); psk != "" {
		return psk
	}
	return strings.TrimSpace(st.L2TPPSK)
}

func (a *App) addUser(username, password, billingRuleID string, allowedServices []string, maxSessions int, note, l2tpPSK string) (User, error) {
	services, err := validateAllowedServices(allowedServices)
	if err != nil {
		return User{}, err
	}
	if maxSessions < 0 || maxSessions > maxSessionsLimit {
		return User{}, fmt.Errorf("最大同时拨号数需要 0 到 %d 之间的整数", maxSessionsLimit)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, u := range a.State.Users {
		if u.Username == username {
			return User{}, errors.New("用户名已存在")
		}
	}
	wgStart, wgEnd := poolForService(a.State, "wireguard")
	wgRange, err := parsePoolRange("wireguard", wgStart, wgEnd)
	if err != nil {
		return User{}, err
	}
	wgAddress, ok := nextFreeHostInRange(a.State.Users, wgPoolPrefix, wgRange.StartHost, wgRange.EndHost, func(u User) string { return u.WGAddress })
	if !ok {
		return User{}, fmt.Errorf("WireGuard 地址池已满（%s - %s）", wgStart, wgEnd)
	}
	priv, err := wgGenKey()
	if err != nil {
		return User{}, err
	}
	pub, err := wgPubKey(priv)
	if err != nil {
		return User{}, err
	}
	psk, err := wgGenPSK()
	if err != nil {
		return User{}, err
	}
	user := User{
		Username:        username,
		Password:        password,
		L2TPPSK:         l2tpPSK,
		Note:            note,
		Enabled:         true,
		WGPrivateKey:    priv,
		WGPublicKey:     pub,
		WGPreSharedKey:  psk,
		WGAddress:       wgAddress,
		CreatedAt:       time.Now().Format(time.RFC3339),
		AllowedServices: services,
		MaxSessions:     maxSessions,
	}
	ruleName := ""
	if rid := strings.TrimSpace(billingRuleID); rid != "" {
		rule := findBillingRule(a.State.BillingRules, rid)
		if rule == nil {
			return User{}, errors.New("计费规则不存在")
		}
		applyBillingRuleToUser(&user, *rule, true)
		ruleName = rule.Name
	}
	snap := a.snapshotLocked()
	if host := hostOctet(wgAddress, wgPoolPrefix); host+1 > a.State.WGNextIP {
		a.State.WGNextIP = host + 1
	}
	a.State.Users = append(a.State.Users, user)
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return User{}, err
	}
	if err := a.applyUserFilesLocked(); err != nil {
		a.State = snap
		_ = a.saveLocked()
		return User{}, err
	}
	event := "创建用户：" + username
	if ruleName != "" {
		event += "（套用规则：" + ruleName + "）"
	}
	a.appendEventLockedC("info", "user", event, "user="+username+" allowed_services="+strings.Join(user.effectiveServices(), ",")+" max_sessions="+strconv.Itoa(user.MaxSessions))
	return user, nil
}

// snapshotLocked copies State, including the Users slice, so a failed save
// can roll back in-memory changes without touching the live backing array.
func (a *App) snapshotLocked() State {
	snap := a.State
	snap.Users = append([]User(nil), a.State.Users...)
	snap.DNS = append([]string(nil), a.State.DNS...)
	snap.BillingRules = append([]BillingRule(nil), a.State.BillingRules...)
	return snap
}

// nextFreeHost returns the lowest unused host address in a /24 such as
// "10.66.0". Hosts 2-254 are allocatable (.1 is the server). Deleted users
// release their address, so long-lived installations do not leak the pool.
func nextFreeHost(users []User, prefix string, addressOf func(User) string) (string, bool) {
	return nextFreeHostInRange(users, prefix, 2, 254, addressOf)
}

func nextFreeHostInRange(users []User, prefix string, startHost, endHost int, addressOf func(User) string) (string, bool) {
	used := make(map[int]bool, len(users))
	for _, u := range users {
		if host := hostOctet(addressOf(u), prefix); host > 0 {
			used[host] = true
		}
	}
	for host := startHost; host <= endHost; host++ {
		if !used[host] {
			return fmt.Sprintf("%s.%d", prefix, host), true
		}
	}
	return "", false
}

func hostOctet(address, prefix string) int {
	rest, ok := strings.CutPrefix(strings.TrimSpace(address), prefix+".")
	if !ok || rest == "" || strings.Contains(rest, ".") {
		return 0
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 2 || n > 254 {
		return 0
	}
	return n
}

func (a *App) removeUser(username string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := -1
	for i, u := range a.State.Users {
		if u.Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("用户不存在")
	}
	snap := a.snapshotLocked()
	removed := a.State.Users[idx]
	a.State.Users = append(a.State.Users[:idx], a.State.Users[idx+1:]...)
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return err
	}
	if err := a.applyUserFilesLocked(); err != nil {
		a.State = snap
		_ = a.saveLocked()
		return err
	}
	if n := terminateL2TPSessionsForAccount(username, removed.L2TPAddress); n > 0 {
		a.appendEventLockedC("info", "user", fmt.Sprintf("断开用户 %s 的 %d 个 L2TP 会话", username, n), "user="+username+" l2tp="+removed.L2TPAddress)
	}
	if err := terminateOpenVPNSessionsForUser(username); err == nil {
		a.appendEventLockedC("info", "user", fmt.Sprintf("断开用户 %s 的 OpenVPN 会话", username), "user="+username)
	}
	a.appendEventLockedC("info", "user", "删除用户："+username, "user="+username+" l2tp="+removed.L2TPAddress+" wg="+removed.WGAddress)
	return nil
}

type userUpdate struct {
	Enabled         *bool
	Password        *string
	L2TPPSK         *string
	Note            *string
	QuotaBytes      *int64
	CycleMode       *string
	CycleDays       *int
	CycleAnchor     *string
	UploadKbps      *int
	DownloadKbps    *int
	PricePerGBCents *int64
	BillingRuleID   *string
	AllowedServices *[]string
	MaxSessions     *int
}

func (a *App) updateUser(username string, patch userUpdate) (User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := -1
	for i := range a.State.Users {
		if a.State.Users[i].Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		return User{}, errors.New("用户不存在")
	}
	snap := a.snapshotLocked()
	u := &a.State.Users[idx]
	changed := false
	pwChanged := false
	billingChanged := false
	servicesChanged := false
	oldOpenVPN := u.allowsService("openvpn")
	oldL2TP := u.allowsService("l2tp")
	if patch.AllowedServices != nil {
		services, err := validateAllowedServices(*patch.AllowedServices)
		if err != nil {
			a.State = snap
			return User{}, err
		}
		if !sameStringSet(u.effectiveServices(), services) || len(u.AllowedServices) == 0 {
			u.AllowedServices = services
			changed = true
			servicesChanged = true
		}
	}
	if patch.MaxSessions != nil {
		if *patch.MaxSessions < 0 || *patch.MaxSessions > maxSessionsLimit {
			a.State = snap
			return User{}, fmt.Errorf("最大同时拨号数需要 0 到 %d 之间的整数", maxSessionsLimit)
		}
		if u.MaxSessions != *patch.MaxSessions {
			u.MaxSessions = *patch.MaxSessions
			changed = true
			servicesChanged = true
		}
	}
	revokedOpenVPN := oldOpenVPN && !u.allowsService("openvpn")
	revokedL2TP := oldL2TP && !u.allowsService("l2tp")
	pskChanged := false
	if patch.L2TPPSK != nil {
		if *patch.L2TPPSK == "" && u.allowsService("l2tp") {
			a.State = snap
			return User{}, errors.New("L2TP 用户需要预共享密钥")
		}
		if *patch.L2TPPSK != u.L2TPPSK {
			u.L2TPPSK = *patch.L2TPPSK
			changed = true
			pskChanged = true
		}
	}
	if !oldL2TP && u.allowsService("l2tp") && u.L2TPPSK == "" {
		psk, err := wgGenPSK()
		if err != nil {
			a.State = snap
			return User{}, err
		}
		u.L2TPPSK = psk
		changed = true
		pskChanged = true
	}
	if patch.Password != nil && *patch.Password != u.Password {
		u.Password = *patch.Password
		changed = true
		pwChanged = true
	}
	noteChanged := false
	if patch.Note != nil && *patch.Note != u.Note {
		u.Note = *patch.Note
		changed = true
		noteChanged = true
	}
	if patch.Enabled != nil {
		if *patch.Enabled {
			if !u.Enabled || u.DisabledReason != "" {
				u.Enabled = true
				u.DisabledReason = ""
				changed = true
			}
		} else if u.Enabled || u.DisabledReason != "" {
			u.Enabled = false
			u.DisabledReason = ""
			changed = true
		}
	}
	if patch.QuotaBytes != nil {
		if *patch.QuotaBytes < 0 || *patch.QuotaBytes > maxQuotaBytes {
			a.State = snap
			return User{}, errors.New("流量配额格式错误：需要 0 到 1024 TB 之间的字节数")
		}
		if u.QuotaBytes != *patch.QuotaBytes {
			u.QuotaBytes = *patch.QuotaBytes
			changed = true
			billingChanged = true
		}
	}
	if patch.CycleMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*patch.CycleMode))
		if mode == "" {
			mode = "month"
		}
		if mode != "month" && mode != "custom" && mode != "none" && mode != "package" && mode != "week" && mode != "quarter" && mode != "year" {
			a.State = snap
			return User{}, errors.New("套餐周期格式错误：流量套餐用 none，周期套餐可用 week/quarter/month/year 或 custom")
		}
		mode = normalizeCycleMode(mode)
		if u.CycleMode != mode {
			u.CycleMode = mode
			changed = true
			billingChanged = true
		}
	}
	if patch.CycleDays != nil {
		if *patch.CycleDays < 0 || *patch.CycleDays > 366 {
			a.State = snap
			return User{}, errors.New("自定义周期天数格式错误：需要 1 到 366")
		}
		if u.CycleDays != *patch.CycleDays {
			u.CycleDays = *patch.CycleDays
			changed = true
			billingChanged = true
		}
	}
	if patch.CycleAnchor != nil {
		anchor := strings.TrimSpace(*patch.CycleAnchor)
		if anchor != "" && !validCycleDate(anchor) {
			a.State = snap
			return User{}, errors.New("周期起始日期格式错误：需要 YYYY-MM-DD")
		}
		if u.CycleAnchor != anchor {
			u.CycleAnchor = anchor
			changed = true
			billingChanged = true
		}
	}
	if patch.UploadKbps != nil {
		if *patch.UploadKbps < 0 || *patch.UploadKbps > maxBandwidthKbps {
			a.State = snap
			return User{}, errors.New("上行带宽限制格式错误：需要 0 到 10000000 kbit/s")
		}
		if u.UploadKbps != *patch.UploadKbps {
			u.UploadKbps = *patch.UploadKbps
			changed = true
			billingChanged = true
		}
	}
	if patch.DownloadKbps != nil {
		if *patch.DownloadKbps < 0 || *patch.DownloadKbps > maxBandwidthKbps {
			a.State = snap
			return User{}, errors.New("下行带宽限制格式错误：需要 0 到 10000000 kbit/s")
		}
		if u.DownloadKbps != *patch.DownloadKbps {
			u.DownloadKbps = *patch.DownloadKbps
			changed = true
			billingChanged = true
		}
	}
	if patch.PricePerGBCents != nil {
		if *patch.PricePerGBCents < 0 || *patch.PricePerGBCents > maxPricePerGBCents {
			a.State = snap
			return User{}, errors.New("流量单价格式错误：需要 0 到 10000000 元/GB")
		}
		if u.PricePerGBCents != *patch.PricePerGBCents {
			u.PricePerGBCents = *patch.PricePerGBCents
			changed = true
			billingChanged = true
		}
	}
	if patch.BillingRuleID != nil {
		rid := strings.TrimSpace(*patch.BillingRuleID)
		if rid != "" {
			rule := findBillingRule(a.State.BillingRules, rid)
			if rule == nil {
				a.State = snap
				return User{}, errors.New("计费规则不存在")
			}
			before := *u
			applyBillingRuleToUser(u, *rule, u.BillingRuleID != rid)
			if u.BillingRuleID != before.BillingRuleID || u.QuotaBytes != before.QuotaBytes ||
				u.CycleMode != before.CycleMode || u.CycleDays != before.CycleDays || u.CycleAnchor != before.CycleAnchor ||
				u.UploadKbps != before.UploadKbps || u.DownloadKbps != before.DownloadKbps || u.PricePerGBCents != before.PricePerGBCents {
				changed = true
				billingChanged = true
			}
		} else if u.BillingRuleID != "" {
			u.BillingRuleID = ""
			changed = true
			billingChanged = true
		}
	} else if patch.QuotaBytes != nil || patch.CycleMode != nil || patch.CycleDays != nil || patch.CycleAnchor != nil ||
		patch.UploadKbps != nil || patch.DownloadKbps != nil || patch.PricePerGBCents != nil {
		// Direct per-field edits detach a user from a shared rule so later
		// rule edits do not overwrite explicit custom values.
		if u.BillingRuleID != "" {
			u.BillingRuleID = ""
			changed = true
			billingChanged = true
		}
	}
	if patch.CycleMode != nil || patch.CycleDays != nil || patch.CycleAnchor != nil {
		mode := normalizeCycleMode(u.CycleMode)
		switch mode {
		case "custom":
			if u.CycleDays < 1 || u.CycleDays > 366 {
				a.State = snap
				return User{}, errors.New("自定义周期必须设置 1 到 366 天")
			}
			if strings.TrimSpace(u.CycleAnchor) == "" {
				u.CycleAnchor = billingToday()
				billingChanged = true
			}
		case "none":
			if u.CycleDays != 0 {
				u.CycleDays = 0
				changed = true
				billingChanged = true
			}
			if u.CycleAnchor != "" {
				u.CycleAnchor = ""
				changed = true
				billingChanged = true
			}
		case "month", "week", "quarter", "year":
			if u.CycleDays != 0 {
				u.CycleDays = 0
				changed = true
				billingChanged = true
			}
			if u.CycleAnchor != "" {
				u.CycleAnchor = ""
				changed = true
				billingChanged = true
			}
		}
		if u.CycleMode != mode {
			u.CycleMode = mode
			billingChanged = true
			changed = true
		}
	}
	if !changed {
		return *u, nil
	}
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return User{}, err
	}
	if err := a.applyUserFilesLocked(); err != nil {
		a.State = snap
		_ = a.saveLocked()
		return User{}, err
	}
	if pwChanged || pskChanged || (patch.Enabled != nil && !*patch.Enabled) {
		if err := terminateOpenVPNSessionsForUser(username); err == nil {
			a.appendEventLocked("info", fmt.Sprintf("断开用户 %s 的 OpenVPN 会话", username))
		}
		if n := terminateL2TPSessionsForAccount(username, u.L2TPAddress); n > 0 {
			a.appendEventLocked("info", fmt.Sprintf("断开用户 %s 的 %d 个 L2TP 会话", username, n))
		}
	} else if revokedOpenVPN || revokedL2TP {
		if revokedOpenVPN {
			if err := terminateOpenVPNSessionsForUser(username); err == nil {
				a.appendEventLocked("info", fmt.Sprintf("用户 %s 已取消开通 OpenVPN，断开现有会话", username))
			}
		}
		if revokedL2TP {
			if n := terminateL2TPSessionsForAccount(username, u.L2TPAddress); n > 0 {
				a.appendEventLocked("info", fmt.Sprintf("用户 %s 已取消开通 L2TP，断开 %d 个现有会话", username, n))
			}
		}
	}
	if billingChanged {
		ruleLabel := ""
		if u.BillingRuleID != "" {
			if r := findBillingRule(a.State.BillingRules, u.BillingRuleID); r != nil {
				ruleLabel = "，规则=" + r.Name
			}
		}
		a.appendEventLocked("info", fmt.Sprintf("更新用户 %s 计费设置：配额=%d bytes，周期=%s，上行=%d kbit/s，下行=%d kbit/s，单价=%d 分/GB%s",
			username, u.QuotaBytes, normalizeCycleMode(u.CycleMode), u.UploadKbps, u.DownloadKbps, u.PricePerGBCents, ruleLabel))
	}
	if servicesChanged {
		services := u.effectiveServices()
		labels := make([]string, 0, len(services))
		for _, svc := range services {
			labels = append(labels, serviceLabel(svc))
		}
		a.appendEventLocked("info", fmt.Sprintf("更新用户 %s 服务权限：开通=%s，最大同时拨号=%d%s",
			username, strings.Join(labels, "、"), u.MaxSessions, map[bool]string{true: "（不限制）", false: ""}[u.MaxSessions == 0]))
	}
	if patch.Enabled != nil {
		a.appendEventLocked("info", fmt.Sprintf("用户 %s %s", username, map[bool]string{true: "启用", false: "停用"}[*patch.Enabled]))
	}
	if patch.Password != nil {
		a.appendEventLocked("info", "重置用户密码："+username)
	}
	if noteChanged {
		a.appendEventLocked("info", "更新用户备注："+username)
	}
	if pskChanged {
		a.appendEventLocked("info", "更新用户 L2TP 预共享密钥："+username)
	}
	return *u, nil
}

func (a *App) resetUserWG(username string) (User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := -1
	for i := range a.State.Users {
		if a.State.Users[i].Username == username {
			idx = i
			break
		}
	}
	if idx < 0 {
		return User{}, errors.New("用户不存在")
	}
	priv, err := wgGenKey()
	if err != nil {
		return User{}, err
	}
	pub, err := wgPubKey(priv)
	if err != nil {
		return User{}, err
	}
	psk, err := wgGenPSK()
	if err != nil {
		return User{}, err
	}
	snap := a.snapshotLocked()
	u := &a.State.Users[idx]
	u.WGPrivateKey = priv
	u.WGPublicKey = pub
	u.WGPreSharedKey = psk
	if err := a.saveLocked(); err != nil {
		a.State = snap
		return User{}, err
	}
	if err := a.applyUserFilesLocked(); err != nil {
		a.State = snap
		_ = a.saveLocked()
		return User{}, err
	}
	a.appendEventLocked("info", "重新生成 WireGuard 密钥："+username)
	return *u, nil
}

func userErrorStatus(err error) int {
	if strings.Contains(err.Error(), "不存在") {
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

func (a *App) applyUserFilesLocked() error {
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
	}
	if err := writeL2TPConfigs(a.State); err != nil {
		return err
	}
	if err := writeWireGuardConfig(a.State); err != nil {
		return err
	}
	return syncWireGuard()
}

func (a *App) setOpenVPNLZO(enabled bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if openVPNLZOOf(a.State) == enabled {
		return nil
	}
	old := a.State.OpenVPNLZO
	v := enabled
	a.State.OpenVPNLZO = &v
	if err := a.saveLocked(); err != nil {
		a.State.OpenVPNLZO = old
		return err
	}
	if a.skipApplyFiles || os.Getenv("ROUTER_VPN_PREVIEW") == "1" {
		return nil
	}
	if err := writeOpenVPNServerConfig(a.State); err != nil {
		a.State.OpenVPNLZO = old
		_ = a.saveLocked()
		return err
	}
	if isActive("router-vpn-openvpn.service") {
		return restartUnit("router-vpn-openvpn.service")
	}
	return nil
}

func (a *App) setServiceAutostart(name string, enabled bool) error {
	var units []string
	switch name {
	case "openvpn":
		units = []string{"router-vpn-openvpn.service"}
	case "l2tp":
		units = []string{"strongswan-starter.service", "xl2tpd.service"}
	case "wireguard":
		units = []string{"wg-quick@wg0.service"}
	default:
		return fmt.Errorf("unknown service %q", name)
	}
	action := "disable"
	if enabled {
		action = "enable"
	}
	for _, unit := range units {
		if err := runSystemctl(action, unit); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) setService(name string, enabled bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch name {
	case "openvpn":
		if err := writeOpenVPNServerConfig(a.State); err != nil {
			return err
		}
		if err := runSystemctl("restart", "router-vpn-nat.service"); err != nil {
			log.Printf("nat service warning: %v", err)
		}
		if enabled {
			return restartUnit("router-vpn-openvpn.service")
		}
		return stopUnit("router-vpn-openvpn.service")
	case "l2tp":
		if err := writeL2TPConfigs(a.State); err != nil {
			return err
		}
		_ = runSystemctl("restart", "router-vpn-nat.service")
		if enabled {
			if err := restartUnit("strongswan-starter.service"); err != nil {
				return err
			}
			return restartUnit("xl2tpd.service")
		}
		_ = stopUnit("xl2tpd.service")
		return stopUnit("strongswan-starter.service")
	case "wireguard":
		if err := writeWireGuardConfig(a.State); err != nil {
			return err
		}
		if err := runSystemctl("restart", "router-vpn-nat.service"); err != nil {
			log.Printf("nat service warning: %v", err)
		}
		if enabled {
			return restartUnit("wg-quick@wg0.service")
		}
		return stopUnit("wg-quick@wg0.service")
	default:
		return fmt.Errorf("unknown service %q", name)
	}
}

func validPassword(p string) bool {
	if len(p) < 4 || len(p) > 64 {
		return false
	}
	for _, r := range p {
		if unicode.IsSpace(r) || r == '"' || r == '\'' || r == '\\' || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func authFile(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	lines := strings.SplitN(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n", 3)
	if len(lines) < 2 {
		return false
	}
	username := strings.TrimSpace(lines[0])
	password := lines[1]
	stateBytes, err := os.ReadFile(statePath)
	if err != nil {
		return false
	}
	var st State
	if err := json.Unmarshal(stateBytes, &st); err != nil {
		return false
	}
	normalizeState(&st)
	for _, u := range st.Users {
		if u.Enabled && u.Username == username && u.allowsService("openvpn") &&
			subtle.ConstantTimeCompare([]byte(u.Password), []byte(password)) == 1 {
			return true
		}
	}
	return false
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func isActive(unit string) bool {
	return exec.Command("systemctl", "is-active", "--quiet", unit).Run() == nil
}

func restartUnit(unit string) error {
	_ = exec.Command("systemctl", "reset-failed", unit).Run()
	return runSystemctl("restart", unit)
}

func stopUnit(unit string) error {
	return runSystemctl("stop", unit)
}

func runSystemctl(args ...string) error {
	cmd := exec.Command("systemctl", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

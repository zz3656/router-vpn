package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"router-vpn/internal/store"
	"router-vpn/internal/sysops"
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

	// Per-user OpenVPN PKI: each user has a personal CA that signs that
	// user's client certificate. The server trusts the union of all user CAs
	// (ca-bundle.crt) and requires a client certificate, so credentials are
	// per-user and revocable one by one.
	OVPNCACert     string `json:"ovpn_ca_cert,omitempty"`
	OVPNCAKey      string `json:"ovpn_ca_key,omitempty"`
	OVPNClientCert string `json:"ovpn_client_cert,omitempty"`
	OVPNClientKey  string `json:"ovpn_client_key,omitempty"`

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

	// ChargedCents records how much of each period's usage cost has already
	// been deducted from BalanceCents, keyed by period key. The marker moves
	// in the same atomic state.json write as the balance, so a crash can
	// neither lose a charge nor charge twice: usage.json holds the cost owed,
	// state.json holds the cost applied, and the difference is retried.
	ChargedCents map[string]int64 `json:"charged_cents,omitempty"`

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
	Schema             int               `json:"schema"`
	AdminUser          string            `json:"admin_user"`
	AdminPassword      string            `json:"admin_password,omitempty"` // legacy plaintext; migrated to hash on load
	AdminPasswordHash  string            `json:"admin_password_hash,omitempty"`
	PublicHost         string            `json:"public_host"`
	OpenVPNPort        int               `json:"openvpn_port,omitempty"`
	L2TPPort           int               `json:"l2tp_port,omitempty"`
	WireGuardPort      int               `json:"wireguard_port,omitempty"`
	PanelPort          int               `json:"panel_port,omitempty"`
	OpenVPNLZO         *bool             `json:"openvpn_lzo,omitempty"`
	OpenVPNAdvanced    OpenVPNAdvanced   `json:"openvpn_advanced,omitempty"`
	L2TPAdvanced       L2TPAdvanced      `json:"l2tp_advanced,omitempty"`
	WireGuardAdvanced  WireGuardAdvanced `json:"wireguard_advanced,omitempty"`
	DNS                []string          `json:"dns"`
	L2TPPSK            string            `json:"l2tp_psk"`
	WGServerPrivateKey string            `json:"wg_server_private_key"`
	WGServerPublicKey  string            `json:"wg_server_public_key"`
	WGNextIP           int               `json:"wg_next_ip"`
	L2TPNextIP         int               `json:"l2tp_next_ip"`
	OpenVPNPoolStart   string            `json:"openvpn_pool_start,omitempty"`
	OpenVPNPoolEnd     string            `json:"openvpn_pool_end,omitempty"`
	L2TPPoolStart      string            `json:"l2tp_pool_start,omitempty"`
	L2TPPoolEnd        string            `json:"l2tp_pool_end,omitempty"`
	WGPoolStart        string            `json:"wg_pool_start,omitempty"`
	WGPoolEnd          string            `json:"wg_pool_end,omitempty"`
	Users              []User            `json:"users"`
	BillingRules       []BillingRule     `json:"billing_rules,omitempty"`
	EntryEnabled       bool              `json:"entry_enabled,omitempty"`
	EntryPath          string            `json:"entry_path,omitempty"`
	SetupDone          bool              `json:"setup_done,omitempty"`
	InitialPassword    bool              `json:"initial_password,omitempty"`
	EnabledServices    map[string]bool   `json:"enabled_services,omitempty"`
}

type App struct {
	// mu 保护 State / sessions / events。临界区里只做内存读写与落盘 state.json，
	// 不允许出现写 /etc、systemctl、生成证书密钥、等待单元 active 这类系统副作用
	// （Phase 3b）。
	mu sync.Mutex
	// applyMu 串行化系统副作用：改受管配置、执行重启计划、生成服务端密钥、踢会话
	// 都要先拿它。锁顺序固定为 applyMu → a.mu（拿住 a.mu 后绝不能再拿 applyMu）。
	applyMu  sync.Mutex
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
	// applyFilesHook 仅测试用：替换受管配置写入器（openvpn / l2tp / wireguard /
	// nat），用来注入「写配置失败」并验证 state 与配置一起回滚。
	applyFilesHook func(kind string, st State) error
	// applyUserFilesHook 供单测注入用户配置写入（跳过真正的 /etc 写入与重启）。
	applyUserFilesHook func(st State) error

	updateMu sync.Mutex
	update   UpdateStatus

	// Short-lived caches for the 2-second status poll (systemctl show costs
	// ~40ms per call). Generations are bumped on mutations so actions show up
	// immediately; TTL bounds staleness otherwise.
	serviceCacheMu    sync.Mutex
	serviceCacheAt    time.Time
	serviceCacheGen   uint64
	serviceCacheSeen  uint64
	serviceCacheViews map[string]serviceView

	problemsCacheMu   sync.Mutex
	problemsCacheAt   time.Time
	problemsCacheGen  uint64
	problemsCacheSeen uint64
	problemsCache     []Problem
}

// invalidateCaches bumps the cache generations so the next read recomputes
// fresh service state / problems after admin mutations.
func (a *App) invalidateCaches() {
	atomic.AddUint64(&a.serviceCacheGen, 1)
	atomic.AddUint64(&a.problemsCacheGen, 1)
}

func main() {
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
	default:
		fmt.Fprintln(os.Stderr, "usage: router-vpn [init|repair|serve|auth-file <file>|snapshot|restore <snapshot-dir>|ledger-reset]")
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
		// Self-heal missing unit files (for example after an uninstall that
		// kept the data directory, then a reinstall without running init).
		if _, err := os.Stat("/etc/systemd/system/router-vpn.service"); os.IsNotExist(err) {
			if werr := writeSystemdUnits(); werr == nil {
				_ = runCmdOK("systemctl", "daemon-reload")
			} else {
				log.Printf("sync systemd units warning: %v", werr)
			}
		}
		// Rewriting managed daemon configs on every start keeps template fixes
		// (for example the L2TP ppp options) in sync on existing installs.
		// The VPN daemons are not restarted here; pppd reads its options file
		// per new L2TP session and the ip-up hook is picked up dynamically.
		// 未启用的协议尚未生成密钥/证书，不提前写配置（在首次向导或服务页启用时生成）。
		if serviceProvisioned(a.State, "openvpn") {
			if err := writeOpenVPNServerConfig(a.State); err != nil {
				log.Printf("sync OpenVPN config warning: %v", err)
			}
		}
		if serviceProvisioned(a.State, "l2tp") {
			if err := writeL2TPConfigs(a.State); err != nil {
				log.Printf("sync L2TP config warning: %v", err)
			}
		}
		if serviceProvisioned(a.State, "wireguard") {
			if err := writeWireGuardConfig(a.State); err != nil {
				log.Printf("sync WireGuard config warning: %v", err)
			}
		}
		if err := writeNATScript(a.State); err != nil {
			log.Printf("sync NAT script warning: %v", err)
		}
	}
	a.usage = loadUsageManager(usagePath)
	if trusted, reason := a.usage.isTrusted(); !trusted {
		a.appendEventC("error", "billing", "流量账本不可信，已停止记账与自动封禁/解封："+reason, "usage="+usagePath)
	}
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
	mux.HandleFunc("/api/settings/l2tp-psk", a.withSession(a.handleSettingsPSK))
	mux.HandleFunc("/api/users", a.withSession(a.handleUsers))
	mux.HandleFunc("/api/users/", a.withSession(a.handleUserSub))
	mux.HandleFunc("/api/usage", a.withSession(a.handleUsage))
	mux.HandleFunc("/api/billing/rules", a.withSession(a.handleBillingRules))
	mux.HandleFunc("/api/billing/rules/", a.withSession(a.handleBillingRules))
	mux.HandleFunc("/api/services/", a.withSession(a.handleServices))
	mux.HandleFunc("/api/setup", a.withSession(a.handleSetupStatus))
	mux.HandleFunc("/api/setup/password", a.withSession(a.handleSetupPassword))
	mux.HandleFunc("/api/setup/services", a.withSession(a.handleSetupServices))
	mux.HandleFunc("/api/setup/complete", a.withSession(a.handleSetupComplete))
	mux.HandleFunc("/api/security/entry", a.withSession(a.handleSecurityEntry))
	mux.HandleFunc("/api/ca", a.withSession(a.handleCA))
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/", a.handleIndex)
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           withAccessLog(a.withEntryGate(withSecurityHeaders(mux))),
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
	if st.AdminUser == "" || (st.AdminPassword == "" && st.AdminPasswordHash == "") {
		return nil, errors.New("state is missing panel credentials")
	}
	changed := normalizeState(&st)
	a := &App{State: st, sessions: make(map[string]*adminSession), events: loadEventsFile(eventsPath)}
	// OpenVPN 密钥/证书只在启用 OpenVPN（或曾启用）后才存在；未启用前不在启动时生成
	if serviceProvisioned(st, "openvpn") {
		if err := a.applyOpenVPNUserFiles(st); err != nil {
			log.Printf("openvpn user cert bootstrap warning: %v", err)
		}
		st = a.State // 补齐的个人证书要带进后面的迁移写盘
	}
	if changed {
		if err := a.saveLocked(); err != nil {
			log.Printf("state migration save warning: %v", err)
		}
		if serviceProvisioned(st, "openvpn") {
			if err := writeOpenVPNServerConfig(st); err != nil {
				log.Printf("state migration OpenVPN config warning: %v", err)
			}
		}
		if serviceProvisioned(st, "l2tp") {
			if err := writeL2TPConfigs(st); err != nil {
				log.Printf("state migration L2TP config warning: %v", err)
			}
		}
		if serviceProvisioned(st, "wireguard") {
			if err := writeWireGuardConfig(st); err != nil {
				log.Printf("state migration WireGuard config warning: %v", err)
			}
		}
	}
	sanitizeBackupFiles()
	return a, nil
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
	Active      bool   `json:"active"`
	Enabled     bool   `json:"enabled"`
	Failed      bool   `json:"failed"`
	State       string `json:"state"`
	Port        int    `json:"port"`
	Protocol    string `json:"protocol"`
	Unit        string `json:"unit"`
	PoolStart   string `json:"pool_start,omitempty"`
	PoolEnd     string `json:"pool_end,omitempty"`
	UserEnabled bool   `json:"user_enabled"`
}

func (a *App) handleVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeData(w, http.StatusOK, map[string]string{"version": version})
}

func (a *App) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	a.mu.Lock()
	publicHost := a.State.PublicHost
	dns := append([]string(nil), a.State.DNS...)
	wgPub := a.State.WGServerPublicKey
	userCount := len(a.State.Users)
	ovpnPort := openVPNPortOf(a.State)
	l2tpPort := l2tpPortOf(a.State)
	wgPort := wireGuardPortOf(a.State)
	ovpnLZO := openVPNLZOOf(a.State)
	ovpnAdv := a.State.OpenVPNAdvanced.effective()
	panelPort := panelPortOf(a.State)
	entryEnabled := a.State.EntryEnabled
	entryPath := a.State.EntryPath
	enabledSvcs := effectiveEnabledServices(a.State.EnabledServices)
	a.mu.Unlock()
	status := map[string]interface{}{
		"version":              version,
		"public_host":          publicHost,
		"openvpn_port":         ovpnPort,
		"openvpn_lzo":          ovpnLZO,
		"openvpn_advanced":     ovpnAdv,
		"l2tp_port":            l2tpPort,
		"wireguard_port":       wgPort,
		"panel_port":           panelPort,
		"dns":                  dns,
		"wg_server_public_key": wgPub,
		"openvpn_ca":           openVPNCA(),
		"user_count":           userCount,
		"services":             a.serviceViews(),
		"entry_enabled":        entryEnabled,
		"entry_path":           entryPath,
		"enabled_services":     enabledSvcs,
	}
	writeData(w, http.StatusOK, status)
}

func copyServiceViews(in map[string]serviceView) map[string]serviceView {
	out := make(map[string]serviceView, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// serviceViews reports systemd health for the three VPN protocols. Results are
// cached for one second so /api/status and /api/problems polls don't each spawn
// `systemctl show`; mutations bump the generation for an immediate refresh.
func (a *App) serviceViews() map[string]serviceView {
	gen := atomic.LoadUint64(&a.serviceCacheGen)
	a.serviceCacheMu.Lock()
	if a.serviceCacheViews != nil && a.serviceCacheSeen == gen && time.Since(a.serviceCacheAt) < time.Second {
		out := copyServiceViews(a.serviceCacheViews)
		a.serviceCacheMu.Unlock()
		return out
	}
	a.serviceCacheMu.Unlock()
	views := a.computeServiceViews()
	a.serviceCacheMu.Lock()
	a.serviceCacheViews = views
	a.serviceCacheAt = time.Now()
	a.serviceCacheSeen = gen
	a.serviceCacheMu.Unlock()
	return copyServiceViews(views)
}

func (a *App) computeServiceViews() map[string]serviceView {
	a.mu.Lock()
	ovpnPort := openVPNPortOf(a.State)
	l2tpPort := l2tpPortOf(a.State)
	wgPort := wireGuardPortOf(a.State)
	ovpnProto := openVPNProtoOf(a.State)
	ovpnPoolStart, ovpnPoolEnd := poolForService(a.State, "openvpn")
	l2tpPoolStart, l2tpPoolEnd := poolForService(a.State, "l2tp")
	wgPoolStart, wgPoolEnd := poolForService(a.State, "wireguard")
	en := effectiveEnabledServices(a.State.EnabledServices)
	a.mu.Unlock()
	openActive, openEnabled, openFailed := serviceHealth("router-vpn-openvpn.service")
	l2tpActive, l2tpEnabled, l2tpFailed := serviceHealth("strongswan-starter.service", "xl2tpd.service")
	wgActive, wgEnabled, wgFailed := serviceHealth("wg-quick@wg0.service")
	return map[string]serviceView{
		"openvpn":   {Active: openActive, Enabled: openEnabled, Failed: openFailed, State: serviceState(openActive, openFailed), Port: ovpnPort, Protocol: ovpnProto, Unit: "router-vpn-openvpn.service", PoolStart: ovpnPoolStart, PoolEnd: ovpnPoolEnd, UserEnabled: en["openvpn"]},
		"l2tp":      {Active: l2tpActive, Enabled: l2tpEnabled, Failed: l2tpFailed, State: serviceState(l2tpActive, l2tpFailed), Port: l2tpPort, Protocol: "udp", Unit: "strongswan-starter.service + xl2tpd.service", PoolStart: l2tpPoolStart, PoolEnd: l2tpPoolEnd, UserEnabled: en["l2tp"]},
		"wireguard": {Active: wgActive, Enabled: wgEnabled, Failed: wgFailed, State: serviceState(wgActive, wgFailed), Port: wgPort, Protocol: "udp", Unit: "wg-quick@wg0.service", PoolStart: wgPoolStart, PoolEnd: wgPoolEnd, UserEnabled: en["wireguard"]},
	}
}

func (a *App) handleCA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	data, err := os.ReadFile(filepath.Join(etcDir, "openvpn", "ca.crt"))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "ca.missing", "CA 证书文件不存在")
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="router-vpn-ca.crt"`)
	_, _ = w.Write(data)
}

func (a *App) handleServices(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/services/")
	if name == "wireguard/rotate-key" {
		a.handleWireGuardRotateKey(w, r)
		return
	}
	if strings.HasSuffix(name, "/advanced") {
		a.handleServiceAdvanced(w, r, strings.TrimSuffix(name, "/advanced"))
		return
	}
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	if name != "openvpn" && name != "l2tp" && name != "wireguard" {
		writeErr(w, errNotFound("service.not_found", "未知服务"))
		return
	}
	var req struct {
		Action    string `json:"action"`
		Enabled   *bool  `json:"enabled"`
		Port      int    `json:"port"`
		PoolStart string `json:"pool_start"`
		PoolEnd   string `json:"pool_end"`
		// DryRun 只返回影响面（计划），不落盘、不写配置、不动任何服务。
		DryRun bool `json:"dry_run"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.Action == "pool" {
		if req.DryRun {
			// 预览只校验并返回计划：dry_run 在任何 action 下都不许真的动系统。
			if _, err := parsePoolRange(name, req.PoolStart, req.PoolEnd); err != nil {
				writeErr(w, asBadRequest("service.pool", err))
				return
			}
			writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": planForServiceChange(name, []string{"pool"}, a.probeActive(serviceUnits(name)))})
			return
		}
		if err := a.setServicePool(name, req.PoolStart, req.PoolEnd); err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 地址池更新失败: %v", serviceLabel(name), err), fmt.Sprintf("service=%s start=%s end=%s remote=%s", name, req.PoolStart, req.PoolEnd, clientIP(r)))
			writeErr(w, err)
			return
		}
		a.mu.Lock()
		start, end := poolForService(a.State, name)
		a.mu.Unlock()
		a.appendEventC("info", "service", fmt.Sprintf("服务 %s 地址池更新为 %s - %s", serviceLabel(name), start, end), fmt.Sprintf("service=%s pool_start=%s pool_end=%s remote=%s", name, start, end, clientIP(r)))
		writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "pool_start": start, "pool_end": end})
		return
	}
	if req.Action == "port" {
		if req.DryRun {
			// 预览只校验并返回计划：dry_run 在任何 action 下都不许真的动系统。
			// 校验要读当前端口，必须在锁内做（不能拿浅拷贝到锁外读共享字段）。
			a.mu.Lock()
			err := validateServicePortFor(a.State, name, req.Port)
			a.mu.Unlock()
			if err != nil {
				writeErr(w, asBadRequest("service.port", err))
				return
			}
			writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": planForServiceChange(name, []string{"port"}, a.probeActive(serviceUnits(name)))})
			return
		}
		if err := a.setServicePort(name, req.Port); err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 端口更新失败: %v", serviceLabel(name), err), fmt.Sprintf("service=%s port=%d remote=%s", name, req.Port, clientIP(r)))
			writeErr(w, err)
			return
		}
		a.appendEventC("info", "service", fmt.Sprintf("服务 %s 端口更新为 %d", serviceLabel(name), req.Port), fmt.Sprintf("service=%s port=%d remote=%s", name, req.Port, clientIP(r)))
		writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "port": req.Port})
		return
	}
	if req.Action == "lzo" {
		if req.Enabled == nil {
			writeErr(w, errBadRequest("service.missing_enabled", "缺少 enabled"))
			return
		}
		if name != "openvpn" {
			writeErr(w, errBadRequest("service.lzo_unsupported", "只有 OpenVPN 支持 LZO 压缩开关"))
			return
		}
		if req.DryRun {
			writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": planForServiceChange("openvpn", []string{"lzo"}, a.probeActive(serviceUnits("openvpn")))})
			return
		}
		if err := a.setOpenVPNLZO(*req.Enabled); err != nil {
			writeErr(w, asInternal("service.apply", err))
			return
		}
		a.appendEventC("info", "service", fmt.Sprintf("OpenVPN LZO 压缩%s", map[bool]string{true: "已启用", false: "已关闭"}[*req.Enabled]), fmt.Sprintf("enabled=%t remote=%s", *req.Enabled, clientIP(r)))
		writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "enabled": *req.Enabled})
		return
	}
	if req.Action == "autostart" {
		if req.Enabled == nil {
			writeErr(w, errBadRequest("service.missing_enabled", "缺少 enabled"))
			return
		}
		if req.DryRun {
			writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": withAutostartSteps(sysops.NewPlan(), name, req.Enabled, a.probeAutostart(name))})
			return
		}
		if err := a.setServiceAutostart(name, *req.Enabled); err != nil {
			a.appendEventC("error", "service", fmt.Sprintf("服务 %s 开机启动设置失败: %v", serviceLabel(name), err), fmt.Sprintf("service=%s enabled=%t remote=%s", name, *req.Enabled, clientIP(r)))
			writeErr(w, asInternal("service.autostart", err))
			return
		}
		a.appendEventC("info", "service", fmt.Sprintf("服务 %s 开机启动%s", serviceLabel(name), map[bool]string{true: "已启用", false: "已关闭"}[*req.Enabled]), fmt.Sprintf("service=%s enabled=%t remote=%s", name, *req.Enabled, clientIP(r)))
		writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "enabled": *req.Enabled})
		return
	}
	if req.Action == "" {
		if req.Enabled == nil {
			writeErr(w, errBadRequest("service.missing_action", "缺少 action 或 enabled"))
			return
		}
		if *req.Enabled {
			req.Action = "start"
		} else {
			req.Action = "stop"
		}
	}
	if req.Action != "start" && req.Action != "stop" && req.Action != "restart" {
		writeErr(w, errBadRequest("service.invalid_action", "action 只能是 start/stop/restart"))
		return
	}
	// serviceProvisioned 要 stat /etc 下的文件：拿深拷贝快照到锁外做，别把文件
	// I/O 留在 a.mu 临界区里。
	provisioned := serviceProvisioned(a.snapshot(), name)
	plan := serviceActionPlan(name, req.Action, provisioned)
	if req.DryRun {
		writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "dry_run": true, "plan": plan})
		return
	}
	if err := a.setService(name, req.Action != "stop"); err != nil {
		a.appendEventC("error", "service", fmt.Sprintf("服务 %s %s 失败: %v", serviceLabel(name), req.Action, err), "service="+name+" action="+req.Action+" remote="+clientIP(r))
		writeErr(w, asInternal("service.apply", err))
		return
	}
	a.setUserEnabledFlag(name, req.Action != "stop")
	a.appendEventC("info", "service", fmt.Sprintf("服务 %s %s", serviceLabel(name), req.Action), "service="+name+" action="+req.Action+" remote="+clientIP(r))
	writeData(w, http.StatusOK, map[string]interface{}{"ok": true, "plan": plan})
}

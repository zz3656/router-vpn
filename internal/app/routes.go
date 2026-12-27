package app

// routes.go：路由表 a.routes()、中间件链、serve() 启动与关闭、静态资源 handler。

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"router-vpn/internal/update"
	"strconv"
	"strings"
	"syscall"
	"time"

	"router-vpn/internal/api"
	"router-vpn/internal/domain"
	"router-vpn/internal/system"
	"router-vpn/internal/usage"
)

// routes 组装面板的 HTTP 路由表与中间件链：访问日志 → 安全入口门禁 → 安全响应头 →
// 业务 mux。加新路由只改这里（docs/api-contract.md 有完整路由表与错误码）。
func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", a.handleLogin)
	mux.HandleFunc("/api/auth/login-token", a.withSession(a.handleLoginTokenCreate))
	mux.HandleFunc("/api/auth/login-token/consume", a.handleLoginTokenConsume)
	mux.HandleFunc("/api/auth/logout", a.withSession(a.handleLogout))
	mux.HandleFunc("/api/auth/password", a.withSession(a.handleAdminPassword))
	mux.HandleFunc("/api/auth/username", a.withSession(a.handleAdminUsername))
	mux.HandleFunc("/api/auth/totp/setup", a.withSession(a.handleTOTPSetup))
	mux.HandleFunc("/api/auth/totp/enable", a.withSession(a.handleTOTPEnable))
	mux.HandleFunc("/api/auth/totp/disable", a.withSession(a.handleTOTPDisable))
	mux.HandleFunc("/api/version", a.handleVersion)
	mux.HandleFunc("/api/update", a.withSession(a.handleUpdate))
	mux.HandleFunc("/api/update/check", a.withSession(a.handleUpdateCheck))
	mux.HandleFunc("/api/update/ignore", a.withSession(a.handleUpdateIgnore))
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
	mux.HandleFunc("/api/backup/export", a.withSession(a.handleBackupExport))
	mux.HandleFunc("/api/backup/import", a.withSession(a.handleBackupImport))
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
	// 订阅链接（Phase 5a）：公开端点，凭私密令牌访问，不走会话/CSRF。
	mux.HandleFunc("/s/", a.handleSubscriptionPublic)
	// Prometheus 指标（Phase 5b）：只读，Bearer 令牌鉴权（ROUTER_VPN_METRICS_TOKEN）。
	mux.HandleFunc("/metrics", a.handleMetrics)
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/", a.handleIndex)
	return api.WithAccessLog(a.withEntryGate(api.WithSecurityHeaders(mux)))
}

func serve() {
	a, err := loadApp()
	if err != nil {
		log.Fatalf("load state: %v", err)
	}
	listenAddr := panelListen
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("0.0.0.0:%d", domain.PanelPortOf(a.State))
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
		// Exception: when public_host changed under an older build and the
		// OpenVPN server cert had to be re-signed, restart OpenVPN so it loads
		// the new cert.
		// 未启用的协议尚未生成密钥/证书，不提前写配置（在首次向导或服务页启用时生成）。
		if serviceProvisioned(a.State, "openvpn") {
			certChanged, werr := writeOpenVPNServerConfig(a.State)
			if werr != nil {
				log.Printf("sync OpenVPN config warning: %v", werr)
			} else if certChanged && isActive("router-vpn-openvpn.service") {
				if rerr := restartUnit("router-vpn-openvpn.service"); rerr != nil {
					log.Printf("sync OpenVPN restart warning: %v", rerr)
				}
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
	a.usage = usage.Load(usagePath)
	if trusted, reason := a.usage.Trusted(); !trusted {
		a.appendEventC("error", "billing", "流量账本不可信，已停止记账与自动封禁/解封："+reason, "usage="+usagePath)
	}
	a.system = system.NewSamplerWithHistory(historyPath)
	if cached := loadUpdateCache(); cached.CheckedAt != "" || cached.LatestVersion != "" {
		a.update = update.Status{
			LatestVersion:  cached.LatestVersion,
			LatestTag:      cached.LatestTag,
			ReleaseNotes:   cached.ReleaseNotes,
			ReleaseURL:     cached.ReleaseURL,
			PublishedAt:    cached.PublishedAt,
			CheckedAt:      cached.CheckedAt,
			IgnoredVersion: cached.IgnoredVersion,
			Error:          cached.Error,
		}
	}
	go a.system.Run()
	go a.runL2TPReaper()
	go a.runSessionWatcher()
	a.startUpdateScheduler()
	_ = runSystemctl("restart", "router-vpn-nat.service")
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           a.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	tlsCert, tlsKey, useTLS := api.PanelTLSConfig()
	if (strings.TrimSpace(os.Getenv("ROUTER_VPN_TLS_CERT")) == "") != (strings.TrimSpace(os.Getenv("ROUTER_VPN_TLS_KEY")) == "") {
		log.Fatalf("ROUTER_VPN_TLS_CERT 与 ROUTER_VPN_TLS_KEY 需要同时设置")
	}
	errCh := make(chan error, 1)
	go func() {
		if useTLS {
			log.Printf("RouterVPN panel listening on https://%s", listenAddr)
			errCh <- srv.ListenAndServeTLS(tlsCert, tlsKey)
			return
		}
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
		if !a.frozen.Load() {
			if a.system != nil {
				a.system.FlushHistory()
			}
			a.appendEvent("info", "面板停止")
			a.flushEventsNow()
		}
	}
}

func (a *App) handleIndex(w http.ResponseWriter, r *http.Request) {
	asset := loadStaticAssets()[r.URL.Path]
	if asset == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", asset.ctype)
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", asset.etag)
	h.Set("Vary", "Accept-Encoding")
	if etagMatches(r.Header.Get("If-None-Match"), asset.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := asset.body
	if asset.gzBody != nil && acceptsGzip(r.Header.Get("Accept-Encoding")) {
		h.Set("Content-Encoding", "gzip")
		body = asset.gzBody
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"router-vpn/internal/domain"
	"router-vpn/internal/session"
	"router-vpn/internal/system"
	"router-vpn/internal/usage"
)

func TestMetricsEndpointToken(t *testing.T) {
	oldToken := metricsToken
	metricsToken = ""
	defer func() { metricsToken = oldToken }()

	app := &App{State: domain.State{Schema: 11, Users: []domain.User{
		{Username: "a", Enabled: true},
		{Username: "b", Enabled: false},
	}}, sessions: map[string]*adminSession{}}
	get := func(remote, auth string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		req.RemoteAddr = remote
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		app.handleMetrics(rec, req)
		return rec
	}

	// 未配置令牌：端点关闭（404），不给任何内部信息。
	if rec := get("203.0.113.5:1", ""); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "metrics.disabled") {
		t.Fatalf("disabled metrics: status=%d body=%s", rec.Code, rec.Body.String())
	}

	metricsToken = "s3cret-metrics-token"
	if rec := get("203.0.113.5:1", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: status=%d want 401", rec.Code)
	}
	if rec := get("203.0.113.5:1", "Bearer wrong-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: status=%d want 401", rec.Code)
	}
	if rec := get("203.0.113.5:1", "Basic s3cret-metrics-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong scheme: status=%d want 401", rec.Code)
	}
	rec := get("203.0.113.5:1", "Bearer s3cret-metrics-token")
	if rec.Code != http.StatusOK {
		t.Fatalf("valid token: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") || !strings.Contains(ct, "version=0.0.4") {
		t.Errorf("Content-Type = %q", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"routervpn_up 1",
		`routervpn_version_info{version="` + version + `"} 1`,
		`routervpn_users{state="enabled"} 1`,
		`routervpn_users{state="disabled"} 1`,
		`routervpn_sessions{protocol="openvpn"} 0`,
		`routervpn_sessions{protocol="l2tp"} 0`,
		`routervpn_sessions{protocol="wireguard"} 0`,
		"routervpn_ledger_trusted 0",
		"# HELP routervpn_up ",
		"# TYPE routervpn_up gauge",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}
	// 方法不对返回 405，而不是落到鉴权逻辑。
	rec = httptest.NewRecorder()
	app.handleMetrics(rec, httptest.NewRequest(http.MethodPost, "/metrics", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /metrics: status=%d want 405", rec.Code)
	}
}

// TestMetricsIncludesLedgerAndSystem：账本可信标记与主机采样在可用时导出。
func TestMetricsIncludesLedgerAndSystem(t *testing.T) {
	oldToken := metricsToken
	metricsToken = "tok"
	defer func() { metricsToken = oldToken }()

	dir := t.TempDir()
	app := &App{State: domain.State{Schema: 11}, sessions: map[string]*adminSession{}}
	app.usage = usage.Load(filepath.Join(dir, "usage.json"))
	app.system = system.NewSampler()
	body := app.metricsText()
	for _, want := range []string{
		"routervpn_ledger_trusted 1",
		"routervpn_system_cpu_percent ",
		"routervpn_system_memory_bytes{state=\"used\"} ",
		"routervpn_system_disk_percent ",
		"routervpn_system_load1 ",
		"routervpn_panel_uptime_seconds ",
		"routervpn_panel_goroutines ",
		"routervpn_panel_memory_bytes ",
		"routervpn_session_rx_rate_bytes_per_second",
		"routervpn_session_tx_rate_bytes_per_second",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}
}

// TestMetricsAggregatesSessionRates：按协议汇总在线会话速率，离线会话不计入。
func TestMetricsAggregatesSessionRates(t *testing.T) {
	app := &App{
		State: domain.State{Schema: 11, Users: []domain.User{{Username: "alice", Enabled: true}}},
		sessionCache: []session.VPNSession{
			{Protocol: "openvpn", Username: "alice", Online: true, RxRate: 100, TxRate: 250.5},
			{Protocol: "openvpn", Username: "bob", Online: true, RxRate: 50, TxRate: 20},
			{Protocol: "openvpn", Username: "idle", Online: false, RxRate: 999, TxRate: 999},
			{Protocol: "wireguard", Username: "alice", Online: true, RxRate: 10, TxRate: 5},
		},
		sessionCacheAt: time.Now(),
	}
	in := app.metricsInput()
	if in.OpenVPNSessions != 3 || in.WireGuardSessions != 1 || in.L2TPSessions != 0 {
		t.Fatalf("session counts = ovpn:%d l2tp:%d wg:%d", in.OpenVPNSessions, in.L2TPSessions, in.WireGuardSessions)
	}
	if in.OpenVPNRxRate != 150 || in.OpenVPNTxRate != 270.5 {
		t.Errorf("openvpn rates = %v/%v", in.OpenVPNRxRate, in.OpenVPNTxRate)
	}
	if in.WireGuardRxRate != 10 || in.WireGuardTxRate != 5 {
		t.Errorf("wireguard rates = %v/%v", in.WireGuardRxRate, in.WireGuardTxRate)
	}
	body := app.metricsText()
	for _, want := range []string{
		`routervpn_session_rx_rate_bytes_per_second{protocol="openvpn"} 150.0`,
		`routervpn_session_tx_rate_bytes_per_second{protocol="openvpn"} 270.5`,
		`routervpn_session_rx_rate_bytes_per_second{protocol="l2tp"} 0.0`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}
}

// TestMetricsBypassesEntryGate：指标端点自带令牌，安全入口开启时也能被 Prometheus 抓取。
func TestMetricsBypassesEntryGate(t *testing.T) {
	oldToken := metricsToken
	metricsToken = "tok"
	defer func() { metricsToken = oldToken }()
	app := &App{State: domain.State{Schema: 11, EntryEnabled: true, EntryPath: "abc12345"},
		sessions: map[string]*adminSession{}}
	gate := app.withEntryGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app.handleMetrics(w, r)
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.RemoteAddr = "203.0.113.30:40000"
	req.Header.Set("Authorization", "Bearer tok")
	gate.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics through entry gate: status=%d want 200", rec.Code)
	}
	// 别的路径照旧被门禁挡住。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.RemoteAddr = "203.0.113.30:40001"
	gate.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("entry gate leaked another path: status=%d", rec.Code)
	}
}

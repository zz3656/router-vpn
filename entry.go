package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"router-vpn/internal/domain"
)

// 安全入口（access entry）：开启后，只有访问 http://host:port/<entry> 的请求
// 才会拿到访问 cookie（或已登录会话），其它请求一律 404，不泄露入口存在。
const (
	entryCookieName = "rv_entry"
	entryAlphabet   = "abcdefghjkmnpqrstuvwxyz23456789"
	entryLength     = 8
)

var (
	entryPathRE     = regexp.MustCompile(`^[a-z0-9]{6,32}$`)
	reservedEntries = map[string]bool{"api": true, "assets": true, "favicon.ico": true, "index.html": true}
)

func generateEntryPath() (string, error) {
	buf := make([]byte, entryLength)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, entryLength)
	for i, b := range buf {
		out[i] = entryAlphabet[int(b)%len(entryAlphabet)]
	}
	return string(out), nil
}

func validEntryPath(p string) bool {
	return entryPathRE.MatchString(p) && !reservedEntries[p]
}

// setupPendingLocked reports whether the first-run wizard must still be shown.
// States migrated from older schemas are treated as already set up.
func (a *App) setupPendingLocked() bool {
	return a.State.Schema >= 10 && !a.State.SetupDone
}

func (a *App) setupPending() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.setupPendingLocked()
}

// setupAllowedRequest lists the mutations the wizard itself needs before
// SetupDone flips to true (password, entry, services bundle, rules, users).
func setupAllowedRequest(method, path string) bool {
	if method == http.MethodGet || method == http.MethodHead {
		return true
	}
	switch {
	case strings.HasPrefix(path, "/api/auth/"):
		return true
	case path == "/api/setup" || strings.HasPrefix(path, "/api/setup/"):
		return true
	case path == "/api/security/entry":
		return true
	case path == "/api/billing/rules" || strings.HasPrefix(path, "/api/billing/rules/"):
		return true
	case path == "/api/users" || strings.HasPrefix(path, "/api/users/"):
		return true
	}
	return false
}

func (a *App) setEntryCookie(w http.ResponseWriter, r *http.Request, value string) {
	if value == "" {
		http.SetCookie(w, &http.Cookie{Name: entryCookieName, Value: "", Path: "/", HttpOnly: true, Secure: isHTTPSRequest(r), SameSite: http.SameSiteLaxMode, MaxAge: -1})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     entryCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   365 * 24 * 60 * 60,
	})
}

// withEntryGate blocks every request unless the entry switch is off, the
// request carries the entry cookie, it is the entry URL itself, or an admin
// session is already active.
func (a *App) withEntryGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		enabled := a.State.EntryEnabled
		entry := a.State.EntryPath
		a.mu.Unlock()
		if !enabled || entry == "" {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/s/") || r.URL.Path == "/metrics" {
			// 订阅链接（Phase 5a）与指标端点（Phase 5b）各自带令牌鉴权，不依赖
			// 安全入口 cookie。
			next.ServeHTTP(w, r)
			return
		}
		ip := clientIP(r)
		now := time.Now()
		entryKey := loginKeyEntryPrefix + ip
		limits := a.loginLimits()
		// 入口探测限速（Phase 4d）：同一 IP 在窗口内踩了太多次 404，就先暂停处理
		// 入口请求（照样回 404，不泄露入口是否存在）。
		if allowed, _ := limits.allowKey(entryKey, now); !allowed {
			http.NotFound(w, r)
			return
		}
		p := r.URL.Path
		if p == "/"+entry || p == "/"+entry+"/" {
			limits.clearKey(entryKey)
			a.setEntryCookie(w, r, entry)
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		if c, err := r.Cookie(entryCookieName); err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(entry)) == 1 {
			next.ServeHTTP(w, r)
			return
		}
		if _, ok := a.currentSession(r); ok {
			next.ServeHTTP(w, r)
			return
		}
		limits.failKey(entryKey, now, entryMissLimit, entryMissWindow, entryMissLockout)
		http.NotFound(w, r)
	})
}

func (a *App) entrySnapshot() (enabled bool, entry string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.State.EntryEnabled, a.State.EntryPath
}

// handleSecurityEntry is GET/PUT /api/security/entry used by both the setup
// wizard (step 1) and the settings page.
func (a *App) handleSecurityEntry(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.mu.Lock()
		resp := map[string]interface{}{
			"enabled":    a.State.EntryEnabled,
			"path":       a.State.EntryPath,
			"host":       a.State.PublicHost,
			"panel_port": domain.PanelPortOf(a.State),
		}
		a.mu.Unlock()
		writeData(w, http.StatusOK, resp)
	case http.MethodPut:
		var req struct {
			Enabled *bool  `json:"enabled"`
			Path    string `json:"path"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeAPIError(w, http.StatusBadRequest, "entry.bad_json", "请求格式错误")
			return
		}
		path := strings.ToLower(strings.TrimSpace(req.Path))
		path = strings.Trim(path, "/")
		if path != "" && !validEntryPath(path) {
			writeAPIError(w, http.StatusBadRequest, "entry.invalid_path", "安全入口需为 6-32 位小写字母或数字，且不能是 api / assets / index.html / favicon.ico")
			return
		}
		a.mu.Lock()
		oldEnabled, oldPath := a.State.EntryEnabled, a.State.EntryPath
		enabled := oldEnabled
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		newPath := oldPath
		if path != "" {
			newPath = path
		}
		if enabled && newPath == "" {
			gen, err := generateEntryPath()
			if err != nil {
				a.mu.Unlock()
				writeAPIError(w, http.StatusInternalServerError, "entry.generate", "无法生成安全入口")
				return
			}
			newPath = gen
		}
		a.State.EntryEnabled = enabled
		a.State.EntryPath = newPath
		err := a.saveLocked()
		if err != nil {
			a.State.EntryEnabled, a.State.EntryPath = oldEnabled, oldPath
			a.mu.Unlock()
			writeAPIError(w, http.StatusInternalServerError, "entry.save", err.Error())
			return
		}
		host, port := a.State.PublicHost, domain.PanelPortOf(a.State)
		a.mu.Unlock()
		if enabled && newPath != "" {
			a.setEntryCookie(w, r, newPath)
		} else if !enabled {
			a.setEntryCookie(w, r, "")
		}
		var changed []string
		if enabled != oldEnabled {
			changed = append(changed, fmt.Sprintf("enabled=%t", enabled))
		}
		if newPath != oldPath {
			changed = append(changed, "path")
		}
		if len(changed) > 0 {
			stateText := map[bool]string{true: "已开启", false: "已关闭"}[enabled]
			a.appendEventC("info", "settings", "安全入口"+stateText, fmt.Sprintf("%s remote=%s", strings.Join(changed, " "), clientIP(r)))
		}
		resp := map[string]interface{}{
			"ok": true, "enabled": enabled, "path": newPath, "host": host, "panel_port": port,
			"changed": len(changed) > 0,
		}
		if enabled && newPath != "" {
			resp["url"] = fmt.Sprintf("http://%s:%d/%s", host, port, newPath)
		}
		writeData(w, http.StatusOK, resp)
	default:
		writeMethodNotAllowed(w, http.MethodGet, http.MethodPut)
	}
}

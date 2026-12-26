package api

import (
	"log"
	"net/http"
	"strings"
	"time"
)

// StatusRecorder lets the access log middleware observe API response codes
// without changing handler behaviour.
type StatusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *StatusRecorder) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *StatusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Status 返回已记录的状态码；未显式写头时按 200 处理。
func (w *StatusRecorder) Status() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// WithAccessLog writes a compact audit line to the service journal for admin
// API mutations and any 5xx response. It deliberately skips routine polling
// GETs (/api/status, /api/system, /api/sessions) to avoid flooding the journal.
func WithAccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &StatusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		status := rec.Status()
		isAPI := strings.HasPrefix(r.URL.Path, "/api/")
		if isAPI && (r.Method != http.MethodGet || status >= 500) {
			query := ""
			if r.URL.RawQuery != "" {
				query = " query=" + r.URL.RawQuery
			}
			log.Printf("access[api]: status=%d method=%s path=%s remote=%s dur=%s%s",
				status, r.Method, r.URL.Path, ClientIP(r), time.Since(start).Round(time.Millisecond), query)
		}
	})
}

// WithSecurityHeaders adds defensive response headers shared by the panel
// and API. API responses contain credentials and keys, so they are never
// stored by browsers or intermediate caches.
func WithSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		if IsHTTPSRequest(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

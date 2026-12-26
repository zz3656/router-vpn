package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func staticGet(t *testing.T, a *App, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	a.handleIndex(rec, r)
	return rec
}

func TestStaticAssetETag304(t *testing.T) {
	a := &App{}
	rec := staticGet(t, a, "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag = %q", etag)
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("Vary = %q", rec.Header().Get("Vary"))
	}
	if rec.Body.Len() == 0 {
		t.Fatal("identity body empty")
	}

	// 同一内容经 /index.html 也是同一 ETag。
	if got := staticGet(t, a, "/index.html", nil).Header().Get("ETag"); got != etag {
		t.Fatalf("/index.html ETag = %q, want %q", got, etag)
	}

	// 精确 ETag、列表中的 ETag、W/ 弱形式都命中 304 且无 body。
	for _, hdr := range []string{etag, `"other", ` + etag, "W/" + etag, "*"} {
		rec304 := staticGet(t, a, "/", map[string]string{"If-None-Match": hdr})
		if rec304.Code != http.StatusNotModified {
			t.Fatalf("If-None-Match %q: status = %d, want 304", hdr, rec304.Code)
		}
		if rec304.Body.Len() != 0 {
			t.Fatalf("If-None-Match %q: 304 body not empty (%d bytes)", hdr, rec304.Body.Len())
		}
	}
	// 不匹配的 ETag 返回完整 200。
	rec200 := staticGet(t, a, "/", map[string]string{"If-None-Match": `"nope"`})
	if rec200.Code != http.StatusOK || rec200.Body.Len() == 0 {
		t.Fatalf("mismatched If-None-Match: status = %d len=%d", rec200.Code, rec200.Body.Len())
	}
}

func TestStaticAssetGzip(t *testing.T) {
	a := &App{}
	rec := staticGet(t, a, "/assets/js/core.js", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/javascript; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("identity request got Content-Encoding %q", rec.Header().Get("Content-Encoding"))
	}
	identity := rec.Body.Bytes()

	recGz := staticGet(t, a, "/assets/js/core.js", map[string]string{"Accept-Encoding": "gzip, deflate, br"})
	if recGz.Code != http.StatusOK {
		t.Fatalf("gzip status = %d", recGz.Code)
	}
	if recGz.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q", recGz.Header().Get("Content-Encoding"))
	}
	if recGz.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("Vary = %q", recGz.Header().Get("Vary"))
	}
	zr, err := gzip.NewReader(bytes.NewReader(recGz.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	if !bytes.Equal(plain, identity) {
		t.Fatal("gunzip body differs from identity body")
	}
	if recGz.Body.Len() >= len(identity) {
		t.Fatalf("gzip %d bytes not smaller than identity %d", recGz.Body.Len(), len(identity))
	}
	if recGz.Header().Get("Content-Length") != strconv.Itoa(recGz.Body.Len()) {
		t.Fatalf("Content-Length = %q, body %d", recGz.Header().Get("Content-Length"), recGz.Body.Len())
	}
	// ETag 与原文一致，且 304 对 gzip 客户端同样生效。
	if recGz.Header().Get("ETag") == "" || recGz.Header().Get("ETag") != rec.Header().Get("ETag") {
		t.Fatalf("gzip ETag = %q, identity ETag = %q", recGz.Header().Get("ETag"), rec.Header().Get("ETag"))
	}
	rec304 := staticGet(t, a, "/assets/js/core.js", map[string]string{
		"Accept-Encoding": "gzip",
		"If-None-Match":   rec.Header().Get("ETag"),
	})
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("gzip 304 status = %d", rec304.Code)
	}

	// q=0 不接受 gzip。
	for _, ae := range []string{"gzip;q=0", "gzip; q=0.0", "identity", "br"} {
		recQ := staticGet(t, a, "/assets/js/core.js", map[string]string{"Accept-Encoding": ae})
		if recQ.Header().Get("Content-Encoding") != "" {
			t.Fatalf("Accept-Encoding %q should not gzip", ae)
		}
	}
	for _, ae := range []string{"gzip", "GZIP", "deflate, gzip;q=0.5", "br;q=1, gzip; q=0.1"} {
		recQ := staticGet(t, a, "/assets/js/core.js", map[string]string{"Accept-Encoding": ae})
		if recQ.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("Accept-Encoding %q should gzip", ae)
		}
	}
}

func TestStaticAsset404(t *testing.T) {
	a := &App{}
	for _, p := range []string{"/assets/js/missing.js", "/assets/../secret", "/assets/", "/anything"} {
		if rec := staticGet(t, a, p, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", p, rec.Code)
		}
	}
	// 全部嵌入资源都能通过表取到并带 ETag 与 Content-Type。
	assets := loadStaticAssets()
	for _, p := range []string{
		"/", "/index.html",
		"/assets/css/tokens.css", "/assets/css/layout.css", "/assets/css/components.css",
		"/assets/css/responsive.css", "/assets/css/ui-enhancements.css",
		"/assets/js/theme-init.js", "/assets/js/components.js", "/assets/js/pure.js",
		"/assets/js/core.js", "/assets/js/dashboard.js", "/assets/js/views.js",
		"/assets/js/views-billing.js", "/assets/js/views-services.js",
		"/assets/js/drawer.js", "/assets/js/setup.js", "/assets/js/main.js",
	} {
		rec := staticGet(t, a, p, nil)
		if rec.Code != http.StatusOK || rec.Header().Get("ETag") == "" || rec.Header().Get("Content-Type") == "" {
			t.Fatalf("GET %s: status=%d etag=%q ctype=%q", p, rec.Code, rec.Header().Get("ETag"), rec.Header().Get("Content-Type"))
		}
	}
	if assets["/"] != assets["/index.html"] {
		t.Fatal("/ and /index.html should share the same asset")
	}
	if !acceptsGzip("gzip, deflate") || acceptsGzip("") || acceptsGzip("gzip;q=0") || acceptsGzip("br") {
		t.Fatal("acceptsGzip mismatch")
	}
	if !etagMatches(`W/"a", "b"`, `"b"`) || etagMatches(`"a"`, `"b"`) || etagMatches("", `"b"`) {
		t.Fatal("etagMatches mismatch")
	}
}

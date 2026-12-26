package app

// static_assets.go：嵌入静态资源的预处理表（强 ETag、gzip 预压缩）与协商辅助。
// 资源随二进制发布、运行期不会变化，所以首次请求时构建一次即可：命中
// If-None-Match 返回 304 零传输；客户端支持 gzip 时直接发预压缩字节。

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	web "router-vpn/web"
)

type staticAsset struct {
	body   []byte
	gzBody []byte // 可压缩类型的 gzip 副本；其它类型为 nil
	etag   string
	ctype  string
}

var (
	staticOnce   sync.Once
	staticAssets map[string]*staticAsset
)

// loadStaticAssets 返回以请求路径为键的资源表（含 "/" 与 "/index.html" 指向
// 同一份 index）。路径只按精确键查找，因此不存在目录穿越面。
func loadStaticAssets() map[string]*staticAsset {
	staticOnce.Do(func() {
		assets := make(map[string]*staticAsset)
		_ = fs.WalkDir(web.FS, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			data, rerr := web.FS.ReadFile(p)
			if rerr != nil {
				return nil
			}
			rel := "/" + p
			ctype := "application/octet-stream"
			switch filepath.Ext(rel) {
			case ".html":
				ctype = "text/html; charset=utf-8"
			case ".css":
				ctype = "text/css; charset=utf-8"
			case ".js":
				ctype = "application/javascript; charset=utf-8"
			case ".svg":
				ctype = "image/svg+xml"
			}
			sum := sha256.Sum256(data)
			asset := &staticAsset{body: data, etag: `"` + hex.EncodeToString(sum[:12]) + `"`, ctype: ctype}
			if strings.HasPrefix(ctype, "text/") || strings.HasPrefix(ctype, "application/javascript") || ctype == "image/svg+xml" {
				var buf bytes.Buffer
				zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
				_, _ = zw.Write(data)
				_ = zw.Close()
				asset.gzBody = buf.Bytes()
			}
			assets[rel] = asset
			return nil
		})
		if idx := assets["/index.html"]; idx != nil {
			assets["/"] = idx
		}
		staticAssets = assets
	})
	return staticAssets
}

// etagMatches 实现 If-None-Match 的弱比较（RFC 9110）：支持 "*"、逗号列表与
// W/ 前缀；gzip 与原文共用同一 ETag，弱比较下两者都命中。
func etagMatches(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if candidate == "*" {
			return true
		}
		if strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}

// acceptsGzip 解析 Accept-Encoding，接受 gzip 且 q 不为 0 时返回 true。
func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		enc := part
		q := 1.0
		if i := strings.Index(part, ";"); i >= 0 {
			enc = strings.TrimSpace(part[:i])
			rest := strings.TrimSpace(part[i+1:])
			if strings.HasPrefix(rest, "q=") {
				if v, err := strconv.ParseFloat(strings.TrimPrefix(rest, "q="), 64); err == nil {
					q = v
				}
			}
		}
		if strings.EqualFold(enc, "gzip") && q > 0 {
			return true
		}
	}
	return false
}

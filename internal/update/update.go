// Package update holds the pure, side-effect-free pieces of the panel's
// self-update flow: version comparison, release asset selection, digest and
// download URL validation, and request schedule helpers. Network calls and
// binary replacement stay in internal/app.
package update

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const AssetName = "router-vpn-linux-amd64"

// Release is the subset of the GitHub release API response used by the
// updater.
type Release struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		URL                string `json:"url"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

// Status is the persisted/API update-check state.
type Status struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	LatestTag       string `json:"latest_tag"`
	ReleaseNotes    string `json:"release_notes"`
	ReleaseURL      string `json:"release_url"`
	PublishedAt     string `json:"published_at"`
	CheckedAt       string `json:"checked_at"`
	NextCheckAt     string `json:"next_check_at"`
	UpdateAvailable bool   `json:"update_available"`
	IgnoredVersion  string `json:"ignored_version,omitempty"`
	UpdateIgnored   bool   `json:"update_ignored"`
	Error           string `json:"error,omitempty"`
	Checking        bool   `json:"checking,omitempty"`
	Applying        bool   `json:"applying,omitempty"`
}

func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

// ParseVersion parses up to three numeric version components.
func ParseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(NormalizeVersion(v), ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		if p == "" {
			return out, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// IsNewerVersion reports whether latest is numerically newer than current.
func IsNewerVersion(latest, current string) bool {
	l, lok := ParseVersion(latest)
	c, cok := ParseVersion(current)
	if !lok || !cok {
		return false
	}
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// IsIgnored reports whether the checked latest version matches the version
// the admin asked to ignore. A newer release has a different version string,
// so it is announced again even while an older version stays ignored.
func IsIgnored(latest, ignored string) bool {
	latest = NormalizeVersion(latest)
	ignored = NormalizeVersion(ignored)
	return latest != "" && ignored != "" && latest == ignored
}

// NextMidnight returns the next local 00:00:00 strictly after now.
func NextMidnight(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, now.Location())
}

// ReleaseAsset picks the named asset's download URL and digest.
func ReleaseAsset(rel *Release, name string) (url, digest string, ok bool) {
	for _, asset := range rel.Assets {
		if asset.Name != name {
			continue
		}
		url = asset.BrowserDownloadURL
		if url == "" {
			url = asset.URL
		}
		return url, asset.Digest, url != ""
	}
	return "", "", false
}

// ParseDigest 解析 GitHub Release 资产的 digest 字段（形如
// "sha256:<64 位十六进制>"）。缺失、算法未知或格式不对一律拒绝：自更新必须校验
// 摘要，不能因为上游没提供就跳过校验（Phase 4a）。
func ParseDigest(digest string) ([]byte, error) {
	algo, hexPart, ok := strings.Cut(strings.TrimSpace(digest), ":")
	if !ok || !strings.EqualFold(algo, "sha256") {
		return nil, fmt.Errorf("Release 未提供可用的 sha256 摘要，拒绝安装更新包")
	}
	want, err := hex.DecodeString(strings.ToLower(strings.TrimSpace(hexPart)))
	if err != nil || len(want) != sha256.Size {
		return nil, fmt.Errorf("Release 提供的 sha256 摘要格式不正确，拒绝安装更新包")
	}
	return want, nil
}

// URLAllowed 拒绝从明文 http 下载更新包（防止 TLS 降级/中间人替换）。
// 回环地址例外：单测和本机镜像都跑在 127.0.0.1，不涉及网络攻击面。
func URLAllowed(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("更新包下载地址无效")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		switch u.Hostname() {
		case "127.0.0.1", "::1", "localhost":
			return nil
		}
	}
	return fmt.Errorf("更新包下载地址必须使用 https（当前：%s）", u.Scheme)
}

func ValidateBinary(data []byte) error {
	if len(data) < 4 || string(data[:4]) != "\x7fELF" {
		return fmt.Errorf("下载的文件不是有效的 ELF 二进制")
	}
	return nil
}

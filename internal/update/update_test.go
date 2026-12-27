package update

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"1.2.0", "1.1.1", true},
		{"v1.2.0", "1.1.1", true},
		{"1.1.1", "1.1.1", false},
		{"1.1.0", "1.1.1", false},
		{"2.0.0", "1.9.9", true},
		{"1.10.0", "1.9.0", true},
		{"bad", "1.0.0", false},
	}
	for _, tc := range cases {
		if got := IsNewerVersion(tc.latest, tc.current); got != tc.want {
			t.Errorf("IsNewerVersion(%q,%q)=%v want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestIsIgnored(t *testing.T) {
	cases := []struct {
		latest, ignored string
		want            bool
	}{
		{"1.2.0", "1.2.0", true},
		{"v1.2.0", "1.2.0", true},
		{"1.2.0", "v1.2.0", true},
		{"1.3.0", "1.2.0", false},
		{"1.2.0", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		if got := IsIgnored(tc.latest, tc.ignored); got != tc.want {
			t.Errorf("IsIgnored(%q,%q)=%v want %v", tc.latest, tc.ignored, got, tc.want)
		}
	}
}

func TestNextMidnight(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 23, 23, 59, 30, 0, loc)
	got := NextMidnight(now)
	want := time.Date(2026, 12, 24, 0, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("NextMidnight=%v want %v", got, want)
	}
	now = time.Date(2026, 12, 24, 0, 0, 0, 0, loc)
	if got := NextMidnight(now); !got.Equal(time.Date(2026, 12, 25, 0, 0, 0, 0, loc)) {
		t.Fatalf("midnight edge NextMidnight=%v", got)
	}
}

func TestReleaseAssetAndDigestValidation(t *testing.T) {
	rel := &Release{TagName: "v2.0.0"}
	sum := sha256.Sum256([]byte("payload"))
	rel.Assets = append(rel.Assets, struct {
		Name               string `json:"name"`
		URL                string `json:"url"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
		Size               int64  `json:"size"`
	}{Name: AssetName, BrowserDownloadURL: "https://example.com/bin", Digest: "sha256:" + hex.EncodeToString(sum[:])})
	u, d, ok := ReleaseAsset(rel, AssetName)
	if !ok || u != "https://example.com/bin" || d != "sha256:"+hex.EncodeToString(sum[:]) {
		t.Fatalf("ReleaseAsset = %q %q %v", u, d, ok)
	}
	if _, _, ok := ReleaseAsset(rel, "missing"); ok {
		t.Fatal("missing asset must not be found")
	}
	if _, err := ParseDigest(d); err != nil {
		t.Fatalf("ParseDigest: %v", err)
	}
	for _, bad := range []string{"", "sha256:xyz", "md5:" + hex.EncodeToString(sum[:])} {
		if _, err := ParseDigest(bad); err == nil {
			t.Errorf("ParseDigest(%q) should fail", bad)
		}
	}
	if err := URLAllowed("https://example.com/bin"); err != nil {
		t.Errorf("https should be allowed: %v", err)
	}
	if err := URLAllowed("http://127.0.0.1:8080/bin"); err != nil {
		t.Errorf("loopback http should be allowed: %v", err)
	}
	if err := URLAllowed("http://example.com/bin"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("plain http must be rejected, got %v", err)
	}
	if err := ValidateBinary([]byte("\x7fELF")); err != nil {
		t.Errorf("ELF header should pass: %v", err)
	}
	if err := ValidateBinary([]byte("PE\x00\x00")); err == nil {
		t.Error("non-ELF should fail")
	}
}

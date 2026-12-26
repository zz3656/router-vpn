package main

import (
	"os"
	"path/filepath"
	"strings"

	"router-vpn/internal/domain"
	"router-vpn/internal/service"
)

// buildOpenVPNGlobalCA returns the shared server CA that signs the server
// certificate. iKuai's "CA 证书" field is used to verify the SERVER cert, so it
// must be this global CA — not the user's personal CA (which only signs the
// client cert and cannot verify the server). Seam for tests.
var buildOpenVPNGlobalCA = func() string {
	if b, err := os.ReadFile(filepath.Join(openVPNDir, "ca.crt")); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

// readOpenVPNTAKey reads the server-side static key (ta.key). Missing file
// yields an empty string; callers surface that as a warning.
func readOpenVPNTAKey() string {
	if b, err := os.ReadFile(filepath.Join(openVPNDir, "ta.key")); err == nil {
		return string(b)
	}
	return ""
}

// buildUserAuthInfo 是 internal/service.BuildUserAuthInfo 的根包薄包装：
// 文件读取接缝（全局 CA / ta.key）留在根包，纯拼接逻辑在 service 包。
func buildUserAuthInfo(user domain.User, publicHost string, ovpnPort, l2tpPort, wgPort int, serverWGPublic string, dns []string, l2tpPSK string, taKey string, ovpnAdv domain.OpenVPNAdvanced, wgAdv domain.WireGuardAdvanced, ovpnLZO bool) []service.AuthInfoItem {
	return service.BuildUserAuthInfo(user, publicHost, ovpnPort, l2tpPort, wgPort, serverWGPublic, dns, l2tpPSK, taKey, buildOpenVPNGlobalCA(), ovpnAdv, wgAdv, ovpnLZO)
}

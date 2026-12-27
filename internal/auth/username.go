package auth

import "unicode"

// ValidLoginUsername 约束登录用户名的形状：用户名会写进日志与事件，放任任意字符
// 会导致日志注入和事件膨胀（Phase 4d）。
func ValidLoginUsername(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '"' || r == '\\' {
			return false
		}
	}
	return true
}

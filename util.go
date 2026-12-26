package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"router-vpn/internal/domain"
)

func authFile(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	lines := strings.SplitN(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n", 3)
	if len(lines) < 2 {
		return false
	}
	username := strings.TrimSpace(lines[0])
	password := lines[1]
	// 数据面认证限速（Phase 4e）：每次认证是一个独立进程，限速状态放在 /run 的
	// 小文件里；形状可疑的用户名不做记录，避免被当成文件名/键滥用。
	throttle := len(username) > 0 && len(username) <= 64 && !strings.ContainsAny(username, "\r\n\t \"'\\")
	if throttle && authThrottleBlocked(username) {
		return false
	}
	stateBytes, err := os.ReadFile(statePath)
	if err != nil {
		return false
	}
	var st domain.State
	if err := json.Unmarshal(stateBytes, &st); err != nil {
		return false
	}
	normalizeState(&st)
	for _, u := range st.Users {
		if u.Enabled && u.Username == username && u.AllowsService("openvpn") &&
			subtle.ConstantTimeCompare([]byte(u.Password), []byte(password)) == 1 {
			if throttle {
				authThrottleSuccess(username)
			}
			return true
		}
	}
	if throttle {
		authThrottleFail(username)
	}
	return false
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

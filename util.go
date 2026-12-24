package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"unicode"
)

func validPassword(p string) bool {
	if len(p) < 4 || len(p) > 64 {
		return false
	}
	for _, r := range p {
		if unicode.IsSpace(r) || r == '"' || r == '\'' || r == '\\' || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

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
	stateBytes, err := os.ReadFile(statePath)
	if err != nil {
		return false
	}
	var st State
	if err := json.Unmarshal(stateBytes, &st); err != nil {
		return false
	}
	normalizeState(&st)
	for _, u := range st.Users {
		if u.Enabled && u.Username == username && u.allowsService("openvpn") &&
			subtle.ConstantTimeCompare([]byte(u.Password), []byte(password)) == 1 {
			return true
		}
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

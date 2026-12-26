package domain

import (
	"net"
	"strings"
	"unicode"
)

var DefaultDNS = []string{"223.5.5.5", "119.29.29.29"}

func ValidPassword(p string) bool {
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

func ValidPublicHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.To4() != nil
	}
	// Hostname: DNS labels of 1-63 chars, alphanumeric with inner hyphens.
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

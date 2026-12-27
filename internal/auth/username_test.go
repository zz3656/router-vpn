package auth

import (
	"strings"
	"testing"
)

func TestValidLoginUsername(t *testing.T) {
	for _, name := range []string{"admin", "alice", "user-1", "张三"} {
		if !ValidLoginUsername(name) {
			t.Errorf("ValidLoginUsername(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"", "a\nb", "a b", strings.Repeat("x", 65), `ad"min`, `a\b`, "adm\tin"} {
		if ValidLoginUsername(name) {
			t.Errorf("ValidLoginUsername(%q) = true, want false", name)
		}
	}
}

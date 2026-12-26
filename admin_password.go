package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"

	"router-vpn/internal/domain"
)

// Admin panel passwords are stored as salted SHA-256 hashes
// ("sha256$<salt hex>$<hash hex>"). Legacy states that still carry a plaintext
// admin_password are migrated (and hashed) by normalizeState on startup.
const adminPasswordHashPrefix = "sha256"

func hashAdminPassword(pw string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		// crypto/rand should never fail on supported systems; keep a
		// deterministic fallback instead of panicking so login stays usable.
		copy(salt, []byte("routervpn-fallback"))
	}
	sum := sha256.Sum256(append(salt, []byte(pw)...))
	return adminPasswordHashPrefix + "$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(sum[:])
}

func verifyAdminPasswordHash(pw, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != adminPasswordHashPrefix {
		return false
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := hex.DecodeString(parts[2])
	if err != nil || len(want) != sha256.Size {
		return false
	}
	sum := sha256.Sum256(append(salt, []byte(pw)...))
	return subtle.ConstantTimeCompare(sum[:], want) == 1
}

// adminPasswordMatches accepts the hashed form (current) and falls back to the
// legacy plaintext field so tests and freshly hand-edited states still work.
func adminPasswordMatches(st domain.State, candidate string) bool {
	if st.AdminPasswordHash != "" {
		return verifyAdminPasswordHash(candidate, st.AdminPasswordHash)
	}
	if st.AdminPassword == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(st.AdminPassword)) == 1
}

// setAdminPassword stores the hash and drops any legacy plaintext password.
func setAdminPassword(st *domain.State, pw string) {
	st.AdminPasswordHash = hashAdminPassword(pw)
	st.AdminPassword = ""
}

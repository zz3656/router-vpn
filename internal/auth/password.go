// Package auth holds the stateless credential primitives used by the admin
// panel: password hashing (PBKDF2-HMAC-SHA256 with legacy SHA-256
// compatibility) and TOTP (RFC 6238). It touches no files and keeps no state.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
)

// 管理员面板口令存储为 PBKDF2-HMAC-SHA256：
//
//	pbkdf2-sha256$<迭代次数>$<盐 hex>$<摘要 hex>
//
// 旧版本用加盐单次 SHA-256（sha256$<盐>$<摘要>），仍可校验；登录成功后会用当前
// 参数重算并落盘（PasswordNeedsUpgrade）。明文 admin_password 由 normalizeState
// 在启动时迁移并清空，这里不再接受明文回退（Phase 4c）。
const (
	passwordHashPrefix = "pbkdf2-sha256"
	legacyPrefix       = "sha256"
	// kdfIter 是 OWASP 对 PBKDF2-HMAC-SHA256 的推荐下限量级；
	// 管理员登录很少，几百毫秒的校验开销可以接受。
	kdfIter = 210_000
	saltLen = 16
	keyLen  = 32
)

// HashPassword 用随机盐和当前迭代次数计算管理员口令哈希。
func HashPassword(pw string) string {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		// crypto/rand 在受支持的平台上不会失败；保留确定性的兜底盐而不是
		// panic，避免登录入口整体不可用（与旧实现一致）。
		copy(salt, []byte("routervpn-fallback"))
	}
	key := pbkdf2SHA256([]byte(pw), salt, kdfIter, keyLen)
	return passwordHashPrefix + "$" + strconv.Itoa(kdfIter) + "$" +
		hex.EncodeToString(salt) + "$" + hex.EncodeToString(key)
}

// pbkdf2SHA256 是 RFC 8018 §5.2 的 PBKDF2（PRF = HMAC-SHA-256）。标准库在 Go 1.24
// 才有 crypto/pbkdf2，这里按标准库实现写一份，保持「零第三方依赖」。
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	blocks := (keyLen + hashLen - 1) / hashLen
	out := make([]byte, 0, blocks*hashLen)
	buf := make([]byte, 4)
	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(buf, uint32(block))
		prf.Write(buf)
		u := prf.Sum(nil)
		t := append([]byte(nil), u...)
		for i := 1; i < iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

// VerifyPassword 校验口令是否匹配存储的哈希（当前 PBKDF2 或旧版 sha256 格式）。
func VerifyPassword(pw, stored string) bool {
	switch {
	case strings.HasPrefix(stored, passwordHashPrefix+"$"):
		return verifyPBKDF2Password(pw, stored)
	case strings.HasPrefix(stored, legacyPrefix+"$"):
		return verifyLegacyPassword(pw, stored)
	}
	return false
}

func verifyPBKDF2Password(pw, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != passwordHashPrefix {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1000 || iter > 10_000_000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := hex.DecodeString(parts[3])
	if err != nil || len(want) == 0 || len(want) > 64 {
		return false
	}
	got := pbkdf2SHA256([]byte(pw), salt, iter, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// verifyLegacyPassword 校验旧版加盐单次 SHA-256 哈希（兼容已有 state 与运维脚本
// 生成的哈希）。
func verifyLegacyPassword(pw, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != legacyPrefix {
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

// PasswordNeedsUpgrade 报告存储的哈希是否弱于当前参数（旧 sha256，或 PBKDF2
// 迭代次数低于当前要求），登录成功后应当重算。
func PasswordNeedsUpgrade(stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != passwordHashPrefix {
		return true
	}
	iter, err := strconv.Atoi(parts[1])
	return err != nil || iter < kdfIter
}

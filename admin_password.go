package main

import (
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"router-vpn/internal/store"
	"strconv"
	"strings"

	"router-vpn/internal/domain"
)

// 管理员面板口令存储为 PBKDF2-HMAC-SHA256：
//
//	pbkdf2-sha256$<迭代次数>$<盐 hex>$<摘要 hex>
//
// 旧版本用加盐单次 SHA-256（sha256$<盐>$<摘要>），仍可校验；登录成功后会用当前
// 参数重算并落盘（adminPasswordNeedsUpgrade）。明文 admin_password 由 normalizeState
// 在启动时迁移并清空，这里不再接受明文回退（Phase 4c）。
const (
	adminPasswordHashPrefix   = "pbkdf2-sha256"
	adminPasswordLegacyPrefix = "sha256"
	// adminPasswordKDFIter 是 OWASP 对 PBKDF2-HMAC-SHA256 的推荐下限量级；
	// 管理员登录很少，几百毫秒的校验开销可以接受。
	adminPasswordKDFIter = 210_000
	adminPasswordSaltLen = 16
	adminPasswordKeyLen  = 32
)

func hashAdminPassword(pw string) string {
	salt := make([]byte, adminPasswordSaltLen)
	if _, err := rand.Read(salt); err != nil {
		// crypto/rand 在受支持的平台上不会失败；保留确定性的兜底盐而不是
		// panic，避免登录入口整体不可用（与旧实现一致）。
		copy(salt, []byte("routervpn-fallback"))
	}
	key := pbkdf2SHA256([]byte(pw), salt, adminPasswordKDFIter, adminPasswordKeyLen)
	return adminPasswordHashPrefix + "$" + strconv.Itoa(adminPasswordKDFIter) + "$" +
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

func verifyAdminPasswordHash(pw, stored string) bool {
	switch {
	case strings.HasPrefix(stored, adminPasswordHashPrefix+"$"):
		return verifyPBKDF2AdminPassword(pw, stored)
	case strings.HasPrefix(stored, adminPasswordLegacyPrefix+"$"):
		return verifyLegacyAdminPassword(pw, stored)
	}
	return false
}

func verifyPBKDF2AdminPassword(pw, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != adminPasswordHashPrefix {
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

// verifyLegacyAdminPassword 校验旧版加盐单次 SHA-256 哈希（兼容已有 state 与
// 运维脚本生成的哈希）。
func verifyLegacyAdminPassword(pw, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != adminPasswordLegacyPrefix {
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

// adminPasswordNeedsUpgrade 报告存储的哈希是否弱于当前参数（旧 sha256，或
// PBKDF2 迭代次数低于当前要求），登录成功后应当重算。
func adminPasswordNeedsUpgrade(stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != adminPasswordHashPrefix {
		return true
	}
	iter, err := strconv.Atoi(parts[1])
	return err != nil || iter < adminPasswordKDFIter
}

// adminPasswordMatches 只接受哈希；明文 admin_password 由 normalizeState 在启动时
// 迁移并清空（Phase 4c 移除了明文回退）。
func adminPasswordMatches(st domain.State, candidate string) bool {
	if st.AdminPasswordHash == "" {
		return false
	}
	return verifyAdminPasswordHash(candidate, st.AdminPasswordHash)
}

// setAdminPassword stores the hash and drops any legacy plaintext password.
func setAdminPassword(st *domain.State, pw string) {
	st.AdminPasswordHash = hashAdminPassword(pw)
	st.AdminPassword = ""
}

// updateStateFile 离线读取加密 state、应用 mutate 后重新加密并原子写回；
// reset-password / reset-2fa 这类需停止面板执行的维护子命令共用。
func updateStateFile(mutate func(*domain.State) error) error {
	plain, err := decodeStateFile()
	if err != nil {
		return fmt.Errorf("读取 state 失败：%w", err)
	}
	var st domain.State
	if err := json.Unmarshal(plain, &st); err != nil {
		return fmt.Errorf("解析 state 失败：%w", err)
	}
	if st.AdminUser == "" {
		return errors.New("state 里没有管理员账号")
	}
	if err := mutate(&st); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	enc, err := encryptStateBytes(append(data, '\n'))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(statePath), 0700); err != nil {
		return err
	}
	return store.WriteFileAtomic(statePath, enc, store.FilePerm)
}

// resetAdminPassword 在忘记管理员口令时离线重设（面板停止、运行在数据目录锁下）。
// state.json 加密存储之后不能直接编辑文件，所以提供这个子命令；与旧版
// dev/reset-password.sh 做的事一样，只是走同一套加密/哈希逻辑。
func resetAdminPassword(newPassword string) error {
	if !domain.ValidPassword(newPassword) {
		return errors.New("密码需要 4-64 位，且不能包含空白、引号、反斜杠或控制字符")
	}
	return updateStateFile(func(st *domain.State) error {
		setAdminPassword(st, newPassword)
		st.InitialPassword = false
		st.SetupDone = true
		return nil
	})
}

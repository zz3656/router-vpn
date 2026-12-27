package app

// admin_password.go：管理员口令哈希的 state 绑定部分（口令哈希与校验原语在
// internal/auth）。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"router-vpn/internal/auth"
	"router-vpn/internal/domain"
	"router-vpn/internal/store"
)

// adminPasswordMatches 只接受哈希；明文 admin_password 由 normalizeState 在启动时
// 迁移并清空（Phase 4c 移除了明文回退）。
func adminPasswordMatches(st domain.State, candidate string) bool {
	if st.AdminPasswordHash == "" {
		return false
	}
	return auth.VerifyPassword(candidate, st.AdminPasswordHash)
}

// setAdminPassword stores the hash and drops any legacy plaintext password.
func setAdminPassword(st *domain.State, pw string) {
	st.AdminPasswordHash = auth.HashPassword(pw)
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

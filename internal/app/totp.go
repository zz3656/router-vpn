package app

// totp.go：管理员两步验证的离线恢复。TOTP 原语（密钥生成、验证、绑定 URI）在
// internal/auth；这里只保留需要读写 state 的 reset-2fa 维护操作。

import (
	"errors"

	"router-vpn/internal/domain"
)

// resetAdminTOTP 在面板停止（数据目录锁已持有）时离线关闭管理员两步验证，
// 用于管理员丢失身份验证器 App 后的恢复。
func resetAdminTOTP() error {
	return updateStateFile(func(st *domain.State) error {
		if st.AdminTOTPSecret == "" && st.AdminTOTPLastStep == 0 {
			return errors.New("当前未开启管理员两步验证")
		}
		st.AdminTOTPSecret = ""
		st.AdminTOTPLastStep = 0
		return nil
	})
}

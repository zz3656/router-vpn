package app

// state_crypto.go：state.json 加密存储在 app 侧的胶水——密钥路径（环境变量
// ROUTER_VPN_STATE_KEY 优先，否则 state.json 同目录的 state.key）与读写入口；
// AES-256-GCM 原语在 internal/store。

import (
	"os"
	"path/filepath"
	"strings"

	"router-vpn/internal/store"
)

// stateKeyFile 返回主密钥路径：ROUTER_VPN_STATE_KEY 优先，否则是 state.json
// 同目录的 state.key。每次调用时计算，测试改了 statePath 会跟着变。
func stateKeyFile() string {
	if p := strings.TrimSpace(os.Getenv("ROUTER_VPN_STATE_KEY")); p != "" {
		return p
	}
	return filepath.Join(filepath.Dir(statePath), "state.key")
}

func stateCipher() store.StateCipher {
	return store.StateCipher{KeyPath: stateKeyFile()}
}

func encryptStateBytes(plain []byte) ([]byte, error) {
	return stateCipher().Encrypt(plain)
}

func decryptStateBytes(data []byte) (plain []byte, encrypted bool, err error) {
	return stateCipher().Decrypt(data)
}

// decodeStateFile 读取并解密 state.json（状态读取的统一入口）。
func decodeStateFile() ([]byte, error) {
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return nil, err
	}
	plain, _, err := decryptStateBytes(raw)
	return plain, err
}

// decodeStateBytes 给测试与工具用：把可能加密的 state 字节解成明文 JSON。
func decodeStateBytes(raw []byte) ([]byte, error) {
	plain, _, err := decryptStateBytes(raw)
	return plain, err
}

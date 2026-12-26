package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Phase 4h：state.json 在磁盘上加密存储（AES-256-GCM），密钥是数据目录里的
// state.key（0600）。.bak、每日快照与 data snapshot 都只拿到密文——单独泄露一份
// state.json 读不出用户密码、私钥、PSK 与服务端密钥。旧版明文 state 在启动时
// 自动迁移；state.key 与 state.json 分开存放，恢复备份时要连密钥一起带走。
const stateCipherMagic = "RVENC1\n"

// stateKeyFile 返回主密钥路径：ROUTER_VPN_STATE_KEY 优先，否则是 state.json
// 同目录的 state.key。每次调用时计算，测试改了 statePath 会跟着变。
func stateKeyFile() string {
	if p := strings.TrimSpace(os.Getenv("ROUTER_VPN_STATE_KEY")); p != "" {
		return p
	}
	return filepath.Join(filepath.Dir(statePath), "state.key")
}

// loadStateKey 读取（不存在时生成）32 字节主密钥文件。
func loadStateKey() ([]byte, error) {
	path := stateKeyFile()
	data, err := os.ReadFile(path)
	if err == nil {
		if len(data) != 32 {
			return nil, fmt.Errorf("state key %s 长度不对（%d 字节，需要 32）", path, len(data))
		}
		return data, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// O_EXCL：两个进程同时首次启动时只有一个能生成密钥，另一个读回它。
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		if os.IsExist(err) {
			if data, rerr := os.ReadFile(path); rerr == nil && len(data) == 32 {
				return data, nil
			}
		}
		return nil, err
	}
	if _, err := f.Write(key); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return nil, err
	}
	return key, nil
}

func newStateAEAD() (cipher.AEAD, error) {
	key, err := loadStateKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// encryptStateBytes 用 state.key 加密一段 state JSON：magic + 随机 nonce + 密文。
func encryptStateBytes(plain []byte) ([]byte, error) {
	aead, err := newStateAEAD()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte(stateCipherMagic), nonce...)
	return aead.Seal(out, nonce, plain, []byte(stateCipherMagic)), nil
}

// decryptStateBytes 解密 state 文件内容。输入不是密文（旧版明文 state 或备份）
// 时原样返回且 encrypted=false，由调用方决定是否迁移。
func decryptStateBytes(data []byte) (plain []byte, encrypted bool, err error) {
	if !bytes.HasPrefix(data, []byte(stateCipherMagic)) {
		return data, false, nil
	}
	aead, err := newStateAEAD()
	if err != nil {
		return nil, true, err
	}
	body := data[len(stateCipherMagic):]
	if len(body) < aead.NonceSize() {
		return nil, true, errors.New("state.json 密文被截断")
	}
	nonce, ct := body[:aead.NonceSize()], body[aead.NonceSize():]
	plain, err = aead.Open(nil, nonce, ct, []byte(stateCipherMagic))
	if err != nil {
		return nil, true, errors.New("state.json 解密失败（state.key 不匹配或文件损坏）")
	}
	return plain, true, nil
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

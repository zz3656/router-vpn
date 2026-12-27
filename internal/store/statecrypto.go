package store

// statecrypto.go：state.json 在磁盘上加密存储（AES-256-GCM）。state.key 是
// 32 字节主密钥（0600）；.bak、每日快照与 data snapshot 都只拿到密文——单独泄露
// 一份 state.json 读不出用户密码、私钥、PSK 与服务端密钥。旧版明文 state 在
// 读取时原样返回（encrypted=false），由调用方决定是否迁移；state.key 与
// state.json 分开存放，恢复备份时要连密钥一起带走。

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// StateCipherMagic 是加密 state 文件的前缀（版本化信封）。
const StateCipherMagic = "RVENC1\n"

const stateKeyLen = 32

// StateCipher 绑定主密钥路径与加解密操作；每次调用都从磁盘读取（首次自动
// 生成）密钥，测试更换 key 文件后立即生效。
type StateCipher struct {
	KeyPath string
}

// loadOrCreateKey 读取（不存在时生成）32 字节主密钥文件。
func loadOrCreateKey(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		if len(data) != stateKeyLen {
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
	key := make([]byte, stateKeyLen)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// O_EXCL：两个进程同时首次启动时只有一个能生成密钥，另一个读回它。
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		if os.IsExist(err) {
			if data, rerr := os.ReadFile(path); rerr == nil && len(data) == stateKeyLen {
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

func newStateAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Encrypt 用 KeyPath 对应的主密钥加密一段 state JSON：magic + 随机 nonce + 密文。
func (c StateCipher) Encrypt(plain []byte) ([]byte, error) {
	key, err := loadOrCreateKey(c.KeyPath)
	if err != nil {
		return nil, err
	}
	aead, err := newStateAEAD(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte(StateCipherMagic), nonce...)
	return aead.Seal(out, nonce, plain, []byte(StateCipherMagic)), nil
}

// Decrypt 解密 state 文件内容。输入不是密文（旧版明文 state 或备份）时原样返回
// 且 encrypted=false，由调用方决定是否迁移。
func (c StateCipher) Decrypt(data []byte) (plain []byte, encrypted bool, err error) {
	if !bytes.HasPrefix(data, []byte(StateCipherMagic)) {
		return data, false, nil
	}
	key, err := loadOrCreateKey(c.KeyPath)
	if err != nil {
		return nil, true, err
	}
	return DecryptStateWithKey(data, key)
}

// DecryptStateWithKey 用调用方提供的 32 字节主密钥解密 state 密文。它不读写
// state.key，供校验导入的备份（密钥来自快照或当前数据目录）使用；输入不是
// 密文（旧版明文）时原样返回且 encrypted=false。
func DecryptStateWithKey(data, key []byte) (plain []byte, encrypted bool, err error) {
	if !bytes.HasPrefix(data, []byte(StateCipherMagic)) {
		return data, false, nil
	}
	if len(key) != stateKeyLen {
		return nil, true, errors.New("state.key 缺失或长度不对（需要 32 字节）")
	}
	aead, err := newStateAEAD(key)
	if err != nil {
		return nil, true, err
	}
	body := data[len(StateCipherMagic):]
	if len(body) < aead.NonceSize() {
		return nil, true, errors.New("state.json 密文被截断")
	}
	nonce, ct := body[:aead.NonceSize()], body[aead.NonceSize():]
	plain, err = aead.Open(nil, nonce, ct, []byte(StateCipherMagic))
	if err != nil {
		return nil, true, errors.New("state.json 解密失败（state.key 不匹配或文件损坏）")
	}
	return plain, true, nil
}

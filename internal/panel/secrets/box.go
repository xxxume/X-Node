package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const encPrefix = "v1:"

// Box 使用 32 字节主密钥对敏感字符串做 AES-256-GCM 加解密。
type Box struct {
	key [32]byte
}

// New 从 base64 / hex / 原始 32 字节字符串构造 Box。
func New(masterKey string) (*Box, error) {
	raw, err := decodeKey(masterKey)
	if err != nil {
		return nil, err
	}
	b := &Box{}
	copy(b.key[:], raw)
	return b, nil
}

// NewFromBytes 直接使用 32 字节密钥。
func NewFromBytes(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("主密钥必须为 32 字节")
	}
	b := &Box{}
	copy(b.key[:], key)
	return b, nil
}

func decodeKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("主密钥不能为空")
	}
	if raw, err := base64.StdEncoding.DecodeString(s); err == nil && len(raw) == 32 {
		return raw, nil
	}
	if raw, err := base64.RawURLEncoding.DecodeString(s); err == nil && len(raw) == 32 {
		return raw, nil
	}
	if raw, err := hex.DecodeString(s); err == nil && len(raw) == 32 {
		return raw, nil
	}
	if len(s) == 32 {
		return []byte(s), nil
	}
	// 长度不为 32 时做一次 SHA-256 派生，避免部署时因格式问题启动失败。
	sum := sha256.Sum256([]byte(s))
	return sum[:], nil
}

// EncryptString 加密为 "v1:" + base64(nonce||ciphertext)。
func (b *Box) EncryptString(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	block, err := aes.NewCipher(b.key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return encPrefix + base64.StdEncoding.EncodeToString(out), nil
}

// DecryptString 解密 EncryptString 的结果。
func (b *Box) DecryptString(enc string) (string, error) {
	enc = strings.TrimSpace(enc)
	if enc == "" {
		return "", nil
	}
	if !strings.HasPrefix(enc, encPrefix) {
		return "", errors.New("密文格式不正确")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc, encPrefix))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(b.key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("密文长度不正确")
	}
	nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", errors.New("解密失败：主密钥不匹配或数据被篡改")
	}
	return string(plain), nil
}

// RandomToken 生成 n 字节随机数的 base64url 编码。
func RandomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// RandomHex 生成 n 字节随机数的 hex 编码。
func RandomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

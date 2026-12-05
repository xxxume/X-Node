package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Claims 是 JWT 载荷。token_version 用于改密/禁用后立即吊销旧 token。
type Claims struct {
	Subject      int64  `json:"sub"`
	Role         string `json:"role"`
	TokenVersion int64  `json:"tv"`
	IssuedAt     int64  `json:"iat"`
	ExpiresAt    int64  `json:"exp"`
}

// Manager 负责签发与校验 HS256 JWT。
type Manager struct {
	secret []byte
}

func NewManager(secret string) *Manager {
	return &Manager{secret: []byte(secret)}
}

// Issue 签发 token，返回 token 与过期 Unix 秒。
func (m *Manager) Issue(userID int64, role string, tokenVersion int64, ttl time.Duration) (string, int64, error) {
	now := time.Now()
	claims := Claims{
		Subject: userID, Role: role, TokenVersion: tokenVersion,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix(),
	}
	header := map[string]string{"alg": "HS256", "typ": "JWT"}
	hb, err := json.Marshal(header)
	if err != nil {
		return "", 0, err
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		return "", 0, err
	}
	signing := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(cb)
	sig := m.sign(signing)
	return signing + "." + sig, claims.ExpiresAt, nil
}

func (m *Manager) sign(data string) string {
	h := hmac.New(sha256.New, m.secret)
	h.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

var (
	ErrMalformedToken = errors.New("token 格式不正确")
	ErrBadSignature   = errors.New("token 签名不正确")
	ErrExpiredToken   = errors.New("token 已过期")
)

// Verify 校验 token 并返回载荷。
func (m *Manager) Verify(token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrMalformedToken
	}
	data := parts[0] + "." + parts[1]
	if !hmac.Equal([]byte(m.sign(data)), []byte(parts[2])) {
		return nil, ErrBadSignature
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrMalformedToken
	}
	var claims Claims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, ErrMalformedToken
	}
	if claims.ExpiresAt <= time.Now().Unix() {
		return nil, ErrExpiredToken
	}
	if claims.Subject <= 0 {
		return nil, ErrMalformedToken
	}
	return &claims, nil
}

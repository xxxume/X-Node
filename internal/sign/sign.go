package sign

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	HeaderKeyID     = "X-XN-Key-Id"
	HeaderTimestamp = "X-XN-Timestamp"
	HeaderNonce     = "X-XN-Nonce"
	HeaderSignature = "X-XN-Signature"

	// DefaultWindow 是默认时间戳允许偏差。
	DefaultWindow = 300 * time.Second
)

var (
	ErrMissingHeaders = errors.New("缺少签名头")
	ErrBadTimestamp   = errors.New("时间戳不合法")
	ErrExpired        = errors.New("请求已过期")
	ErrReplay         = errors.New("请求重放")
	ErrBadSignature   = errors.New("签名校验失败")
)

// Canonical 构造规范化字符串：
// METHOD\nPATH\nTIMESTAMP\nNONCE\nhex(SHA256(body))
func Canonical(method, path string, ts int64, nonce string, body []byte) string {
	sum := sha256.Sum256(body)
	return method + "\n" + path + "\n" + strconv.FormatInt(ts, 10) + "\n" + nonce + "\n" + hex.EncodeToString(sum[:])
}

// Sign 计算 HMAC-SHA256 签名（hex）。
func Sign(secret []byte, method, path string, ts int64, nonce string, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(Canonical(method, path, ts, nonce, body)))
	return hex.EncodeToString(mac.Sum(nil))
}

// NewNonce 生成 16 字节随机 nonce。
func NewNonce() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buf)
}

// SetHeaders 为请求写入签名头。
func SetHeaders(req *http.Request, secret []byte, keyID int, body []byte, now time.Time) {
	ts := now.Unix()
	nonce := NewNonce()
	req.Header.Set(HeaderKeyID, strconv.Itoa(keyID))
	req.Header.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(HeaderNonce, nonce)
	req.Header.Set(HeaderSignature, Sign(secret, req.Method, req.URL.Path, ts, nonce, body))
}

// NonceCache 是带 TTL 的内存 nonce 去重缓存。
type NonceCache struct {
	mu   sync.Mutex
	seen map[string]time.Time
	ttl  time.Duration
	last time.Time
}

func NewNonceCache(ttl time.Duration) *NonceCache {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &NonceCache{seen: map[string]time.Time{}, ttl: ttl, last: time.Now()}
}

// Seen 判断 nonce 是否已使用。
func (c *NonceCache) Seen(nonce string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gcLocked(time.Now())
	_, ok := c.seen[nonce]
	return ok
}

// Store 记录 nonce。
func (c *NonceCache) Store(nonce string) {
	c.mu.Lock()
	c.seen[nonce] = time.Now().Add(c.ttl)
	c.mu.Unlock()
}

func (c *NonceCache) gcLocked(now time.Time) {
	if now.Sub(c.last) < time.Minute {
		return
	}
	c.last = now
	for k, exp := range c.seen {
		if now.After(exp) {
			delete(c.seen, k)
		}
	}
}

// Verify 校验请求签名与防重放。secrets 允许同时传入新旧密钥（轮换灰度）。
// 只有验签通过后才写入 nonce，避免攻击者用错误签名污染缓存。
func Verify(req *http.Request, body []byte, secrets [][]byte, cache *NonceCache, window time.Duration, now time.Time) error {
	if len(secrets) == 0 {
		return ErrBadSignature
	}
	tsStr := req.Header.Get(HeaderTimestamp)
	nonce := req.Header.Get(HeaderNonce)
	sig := req.Header.Get(HeaderSignature)
	if tsStr == "" || nonce == "" || sig == "" {
		return ErrMissingHeaders
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return ErrBadTimestamp
	}
	if window <= 0 {
		window = DefaultWindow
	}
	if absDuration(time.Duration(now.Unix()-ts)*time.Second) > window {
		return ErrExpired
	}
	if cache != nil && cache.Seen(nonce) {
		return ErrReplay
	}
	ok := false
	for _, secret := range secrets {
		expect := Sign(secret, req.Method, req.URL.Path, ts, nonce, body)
		if hmac.Equal([]byte(expect), []byte(sig)) {
			ok = true
			break
		}
	}
	if !ok {
		return ErrBadSignature
	}
	if cache != nil {
		cache.Store(nonce)
	}
	return nil
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

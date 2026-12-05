package sign

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// newSignedRequest 构造一个已签名的请求，便于多组用例复用。
func newSignedRequest(t *testing.T, secret []byte, method, path string, body []byte, now time.Time) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	SetHeaders(req, secret, 1, body, now)
	return req
}

func TestVerifySuccess(t *testing.T) {
	secret := []byte("agent-secret")
	body := []byte(`{"config":{"log":{"level":"info"}}}`)
	now := time.Now()
	req := newSignedRequest(t, secret, http.MethodPost, "/push-config", body, now)

	cache := NewNonceCache(time.Minute)
	if err := Verify(req, body, [][]byte{secret}, cache, DefaultWindow, now); err != nil {
		t.Fatalf("正确签名应通过校验: %v", err)
	}
}

func TestVerifyRejectsBadSignature(t *testing.T) {
	secret := []byte("agent-secret")
	body := []byte(`{"a":1}`)
	now := time.Now()
	req := newSignedRequest(t, secret, http.MethodPost, "/push-config", body, now)

	// 请求体被篡改后签名不再匹配。
	tampered := []byte(`{"a":2}`)
	if err := Verify(req, tampered, [][]byte{secret}, nil, DefaultWindow, now); err != ErrBadSignature {
		t.Fatalf("篡改请求体应返回 ErrBadSignature，实际: %v", err)
	}
}

func TestVerifyRejectsPathTamper(t *testing.T) {
	secret := []byte("agent-secret")
	body := []byte(`{}`)
	now := time.Now()
	req := newSignedRequest(t, secret, http.MethodPost, "/push-config", body, now)

	// 签名时路径为 /push-config，验签时改成其他路径应失败。
	req.URL.Path = "/heartbeat"
	if err := Verify(req, body, [][]byte{secret}, nil, DefaultWindow, now); err != ErrBadSignature {
		t.Fatalf("篡改路径应返回 ErrBadSignature，实际: %v", err)
	}
}

func TestVerifyRejectsExpired(t *testing.T) {
	secret := []byte("agent-secret")
	body := []byte(`{}`)
	now := time.Now()
	req := newSignedRequest(t, secret, http.MethodPost, "/push-config", body, now)

	// 超出时间窗。
	if err := Verify(req, body, [][]byte{secret}, nil, 5*time.Minute, now.Add(10*time.Minute)); err != ErrExpired {
		t.Fatalf("超时请求应返回 ErrExpired，实际: %v", err)
	}
	// 窗口内仍应通过。
	if err := Verify(req, body, [][]byte{secret}, nil, 5*time.Minute, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("窗口内请求应通过: %v", err)
	}
}

func TestVerifyRejectsReplay(t *testing.T) {
	secret := []byte("agent-secret")
	body := []byte(`{"x":1}`)
	now := time.Now()
	req := newSignedRequest(t, secret, http.MethodPost, "/push-config", body, now)

	cache := NewNonceCache(time.Minute)
	if err := Verify(req, body, [][]byte{secret}, cache, DefaultWindow, now); err != nil {
		t.Fatalf("首次验签应通过: %v", err)
	}
	if err := Verify(req, body, [][]byte{secret}, cache, DefaultWindow, now); err != ErrReplay {
		t.Fatalf("重复请求应返回 ErrReplay，实际: %v", err)
	}
}

func TestVerifyMissingHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/push-config", nil)
	if err := Verify(req, nil, [][]byte{[]byte("k")}, nil, DefaultWindow, time.Now()); err != ErrMissingHeaders {
		t.Fatalf("缺少签名头应返回 ErrMissingHeaders，实际: %v", err)
	}
}

func TestVerifyKeyRotation(t *testing.T) {
	oldKey := []byte("old-secret")
	newKey := []byte("new-secret")
	body := []byte(`{}`)
	now := time.Now()
	req := newSignedRequest(t, newKey, http.MethodPost, "/heartbeat", body, now)

	// 面板同时持有新旧密钥时，新密钥签名应通过。
	if err := Verify(req, body, [][]byte{oldKey, newKey}, nil, DefaultWindow, now); err != nil {
		t.Fatalf("密钥轮换期间应接受新密钥签名: %v", err)
	}
	// 仅保留旧密钥时应失败。
	if err := Verify(req, body, [][]byte{oldKey}, nil, DefaultWindow, now); err != ErrBadSignature {
		t.Fatalf("旧密钥不应验证新签名，实际: %v", err)
	}
}

func TestVerifyEmptySecrets(t *testing.T) {
	req := newSignedRequest(t, []byte("k"), http.MethodPost, "/push-config", nil, time.Now())
	if err := Verify(req, nil, nil, nil, DefaultWindow, time.Now()); err != ErrBadSignature {
		t.Fatalf("没有可用密钥时应返回 ErrBadSignature，实际: %v", err)
	}
}

// TestBadSignatureDoesNotPoisonNonce 校验失败时不应写入 nonce 缓存。
func TestBadSignatureDoesNotPoisonNonce(t *testing.T) {
	secret := []byte("agent-secret")
	body := []byte(`{"ok":true}`)
	now := time.Now()
	req := newSignedRequest(t, secret, http.MethodPost, "/push-config", body, now)
	cache := NewNonceCache(time.Minute)

	// 先用错误密钥验证，nonce 不应被记录。
	if err := Verify(req, body, [][]byte{[]byte("wrong")}, cache, DefaultWindow, now); err != ErrBadSignature {
		t.Fatalf("错误密钥应失败: %v", err)
	}
	// 再用正确密钥验证，仍应通过。
	if err := Verify(req, body, [][]byte{secret}, cache, DefaultWindow, now); err != nil {
		t.Fatalf("正确密钥应通过且 nonce 未被污染: %v", err)
	}
}

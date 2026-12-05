package auth

import "testing"

// TestHashAndVerifyPassword 校验 Argon2id 散列可以被正确验证，
// 并覆盖编码格式中参数段、salt 段、hash 段的下标问题。
func TestHashAndVerifyPassword(t *testing.T) {
	encoded, err := HashPassword("SmokeTest123!")
	if err != nil {
		t.Fatalf("生成口令散列失败: %v", err)
	}
	if !VerifyPassword(encoded, "SmokeTest123!") {
		t.Fatalf("正确密码应校验通过，散列: %s", encoded)
	}
	if VerifyPassword(encoded, "WrongPassword") {
		t.Fatal("错误密码不应通过")
	}
	if VerifyPassword("not-a-hash", "SmokeTest123!") {
		t.Fatal("非法散列不应通过")
	}
}

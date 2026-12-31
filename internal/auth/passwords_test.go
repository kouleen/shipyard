package auth

import "testing"

func TestHashAndCheckPassword(t *testing.T) {
	hash, err := HashPassword("shipyard123")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	if hash == "shipyard123" {
		t.Fatal("密码哈希不能等于明文")
	}
	if !CheckPassword(hash, "shipyard123") {
		t.Fatal("正确密码应校验通过")
	}
	if CheckPassword(hash, "wrong-password") {
		t.Fatal("错误密码不应校验通过")
	}
}

func TestRandomTokenAndPassword(t *testing.T) {
	token, err := RandomToken()
	if err != nil {
		t.Fatalf("RandomToken() error = %v", err)
	}
	if len(token) != 64 {
		t.Fatalf("会话令牌长度 = %d, want 64", len(token))
	}

	password, err := RandomPassword()
	if err != nil {
		t.Fatalf("RandomPassword() error = %v", err)
	}
	if len(password) != 16 {
		t.Fatalf("初始密码长度 = %d, want 16", len(password))
	}
	another, err := RandomPassword()
	if err != nil {
		t.Fatalf("RandomPassword() error = %v", err)
	}
	if password == another {
		t.Fatal("两次生成的初始密码不应相同")
	}
}

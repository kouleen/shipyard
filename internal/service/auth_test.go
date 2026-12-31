package service

import (
	"errors"
	"testing"
)

func TestEnsureAdminGeneratesPasswordAndLogin(t *testing.T) {
	svc, _ := newTestService(t, &fakeExecutor{})

	generated, err := svc.EnsureAdmin()
	if err != nil {
		t.Fatalf("EnsureAdmin() error = %v", err)
	}
	if generated == "" {
		t.Fatal("首次启动应生成初始密码")
	}

	// 第二次启动不应重新生成密码。
	again, err := svc.EnsureAdmin()
	if err != nil {
		t.Fatalf("EnsureAdmin() error = %v", err)
	}
	if again != "" {
		t.Fatalf("已有管理员时不应重新生成密码, got %q", again)
	}

	if _, loginErr := svc.Login("admin", "wrong-password"); !errors.Is(loginErr, ErrInvalidCredentials) {
		t.Fatalf("错误密码应返回 ErrInvalidCredentials, got %v", loginErr)
	}

	sess, err := svc.Login("admin", generated)
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if sess.Username != "admin" || sess.Token == "" {
		t.Fatalf("会话信息不正确: %+v", sess)
	}

	got, ok := svc.Authenticate(sess.Token)
	if !ok || got.Username != "admin" {
		t.Fatalf("Authenticate() = %+v, %v", got, ok)
	}

	svc.Logout(sess.Token)
	if _, ok := svc.Authenticate(sess.Token); ok {
		t.Fatal("登出后令牌应失效")
	}
}

func TestEnsureAdminEnvPasswordResetsPassword(t *testing.T) {
	svc, _ := newTestService(t, &fakeExecutor{})

	svc.cfg.AdminPassword = "shipyard123"
	if generated, err := svc.EnsureAdmin(); err != nil || generated != "" {
		t.Fatalf("显式配置密码时不应生成初始密码: %q, %v", generated, err)
	}
	if _, err := svc.Login("admin", "shipyard123"); err != nil {
		t.Fatalf("配置密码后应可登录: %v", err)
	}

	// 修改环境变量中的密码后重启，旧密码立即失效。
	svc.cfg.AdminPassword = "shipyard456"
	if _, err := svc.EnsureAdmin(); err != nil {
		t.Fatalf("EnsureAdmin() error = %v", err)
	}
	if _, err := svc.Login("admin", "shipyard123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("旧密码应失效, got %v", err)
	}
	if _, err := svc.Login("admin", "shipyard456"); err != nil {
		t.Fatalf("新密码应可登录: %v", err)
	}
}

func TestEnsureAdminRejectsShortPassword(t *testing.T) {
	svc, _ := newTestService(t, &fakeExecutor{})
	svc.cfg.AdminPassword = "short"
	if _, err := svc.EnsureAdmin(); err == nil {
		t.Fatal("小于 8 位的管理员密码应被拒绝")
	}
}

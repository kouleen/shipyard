// Package auth 提供管理员密码哈希与会话令牌生成能力。
package auth

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

// MinPasswordLength 管理员密码最小长度，显式配置与自动生成共用同一规则。
const MinPasswordLength = 8

// HashPassword 用 bcrypt 生成密码哈希，落库的只有哈希值。
func HashPassword(plain string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("生成密码哈希失败: %w", err)
	}
	return string(b), nil
}

// CheckPassword 常量时间比对明文密码与哈希。
func CheckPassword(hashed, plain string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hashed), []byte(plain)) == nil
}

// RandomToken 生成 32 字节随机十六进制会话令牌。
func RandomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成会话令牌失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// RandomPassword 生成 12 字节随机密码（16 位 URL 安全字符），用于首次启动的初始密码。
func RandomPassword() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成初始密码失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

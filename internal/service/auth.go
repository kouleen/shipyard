package service

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kouleen/shipyard/internal/auth"
	"github.com/kouleen/shipyard/internal/model"
)

// ErrInvalidCredentials 用户名或密码错误；账号不存在与密码错误使用同一文案，避免枚举账号。
var ErrInvalidCredentials = errors.New("用户名或密码错误")

// 未显式配置 SessionTTL 时的兜底有效期。
const defaultSessionTTL = 24 * time.Hour

// Session 内存会话，只保存身份信息。
type Session struct {
	Token     string
	UserID    uint
	Username  string
	ExpiresAt time.Time
}

// LoginInput 登录请求体。
type LoginInput struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// sessionStore 进程内会话表；服务重启后全部失效，需要重新登录。
type sessionStore struct {
	mu    sync.Mutex
	items map[string]Session
}

func newSessionStore() *sessionStore {
	return &sessionStore{items: make(map[string]Session)}
}

func (s *sessionStore) set(sess Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[sess.Token] = sess
}

func (s *sessionStore) get(token string) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.items[token]
	if !ok {
		return Session{}, false
	}
	if time.Now().After(sess.ExpiresAt) {
		delete(s.items, token)
		return Session{}, false
	}
	return sess, true
}

func (s *sessionStore) delete(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, token)
}

// EnsureAdmin 初始化管理员账号：
//   - 显式配置 SHIPYARD_ADMIN_PASSWORD 时，每次启动都把账号与密码重置为该值；
//   - 未配置且数据库无账号时，生成随机初始密码并返回，由调用方打印到启动日志；
//   - 未配置且已有账号时保持不变。
func (s *Service) EnsureAdmin() (string, error) {
	username := strings.TrimSpace(s.cfg.AdminUser)
	if username == "" {
		username = "admin"
	}
	password := s.cfg.AdminPassword
	if password != "" && len(password) < auth.MinPasswordLength {
		return "", fmt.Errorf("SHIPYARD_ADMIN_PASSWORD 至少 %d 位", auth.MinPasswordLength)
	}

	var user model.AuthUser
	result := s.store.DB.Order("id asc").Limit(1).Find(&user)
	if result.Error != nil {
		return "", fmt.Errorf("读取管理员账号失败: %w", result.Error)
	}
	exists := result.RowsAffected > 0

	if password != "" {
		hash, hashErr := auth.HashPassword(password)
		if hashErr != nil {
			return "", hashErr
		}
		user.Username = username
		user.PasswordHash = hash
		if !exists {
			if createErr := s.store.DB.Create(&user).Error; createErr != nil {
				return "", fmt.Errorf("创建管理员账号失败: %w", createErr)
			}
			return "", nil
		}
		if saveErr := s.store.DB.Save(&user).Error; saveErr != nil {
			return "", fmt.Errorf("更新管理员账号失败: %w", saveErr)
		}
		return "", nil
	}
	if exists {
		return "", nil
	}

	generated, genErr := auth.RandomPassword()
	if genErr != nil {
		return "", genErr
	}
	hash, hashErr := auth.HashPassword(generated)
	if hashErr != nil {
		return "", hashErr
	}
	user = model.AuthUser{Username: username, PasswordHash: hash}
	if createErr := s.store.DB.Create(&user).Error; createErr != nil {
		return "", fmt.Errorf("创建管理员账号失败: %w", createErr)
	}
	return generated, nil
}

// Login 校验用户名与密码，成功后创建内存会话。
func (s *Service) Login(username, password string) (Session, error) {
	username = strings.TrimSpace(username)
	var user model.AuthUser
	result := s.store.DB.Where("username = ?", username).Limit(1).Find(&user)
	if result.Error != nil {
		return Session{}, fmt.Errorf("读取管理员账号失败: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return Session{}, ErrInvalidCredentials
	}
	if !auth.CheckPassword(user.PasswordHash, password) {
		return Session{}, ErrInvalidCredentials
	}

	token, err := auth.RandomToken()
	if err != nil {
		return Session{}, err
	}
	ttl := s.cfg.SessionTTL
	if ttl <= 0 {
		ttl = defaultSessionTTL
	}
	sess := Session{
		Token:     token,
		UserID:    user.ID,
		Username:  user.Username,
		ExpiresAt: time.Now().Add(ttl),
	}
	s.sessions.set(sess)
	return sess, nil
}

// Authenticate 校验会话令牌；不存在或已过期返回 false。
func (s *Service) Authenticate(token string) (Session, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
		return Session{}, false
	}
	return s.sessions.get(token)
}

// Logout 删除会话；令牌不存在时为空操作。
func (s *Service) Logout(token string) {
	if strings.TrimSpace(token) == "" {
		return
	}
	s.sessions.delete(token)
}

// Package config 加载 Shipyard 的运行参数，全部来自环境变量并提供默认值。
package config

import (
	"os"
	"strconv"
	"time"
)

// Config Shipyard 运行配置。
type Config struct {
	// HTTPAddr HTTP 监听地址，例如 ":8080"。
	HTTPAddr string
	// DBPath SQLite 数据库文件路径。
	DBPath string
	// WorkDir 代码拉取工作目录：每个应用一个子目录，复用增量 clone。
	WorkDir string
	// GitBin git 可执行文件路径。
	GitBin string
	// MaxParallel 同时执行的构建发布流水线数量。
	MaxParallel int
	// QueueSize 等待执行的流水线队列长度，超过后 webhook 返回 429。
	QueueSize int
	// LogLimitBytes 单次运行落库日志的字节上限，超出后截断。
	LogLimitBytes int
	// SSEKeepAlive SSE 保活注释帧间隔，0 表示禁用。
	SSEKeepAlive time.Duration
	// AdminUser 管理员用户名，默认 admin。
	AdminUser string
	// AdminPassword 管理员密码；显式设置时每次启动都会把数据库密码重置为该值。
	AdminPassword string
	// SessionTTL 登录会话有效期，会话保存在进程内存，重启后全部失效。
	SessionTTL time.Duration
}

// Load 从环境变量读取配置，缺省时使用内置默认值。
func Load() *Config {
	return &Config{
		HTTPAddr:      getenv("SHIPYARD_HTTP_ADDR", ":8080"),
		DBPath:        getenv("SHIPYARD_DB_PATH", "./shipyard.db"),
		WorkDir:       getenv("SHIPYARD_WORK_DIR", "./data/repos"),
		GitBin:        getenv("SHIPYARD_GIT_BIN", "git"),
		MaxParallel:   clampInt(getint("SHIPYARD_MAX_PARALLEL", 2), 1, 16),
		QueueSize:     clampInt(getint("SHIPYARD_QUEUE_SIZE", 64), 1, 4096),
		LogLimitBytes: clampInt(getint("SHIPYARD_LOG_LIMIT_BYTES", 512<<10), 4<<10, 16<<20),
		SSEKeepAlive:  loadKeepAlive(),
		AdminUser:     getenv("SHIPYARD_ADMIN_USER", "admin"),
		AdminPassword: os.Getenv("SHIPYARD_ADMIN_PASSWORD"),
		SessionTTL:    loadSessionTTL(),
	}
}

// loadKeepAlive 读取 SSE 保活间隔，默认 30s；显式配 0 表示禁用。
func loadKeepAlive() time.Duration {
	const defaultInterval = 30 * time.Second
	raw := os.Getenv("SHIPYARD_SSE_KEEPALIVE")
	if raw == "" {
		return defaultInterval
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return defaultInterval
	}
	return d
}

// loadSessionTTL 读取登录会话有效期，默认 24h；非法格式或非正值回退默认。
func loadSessionTTL() time.Duration {
	const defaultTTL = 24 * time.Hour
	raw := os.Getenv("SHIPYARD_SESSION_TTL")
	if raw == "" {
		return defaultTTL
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return defaultTTL
	}
	return d
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getint(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

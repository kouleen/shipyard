// Package api 装配 HTTP 路由与处理器，提供 REST 接口、Webhook 回调、SSE 实时推送与静态前端。
package api

import (
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/kouleen/shipyard/internal/service"
	"github.com/kouleen/shipyard/web"
)

// Handler 持有业务服务，聚合全部 HTTP 处理器。
type Handler struct {
	svc *service.Service
}

// NewHandler 创建处理器。
func NewHandler(svc *service.Service) *Handler {
	return &Handler{svc: svc}
}

// NewRouter 构建 Gin 路由引擎。
func (h *Handler) NewRouter() (*gin.Engine, error) {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(requestLogger())

	api := r.Group("/api")
	api.GET("/health", func(c *gin.Context) { ok(c, gin.H{"status": "up"}) })
	// 登录接口公开，其余 /api 路由统一要求有效会话。
	api.POST("/auth/login", h.login)

	secured := api.Group("")
	secured.Use(h.requireAuth)
	{
		secured.GET("/auth/me", h.me)
		secured.POST("/auth/logout", h.logout)
		secured.GET("/events", h.events)

		secured.GET("/projects", h.listProjects)
		secured.POST("/projects", h.createProject)
		secured.GET("/projects/:id", h.getProject)
		secured.PUT("/projects/:id", h.updateProject)
		secured.DELETE("/projects/:id", h.deleteProject)
		secured.POST("/projects/:id/runs", h.triggerRun)
		secured.POST("/projects/:id/secret", h.regenerateSecret)

		secured.GET("/runs", h.listRuns)
		secured.GET("/runs/:id", h.getRun)
		secured.DELETE("/runs/:id", h.deleteRun)
	}

	// Webhook 回调：密钥在路径里，独立于 /api 前缀，方便直接填入各平台。
	r.POST("/hook/:token", h.webhook)

	// 兼容浏览器直接请求 /favicon.ico 的场景。
	r.GET("/favicon.ico", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "/favicon.svg")
	})

	// 静态前端（go:embed 打包进单二进制）。
	staticFS, err := fsSub()
	if err != nil {
		return nil, err
	}
	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		if len(path) >= 4 && path[:4] == "/api" {
			fail(c, http.StatusNotFound, "接口不存在")
			return
		}
		if f, err := staticFS.Open(path[1:]); err == nil {
			_ = f.Close()
			http.FileServer(http.FS(staticFS)).ServeHTTP(c.Writer, c.Request)
			return
		}
		c.Request.URL.Path = "/"
		http.FileServer(http.FS(staticFS)).ServeHTTP(c.Writer, c.Request)
	})
	return r, nil
}

// requestLogger 最小访问日志：只记方法、路径、状态码、耗时，不写查询参数与请求体。
func requestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		log.Printf("HTTP %s %s -> %d (%s, %d bytes)",
			c.Request.Method,
			c.Request.URL.Path,
			c.Writer.Status(),
			time.Since(start).Round(time.Millisecond),
			c.Writer.Size(),
		)
	}
}

// pathID 解析路径中的 uint 主键。
func pathID(c *gin.Context) (uint, bool) {
	raw := c.Param("id")
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "ID 非法")
		return 0, false
	}
	return uint(id), true
}

// reportError 按错误类型映射 HTTP 状态码。
func reportError(c *gin.Context, err error, notFoundMsg string) {
	switch {
	case err == nil:
		return
	case errors.Is(err, gorm.ErrRecordNotFound):
		fail(c, http.StatusNotFound, notFoundMsg)
	case errors.Is(err, service.ErrQueueFull):
		fail(c, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, service.ErrProjectDisabled):
		fail(c, http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrRunningCannotDelete):
		fail(c, http.StatusConflict, err.Error())
	default:
		fail(c, http.StatusBadRequest, err.Error())
	}
}

// fsSub 取出嵌入的前端静态资源根目录。
func fsSub() (fs.FS, error) {
	return fs.Sub(web.Assets, "static")
}

// events 全局 SSE 入口：推送运行状态与实时日志，需配合反向代理关闭缓冲。
func (h *Handler) events(c *gin.Context) {
	ch, cancel := h.svc.Broker().Subscribe()
	defer cancel()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	c.Writer.Flush()

	_, _ = c.Writer.Write([]byte("event: ready\ndata: {}\n\n"))
	c.Writer.Flush()

	var tick <-chan time.Time
	if interval := h.svc.SSEKeepAlive(); interval > 0 {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		tick = ticker.C
	}

	c.Stream(func(_ io.Writer) bool {
		select {
		case e, alive := <-ch:
			if !alive {
				return false
			}
			frame, err := e.Marshal()
			if err != nil {
				return true
			}
			if _, err := c.Writer.Write(frame); err != nil {
				return false
			}
			c.Writer.Flush()
			return true
		case <-tick:
			if _, err := c.Writer.Write([]byte(": keepalive\n\n")); err != nil {
				return false
			}
			c.Writer.Flush()
			return true
		case <-c.Request.Context().Done():
			return false
		}
	})
}

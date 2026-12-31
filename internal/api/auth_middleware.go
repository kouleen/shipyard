package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// ctxSessionKey 会话在 gin.Context 中的键名。
const ctxSessionKey = "shipyard.session"

// extractToken 同时支持 Authorization Bearer 与 access_token 查询参数：
// EventSource 无法自定义请求头，SSE 长连接依赖查询参数携带令牌。
func extractToken(c *gin.Context) string {
	header := c.GetHeader("Authorization")
	if strings.HasPrefix(header, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	}
	return strings.TrimSpace(c.Query("access_token"))
}

// requireAuth 校验会话并把身份注入请求上下文，失败统一 401。
func (h *Handler) requireAuth(c *gin.Context) {
	sess, ok := h.svc.Authenticate(extractToken(c))
	if !ok {
		fail(c, http.StatusUnauthorized, "未登录或登录已过期")
		c.Abort()
		return
	}
	c.Set(ctxSessionKey, sess)
	c.Next()
}

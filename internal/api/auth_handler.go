package api

import (
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kouleen/shipyard/internal/service"
)

// login 管理员登录（公开接口），成功后返回会话令牌。
func (h *Handler) login(c *gin.Context) {
	var in service.LoginInput
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "请求体解析失败")
		return
	}
	sess, err := h.svc.Login(in.Username, in.Password)
	if err != nil {
		if errors.Is(err, service.ErrInvalidCredentials) {
			fail(c, http.StatusUnauthorized, err.Error())
			return
		}
		log.Printf("登录失败: %v", err)
		fail(c, http.StatusInternalServerError, "登录失败，请稍后重试")
		return
	}
	ok(c, gin.H{
		"token": sess.Token,
		"user":  gin.H{"username": sess.Username},
	})
}

// logout 销毁当前会话令牌。
func (h *Handler) logout(c *gin.Context) {
	h.svc.Logout(extractToken(c))
	ok(c, gin.H{"logged_out": true})
}

// me 返回当前登录用户，供前端启动时校验令牌。
func (h *Handler) me(c *gin.Context) {
	value, exists := c.Get(ctxSessionKey)
	sess, valid := value.(service.Session)
	if !exists || !valid {
		fail(c, http.StatusUnauthorized, "未登录或登录已过期")
		return
	}
	ok(c, gin.H{"user": gin.H{"username": sess.Username}})
}

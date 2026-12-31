package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// resp 统一响应包裹：成功返回 {code:0, data}，失败返回 {code!=0, message}。
type resp struct {
	Code    int    `json:"code"`
	Message string `json:"message,omitempty"`
	Data    any    `json:"data,omitempty"`
}

func ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, resp{Code: 0, Data: data})
}

func fail(c *gin.Context, status int, msg string) {
	c.JSON(status, resp{Code: status, Message: msg})
}

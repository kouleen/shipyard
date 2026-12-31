package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/kouleen/shipyard/internal/model"
	"github.com/kouleen/shipyard/internal/webhook"
)

// webhook 接收各平台 push 回调或自定义触发请求。
// 路径密钥决定目标应用；签名头存在时强制校验，分支不匹配/非 push 事件返回 200 忽略。
func (h *Handler) webhook(c *gin.Context) {
	p, err := h.svc.ProjectBySecret(c.Param("token"))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "Webhook 地址无效")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
	if err != nil {
		fail(c, http.StatusBadRequest, "读取回调体失败或超过 1 MiB 上限")
		return
	}
	event, err := webhook.Parse(c.Request.Header, body, p.WebhookSecret)
	if err != nil {
		if errors.Is(err, webhook.ErrInvalidSignature) {
			fail(c, http.StatusUnauthorized, "签名或令牌校验失败")
			return
		}
		fail(c, http.StatusBadRequest, err.Error())
		return
	}

	if event.Kind != "push" {
		ok(c, gin.H{"ignored": true, "reason": "非 push 事件，已忽略", "event": event.Kind})
		return
	}
	if !webhook.BranchMatches(p.Branch, event.Branch) {
		ok(c, gin.H{
			"ignored": true,
			"reason":  fmt.Sprintf("分支不匹配：应用监听 %s，收到 %s", p.Branch, event.Branch),
		})
		return
	}
	if !p.Enabled {
		ok(c, gin.H{"ignored": true, "reason": "应用已停用，已忽略"})
		return
	}

	run, err := h.svc.TriggerRun(p.ID, model.TriggerWebhook)
	if err != nil {
		reportError(c, err, "应用不存在")
		return
	}
	c.JSON(http.StatusAccepted, resp{Code: 0, Data: gin.H{
		"run_id":  run.ID,
		"project": p.Name,
		"branch":  p.Branch,
		"commit":  event.Commit,
		"status":  run.Status,
	}})
}

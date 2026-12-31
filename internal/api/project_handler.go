package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kouleen/shipyard/internal/model"
	"github.com/kouleen/shipyard/internal/service"
)

// listProjects 返回全部应用配置。
func (h *Handler) listProjects(c *gin.Context) {
	projects, err := h.svc.ListProjects()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, projects)
}

// getProject 返回单个应用配置。
func (h *Handler) getProject(c *gin.Context) {
	id, valid := pathID(c)
	if !valid {
		return
	}
	p, err := h.svc.GetProject(id)
	if err != nil {
		reportError(c, err, "应用不存在")
		return
	}
	ok(c, p)
}

// createProject 创建应用。
func (h *Handler) createProject(c *gin.Context) {
	var in service.ProjectInput
	if err := bindJSON(c, &in); err != nil {
		fail(c, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return
	}
	p, err := h.svc.CreateProject(in)
	if err != nil {
		reportError(c, err, "应用不存在")
		return
	}
	ok(c, p)
}

// updateProject 更新应用配置。
func (h *Handler) updateProject(c *gin.Context) {
	id, valid := pathID(c)
	if !valid {
		return
	}
	var in service.ProjectInput
	if err := bindJSON(c, &in); err != nil {
		fail(c, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return
	}
	p, err := h.svc.UpdateProject(id, in)
	if err != nil {
		reportError(c, err, "应用不存在")
		return
	}
	ok(c, p)
}

// deleteProject 删除应用配置（构建历史保留）。
func (h *Handler) deleteProject(c *gin.Context) {
	id, valid := pathID(c)
	if !valid {
		return
	}
	if err := h.svc.DeleteProject(id); err != nil {
		reportError(c, err, "应用不存在")
		return
	}
	ok(c, gin.H{"deleted": id})
}

// triggerRun 手动触发一次构建发布。
func (h *Handler) triggerRun(c *gin.Context) {
	id, valid := pathID(c)
	if !valid {
		return
	}
	run, err := h.svc.TriggerRun(id, model.TriggerManual)
	if err != nil {
		reportError(c, err, "应用不存在")
		return
	}
	c.JSON(http.StatusAccepted, resp{Code: 0, Data: run})
}

// regenerateSecret 重置 webhook 密钥。
func (h *Handler) regenerateSecret(c *gin.Context) {
	id, valid := pathID(c)
	if !valid {
		return
	}
	p, err := h.svc.RegenerateSecret(id)
	if err != nil {
		reportError(c, err, "应用不存在")
		return
	}
	ok(c, p)
}

// bindJSON 限制请求体大小并解析 JSON。
func bindJSON(c *gin.Context, out any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	return c.ShouldBindJSON(out)
}

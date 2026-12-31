package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kouleen/shipyard/internal/service"
)

// listRuns 分页查询构建发布记录。
func (h *Handler) listRuns(c *gin.Context) {
	filter := service.RunFilter{
		Status:   c.Query("status"),
		Page:     queryInt(c, "page", 1),
		PageSize: queryInt(c, "page_size", 10),
	}
	if raw := c.Query("project_id"); raw != "" {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			fail(c, http.StatusBadRequest, "project_id 非法")
			return
		}
		filter.ProjectID = uint(id)
	}
	filter.Normalize()
	runs, total, err := h.svc.ListRuns(filter)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, gin.H{
		"total":     total,
		"page":      filter.Page,
		"page_size": filter.PageSize,
		"items":     runs,
	})
}

// getRun 返回单条运行详情（含完整日志）。
func (h *Handler) getRun(c *gin.Context) {
	id, valid := pathID(c)
	if !valid {
		return
	}
	run, err := h.svc.GetRun(id)
	if err != nil {
		reportError(c, err, "构建记录不存在")
		return
	}
	ok(c, run)
}

// deleteRun 删除构建记录；进行中的运行受保护。
func (h *Handler) deleteRun(c *gin.Context) {
	id, valid := pathID(c)
	if !valid {
		return
	}
	if err := h.svc.DeleteRun(id); err != nil {
		reportError(c, err, "构建记录不存在")
		return
	}
	ok(c, gin.H{"deleted": id})
}

// queryInt 读取整数查询参数，非法值回退默认值。
func queryInt(c *gin.Context, key string, def int) int {
	raw := c.Query(key)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

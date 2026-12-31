package service

import (
	"time"

	"github.com/kouleen/shipyard/internal/model"
)

// RunFilter 运行记录查询条件；零值表示不过滤。
type RunFilter struct {
	ProjectID uint
	Status    string
	Page      int
	PageSize  int
}

// Normalize 把分页参数夹到合法区间，handler 与 service 共用同一口径。
func (f *RunFilter) Normalize() {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 100 {
		f.PageSize = 10
	}
}

// runListColumns 列表查询排除 logs 大字段，避免一次拉取数十 MB 日志。
const runListColumns = "id, project_id, project_name, trigger, status, steps_json, commit_sha, commit_author, commit_message, ref, image_ref, container_id, container_name, error_message, started_at, finished_at, duration_ms, created_at"

// ListRuns 分页查询运行记录。
func (s *Service) ListRuns(filter RunFilter) ([]model.Run, int64, error) {
	filter.Normalize()
	query := s.store.DB.Model(&model.Run{})
	if filter.ProjectID > 0 {
		query = query.Where("project_id = ?", filter.ProjectID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var runs []model.Run
	if err := query.Select(runListColumns).Order("id desc").
		Offset((filter.Page - 1) * filter.PageSize).
		Limit(filter.PageSize).
		Find(&runs).Error; err != nil {
		return nil, 0, err
	}
	for i := range runs {
		runs[i].FillView()
	}
	return runs, total, nil
}

// GetRun 读取单条运行记录（含完整日志）。
func (s *Service) GetRun(id uint) (*model.Run, error) {
	var run model.Run
	if err := s.store.DB.First(&run, id).Error; err != nil {
		return nil, err
	}
	run.FillView()
	return &run, nil
}

// DeleteRun 删除一条运行记录；进行中的运行不允许删除，避免状态与日志写回失败。
func (s *Service) DeleteRun(id uint) error {
	var run model.Run
	if err := s.store.DB.Select("id, status").First(&run, id).Error; err != nil {
		return err
	}
	if run.Status == model.RunStatusRunning || run.Status == model.RunStatusQueued {
		return ErrRunningCannotDelete
	}
	return s.store.DB.Delete(&model.Run{}, id).Error
}

// SSEKeepAlive 暴露 SSE 保活间隔。
func (s *Service) SSEKeepAlive() time.Duration { return s.cfg.SSEKeepAlive }

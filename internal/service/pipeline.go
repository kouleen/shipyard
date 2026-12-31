package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kouleen/shipyard/internal/model"
)

// TriggerRun 创建一次运行并入队。项目停用时拒绝；队列满时把运行直接记为失败并返回 ErrQueueFull。
func (s *Service) TriggerRun(projectID uint, trigger string) (*model.Run, error) {
	p, err := s.GetProject(projectID)
	if err != nil {
		return nil, err
	}
	if !p.Enabled {
		return nil, ErrProjectDisabled
	}
	run := &model.Run{
		ProjectID:   p.ID,
		ProjectName: p.Name,
		Trigger:     trigger,
		Status:      model.RunStatusQueued,
		Ref:         p.Branch,
		CreatedAt:   time.Now(),
	}
	run.SetSteps(initialSteps(p))
	if err := s.store.DB.Create(run).Error; err != nil {
		return nil, fmt.Errorf("创建运行记录失败: %w", err)
	}
	s.updateProjectLastRun(p.ID, run)
	s.publishRun(run)

	select {
	case s.queue <- job{runID: run.ID}:
	default:
		s.finishImmediately(run, ErrQueueFull.Error())
		s.updateProjectLastRun(p.ID, run)
		return run, ErrQueueFull
	}
	run.FillView()
	return run, nil
}

// initialSteps 按项目开关初始化流水线步骤；关闭的步骤直接标记跳过。
func initialSteps(p *model.Project) []model.RunStep {
	steps := []model.RunStep{
		{Key: model.StepCheckout, Name: "拉取代码", Status: model.StepStatusPending},
		{Key: model.StepBuild, Name: "构建镜像", Status: model.StepStatusPending},
		{Key: model.StepPush, Name: "推送镜像", Status: model.StepStatusPending},
		{Key: model.StepDeploy, Name: "部署容器", Status: model.StepStatusPending},
	}
	if !p.PushEnabled {
		steps[2].Status = model.StepStatusSkipped
		steps[2].Message = "未开启镜像推送"
	}
	if !p.DeployEnabled {
		steps[3].Status = model.StepStatusSkipped
		steps[3].Message = "未开启容器部署"
	}
	return steps
}

// worker 串行消费队列；同一项目的并发由项目锁在 processRun 内收敛。
func (s *Service) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-s.queue:
			s.processRun(ctx, j.runID)
		}
	}
}

// processRun 执行一次排队中的运行。
func (s *Service) processRun(ctx context.Context, runID uint) {
	var run model.Run
	if err := s.store.DB.First(&run, runID).Error; err != nil {
		return
	}
	if run.Status != model.RunStatusQueued {
		return
	}

	lock := s.projectLock(run.ProjectID)
	lock.Lock()
	defer lock.Unlock()

	// 拿到项目锁后重新读取，避免同一项目的多个运行重复执行。
	if err := s.store.DB.First(&run, runID).Error; err != nil {
		return
	}
	if run.Status != model.RunStatusQueued {
		return
	}
	run.FillView()

	var p model.Project
	if err := s.store.DB.First(&p, run.ProjectID).Error; err != nil {
		s.finishImmediately(&run, "应用已被删除，流水线未执行")
		return
	}
	p.FillView()

	rec := newRunRecorder(s, &run)
	defer rec.Stop()
	rec.Start()
	rec.Log("开始执行流水线 · 应用 " + p.Name + " · " + triggerLabel(run.Trigger))

	if err := s.executePipeline(ctx, &p, &run, rec); err != nil {
		rec.Finish(model.RunStatusFailed, err.Error())
	} else {
		rec.Finish(model.RunStatusSuccess, "")
	}
	s.updateProjectLastRun(p.ID, &run)
}

// executePipeline 按「拉代码 → 构建 → 推送 → 部署」顺序执行，任一步失败立即终止。
func (s *Service) executePipeline(ctx context.Context, p *model.Project, run *model.Run, rec *runRecorder) error {
	if err := ctxInterrupted(ctx); err != nil {
		return err
	}

	// 1. 拉取代码。
	rec.Log("▶ 拉取代码")
	rec.StartStep(model.StepCheckout)
	started := time.Now()
	commit, err := s.exec.Checkout(ctx, p, rec.Log)
	if err != nil {
		err = pipelineError(ctx, err)
		rec.FinishStep(model.StepCheckout, model.StepStatusFailed, err.Error())
		rec.Log("✗ 拉取代码失败: " + err.Error())
		return err
	}
	rec.SetCommit(commit)
	rec.Log("✓ 拉取代码完成（" + formatDuration(time.Since(started)) + "） " + shortCommit(commit.SHA) + " " + commit.Message)
	rec.FinishStep(model.StepCheckout, model.StepStatusSuccess, shortCommit(commit.SHA)+" · "+p.Branch)

	// 2. 构建镜像。
	if err := ctxInterrupted(ctx); err != nil {
		return err
	}
	rec.Log("▶ 构建镜像")
	rec.StartStep(model.StepBuild)
	started = time.Now()
	ref, err := RenderImageRef(p.ImageRepo, p.TagTemplate, p.Branch, commit.SHA, time.Now())
	if err != nil {
		err = fmt.Errorf("生成镜像标签失败: %w", err)
		rec.FinishStep(model.StepBuild, model.StepStatusFailed, err.Error())
		rec.Log("✗ " + err.Error())
		return err
	}
	rec.SetImageRef(ref)
	if err := s.exec.Build(ctx, p, ref, rec.Log); err != nil {
		err = pipelineError(ctx, err)
		rec.FinishStep(model.StepBuild, model.StepStatusFailed, err.Error())
		rec.Log("✗ 构建镜像失败: " + err.Error())
		return err
	}
	rec.Log("✓ 构建镜像完成（" + formatDuration(time.Since(started)) + "） " + ref)
	rec.FinishStep(model.StepBuild, model.StepStatusSuccess, ref)

	// 3. 推送镜像（可关闭）。
	if p.PushEnabled {
		if err := ctxInterrupted(ctx); err != nil {
			return err
		}
		rec.Log("▶ 推送镜像")
		rec.StartStep(model.StepPush)
		started = time.Now()
		if err := s.exec.Push(ctx, p, ref, rec.Log); err != nil {
			err = pipelineError(ctx, err)
			rec.FinishStep(model.StepPush, model.StepStatusFailed, err.Error())
			rec.Log("✗ 推送镜像失败: " + err.Error())
			return err
		}
		rec.Log("✓ 推送镜像完成（" + formatDuration(time.Since(started)) + "） " + ref)
		rec.FinishStep(model.StepPush, model.StepStatusSuccess, ref)
	} else {
		rec.Log("跳过推送：未开启镜像推送")
	}

	// 4. 部署容器（可关闭）。
	if p.DeployEnabled {
		if err := ctxInterrupted(ctx); err != nil {
			return err
		}
		rec.Log("▶ 部署容器")
		rec.StartStep(model.StepDeploy)
		started = time.Now()
		result, err := s.exec.Deploy(ctx, p, ref, run.ID, rec.Log)
		if err != nil {
			err = pipelineError(ctx, err)
			rec.FinishStep(model.StepDeploy, model.StepStatusFailed, err.Error())
			rec.Log("✗ 部署容器失败: " + err.Error())
			return err
		}
		rec.SetContainer(result.ContainerID, result.ContainerName)
		rec.Log("✓ 部署容器完成（" + formatDuration(time.Since(started)) + "） " + result.ContainerName)
		rec.FinishStep(model.StepDeploy, model.StepStatusSuccess, result.ContainerName)
	} else {
		rec.Log("跳过部署：未开启容器部署")
	}
	return nil
}

// finishImmediately 处理尚未进入 worker 就确定失败的运行（队列满/项目删除）。
func (s *Service) finishImmediately(run *model.Run, reason string) {
	now := time.Now()
	run.FillView()
	run.Status = model.RunStatusFailed
	run.ErrorMessage = reason
	run.FinishedAt = &now
	if run.StartedAt.IsZero() {
		run.StartedAt = run.CreatedAt
	}
	run.DurationMs = now.Sub(run.StartedAt).Milliseconds()
	for i := range run.Steps {
		if run.Steps[i].Status == model.StepStatusPending {
			run.Steps[i].Status = model.StepStatusSkipped
			run.Steps[i].Message = "未执行"
		}
	}
	run.SetSteps(run.Steps)
	_ = s.store.DB.Model(&model.Run{}).Where("id = ?", run.ID).Updates(map[string]any{
		"status":        run.Status,
		"steps_json":    run.StepsJSON,
		"error_message": run.ErrorMessage,
		"started_at":    run.StartedAt,
		"finished_at":   run.FinishedAt,
		"duration_ms":   run.DurationMs,
	}).Error
	s.publishRun(run)
}

// RecoverInterrupted 服务启动时把上次进程遗留的 queued/running 运行标记为中断，
// 避免界面永远显示「进行中」。
func (s *Service) RecoverInterrupted() {
	var runs []model.Run
	if err := s.store.DB.Where("status IN ?", []string{model.RunStatusQueued, model.RunStatusRunning}).Find(&runs).Error; err != nil {
		return
	}
	now := time.Now()
	for i := range runs {
		run := &runs[i]
		run.FillView()
		for j := range run.Steps {
			switch run.Steps[j].Status {
			case model.StepStatusRunning:
				run.Steps[j].Status = model.StepStatusFailed
				run.Steps[j].Message = "服务重启，步骤中断"
				finished := now
				run.Steps[j].FinishedAt = &finished
			case model.StepStatusPending:
				run.Steps[j].Status = model.StepStatusSkipped
				run.Steps[j].Message = "服务重启，未执行"
			}
		}
		if run.StartedAt.IsZero() {
			run.StartedAt = run.CreatedAt
		}
		run.Status = model.RunStatusFailed
		run.ErrorMessage = "服务重启，流水线中断"
		run.FinishedAt = &now
		run.DurationMs = now.Sub(run.StartedAt).Milliseconds()
		run.SetSteps(run.Steps)
		_ = s.store.DB.Model(&model.Run{}).Where("id = ?", run.ID).Updates(map[string]any{
			"status":        run.Status,
			"steps_json":    run.StepsJSON,
			"error_message": run.ErrorMessage,
			"started_at":    run.StartedAt,
			"finished_at":   run.FinishedAt,
			"duration_ms":   run.DurationMs,
		}).Error
		s.updateProjectLastRun(run.ProjectID, run)
		s.publishRun(run)
	}
}

// updateProjectLastRun 把运行摘要写回应用，供卡片直接展示。
func (s *Service) updateProjectLastRun(projectID uint, run *model.Run) {
	_ = s.store.DB.Model(&model.Project{}).Where("id = ?", projectID).Updates(map[string]any{
		"last_run_id":     run.ID,
		"last_run_status": run.Status,
		"last_run_at":     run.CreatedAt,
	}).Error
}

func triggerLabel(trigger string) string {
	if trigger == model.TriggerWebhook {
		return "Webhook 触发"
	}
	return "手动触发"
}

// pipelineError 把服务退出导致的取消翻译成可读原因。
func pipelineError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return errors.New("服务停止，流水线中断")
	}
	return err
}

func ctxInterrupted(ctx context.Context) error {
	if ctx.Err() != nil {
		return errors.New("服务停止，流水线中断")
	}
	return nil
}

func shortCommit(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func formatDuration(d time.Duration) string {
	return d.Round(100 * time.Millisecond).String()
}

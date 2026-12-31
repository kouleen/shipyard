package service

import (
	"log"
	"strings"
	"sync"
	"time"

	"github.com/kouleen/shipyard/internal/event"
	"github.com/kouleen/shipyard/internal/model"
	"github.com/kouleen/shipyard/internal/runner"
)

// runRecorder 负责一次运行的状态/步骤/日志聚合：
//   - 内存维护日志（受字节上限约束）与步骤状态；
//   - 每次状态变化同步落库，日志按 2s 周期刷盘，避免构建输出逐行写 SQLite；
//   - 每个变化都通过事件总线推给前端，实现无轮询的实时进度。
type runRecorder struct {
	svc  *Service
	run  *model.Run
	stop chan struct{}
	done chan struct{}

	mu        sync.Mutex
	logs      strings.Builder
	limit     int
	truncated bool
	dirty     bool
	stopOnce  sync.Once
}

// newRunRecorder 创建记录器并启动日志刷盘循环。
func newRunRecorder(svc *Service, run *model.Run) *runRecorder {
	r := &runRecorder{
		svc:   svc,
		run:   run,
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
		limit: svc.cfg.LogLimitBytes,
	}
	go r.flushLoop()
	return r
}

// flushLoop 周期把日志与状态刷入数据库。
func (r *runRecorder) flushLoop() {
	defer close(r.done)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			r.mu.Lock()
			if r.dirty {
				r.persistLocked()
			}
			r.mu.Unlock()
		}
	}
}

// Start 标记运行进入 running。
func (r *runRecorder) Start() {
	r.mu.Lock()
	r.run.Status = model.RunStatusRunning
	r.run.StartedAt = time.Now()
	r.persistLocked()
	r.mu.Unlock()
	r.publish()
}

// Log 追加一段文本（可含多行），逐行加时间戳、限长并推送实时日志。
func (r *runRecorder) Log(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	stamp := time.Now().Format("15:04:05")
	lines := make([]string, 0, 4)
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if line == "" {
			continue
		}
		lines = append(lines, stamp+" "+clipLine(line, 2000))
	}
	if len(lines) == 0 {
		return
	}
	r.mu.Lock()
	for _, line := range lines {
		if r.truncated {
			break
		}
		if r.logs.Len()+len(line)+1 > r.limit {
			r.truncated = true
			r.logs.WriteString("…日志超过上限，后续输出不再落库\n")
			break
		}
		r.logs.WriteString(line)
		r.logs.WriteByte('\n')
	}
	r.dirty = true
	r.mu.Unlock()

	for _, line := range lines {
		r.svc.broker.Publish(event.Event{
			Type: event.TypeRunLog,
			Data: event.RunLogPayload{RunID: r.run.ID, Line: line},
		})
	}
}

// StartStep 标记步骤开始。
func (r *runRecorder) StartStep(key string) {
	now := time.Now()
	r.mu.Lock()
	for i := range r.run.Steps {
		if r.run.Steps[i].Key != key {
			continue
		}
		r.run.Steps[i].Status = model.StepStatusRunning
		r.run.Steps[i].StartedAt = &now
		r.run.Steps[i].FinishedAt = nil
	}
	r.run.SetSteps(r.run.Steps)
	r.persistLocked()
	r.mu.Unlock()
	r.publish()
}

// FinishStep 标记步骤结束（成功/失败），携带展示消息。
func (r *runRecorder) FinishStep(key, status, message string) {
	now := time.Now()
	r.mu.Lock()
	for i := range r.run.Steps {
		if r.run.Steps[i].Key != key {
			continue
		}
		r.run.Steps[i].Status = status
		r.run.Steps[i].FinishedAt = &now
		r.run.Steps[i].Message = clipLine(message, 500)
	}
	r.run.SetSteps(r.run.Steps)
	r.persistLocked()
	r.mu.Unlock()
	r.publish()
}

// SetCommit 记录本次代码提交信息。
func (r *runRecorder) SetCommit(commit runner.Commit) {
	r.mu.Lock()
	r.run.CommitSHA = commit.SHA
	r.run.CommitAuthor = commit.Author
	r.run.CommitMessage = commit.Message
	r.dirty = true
	r.mu.Unlock()
}

// SetImageRef 记录本次构建产出的镜像引用。
func (r *runRecorder) SetImageRef(ref string) {
	r.mu.Lock()
	r.run.ImageRef = ref
	r.dirty = true
	r.mu.Unlock()
}

// SetContainer 记录部署后的容器信息。
func (r *runRecorder) SetContainer(id, name string) {
	r.mu.Lock()
	r.run.ContainerID = id
	r.run.ContainerName = name
	r.dirty = true
	r.mu.Unlock()
}

// Finish 写入终态：剩余未执行步骤统一标记跳过，失败时记录错误摘要。
func (r *runRecorder) Finish(status, errorMessage string) {
	now := time.Now()
	r.mu.Lock()
	r.run.Status = status
	r.run.ErrorMessage = clipLine(errorMessage, 4000)
	finished := now
	r.run.FinishedAt = &finished
	if r.run.StartedAt.IsZero() {
		r.run.StartedAt = r.run.CreatedAt
	}
	r.run.DurationMs = now.Sub(r.run.StartedAt).Milliseconds()
	for i := range r.run.Steps {
		if r.run.Steps[i].Status != model.StepStatusPending {
			continue
		}
		r.run.Steps[i].Status = model.StepStatusSkipped
		if status == model.RunStatusFailed {
			r.run.Steps[i].Message = "前序步骤失败，未执行"
		} else {
			r.run.Steps[i].Message = "未执行"
		}
	}
	r.run.SetSteps(r.run.Steps)
	r.persistLocked()
	r.mu.Unlock()
	r.publish()
}

// Stop 最后一次落库并停止刷盘循环，可重复调用。
func (r *runRecorder) Stop() {
	r.stopOnce.Do(func() {
		r.mu.Lock()
		r.persistLocked()
		r.mu.Unlock()
		close(r.stop)
		<-r.done
	})
}

// publishLocked 广播运行视图（不含日志）。
func (r *runRecorder) publish() {
	r.mu.Lock()
	view := *r.run
	view.Steps = append([]model.RunStep(nil), r.run.Steps...)
	view.Logs = ""
	r.mu.Unlock()
	r.svc.broker.Publish(event.Event{Type: event.TypeRunUpdate, Data: view})
}

// persistLocked 把运行的可变字段整体写回数据库；失败只记日志，不影响流水线结论。
func (r *runRecorder) persistLocked() {
	err := r.svc.store.DB.Model(&model.Run{}).Where("id = ?", r.run.ID).Updates(map[string]any{
		"status":         r.run.Status,
		"steps_json":     r.run.StepsJSON,
		"logs":           r.logs.String(),
		"commit_sha":     r.run.CommitSHA,
		"commit_author":  r.run.CommitAuthor,
		"commit_message": r.run.CommitMessage,
		"ref":            r.run.Ref,
		"image_ref":      r.run.ImageRef,
		"container_id":   r.run.ContainerID,
		"container_name": r.run.ContainerName,
		"error_message":  r.run.ErrorMessage,
		"started_at":     r.run.StartedAt,
		"finished_at":    r.run.FinishedAt,
		"duration_ms":    r.run.DurationMs,
	}).Error
	if err != nil {
		log.Printf("更新运行记录 %d 失败: %v", r.run.ID, err)
		return
	}
	r.dirty = false
}

// clipLine 按字符截断超长行，避免日志行无限膨胀。
func clipLine(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

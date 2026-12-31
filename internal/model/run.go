package model

import (
	"encoding/json"
	"time"
)

// 运行状态。
const (
	RunStatusQueued  = "queued"
	RunStatusRunning = "running"
	RunStatusSuccess = "success"
	RunStatusFailed  = "failed"
)

// 步骤状态。
const (
	StepStatusPending = "pending"
	StepStatusRunning = "running"
	StepStatusSuccess = "success"
	StepStatusFailed  = "failed"
	StepStatusSkipped = "skipped"
)

// 触发来源。
const (
	TriggerWebhook = "webhook"
	TriggerManual  = "manual"
)

// 流水线步骤 Key，前端按 Key 展示图标与文案。
const (
	StepCheckout = "checkout"
	StepBuild    = "build"
	StepPush     = "push"
	StepDeploy   = "deploy"
)

// RunStep 流水线中的一个执行步骤。
type RunStep struct {
	Key        string     `json:"key"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Message    string     `json:"message,omitempty"`
}

// Run 一次构建发布流水线的完整记录。
type Run struct {
	ID          uint   `gorm:"primarykey" json:"id"`
	ProjectID   uint   `gorm:"index" json:"project_id"`
	ProjectName string `gorm:"size:64" json:"project_name"`
	Trigger     string `gorm:"size:16" json:"trigger"`
	Status      string `gorm:"size:16;index" json:"status"`

	StepsJSON string    `gorm:"type:text" json:"-"`
	Steps     []RunStep `gorm:"-" json:"steps"`

	CommitSHA     string `gorm:"size:64" json:"commit_sha"`
	CommitAuthor  string `gorm:"size:128" json:"commit_author"`
	CommitMessage string `gorm:"type:text" json:"commit_message"`
	Ref           string `gorm:"size:128" json:"ref"`
	ImageRef      string `gorm:"size:255" json:"image_ref"`
	ContainerID   string `gorm:"size:128" json:"container_id"`
	ContainerName string `gorm:"size:128" json:"container_name"`
	ErrorMessage  string `gorm:"type:text" json:"error_message"`

	// Logs 仅详情接口返回，列表接口省略以控制响应体大小。
	Logs string `gorm:"type:text" json:"logs,omitempty"`

	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	DurationMs int64      `json:"duration_ms"`
	CreatedAt  time.Time  `json:"created_at"`
}

// TableName 显式指定表名。
func (Run) TableName() string { return "runs" }

// FillView 把步骤 JSON 文本展开为结构化视图字段。
func (r *Run) FillView() {
	r.Steps = []RunStep{}
	if r.StepsJSON != "" {
		_ = json.Unmarshal([]byte(r.StepsJSON), &r.Steps)
	}
}

// SetSteps 把步骤列表写成 JSON 文本列。
func (r *Run) SetSteps(steps []RunStep) {
	r.Steps = steps
	raw, _ := json.Marshal(steps)
	r.StepsJSON = string(raw)
}

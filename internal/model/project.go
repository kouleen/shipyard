package model

import (
	"encoding/json"
	"time"
)

// Project 一个由 webhook 触发的「拉代码 → 构建镜像 → 推送 → 启动容器」应用配置。
// 仓库密码与镜像仓库密码通过 json:"-" 排除在响应之外，由前端用 has_* 标记是否已保存。
type Project struct {
	ID      uint   `gorm:"primarykey" json:"id"`
	Name    string `gorm:"size:64;not null" json:"name"`
	Enabled bool   `json:"enabled"`

	// 代码源。
	RepoURL      string `gorm:"size:512" json:"repo_url"`
	Branch       string `gorm:"size:128" json:"branch"`
	RepoUsername string `gorm:"size:128" json:"repo_username"`
	RepoPassword string `gorm:"size:512" json:"-"`

	// 镜像构建。
	ImageRepo     string            `gorm:"size:255" json:"image_repo"`
	TagTemplate   string            `gorm:"size:128" json:"tag_template"`
	Dockerfile    string            `gorm:"size:255" json:"dockerfile"`
	ContextDir    string            `gorm:"size:255" json:"context_dir"`
	BuildArgsJSON string            `gorm:"type:text" json:"-"`
	BuildArgs     map[string]string `gorm:"-" json:"build_args"`
	Platform      string            `gorm:"size:64" json:"platform"`
	NoCache       bool              `json:"no_cache"`

	// 镜像推送。
	PushEnabled      bool   `json:"push_enabled"`
	RegistryUsername string `gorm:"size:128" json:"registry_username"`
	RegistryPassword string `gorm:"size:512" json:"-"`

	// 容器部署。
	DeployEnabled bool     `json:"deploy_enabled"`
	ContainerName string   `gorm:"size:128" json:"container_name"`
	PortsJSON     string   `gorm:"type:text" json:"-"`
	Ports         []string `gorm:"-" json:"ports"`
	EnvJSON       string   `gorm:"type:text" json:"-"`
	Env           []string `gorm:"-" json:"env"`
	BindsJSON     string   `gorm:"type:text" json:"-"`
	Binds         []string `gorm:"-" json:"binds"`
	NetworksJSON  string   `gorm:"type:text" json:"-"`
	Networks      []string `gorm:"-" json:"networks"`
	RestartPolicy string   `gorm:"size:32" json:"restart_policy"`

	// Webhook 路径中的密钥，随机生成，可在编辑弹窗重置。
	WebhookSecret string `gorm:"size:64;uniqueIndex" json:"webhook_secret"`

	// 最近一次运行摘要，供应用卡片直接展示，避免列表页 N+1 查询。
	LastRunID     uint       `json:"last_run_id"`
	LastRunStatus string     `gorm:"size:16" json:"last_run_status"`
	LastRunAt     *time.Time `json:"last_run_at"`

	// 非持久化视图字段：凭据是否已保存，前端编辑时留空表示沿用旧值。
	HasRepoPassword     bool `gorm:"-" json:"has_repo_password"`
	HasRegistryPassword bool `gorm:"-" json:"has_registry_password"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName 显式指定表名。
func (Project) TableName() string { return "projects" }

// FillView 把 JSON 文本列展开为结构化视图字段，并补齐凭据是否已保存标记。
// 坏数据降级为空集合，不让单条脏记录影响整个列表。
func (p *Project) FillView() {
	p.BuildArgs = map[string]string{}
	if p.BuildArgsJSON != "" {
		_ = json.Unmarshal([]byte(p.BuildArgsJSON), &p.BuildArgs)
	}
	p.Ports = []string{}
	if p.PortsJSON != "" {
		_ = json.Unmarshal([]byte(p.PortsJSON), &p.Ports)
	}
	p.Env = []string{}
	if p.EnvJSON != "" {
		_ = json.Unmarshal([]byte(p.EnvJSON), &p.Env)
	}
	p.Binds = []string{}
	if p.BindsJSON != "" {
		_ = json.Unmarshal([]byte(p.BindsJSON), &p.Binds)
	}
	p.Networks = []string{}
	if p.NetworksJSON != "" {
		_ = json.Unmarshal([]byte(p.NetworksJSON), &p.Networks)
	}
	p.HasRepoPassword = p.RepoPassword != ""
	p.HasRegistryPassword = p.RegistryPassword != ""
}

// SetBuildArgs 把构建参数写入实体与 JSON 文本列。
func (p *Project) SetBuildArgs(args map[string]string) {
	if len(args) == 0 {
		p.BuildArgs = map[string]string{}
		p.BuildArgsJSON = ""
		return
	}
	p.BuildArgs = args
	raw, _ := json.Marshal(args)
	p.BuildArgsJSON = string(raw)
}

// SetPorts 把端口映射写入实体与 JSON 文本列。
func (p *Project) SetPorts(ports []string) {
	p.Ports = ports
	p.PortsJSON = marshalList(ports)
}

// SetEnv 把环境变量写入实体与 JSON 文本列。
func (p *Project) SetEnv(env []string) {
	p.Env = env
	p.EnvJSON = marshalList(env)
}

// SetBinds 把目录挂载写入实体与 JSON 文本列。
func (p *Project) SetBinds(binds []string) {
	p.Binds = binds
	p.BindsJSON = marshalList(binds)
}

// SetNetworks 把容器网络写入实体与 JSON 文本列，第一个作为主网络。
func (p *Project) SetNetworks(networks []string) {
	p.Networks = networks
	p.NetworksJSON = marshalList(networks)
}

func marshalList(values []string) string {
	if len(values) == 0 {
		return ""
	}
	raw, _ := json.Marshal(values)
	return string(raw)
}

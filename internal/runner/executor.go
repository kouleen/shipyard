// Package runner 实现流水线的四类外部动作：拉取代码、构建镜像、推送镜像、部署容器。
// Executor 接口把 Docker/git 细节隔离在 service 之外，便于用 fake 覆盖状态机测试。
package runner

import (
	"context"

	"github.com/kouleen/shipyard/internal/model"
)

// Commit 一次代码拉取的提交摘要。
type Commit struct {
	SHA     string
	Author  string
	Message string
}

// DeployResult 容器部署结果。
type DeployResult struct {
	ContainerID   string
	ContainerName string
}

// Executor 流水线外部动作执行器。
type Executor interface {
	// Checkout 拉取项目分支最新代码，返回 HEAD 提交信息。
	Checkout(ctx context.Context, p *model.Project, log func(string)) (Commit, error)
	// Build 以项目配置的上下文与 Dockerfile 构建 ref 镜像。
	Build(ctx context.Context, p *model.Project, ref string, log func(string)) error
	// Push 把 ref 镜像推送到其引用自带的仓库。
	Push(ctx context.Context, p *model.Project, ref string, log func(string)) error
	// Deploy 用 ref 镜像重建并启动项目容器。
	Deploy(ctx context.Context, p *model.Project, ref string, runID uint, log func(string)) (DeployResult, error)
}

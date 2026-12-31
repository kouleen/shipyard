package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kouleen/shipyard/internal/config"
	"github.com/kouleen/shipyard/internal/event"
	"github.com/kouleen/shipyard/internal/model"
	"github.com/kouleen/shipyard/internal/runner"
	"github.com/kouleen/shipyard/internal/store"
)

// fakeExecutor 记录调用顺序并允许按步骤注入失败。
type fakeExecutor struct {
	mu          sync.Mutex
	buildErr    error
	checkoutErr error
	deployErr   error
	calls       []string
}

func (f *fakeExecutor) record(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
}

func (f *fakeExecutor) Checkout(context.Context, *model.Project, func(string)) (runner.Commit, error) {
	f.record("checkout")
	if f.checkoutErr != nil {
		return runner.Commit{}, f.checkoutErr
	}
	return runner.Commit{SHA: "abcdef1234567890", Author: "tester", Message: "feat: demo"}, nil
}

func (f *fakeExecutor) Build(context.Context, *model.Project, string, func(string)) error {
	f.record("build")
	return f.buildErr
}

func (f *fakeExecutor) Push(context.Context, *model.Project, string, func(string)) error {
	f.record("push")
	return nil
}

func (f *fakeExecutor) Deploy(context.Context, *model.Project, string, uint, func(string)) (runner.DeployResult, error) {
	f.record("deploy")
	if f.deployErr != nil {
		return runner.DeployResult{}, f.deployErr
	}
	return runner.DeployResult{ContainerID: "0123456789abcdef", ContainerName: "demo"}, nil
}

func (f *fakeExecutor) called(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == name {
			return true
		}
	}
	return false
}

func newTestService(t *testing.T, exec runner.Executor) (*Service, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "shipyard.db"))
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	cfg := &config.Config{
		WorkDir:       filepath.Join(dir, "repos"),
		MaxParallel:   1,
		QueueSize:     8,
		LogLimitBytes: 1 << 20,
	}
	svc := New(cfg, st, event.New(), exec)
	ctx, cancel := context.WithCancel(context.Background())
	svc.Start(ctx)
	t.Cleanup(func() {
		cancel()
		svc.Wait()
		_ = st.Close()
	})
	return svc, st
}

func waitRun(t *testing.T, st *store.Store, id uint) model.Run {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var run model.Run
		if err := st.DB.First(&run, id).Error; err == nil {
			if run.Status == model.RunStatusSuccess || run.Status == model.RunStatusFailed {
				run.FillView()
				return run
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("运行 %d 未在超时内结束", id)
	return model.Run{}
}

func TestPipelineSuccess(t *testing.T) {
	exec := &fakeExecutor{}
	svc, st := newTestService(t, exec)
	p, err := svc.CreateProject(ProjectInput{
		Name:          "demo",
		RepoURL:       "https://example.com/owner/repo.git",
		ImageRepo:     "registry.example.com/owner/demo",
		TagTemplate:   "{short}",
		PushEnabled:   boolPtr(true),
		DeployEnabled: boolPtr(true),
		Ports:         []string{"8080:80"},
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}

	run, err := svc.TriggerRun(p.ID, model.TriggerManual)
	if err != nil {
		t.Fatalf("TriggerRun() error = %v", err)
	}
	done := waitRun(t, st, run.ID)
	if done.Status != model.RunStatusSuccess {
		t.Fatalf("运行状态 = %s, error = %s", done.Status, done.ErrorMessage)
	}
	if done.ImageRef != "registry.example.com/owner/demo:abcdef1" {
		t.Fatalf("镜像引用 = %q", done.ImageRef)
	}
	if done.ContainerName != "demo" || done.ContainerID == "" {
		t.Fatalf("容器信息未记录: %+v", done)
	}
	if !exec.called("checkout") || !exec.called("build") || !exec.called("push") || !exec.called("deploy") {
		t.Fatalf("执行器调用不完整: %v", exec.calls)
	}
	for _, step := range done.Steps {
		if step.Status != model.StepStatusSuccess {
			t.Fatalf("步骤 %s 状态 = %s", step.Name, step.Status)
		}
	}
	if !strings.Contains(done.Logs, "✓ 拉取代码完成") || !strings.Contains(done.Logs, "✓ 部署容器完成") {
		t.Fatalf("日志缺少步骤完成标记: %s", done.Logs)
	}
	if done.DurationMs < 0 {
		t.Fatalf("耗时非法: %d", done.DurationMs)
	}
}

func TestPipelineBuildFailureSkipsRemainingSteps(t *testing.T) {
	exec := &fakeExecutor{buildErr: errors.New("docker build failed: base image not found")}
	svc, st := newTestService(t, exec)
	p, err := svc.CreateProject(ProjectInput{
		Name:          "demo",
		RepoURL:       "https://example.com/owner/repo.git",
		ImageRepo:     "registry.example.com/owner/demo",
		PushEnabled:   boolPtr(true),
		DeployEnabled: boolPtr(true),
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}
	run, err := svc.TriggerRun(p.ID, model.TriggerManual)
	if err != nil {
		t.Fatalf("TriggerRun() error = %v", err)
	}
	done := waitRun(t, st, run.ID)
	if done.Status != model.RunStatusFailed {
		t.Fatalf("运行状态 = %s, want failed", done.Status)
	}
	if !strings.Contains(done.ErrorMessage, "docker build failed") {
		t.Fatalf("错误信息 = %q", done.ErrorMessage)
	}
	status := map[string]string{}
	for _, step := range done.Steps {
		status[step.Key] = step.Status
	}
	if status[model.StepCheckout] != model.StepStatusSuccess {
		t.Fatalf("拉取代码状态 = %s", status[model.StepCheckout])
	}
	if status[model.StepBuild] != model.StepStatusFailed {
		t.Fatalf("构建状态 = %s", status[model.StepBuild])
	}
	if status[model.StepPush] != model.StepStatusSkipped || status[model.StepDeploy] != model.StepStatusSkipped {
		t.Fatalf("后续步骤应跳过: %+v", status)
	}
	if exec.called("push") || exec.called("deploy") {
		t.Fatalf("失败后不应继续执行: %v", exec.calls)
	}
	if !strings.Contains(done.Logs, "✗ 构建镜像失败") {
		t.Fatalf("失败日志缺失: %s", done.Logs)
	}
}

func TestPipelineSkipsDisabledSteps(t *testing.T) {
	exec := &fakeExecutor{}
	svc, st := newTestService(t, exec)
	p, err := svc.CreateProject(ProjectInput{
		Name:          "demo",
		RepoURL:       "https://example.com/owner/repo.git",
		ImageRepo:     "registry.example.com/owner/demo",
		PushEnabled:   boolPtr(false),
		DeployEnabled: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}
	run, err := svc.TriggerRun(p.ID, model.TriggerManual)
	if err != nil {
		t.Fatalf("TriggerRun() error = %v", err)
	}
	done := waitRun(t, st, run.ID)
	if done.Status != model.RunStatusSuccess {
		t.Fatalf("运行状态 = %s, error = %s", done.Status, done.ErrorMessage)
	}
	for _, step := range done.Steps {
		switch step.Key {
		case model.StepPush, model.StepDeploy:
			if step.Status != model.StepStatusSkipped {
				t.Fatalf("步骤 %s 应为 skipped, got %s", step.Key, step.Status)
			}
		default:
			if step.Status != model.StepStatusSuccess {
				t.Fatalf("步骤 %s 应为 success, got %s", step.Key, step.Status)
			}
		}
	}
	if exec.called("push") || exec.called("deploy") {
		t.Fatalf("关闭的步骤不应调用执行器: %v", exec.calls)
	}
	if !strings.Contains(done.Logs, "跳过推送") || !strings.Contains(done.Logs, "跳过部署") {
		t.Fatalf("跳过日志缺失: %s", done.Logs)
	}
}

func boolPtr(v bool) *bool { return &v }

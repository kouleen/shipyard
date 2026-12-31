package service

import (
	"strings"
	"testing"
	"time"
)

func TestRenderImageRef(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 20, 30, 0, time.Local)
	commit := "abcdef1234567890"

	cases := []struct {
		name     string
		repo     string
		template string
		branch   string
		want     string
	}{
		{"短提交", "ghcr.io/o/app", "{short}", "main", "ghcr.io/o/app:abcdef1"},
		{"分支加短提交", "ghcr.io/o/app", "{branch}-{short}", "feature/login", "ghcr.io/o/app:feature-login-abcdef1"},
		{"日期", "registry.local:5000/app", "v{date}", "main", "registry.local:5000/app:v20261231"},
		{"通配分支", "app", "{branch}", "*", "app:any"},
		{"非法字符清洗", "app", "release/{branch}", "fix bug", "app:release-fix-bug"},
		{"默认标签", "app", "", "main", "app:latest"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RenderImageRef(tc.repo, tc.template, tc.branch, commit, now)
			if err != nil {
				t.Fatalf("RenderImageRef() error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("RenderImageRef() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderImageRefRejectsUnknownPlaceholder(t *testing.T) {
	if err := validateTagTemplate("v{unknown}"); err == nil {
		t.Fatal("validateTagTemplate() 应拒绝未知占位符")
	}
	if err := validateTagTemplate("{branch}-{short}-{date}-{time}-{commit}"); err != nil {
		t.Fatalf("validateTagTemplate() 拒绝了合法模板: %v", err)
	}
}

func TestValidateProject(t *testing.T) {
	base := func() ProjectInput {
		enabled, push, deploy := true, true, true
		return ProjectInput{
			Name:          "demo",
			Enabled:       &enabled,
			RepoURL:       "https://example.com/owner/repo.git",
			Branch:        "main",
			ImageRepo:     "registry.example.com/owner/demo",
			TagTemplate:   "{short}",
			PushEnabled:   &push,
			DeployEnabled: &deploy,
			Ports:         []string{"8080:80"},
			Env:           []string{"TZ=Asia/Shanghai"},
		}
	}

	p, err := buildProject(base(), nil)
	if err != nil {
		t.Fatalf("buildProject() error = %v", err)
	}
	if p.Branch != "main" || p.Dockerfile != "Dockerfile" || p.ContextDir != "." {
		t.Fatalf("默认值不正确: %+v", p)
	}
	if p.ContainerName != "demo" {
		t.Fatalf("默认容器名 = %q, want demo", p.ContainerName)
	}
	if p.RestartPolicy != "unless-stopped" {
		t.Fatalf("默认重启策略 = %q", p.RestartPolicy)
	}
	if !p.Enabled || !p.PushEnabled || !p.DeployEnabled {
		t.Fatal("默认开关状态不正确")
	}

	badImage := base()
	badImage.ImageRepo = "registry.example.com/owner/demo:v1"
	if _, err := buildProject(badImage, nil); err == nil || !strings.Contains(err.Error(), "不要带标签") {
		t.Fatalf("带标签的镜像仓库应被拒绝, err = %v", err)
	}

	badPort := base()
	badPort.Ports = []string{"abc"}
	if _, err := buildProject(badPort, nil); err == nil {
		t.Fatal("非法端口应被拒绝")
	}

	badEnv := base()
	badEnv.Env = []string{"NO_EQUALS"}
	if _, err := buildProject(badEnv, nil); err == nil {
		t.Fatal("非法环境变量应被拒绝")
	}

	badBranch := base()
	badBranch.Branch = "-bad"
	if _, err := buildProject(badBranch, nil); err == nil {
		t.Fatal("非法分支应被拒绝")
	}

	traversal := base()
	traversal.ContextDir = "../outside"
	if _, err := buildProject(traversal, nil); err == nil {
		t.Fatal("越界上下文路径应被拒绝")
	}
}

func TestBuildProjectNetworks(t *testing.T) {
	enabled, deploy := true, true
	base := func(networks []string) ProjectInput {
		return ProjectInput{
			Name:          "demo",
			Enabled:       &enabled,
			RepoURL:       "https://example.com/owner/repo.git",
			ImageRepo:     "registry.example.com/owner/demo",
			DeployEnabled: &deploy,
			Networks:      networks,
		}
	}

	p, err := buildProject(base([]string{"bridge", "app-net"}), nil)
	if err != nil {
		t.Fatalf("buildProject() error = %v", err)
	}
	if len(p.Networks) != 2 || p.Networks[0] != "bridge" || p.Networks[1] != "app-net" {
		t.Fatalf("网络列表 = %#v", p.Networks)
	}
	if p.NetworksJSON == "" {
		t.Fatal("网络列表应写入 JSON 列")
	}

	if _, err := buildProject(base([]string{"bad net"}), nil); err == nil {
		t.Fatal("非法网络名应被拒绝")
	}
	if _, err := buildProject(base([]string{"dup", "dup"}), nil); err == nil {
		t.Fatal("重复网络名应被拒绝")
	}
}

func TestUpdateProjectKeepsPassword(t *testing.T) {
	svc, _ := newTestService(t, &fakeExecutor{})
	p, err := svc.CreateProject(ProjectInput{
		Name:         "demo",
		RepoURL:      "https://example.com/owner/repo.git",
		ImageRepo:    "registry.example.com/owner/demo",
		RepoUsername: "git",
		RepoPassword: "secret",
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}
	if p.WebhookSecret == "" {
		t.Fatal("创建应用应生成 webhook 密钥")
	}

	updated, err := svc.UpdateProject(p.ID, ProjectInput{
		Name:         "demo",
		RepoURL:      "https://example.com/owner/repo.git",
		ImageRepo:    "registry.example.com/owner/demo",
		RepoUsername: "git",
		RepoPassword: "",
	})
	if err != nil {
		t.Fatalf("UpdateProject() error = %v", err)
	}
	if updated.RepoPassword != "secret" {
		t.Fatalf("留空密码应保留旧值, got %q", updated.RepoPassword)
	}
	if !updated.HasRepoPassword {
		t.Fatal("HasRepoPassword 应为 true")
	}
}

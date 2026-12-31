package runner

import (
	"archive/tar"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTarContextHonorsDockerignore(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Dockerfile", "FROM alpine\n")
	write(".dockerignore", "node_modules\n*.log\nsecret.txt\nDockerfile\n")
	write("app.go", "package main\n")
	write("keep.txt", "keep")
	write("secret.txt", "secret")
	write("debug.log", "log")
	write("node_modules/pkg/index.js", "module.exports = 1")
	write(".git/config", "[core]")

	rc, err := tarContext(context.Background(), root, "Dockerfile")
	if err != nil {
		t.Fatalf("tarContext() error = %v", err)
	}
	defer rc.Close()

	names := map[string]bool{}
	tr := tar.NewReader(rc)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("读取 tar 失败: %v", err)
		}
		names[strings.TrimSuffix(hdr.Name, "/")] = true
	}

	for _, expected := range []string{"Dockerfile", ".dockerignore", "app.go", "keep.txt"} {
		if !names[expected] {
			t.Fatalf("tar 中缺少 %s，实际条目: %v", expected, names)
		}
	}
	for _, excluded := range []string{"secret.txt", "debug.log", "node_modules", "node_modules/pkg/index.js", ".git", ".git/config"} {
		if names[excluded] {
			t.Fatalf("tar 中不应包含 %s", excluded)
		}
	}
}

func TestSafeJoin(t *testing.T) {
	root := t.TempDir()
	if _, err := safeJoin(root, "sub/dir"); err != nil {
		t.Fatalf("合法相对路径被拒绝: %v", err)
	}
	if _, err := safeJoin(root, "../outside"); err == nil {
		t.Fatal("越界路径应被拒绝")
	}
	if _, err := safeJoin(root, "/abs"); err == nil {
		t.Fatal("绝对路径应被拒绝")
	}
}

func TestParsePorts(t *testing.T) {
	exposed, bindings, err := parsePorts([]string{"8080:80", "127.0.0.1:5353:53/udp"})
	if err != nil {
		t.Fatalf("parsePorts() error = %v", err)
	}
	if _, ok := exposed["80/tcp"]; !ok {
		t.Fatalf("缺少 80/tcp 暴露端口: %v", exposed)
	}
	if got := bindings["80/tcp"]; len(got) != 1 || got[0].HostPort != "8080" {
		t.Fatalf("80/tcp 绑定不正确: %+v", got)
	}
	if got := bindings["53/udp"]; len(got) != 1 || got[0].HostIP != "127.0.0.1" {
		t.Fatalf("53/udp 绑定不正确: %+v", got)
	}
	if _, _, err := parsePorts([]string{"bad"}); err == nil {
		t.Fatal("非法端口应返回错误")
	}
}

func TestRestartPolicyMode(t *testing.T) {
	if got := restartPolicyMode("always"); got != "always" {
		t.Fatalf("always -> %s", got)
	}
	if got := restartPolicyMode(""); got != "no" {
		t.Fatalf("空策略应回退 no, got %s", got)
	}
}

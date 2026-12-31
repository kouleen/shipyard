// Package gitx 封装 git 命令行：清理工作区、拉取指定分支并读取提交信息。
// 仓库凭据通过 GIT_ASKPASS 临时脚本从进程环境读取，不写入 URL、不落到磁盘。
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// Commit 一次拉取后的提交摘要。
type Commit struct {
	SHA     string
	Author  string
	Message string
}

// Runner git 命令执行器。
type Runner struct {
	bin string
}

// New 创建执行器，bin 为空时使用 git。
func New(bin string) *Runner {
	if strings.TrimSpace(bin) == "" {
		bin = "git"
	}
	return &Runner{bin: bin}
}

// Checkout 保证 repoDir 是 repoURL 指定分支的最新浅克隆，并返回当前提交信息。
// 首次克隆在空目录中执行；后续复用现有 .git 做 depth=1 fetch + 强制重置，
// 同时清理未跟踪文件，保证每次构建的源码完全来自远端。
func (r *Runner) Checkout(ctx context.Context, repoDir, repoURL, branch, username, password string, log func(string)) (Commit, error) {
	if log == nil {
		log = func(string) {}
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = "main"
	}
	env, cleanup, err := credentialEnv(username, password)
	if err != nil {
		return Commit{}, err
	}
	defer cleanup()

	if _, statErr := os.Stat(filepath.Join(repoDir, ".git")); statErr != nil {
		if err := os.RemoveAll(repoDir); err != nil {
			return Commit{}, fmt.Errorf("清理旧工作目录失败: %w", err)
		}
		if err := os.MkdirAll(repoDir, 0o755); err != nil {
			return Commit{}, fmt.Errorf("创建工作目录失败: %w", err)
		}
		log("克隆仓库 " + maskURL(repoURL) + " · 分支 " + branch)
		if err := r.run(ctx, repoDir, env, log, "clone", "--depth", "1", "--single-branch", "--branch", branch, "--", repoURL, "."); err != nil {
			return Commit{}, fmt.Errorf("克隆代码失败: %w", err)
		}
	} else {
		log("更新仓库 " + maskURL(repoURL) + " · 分支 " + branch)
		if err := r.run(ctx, repoDir, env, log, "remote", "set-url", "origin", repoURL); err != nil {
			return Commit{}, fmt.Errorf("设置仓库地址失败: %w", err)
		}
		if err := r.run(ctx, repoDir, env, log, "fetch", "--depth", "1", "origin", branch); err != nil {
			return Commit{}, fmt.Errorf("拉取分支 %s 失败: %w", branch, err)
		}
		if err := r.run(ctx, repoDir, env, log, "checkout", "-f", "-B", branch, "FETCH_HEAD"); err != nil {
			return Commit{}, fmt.Errorf("切换分支失败: %w", err)
		}
		if err := r.run(ctx, repoDir, env, log, "clean", "-fdx"); err != nil {
			return Commit{}, fmt.Errorf("清理工作区失败: %w", err)
		}
	}
	return r.commitInfo(ctx, repoDir)
}

// commitInfo 读取 HEAD 的提交哈希、作者与标题。
func (r *Runner) commitInfo(ctx context.Context, repoDir string) (Commit, error) {
	cmd := exec.CommandContext(ctx, r.bin, "log", "-1", "--format=%H%x1f%an%x1f%s")
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Commit{}, ctxErr
		}
		return Commit{}, fmt.Errorf("读取提交信息失败: %w", err)
	}
	parts := strings.SplitN(strings.TrimSpace(string(out)), "\x1f", 3)
	if len(parts) < 3 {
		return Commit{}, errors.New("读取提交信息失败: git 输出格式异常")
	}
	return Commit{SHA: parts[0], Author: parts[1], Message: parts[2]}, nil
}

// run 执行一条 git 子命令，把 stdout/stderr 逐行写入日志；失败时返回最后几行输出作为错误摘要。
func (r *Runner) run(ctx context.Context, dir string, env []string, log func(string), args ...string) error {
	cmd := exec.CommandContext(ctx, r.bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	w := &lineWriter{log: log}
	cmd.Stdout = w
	cmd.Stderr = w
	err := cmd.Run()
	w.flush()
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if tail := w.tail(); tail != "" {
		return errors.New(tail)
	}
	return err
}

// credentialEnv 构造 git 进程环境：有用户名时生成 0700 的 GIT_ASKPASS 脚本，
// 账号密码只存在于子进程环境变量里，脚本本身不含明文。
func credentialEnv(username, password string) ([]string, func(), error) {
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if strings.TrimSpace(username) == "" {
		return env, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "shipyard-git-")
	if err != nil {
		return nil, nil, fmt.Errorf("创建临时凭据目录失败: %w", err)
	}
	script := "#!/bin/sh\ncase \"$1\" in\n  *sername*) printf '%s\\n' \"$SHIPYARD_GIT_USERNAME\" ;;\n  *) printf '%s\\n' \"$SHIPYARD_GIT_PASSWORD\" ;;\nesac\n"
	path := filepath.Join(dir, "askpass.sh")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("写入 git 凭据脚本失败: %w", err)
	}
	env = append(env,
		"GIT_ASKPASS="+path,
		"SHIPYARD_GIT_USERNAME="+username,
		"SHIPYARD_GIT_PASSWORD="+password,
	)
	return env, func() { _ = os.RemoveAll(dir) }, nil
}

// maskURL 隐藏仓库地址中的用户信息（可能含访问令牌），用于日志展示。
func maskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = url.User("***")
	return u.String()
}

// lineWriter 把命令输出按行转发给日志，同时保留最后几行用于失败摘要。
// stdout 与 stderr 会并发写入，内部加锁串行化。
type lineWriter struct {
	mu        sync.Mutex
	buf       []byte
	tailLines []string
	log       func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		idx := bytes.IndexAny(w.buf, "\r\n")
		if idx < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:idx]), "\r")
		w.buf = w.buf[idx+1:]
		w.emit(line)
	}
	// 无换行的超长输出（进度条/异常日志）分段吐出，避免缓冲无限增长。
	if len(w.buf) > 8<<10 {
		w.emit(string(w.buf))
		w.buf = w.buf[:0]
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.emit(string(w.buf))
		w.buf = w.buf[:0]
	}
}

func (w *lineWriter) emit(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	if len(line) > 2000 {
		line = line[:2000] + "…"
	}
	w.tailLines = append(w.tailLines, line)
	if len(w.tailLines) > 8 {
		w.tailLines = w.tailLines[len(w.tailLines)-8:]
	}
	w.log(line)
}

func (w *lineWriter) tail() string {
	if len(w.tailLines) == 0 {
		return ""
	}
	return strings.Join(w.tailLines, "\n")
}

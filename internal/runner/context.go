package runner

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
)

// tarContext 把构建上下文目录流式打包成 tar，供 Docker daemon 直接消费。
// 默认排除 .git，并遵循 .dockerignore（含 ! 例外）；Dockerfile 与 .dockerignore
// 始终打包，符合 Docker 对这两个文件的特殊约定。
func tarContext(ctx context.Context, root, dockerfile string) (io.ReadCloser, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("构建上下文目录不存在: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("构建上下文不是目录: %s", root)
	}
	matcher, err := loadDockerignore(root)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	go func() {
		if err := writeTar(ctx, root, dockerfile, matcher, pw); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = pw.Close()
	}()
	return pr, nil
}

// loadDockerignore 解析上下文根目录的 .dockerignore；文件不存在视为无忽略规则。
func loadDockerignore(root string) (*patternmatcher.PatternMatcher, error) {
	f, err := os.Open(filepath.Join(root, ".dockerignore"))
	if err != nil {
		if os.IsNotExist(err) {
			return patternmatcher.New(nil)
		}
		return nil, fmt.Errorf("打开 .dockerignore 失败: %w", err)
	}
	defer f.Close()
	patterns, err := ignorefile.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("解析 .dockerignore 失败: %w", err)
	}
	pm, err := patternmatcher.New(patterns)
	if err != nil {
		return nil, fmt.Errorf(".dockerignore 规则非法: %w", err)
	}
	return pm, nil
}

// writeTar 遍历目录写入 tar 流；符号链接原样写入，不跟随目标。
func writeTar(ctx context.Context, root, dockerfile string, matcher *patternmatcher.PatternMatcher, w io.Writer) error {
	tw := tar.NewWriter(w)
	defer tw.Close()

	dockerfile = filepath.ToSlash(filepath.Clean(dockerfile))
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		if slash == ".git" || strings.HasPrefix(slash, ".git/") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// Dockerfile 与 .dockerignore 不能被忽略规则排除，否则构建无法读取。
		alwaysInclude := slash == ".dockerignore" || slash == dockerfile
		if matcher != nil && !alwaysInclude {
			excluded, matchErr := matcher.MatchesOrParentMatches(slash)
			if matchErr != nil {
				return matchErr
			}
			if excluded {
				// 没有 ! 例外时整棵子树都可以跳过，避免遍历 node_modules 之类的大目录。
				if d.IsDir() && !matcher.Exclusions() {
					return fs.SkipDir
				}
				return nil
			}
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			hdr, err := tar.FileInfoHeader(info, link)
			if err != nil {
				return err
			}
			hdr.Name = slash
			return tw.WriteHeader(hdr)
		}
		if info.IsDir() {
			hdr, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}
			hdr.Name = slash + "/"
			hdr.Size = 0
			return tw.WriteHeader(hdr)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			_ = f.Close()
			return err
		}
		hdr.Name = slash
		if err := tw.WriteHeader(hdr); err != nil {
			_ = f.Close()
			return err
		}
		_, copyErr := io.Copy(tw, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

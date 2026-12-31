package runner

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/distribution/reference"
	"github.com/docker/docker/api/types/build"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/docker/go-connections/nat"

	"github.com/kouleen/shipyard/internal/gitx"
	"github.com/kouleen/shipyard/internal/model"
)

// dockerHubAuthServer 是 Docker Hub 凭据的 serveraddress，必须使用官方地址而非 docker.io。
const dockerHubAuthServer = "https://index.docker.io/v1/"

// DockerExecutor 基于本机 Docker daemon 执行构建、推送与容器部署。
// Docker 客户端懒初始化：daemon 未就绪时服务仍可管理应用配置，失败在执行阶段清晰暴露。
type DockerExecutor struct {
	workDir string
	git     *gitx.Runner

	mu  sync.Mutex
	cli *client.Client
}

// NewDockerExecutor 创建执行器；workDir 为代码拉取根目录。
func NewDockerExecutor(workDir, gitBin string) *DockerExecutor {
	return &DockerExecutor{workDir: workDir, git: gitx.New(gitBin)}
}

// Checkout 拉取项目分支最新代码。
func (e *DockerExecutor) Checkout(ctx context.Context, p *model.Project, log func(string)) (Commit, error) {
	repoDir := e.repoDir(p.ID)
	if err := os.MkdirAll(filepath.Dir(repoDir), 0o755); err != nil {
		return Commit{}, fmt.Errorf("创建工作目录失败: %w", err)
	}
	commit, err := e.git.Checkout(ctx, repoDir, p.RepoURL, p.Branch, p.RepoUsername, p.RepoPassword, log)
	if err != nil {
		return Commit{}, err
	}
	log("代码就绪 · " + shortSHA(commit.SHA) + " " + commit.Message)
	return Commit{SHA: commit.SHA, Author: commit.Author, Message: commit.Message}, nil
}

// Build 打包构建上下文并调用 Docker API 构建镜像。
func (e *DockerExecutor) Build(ctx context.Context, p *model.Project, ref string, log func(string)) error {
	cli, err := e.client()
	if err != nil {
		return err
	}
	repoDir := e.repoDir(p.ID)
	contextDir, err := safeJoin(repoDir, p.ContextDir)
	if err != nil {
		return fmt.Errorf("构建上下文路径非法: %w", err)
	}
	dockerfile, err := safeJoin(contextDir, p.Dockerfile)
	if err != nil {
		return fmt.Errorf("Dockerfile 路径非法: %w", err)
	}
	if info, statErr := os.Stat(dockerfile); statErr != nil || info.IsDir() {
		return fmt.Errorf("Dockerfile 不存在: %s", filepath.ToSlash(p.Dockerfile))
	}
	dockerfileRel, err := filepath.Rel(contextDir, dockerfile)
	if err != nil {
		return err
	}

	log("构建镜像 " + ref)
	reader, err := tarContext(ctx, contextDir, dockerfileRel)
	if err != nil {
		return err
	}
	defer reader.Close()

	var buildArgs map[string]*string
	if len(p.BuildArgs) > 0 {
		buildArgs = make(map[string]*string, len(p.BuildArgs))
		for k, v := range p.BuildArgs {
			value := v
			buildArgs[k] = &value
		}
	}
	resp, err := cli.ImageBuild(ctx, reader, build.ImageBuildOptions{
		Tags:        []string{ref},
		Dockerfile:  filepath.ToSlash(dockerfileRel),
		BuildArgs:   buildArgs,
		NoCache:     p.NoCache,
		Remove:      true,
		ForceRemove: true,
		Platform:    p.Platform,
	})
	if err != nil {
		return dockerError("构建镜像", err)
	}
	defer resp.Body.Close()
	return parseBuildStream(resp.Body, log)
}

// Push 把镜像推送到引用自带的仓库，凭据来自项目配置（为空时匿名推送）。
func (e *DockerExecutor) Push(ctx context.Context, p *model.Project, ref string, log func(string)) error {
	cli, err := e.client()
	if err != nil {
		return err
	}
	auth, err := encodeRegistryAuth(p, ref)
	if err != nil {
		return err
	}
	log("推送镜像 " + ref)
	rc, err := cli.ImagePush(ctx, ref, image.PushOptions{RegistryAuth: auth})
	if err != nil {
		return dockerError("推送镜像", err)
	}
	defer rc.Close()
	return parsePushStream(rc, log)
}

// Deploy 停止并移除同名旧容器，再用新镜像创建并启动容器。
func (e *DockerExecutor) Deploy(ctx context.Context, p *model.Project, ref string, runID uint, log func(string)) (DeployResult, error) {
	cli, err := e.client()
	if err != nil {
		return DeployResult{}, err
	}
	name := p.ContainerName
	if name == "" {
		return DeployResult{}, errors.New("容器名称不能为空")
	}
	exposed, bindings, err := parsePorts(p.Ports)
	if err != nil {
		return DeployResult{}, err
	}

	if existing, inspectErr := cli.ContainerInspect(ctx, name); inspectErr == nil {
		log("发现同名容器 " + name + "，先停止并移除旧容器")
		timeout := 10
		if stopErr := cli.ContainerStop(ctx, existing.ID, container.StopOptions{Timeout: &timeout}); stopErr != nil && !errdefs.IsNotFound(stopErr) {
			// 停止失败不阻断：随后 Force 移除仍可清理，日志保留原始原因。
			log("停止旧容器返回: " + stopErr.Error())
		}
		if removeErr := cli.ContainerRemove(ctx, existing.ID, container.RemoveOptions{Force: true}); removeErr != nil && !errdefs.IsNotFound(removeErr) {
			return DeployResult{}, dockerError("移除旧容器", removeErr)
		}
	} else if !errdefs.IsNotFound(inspectErr) {
		return DeployResult{}, dockerError("检查同名容器", inspectErr)
	}

	labels := map[string]string{
		"shipyard.project": p.Name,
		"shipyard.run":     strconv.FormatUint(uint64(runID), 10),
	}
	hostConfig := &container.HostConfig{
		Binds:         p.Binds,
		PortBindings:  bindings,
		RestartPolicy: container.RestartPolicy{Name: restartPolicyMode(p.RestartPolicy)},
	}
	if len(p.Networks) > 0 {
		// 第一个网络作为主网络随容器创建，其余网络在启动前依次接入。
		hostConfig.NetworkMode = container.NetworkMode(p.Networks[0])
	}
	created, err := cli.ContainerCreate(ctx, &container.Config{
		Image:        ref,
		Env:          p.Env,
		ExposedPorts: exposed,
		Labels:       labels,
	}, hostConfig, nil, nil, name)
	if err != nil {
		return DeployResult{}, dockerError("创建容器", err)
	}
	for _, networkName := range p.Networks[1:] {
		if connectErr := cli.NetworkConnect(ctx, networkName, created.ID, nil); connectErr != nil {
			// 网络接入失败时清理刚创建的容器，避免留下未启动的半成品。
			_ = cli.ContainerRemove(ctx, created.ID, container.RemoveOptions{Force: true})
			return DeployResult{}, dockerError("接入网络 "+networkName, connectErr)
		}
	}
	if len(p.Networks) > 0 {
		log("容器网络: " + strings.Join(p.Networks, ", "))
	}
	if startErr := cli.ContainerStart(ctx, created.ID, container.StartOptions{}); startErr != nil {
		// 启动失败时清理刚创建的容器，避免留下半成品占用容器名。
		_ = cli.ContainerRemove(ctx, created.ID, container.RemoveOptions{Force: true})
		return DeployResult{}, dockerError("启动容器", startErr)
	}
	log("容器已启动 " + name + " (" + shortSHA(created.ID) + ")")
	return DeployResult{ContainerID: created.ID, ContainerName: name}, nil
}

// repoDir 每个项目独立的工作目录，内部 repo 子目录保存 git 仓库。
func (e *DockerExecutor) repoDir(projectID uint) string {
	return filepath.Join(e.workDir, "project-"+strconv.FormatUint(uint64(projectID), 10), "repo")
}

// client 懒初始化 Docker 客户端，并启用 API 版本协商以兼容不同 daemon。
func (e *DockerExecutor) client() (*client.Client, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cli != nil {
		return e.cli, nil
	}
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, fmt.Errorf("初始化 Docker 客户端失败: %w", err)
	}
	e.cli = cli
	return cli, nil
}

// safeJoin 把用户输入的相对路径拼到根目录下，并拒绝绝对路径与 .. 越界。
func safeJoin(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		rel = "."
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("必须是相对路径: %s", rel)
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("路径不能越出仓库目录: %s", rel)
	}
	return filepath.Join(root, clean), nil
}

// shortSHA 截取哈希前 12 位用于日志展示。
func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// dockerError 把 daemon 不可达的底层错误翻译成可操作的提示。
func dockerError(action string, err error) error {
	msg := err.Error()
	if strings.Contains(msg, "Cannot connect to the Docker daemon") ||
		strings.Contains(msg, "Is the docker daemon running") ||
		strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "no such file or directory") {
		return fmt.Errorf("%s失败: %v（请确认 Docker daemon 已启动，容器运行时需挂载 /var/run/docker.sock）", action, err)
	}
	return fmt.Errorf("%s失败: %w", action, err)
}

// buildFrame Docker 构建流的一行 JSON；errorDetail 与 aux 为经典 builder 字段。
type buildFrame struct {
	Stream      string `json:"stream"`
	Status      string `json:"status"`
	Progress    string `json:"progress"`
	ID          string `json:"id"`
	Error       string `json:"error"`
	ErrorDetail *struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
}

// parseBuildStream 逐行解析构建输出：stream 原文入日志，status 行压缩成单行，
// 出现 error/errorDetail 时返回错误终止流水线。
func parseBuildStream(r io.Reader, log func(string)) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var buildErr error
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var frame buildFrame
		if err := json.Unmarshal(line, &frame); err != nil {
			log(string(line))
			continue
		}
		if frame.Stream != "" {
			log(strings.TrimRight(frame.Stream, "\n"))
		} else if frame.Status != "" {
			log(strings.TrimSpace(strings.Join([]string{frame.ID, frame.Status}, " ")))
		}
		if frame.Error != "" {
			buildErr = errors.New(frame.Error)
		} else if frame.ErrorDetail != nil && frame.ErrorDetail.Message != "" {
			buildErr = errors.New(frame.ErrorDetail.Message)
		}
	}
	if err := scanner.Err(); err != nil && buildErr == nil {
		buildErr = err
	}
	return buildErr
}

// pushFrame 推送流的一行 JSON。
type pushFrame struct {
	Status      string `json:"status"`
	Progress    string `json:"progress"`
	ID          string `json:"id"`
	Error       string `json:"error"`
	ErrorDetail *struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
}

// parsePushStream 解析推送进度；同一层重复状态去重，避免日志刷屏。
func parsePushStream(r io.Reader, log func(string)) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	lastLine := map[string]string{}
	var pushErr error
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var frame pushFrame
		if err := json.Unmarshal(line, &frame); err != nil {
			continue
		}
		if frame.Error != "" {
			pushErr = errors.New(frame.Error)
		} else if frame.ErrorDetail != nil && frame.ErrorDetail.Message != "" {
			pushErr = errors.New(frame.ErrorDetail.Message)
		}
		if frame.Status == "" {
			continue
		}
		text := strings.TrimSpace(strings.Join([]string{frame.ID, frame.Status}, " "))
		if lastLine[frame.ID] != text {
			lastLine[frame.ID] = text
			log(text)
		}
	}
	if err := scanner.Err(); err != nil && pushErr == nil {
		pushErr = err
	}
	return pushErr
}

// encodeRegistryAuth 按 Docker API 要求编码仓库凭据为 base64(JSON)。
// 用户名为空时返回空串表示匿名推送；仓库地址从镜像引用解析，避免手填不一致。
func encodeRegistryAuth(p *model.Project, ref string) (string, error) {
	if strings.TrimSpace(p.RegistryUsername) == "" {
		return "", nil
	}
	server := dockerHubAuthServer
	if named, err := reference.ParseNormalizedNamed(ref); err == nil {
		if domain := reference.Domain(named); domain != "" && domain != "docker.io" {
			server = domain
		}
	}
	raw, err := json.Marshal(struct {
		Username      string `json:"username"`
		Password      string `json:"password"`
		ServerAddress string `json:"serveraddress"`
	}{
		Username:      p.RegistryUsername,
		Password:      p.RegistryPassword,
		ServerAddress: server,
	})
	if err != nil {
		return "", fmt.Errorf("编码仓库凭据失败: %w", err)
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

// parsePorts 把 "8080:80"、"53:53/udp" 形式的端口配置解析为 Docker API 结构。
func parsePorts(specs []string) (nat.PortSet, nat.PortMap, error) {
	exposed := nat.PortSet{}
	if len(specs) == 0 {
		return exposed, nat.PortMap{}, nil
	}
	exposed, bindings, err := nat.ParsePortSpecs(specs)
	if err != nil {
		return nil, nil, fmt.Errorf("端口映射格式非法: %w", err)
	}
	return exposed, bindings, nil
}

// restartPolicyMode 把界面文案映射为 Docker 重启策略。
func restartPolicyMode(name string) container.RestartPolicyMode {
	switch strings.TrimSpace(name) {
	case "always":
		return container.RestartPolicyAlways
	case "on-failure":
		return container.RestartPolicyOnFailure
	case "unless-stopped":
		return container.RestartPolicyUnlessStopped
	default:
		return container.RestartPolicyDisabled
	}
}

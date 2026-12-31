package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/distribution/reference"
	"github.com/docker/go-connections/nat"

	"github.com/kouleen/shipyard/internal/model"
)

// ProjectInput 应用创建/更新入参。
// 布尔字段用指针区分「未传」与 false；密码留空表示沿用已保存值。
type ProjectInput struct {
	Name    string `json:"name"`
	Enabled *bool  `json:"enabled"`

	RepoURL      string `json:"repo_url"`
	Branch       string `json:"branch"`
	RepoUsername string `json:"repo_username"`
	RepoPassword string `json:"repo_password"`

	ImageRepo   string            `json:"image_repo"`
	TagTemplate string            `json:"tag_template"`
	Dockerfile  string            `json:"dockerfile"`
	ContextDir  string            `json:"context_dir"`
	BuildArgs   map[string]string `json:"build_args"`
	Platform    string            `json:"platform"`
	NoCache     *bool             `json:"no_cache"`

	PushEnabled      *bool  `json:"push_enabled"`
	RegistryUsername string `json:"registry_username"`
	RegistryPassword string `json:"registry_password"`

	DeployEnabled *bool    `json:"deploy_enabled"`
	ContainerName string   `json:"container_name"`
	Ports         []string `json:"ports"`
	Env           []string `json:"env"`
	Binds         []string `json:"binds"`
	Networks      []string `json:"networks"`
	RestartPolicy string   `json:"restart_policy"`
}

var (
	branchPattern        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	containerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	buildArgKeyPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	envKeyPattern        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	tagPlaceholder       = regexp.MustCompile(`\{[^}]*\}`)
)

var tagPlaceholders = map[string]struct{}{
	"{branch}": {}, "{commit}": {}, "{short}": {}, "{date}": {}, "{time}": {},
}

// ListProjects 返回全部应用配置，按创建时间倒序。
func (s *Service) ListProjects() ([]model.Project, error) {
	var projects []model.Project
	if err := s.store.DB.Order("id desc").Find(&projects).Error; err != nil {
		return nil, err
	}
	for i := range projects {
		projects[i].FillView()
	}
	return projects, nil
}

// GetProject 读取单个应用配置。
func (s *Service) GetProject(id uint) (*model.Project, error) {
	var p model.Project
	if err := s.store.DB.First(&p, id).Error; err != nil {
		return nil, err
	}
	p.FillView()
	return &p, nil
}

// ProjectBySecret 按 webhook 密钥反查应用，密钥为空时直接视为不存在。
func (s *Service) ProjectBySecret(secret string) (*model.Project, error) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return nil, errors.New("webhook 密钥为空")
	}
	var p model.Project
	if err := s.store.DB.Where("webhook_secret = ?", secret).First(&p).Error; err != nil {
		return nil, err
	}
	p.FillView()
	return &p, nil
}

// CreateProject 校验并创建应用，同时生成 webhook 密钥。
func (s *Service) CreateProject(in ProjectInput) (*model.Project, error) {
	p, err := buildProject(in, nil)
	if err != nil {
		return nil, err
	}
	secret, err := newSecret()
	if err != nil {
		return nil, err
	}
	p.WebhookSecret = secret
	if err := s.store.DB.Create(p).Error; err != nil {
		return nil, fmt.Errorf("保存应用失败: %w", err)
	}
	p.FillView()
	return p, nil
}

// UpdateProject 更新应用配置；密码留空表示沿用旧值。
func (s *Service) UpdateProject(id uint, in ProjectInput) (*model.Project, error) {
	existing, err := s.GetProject(id)
	if err != nil {
		return nil, err
	}
	p, err := buildProject(in, existing)
	if err != nil {
		return nil, err
	}
	if err := s.store.DB.Save(p).Error; err != nil {
		return nil, fmt.Errorf("保存应用失败: %w", err)
	}
	p.FillView()
	return p, nil
}

// DeleteProject 删除应用配置；构建历史保留，工作目录一并清理。
func (s *Service) DeleteProject(id uint) error {
	if err := s.store.DB.Delete(&model.Project{}, id).Error; err != nil {
		return err
	}
	_ = os.RemoveAll(filepath.Join(s.cfg.WorkDir, fmt.Sprintf("project-%d", id)))
	return nil
}

// RegenerateSecret 重置 webhook 密钥，旧地址立即失效。
func (s *Service) RegenerateSecret(id uint) (*model.Project, error) {
	secret, err := newSecret()
	if err != nil {
		return nil, err
	}
	result := s.store.DB.Model(&model.Project{}).Where("id = ?", id).Update("webhook_secret", secret)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, errors.New("应用不存在")
	}
	return s.GetProject(id)
}

// buildProject 把入参归一化为持久化实体并做完整校验。
func buildProject(in ProjectInput, existing *model.Project) (*model.Project, error) {
	p := &model.Project{}
	if existing != nil {
		*p = *existing
	} else {
		p.Enabled = true
		p.PushEnabled = true
		p.DeployEnabled = true
	}

	p.Name = strings.TrimSpace(in.Name)
	p.RepoURL = strings.TrimSpace(in.RepoURL)
	p.Branch = strings.TrimSpace(in.Branch)
	if p.Branch == "" {
		p.Branch = "main"
	}
	p.RepoUsername = strings.TrimSpace(in.RepoUsername)
	if strings.TrimSpace(in.RepoPassword) != "" {
		p.RepoPassword = in.RepoPassword
	}

	p.ImageRepo = strings.TrimSpace(in.ImageRepo)
	p.TagTemplate = strings.TrimSpace(in.TagTemplate)
	if p.TagTemplate == "" {
		p.TagTemplate = "{short}"
	}
	p.Dockerfile = strings.TrimSpace(in.Dockerfile)
	if p.Dockerfile == "" {
		p.Dockerfile = "Dockerfile"
	}
	p.ContextDir = strings.TrimSpace(in.ContextDir)
	if p.ContextDir == "" {
		p.ContextDir = "."
	}
	p.Platform = strings.TrimSpace(in.Platform)
	p.SetBuildArgs(in.BuildArgs)

	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
	if in.NoCache != nil {
		p.NoCache = *in.NoCache
	}
	if in.PushEnabled != nil {
		p.PushEnabled = *in.PushEnabled
	}
	p.RegistryUsername = strings.TrimSpace(in.RegistryUsername)
	if strings.TrimSpace(in.RegistryPassword) != "" {
		p.RegistryPassword = in.RegistryPassword
	}

	if in.DeployEnabled != nil {
		p.DeployEnabled = *in.DeployEnabled
	}
	p.ContainerName = strings.TrimSpace(in.ContainerName)
	if p.ContainerName == "" {
		p.ContainerName = slugName(p.Name)
	}
	p.SetPorts(normalizeLines(in.Ports))
	p.SetEnv(normalizeLines(in.Env))
	p.SetBinds(normalizeLines(in.Binds))
	p.SetNetworks(normalizeLines(in.Networks))
	p.RestartPolicy = strings.TrimSpace(in.RestartPolicy)
	if p.RestartPolicy == "" {
		p.RestartPolicy = "unless-stopped"
	}

	if err := validateProject(p); err != nil {
		return nil, err
	}
	return p, nil
}

// validateProject 校验应用配置的必填项与安全边界。
func validateProject(p *model.Project) error {
	if p.Name == "" {
		return errors.New("应用名称不能为空")
	}
	if len(p.Name) > 64 || strings.ContainsAny(p.Name, "\r\n\t") {
		return errors.New("应用名称不能超过 64 字符且不能包含换行/制表符")
	}
	if p.RepoURL == "" {
		return errors.New("仓库地址不能为空")
	}
	if len(p.RepoURL) > 512 || strings.HasPrefix(p.RepoURL, "-") || strings.ContainsAny(p.RepoURL, " \t\r\n") {
		return errors.New("仓库地址非法")
	}
	if p.Branch != "*" {
		if !branchPattern.MatchString(p.Branch) || strings.Contains(p.Branch, "..") ||
			strings.Contains(p.Branch, "//") || strings.HasSuffix(p.Branch, "/") || strings.HasSuffix(p.Branch, ".lock") {
			return errors.New("分支名非法：仅支持字母、数字、._/-，且不能以 - 开头")
		}
	}
	if p.ImageRepo == "" {
		return errors.New("镜像仓库不能为空")
	}
	if strings.Contains(p.ImageRepo, "://") {
		return errors.New("镜像仓库不要带协议前缀，例如 ghcr.io/owner/app")
	}
	named, err := reference.ParseNormalizedNamed(p.ImageRepo)
	if err != nil {
		return fmt.Errorf("镜像仓库非法: %w", err)
	}
	if _, ok := named.(reference.Tagged); ok {
		return errors.New("镜像仓库不要带标签，标签由标签模板生成")
	}
	if _, ok := named.(reference.Digested); ok {
		return errors.New("镜像仓库不要带 digest")
	}
	if err := validateTagTemplate(p.TagTemplate); err != nil {
		return err
	}
	if _, err := RenderImageRef(p.ImageRepo, p.TagTemplate, p.Branch, "0000000000000000000000000000000000000000", time.Now()); err != nil {
		return err
	}
	if err := validateRelativePath("Dockerfile 路径", p.Dockerfile); err != nil {
		return err
	}
	if err := validateRelativePath("构建上下文路径", p.ContextDir); err != nil {
		return err
	}
	if p.Platform != "" {
		parts := strings.Split(p.Platform, "/")
		if len(parts) < 2 || len(parts) > 3 {
			return errors.New("平台格式应为 os/arch，例如 linux/amd64")
		}
	}
	for key := range p.BuildArgs {
		if !buildArgKeyPattern.MatchString(key) {
			return fmt.Errorf("构建参数名非法: %s", key)
		}
	}
	if _, _, err := nat.ParsePortSpecs(p.Ports); err != nil {
		return fmt.Errorf("端口映射非法: %w", err)
	}
	for _, item := range p.Env {
		idx := strings.Index(item, "=")
		if idx <= 0 {
			return fmt.Errorf("环境变量格式应为 KEY=VALUE: %s", item)
		}
		if !envKeyPattern.MatchString(item[:idx]) {
			return fmt.Errorf("环境变量名非法: %s", item[:idx])
		}
	}
	for _, bind := range p.Binds {
		if err := validateBind(bind); err != nil {
			return err
		}
	}
	if p.ContainerName == "" || len(p.ContainerName) > 128 || !containerNamePattern.MatchString(p.ContainerName) {
		return errors.New("容器名称非法：仅支持字母、数字、._-，且不能以符号开头")
	}
	seenNetworks := make(map[string]struct{}, len(p.Networks))
	for _, name := range p.Networks {
		if !containerNamePattern.MatchString(name) {
			return fmt.Errorf("网络名称非法: %s", name)
		}
		if _, dup := seenNetworks[name]; dup {
			return fmt.Errorf("网络名称重复: %s", name)
		}
		seenNetworks[name] = struct{}{}
	}
	switch p.RestartPolicy {
	case "no", "always", "on-failure", "unless-stopped":
	default:
		return errors.New("重启策略仅支持 no / always / on-failure / unless-stopped")
	}
	return nil
}

// validateTagTemplate 校验标签模板只使用受支持的占位符。
func validateTagTemplate(template string) error {
	for _, token := range tagPlaceholder.FindAllString(template, -1) {
		if _, ok := tagPlaceholders[token]; !ok {
			return fmt.Errorf("标签模板包含未知占位符 %s，可用：{branch} {commit} {short} {date} {time}", token)
		}
	}
	if len(template) > 128 {
		return errors.New("标签模板不能超过 128 字符")
	}
	return nil
}

// RenderImageRef 渲染标签模板并拼成完整镜像引用，供流水线构建/推送/部署共用。
func RenderImageRef(imageRepo, template, branch, commit string, now time.Time) (string, error) {
	short := commit
	if len(short) > 7 {
		short = short[:7]
	}
	branchPart := sanitizeTagPart(branch)
	if branch == "*" {
		branchPart = "any"
	}
	tag := strings.NewReplacer(
		"{branch}", branchPart,
		"{commit}", sanitizeTagPart(commit),
		"{short}", sanitizeTagPart(short),
		"{date}", now.Format("20060102"),
		"{time}", now.Format("20060102150405"),
	).Replace(template)
	tag = sanitizeTag(tag)
	ref := imageRepo + ":" + tag
	if _, err := reference.ParseNormalizedNamed(ref); err != nil {
		return "", fmt.Errorf("渲染后的镜像标签非法: %w", err)
	}
	return ref, nil
}

// sanitizeTagPart 清洗占位符片段：非法字符转 -，去掉首尾分隔符。
func sanitizeTagPart(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), ".-")
}

// sanitizeTag 生成合法 Docker 标签：非法字符转 -，首字符必须为字母/数字/下划线，最长 128。
func sanitizeTag(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	tag := strings.TrimLeft(b.String(), ".-")
	if tag == "" {
		tag = "latest"
	}
	if len(tag) > 128 {
		tag = tag[:128]
	}
	return tag
}

// validateRelativePath 校验仓库内的相对路径，拒绝绝对路径与 .. 越界。
func validateRelativePath(label, raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%s不能为空", label)
	}
	clean := filepath.ToSlash(filepath.Clean(raw))
	if filepath.IsAbs(raw) || strings.HasPrefix(clean, "/") {
		return fmt.Errorf("%s必须是相对路径", label)
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("%s不能越出仓库目录", label)
	}
	return nil
}

// validateBind 校验目录挂载格式 host:container[:ro|rw]。
func validateBind(bind string) error {
	parts := strings.Split(bind, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return fmt.Errorf("挂载格式应为 宿主机路径:容器路径[:ro]: %s", bind)
	}
	if strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return fmt.Errorf("挂载路径不能为空: %s", bind)
	}
	if len(parts) == 3 && parts[2] != "ro" && parts[2] != "rw" {
		return fmt.Errorf("挂载模式仅支持 ro/rw: %s", bind)
	}
	return nil
}

// normalizeLines 去掉空白行与首尾空格，保持顺序。
func normalizeLines(values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// slugName 由应用名生成容器名候选。
func slugName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), ".-")
	if slug == "" {
		slug = "app"
	}
	if len(slug) > 63 {
		slug = slug[:63]
	}
	return slug
}

// newSecret 生成 32 字节随机十六进制 webhook 密钥。
func newSecret() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成 webhook 密钥失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// defaultContainerName 供测试断言默认容器名。
func defaultContainerName(name string) string { return slugName(name) }

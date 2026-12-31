// Package webhook 解析 GitHub / GitLab / Gitea push 回调与自定义 JSON 触发请求，
// 并在请求携带签名/令牌时用项目密钥做校验。
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strings"
)

// ErrInvalidSignature 签名或令牌与项目密钥不一致。
var ErrInvalidSignature = errors.New("webhook 签名校验失败")

// Payload 一次回调解析结果。
type Payload struct {
	// Provider github/gitlab/gitea/custom。
	Provider string
	// Kind push / ping / other（非 push 事件应忽略）。
	Kind    string
	Branch  string
	Commit  string
	Author  string
	Message string
}

// Parse 根据请求头识别平台并解析回调体；签名头存在时强制校验。
func Parse(headers http.Header, body []byte, secret string) (Payload, error) {
	switch {
	case headers.Get("X-GitHub-Event") != "":
		return parseGitHub(headers, body, secret)
	case headers.Get("X-Gitlab-Event") != "":
		return parseGitLab(headers, body, secret)
	case headers.Get("X-Gitea-Event") != "":
		return parseGitea(headers, body, secret)
	default:
		return parseCustom(body)
	}
}

// parseGitHub 解析 GitHub push；支持 X-Hub-Signature-256 HMAC 校验。
func parseGitHub(headers http.Header, body []byte, secret string) (Payload, error) {
	if sig := headers.Get("X-Hub-Signature-256"); sig != "" {
		if !verifyHMAC(secret, body, strings.TrimPrefix(sig, "sha256=")) {
			return Payload{}, ErrInvalidSignature
		}
	}
	var raw struct {
		Ref        string `json:"ref"`
		After      string `json:"after"`
		HeadCommit *struct {
			Message string `json:"message"`
			Author  struct {
				Name string `json:"name"`
			} `json:"author"`
		} `json:"head_commit"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Payload{}, errors.New("GitHub 回调体不是合法 JSON")
	}
	event := headers.Get("X-GitHub-Event")
	out := Payload{Provider: "github", Kind: eventKind(event), Branch: branchFromRef(raw.Ref), Commit: raw.After}
	if out.Kind == "push" && raw.HeadCommit != nil {
		out.Message = raw.HeadCommit.Message
		out.Author = raw.HeadCommit.Author.Name
	}
	return out, nil
}

// parseGitLab 解析 GitLab Push Hook；X-Gitlab-Token 必须与项目密钥一致。
func parseGitLab(headers http.Header, body []byte, secret string) (Payload, error) {
	if token := headers.Get("X-Gitlab-Token"); token != "" && !secureEqual(secret, token) {
		return Payload{}, ErrInvalidSignature
	}
	var raw struct {
		Ref         string `json:"ref"`
		After       string `json:"after"`
		CheckoutSHA string `json:"checkout_sha"`
		UserName    string `json:"user_name"`
		Commits     []struct {
			Message string `json:"message"`
			Author  struct {
				Name string `json:"name"`
			} `json:"author"`
		} `json:"commits"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Payload{}, errors.New("GitLab 回调体不是合法 JSON")
	}
	out := Payload{Provider: "gitlab", Kind: eventKind(headers.Get("X-Gitlab-Event")), Branch: branchFromRef(raw.Ref), Commit: raw.After, Author: raw.UserName}
	if out.Commit == "" {
		out.Commit = raw.CheckoutSHA
	}
	if n := len(raw.Commits); n > 0 {
		out.Message = raw.Commits[n-1].Message
		if out.Author == "" {
			out.Author = raw.Commits[n-1].Author.Name
		}
	}
	return out, nil
}

// parseGitea 解析 Gitea push；X-Gitea-Signature 为十六进制 HMAC-SHA256。
func parseGitea(headers http.Header, body []byte, secret string) (Payload, error) {
	if sig := headers.Get("X-Gitea-Signature"); sig != "" {
		if !verifyHMAC(secret, body, strings.TrimPrefix(sig, "sha256=")) {
			return Payload{}, ErrInvalidSignature
		}
	}
	var raw struct {
		Ref        string `json:"ref"`
		After      string `json:"after"`
		HeadCommit *struct {
			Message string `json:"message"`
			Author  struct {
				Name string `json:"name"`
			} `json:"author"`
		} `json:"head_commit"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Payload{}, errors.New("Gitea 回调体不是合法 JSON")
	}
	out := Payload{Provider: "gitea", Kind: eventKind(headers.Get("X-Gitea-Event")), Branch: branchFromRef(raw.Ref), Commit: raw.After}
	if out.Kind == "push" && raw.HeadCommit != nil {
		out.Message = raw.HeadCommit.Message
		out.Author = raw.HeadCommit.Author.Name
	}
	return out, nil
}

// parseCustom 解析自定义触发体：支持 {branch, commit, message, author}，
// 也兼容 {ref, after, sha}；空体或非 JSON 体视为无条件触发。
func parseCustom(body []byte) (Payload, error) {
	out := Payload{Provider: "custom", Kind: "push"}
	if len(body) == 0 {
		return out, nil
	}
	var raw struct {
		Ref     string `json:"ref"`
		Branch  string `json:"branch"`
		Commit  string `json:"commit"`
		SHA     string `json:"sha"`
		After   string `json:"after"`
		Message string `json:"message"`
		Author  string `json:"author"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		// 自定义调用允许任意请求体（例如表单/纯文本），不因解析失败拒绝触发。
		return out, nil
	}
	out.Branch = strings.TrimSpace(raw.Branch)
	if out.Branch == "" {
		out.Branch = branchFromRef(raw.Ref)
	}
	out.Commit = firstNonEmpty(raw.Commit, raw.SHA, raw.After)
	out.Message = raw.Message
	out.Author = raw.Author
	return out, nil
}

// BranchMatches 判断回调分支是否命中项目配置：支持 * 与 path.Match 通配符。
func BranchMatches(configured, actual string) bool {
	configured = strings.TrimSpace(configured)
	actual = strings.TrimSpace(actual)
	if configured == "" || configured == "*" || actual == "" {
		return true
	}
	if configured == actual {
		return true
	}
	if strings.ContainsAny(configured, "*?[") {
		ok, err := path.Match(configured, actual)
		return err == nil && ok
	}
	return false
}

// eventKind 把平台事件名归一化为 push / ping / other。
func eventKind(event string) string {
	switch {
	case strings.EqualFold(event, "ping"):
		return "ping"
	case strings.Contains(strings.ToLower(event), "push"):
		return "push"
	default:
		return "other"
	}
}

// branchFromRef 去掉 refs/heads/ 前缀；标签等引用保留原样，便于按分支匹配时自然不命中。
func branchFromRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "refs/heads/") {
		return strings.TrimPrefix(ref, "refs/heads/")
	}
	return ref
}

// verifyHMAC 校验十六进制 HMAC-SHA256 签名，兼容带 sha256= 前缀的形态。
func verifyHMAC(secret string, body []byte, signature string) bool {
	signature = strings.TrimSpace(strings.TrimPrefix(signature, "sha256="))
	if secret == "" || signature == "" {
		return false
	}
	provided, err := hex.DecodeString(signature)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), provided)
}

func secureEqual(a, b string) bool {
	return hmac.Equal([]byte(a), []byte(b))
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

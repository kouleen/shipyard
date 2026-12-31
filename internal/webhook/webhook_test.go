package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"testing"
)

func githubSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestParseGitHubPush(t *testing.T) {
	secret := "topsecret"
	body := []byte(`{
		"ref": "refs/heads/main",
		"after": "abcdef1234567890",
		"head_commit": {"message": "feat: ship it", "author": {"name": "kouleen"}}
	}`)
	headers := http.Header{}
	headers.Set("X-GitHub-Event", "push")
	headers.Set("X-Hub-Signature-256", githubSignature(secret, body))

	event, err := Parse(headers, body, secret)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if event.Provider != "github" || event.Kind != "push" {
		t.Fatalf("平台/类型 = %s/%s", event.Provider, event.Kind)
	}
	if event.Branch != "main" || event.Commit != "abcdef1234567890" || event.Message != "feat: ship it" || event.Author != "kouleen" {
		t.Fatalf("解析结果不正确: %+v", event)
	}
}

func TestParseGitHubRejectsBadSignature(t *testing.T) {
	headers := http.Header{}
	headers.Set("X-GitHub-Event", "push")
	headers.Set("X-Hub-Signature-256", "sha256=deadbeef")
	_, err := Parse(headers, []byte(`{"ref":"refs/heads/main"}`), "secret")
	if !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("err = %v, want ErrInvalidSignature", err)
	}
}

func TestParseGitHubPing(t *testing.T) {
	headers := http.Header{}
	headers.Set("X-GitHub-Event", "ping")
	event, err := Parse(headers, []byte(`{}`), "secret")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if event.Kind != "ping" {
		t.Fatalf("Kind = %s, want ping", event.Kind)
	}
}

func TestParseGitLabToken(t *testing.T) {
	headers := http.Header{}
	headers.Set("X-Gitlab-Event", "Push Hook")
	headers.Set("X-Gitlab-Token", "wrong")
	_, err := Parse(headers, []byte(`{"ref":"refs/heads/main"}`), "secret")
	if !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("err = %v, want ErrInvalidSignature", err)
	}

	headers.Set("X-Gitlab-Token", "secret")
	event, err := Parse(headers, []byte(`{"ref":"refs/heads/dev","after":"abc","user_name":"k"}`), "secret")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if event.Branch != "dev" || event.Commit != "abc" {
		t.Fatalf("解析结果不正确: %+v", event)
	}
}

func TestParseCustom(t *testing.T) {
	event, err := Parse(http.Header{}, []byte(`{"branch":"release/1.0","commit":"abc123","message":"manual"}`), "secret")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if event.Provider != "custom" || event.Kind != "push" {
		t.Fatalf("平台/类型 = %s/%s", event.Provider, event.Kind)
	}
	if event.Branch != "release/1.0" || event.Commit != "abc123" {
		t.Fatalf("解析结果不正确: %+v", event)
	}

	// 非 JSON 请求体视为无条件触发，不能报错。
	event, err = Parse(http.Header{}, []byte("hello"), "secret")
	if err != nil || event.Branch != "" {
		t.Fatalf("非 JSON 自定义请求解析失败: %+v, %v", event, err)
	}
}

func TestBranchMatches(t *testing.T) {
	cases := []struct {
		configured string
		actual     string
		want       bool
	}{
		{"main", "main", true},
		{"main", "dev", false},
		{"*", "anything", true},
		{"release/*", "release/1.0", true},
		{"release/*", "feature/x", false},
		{"", "dev", true},
		{"main", "", true},
	}
	for _, tc := range cases {
		if got := BranchMatches(tc.configured, tc.actual); got != tc.want {
			t.Fatalf("BranchMatches(%q, %q) = %v, want %v", tc.configured, tc.actual, got, tc.want)
		}
	}
}

func TestVerifyHMACPrefix(t *testing.T) {
	body := []byte("payload")
	sig := githubSignature("k", body)
	if !verifyHMAC("k", body, sig) {
		t.Fatal("带 sha256= 前缀的签名应校验通过")
	}
	if verifyHMAC("k", body, sig[len("sha256="):]) == false {
		t.Fatal("不带前缀的十六进制签名也应校验通过")
	}
	if verifyHMAC("other", body, sig) {
		t.Fatal("错误密钥不应通过")
	}
}

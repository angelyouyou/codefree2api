// upstream_adapter_test.go 覆盖 chat 适配器与错误翻译。
//
// api 层只认识 api.UpstreamError，upstream 的 APIError/RateLimitError 必须在
// 这里翻译完；否则前端拿不到 401 与 Retry-After 的语义。

package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"codefree2api/internal/api"
	"codefree2api/internal/auth"
	"codefree2api/internal/config"
	"codefree2api/internal/upstream"
)

// 未初始化的客户端要在适配器层直接拒绝，不能解引用 nil。
func TestChatBackendNilClient(t *testing.T) {
	if _, err := (chatBackend{}).Chat(context.Background(), nil, "m", "", ""); err == nil {
		t.Fatal("nil 客户端应报错")
	}
}

// 401/406 要保留 Unauthorized 与原始状态码。
func TestTranslateAPIError(t *testing.T) {
	apiErr := &upstream.APIError{Status: http.StatusUnauthorized, Message: "expired"}
	translated := translateUpstreamError(apiErr)
	var got *api.UpstreamError
	if !errors.As(translated, &got) || !got.Unauthorized || got.Status != http.StatusUnauthorized {
		t.Fatalf("APIError 翻译 = %#v", translated)
	}
}

// 429 要保留 RetryAfter；未知错误原样返回。
func TestTranslateRateLimitErrors(t *testing.T) {
	rl := &upstream.RateLimitError{Message: "slow down", RetryAfter: "7"}
	translated := translateUpstreamError(rl)
	var got *api.UpstreamError
	if !errors.As(translated, &got) || !got.RateLimited || got.RetryAfter != "7" {
		t.Fatalf("RateLimitError 翻译 = %#v", translated)
	}
	translated = translateUpstreamError(upstream.ErrRateLimited)
	if !errors.As(translated, &got) || !got.RateLimited || got.Status != http.StatusTooManyRequests {
		t.Fatalf("ErrRateLimited 翻译 = %#v", translated)
	}
	plain := errors.New("network down")
	if translateUpstreamError(plain) != plain {
		t.Fatal("未知错误应原样返回")
	}
}

// base-url 非默认值时授权端点跟随；nil/空/默认/非法输入回落到官方端点。
func TestAuthEndpointsFallbacks(t *testing.T) {
	token, user := authEndpoints(nil)
	if token != auth.DefaultTokenURL || user != auth.DefaultUserInfoURL {
		t.Fatalf("nil 配置 = %q / %q", token, user)
	}
	for _, cfg := range []*config.Config{
		{BaseURL: ""},
		{BaseURL: upstream.DefaultBaseURL},
		{BaseURL: "ftp://files.example"},
	} {
		token, user = authEndpoints(cfg)
		if token != auth.DefaultTokenURL || user != auth.DefaultUserInfoURL {
			t.Fatalf("base=%q 应回落官方端点，实际 %q / %q", cfg.BaseURL, token, user)
		}
	}
	token, user = authEndpoints(&config.Config{BaseURL: "https://proxy.example/"})
	if !strings.HasPrefix(token, "https://proxy.example/") || !strings.HasPrefix(user, "https://proxy.example/") {
		t.Fatalf("自定义 base 未跟随：%q / %q", token, user)
	}
}

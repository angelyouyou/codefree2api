// models_test.go 覆盖 `GET /v1/models` 与网关鉴权：空目录、别名归组、
// api_key 校验（Bearer / x-api-key / 错误密钥）、错误信封形状。

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/config"
	"codefree2api/internal/model"
)

// fakeCatalog 是 Catalog 的静态实现，避免为了测路由去建库。
type fakeCatalog struct {
	models   []model.Model
	aliases  map[string]string
	builtin  bool
	syncedAt time.Time
}

// List 返回预置模型。
func (f *fakeCatalog) List() []model.Model { return f.models }

// Resolve 在预置模型里按 ID 精确查找。
func (f *fakeCatalog) Resolve(name string) (model.Model, error) {
	for _, m := range f.models {
		if strings.EqualFold(m.ID, name) {
			return m, nil
		}
	}
	return model.Model{}, model.ErrUnknownModel
}

// UsingBuiltin 返回预置标记。
func (f *fakeCatalog) UsingBuiltin() bool { return f.builtin }

// Aliases 返回预置别名表。
func (f *fakeCatalog) Aliases() map[string]string { return f.aliases }

// LastSyncedAt 返回预设同步时间（测试桩）。
func (f *fakeCatalog) LastSyncedAt() time.Time { return f.syncedAt }

// doWithHeaders 发一个可带请求头的请求（既有 helper `do` 不支持请求头）。
func doWithHeaders(t *testing.T, srv *Server, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	return rr
}

// newCatalogServer 组装一个带目录的测试服务器。
func newCatalogServer(t *testing.T, cat Catalog, mutate func(*config.Config)) *Server {
	t.Helper()
	s := newTestServer(t, func(o *Options) { o.Catalog = cat })
	if mutate != nil {
		mutate(s.opts.Config)
	}
	return s
}

// assertModelsListFirst 断言首条模型的字段、扩展能力与别名归组。
func assertModelsListFirst(t *testing.T, got modelsResponse) {
	t.Helper()
	first := got.Data[0]
	if first.ID != "GLM-5.3-TokenPlan" || first.Object != "model" || first.OwnedBy != "codefree" {
		t.Fatalf("基本字段不符: %+v", first)
	}
	if first.ContextWindow != 200000 || first.MaxOutputTokens != 8192 || first.Capabilities == nil || !first.Capabilities.Tools {
		t.Fatalf("扩展字段不符: %+v", first)
	}
	if len(first.Aliases) != 1 || first.Aliases[0] != "glm" {
		t.Fatalf("别名归组不符: %+v", first.Aliases)
	}
}

// assertModelsListSecond 断言缺失 owned_by 的默认值与无别名时的空值。
func assertModelsListSecond(t *testing.T, got modelsResponse) {
	t.Helper()
	if got.Data[1].OwnedBy != "codefree" {
		t.Fatalf("缺失的 owned_by 应默认 codefree: %+v", got.Data[1])
	}
	if got.Data[1].Aliases != nil {
		t.Fatalf("没有别名的模型不应带 aliases 字段: %+v", got.Data[1])
	}
}

// 目录为空（未装配）时返回 200 + 空 data，而不是 500。
func TestModelsWithoutCatalog(t *testing.T) {
	s := newTestServer(t, nil)
	rr := doWithHeaders(t, s, http.MethodGet, "/v1/models", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d", rr.Code)
	}
	var got modelsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if got.Object != "list" || len(got.Data) != 0 {
		t.Fatalf("应为空列表: %+v", got)
	}
}

// 正常列表：字段形状、别名归组、默认 owned_by。
func TestModelsList(t *testing.T) {
	cat := &fakeCatalog{
		models: []model.Model{
			{ID: "GLM-5.3-TokenPlan", DisplayName: "GLM 5.3", ContextWindow: 200000, MaxOutputTokens: 8192,
				Capabilities: model.Capabilities{Tools: true, Reasoning: true}},
			{ID: "Qwen3.8-27B-TokenPlan"}, // OwnedBy 为空 → 默认 codefree
		},
		aliases: map[string]string{"glm": "GLM-5.3-TokenPlan"},
	}
	s := newCatalogServer(t, cat, nil)
	rr := doWithHeaders(t, s, http.MethodGet, "/v1/models", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d body=%s", rr.Code, rr.Body.String())
	}
	var got modelsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if got.Object != "list" || len(got.Data) != 2 {
		t.Fatalf("应有 2 条: %+v", got)
	}
	assertModelsListFirst(t, got)
	assertModelsListSecond(t, got)
}

// 控制台模型列表：与 `/v1/models` 同构，但开了网关鉴权后仍可直接访问。
// 这是接入管理页与模型管理页动态内容的唯一数据源（内嵌页面不带 Authorization）。
func TestConsoleModelsIgnoresGatewayAuth(t *testing.T) {
	cat := &fakeCatalog{models: []model.Model{
		{ID: "DeepSeek-V4.1-Flash-1017-TokenPlan",
			ContextWindow: 200000,
			Capabilities:  model.Capabilities{Image: true, Reasoning: true, Tools: true}},
	}}
	s := newCatalogServer(t, cat, func(c *config.Config) { c.APIKey = "sk-test-key" })

	rr := doWithHeaders(t, s, http.MethodGet, "/console/api/models", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("应为 200（控制台不鉴权），实际 %d body=%s", rr.Code, rr.Body.String())
	}
	var got modelsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if got.Object != "list" || len(got.Data) != 1 || got.Data[0].ID != "DeepSeek-V4.1-Flash-1017-TokenPlan" {
		t.Fatalf("模型列表不符: %+v", got)
	}
	if got.Data[0].Capabilities == nil || !got.Data[0].Capabilities.Image {
		t.Fatalf("capabilities.image 应透传: %+v", got.Data[0])
	}
}

// 配置了 api_key 后，缺密钥/错密钥一律 401，正确密钥放行。
func TestModelsGatewayAuth(t *testing.T) {
	cat := &fakeCatalog{models: []model.Model{{ID: "m1"}}}
	s := newCatalogServer(t, cat, func(c *config.Config) { c.APIKey = "sk-test-key" })

	// 未带凭据
	rr := doWithHeaders(t, s, http.MethodGet, "/v1/models", nil)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("缺凭据应为 401，实际 %d", rr.Code)
	}
	var e errorResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &e); err != nil {
		t.Fatalf("401 响应应是 JSON 信封: %v", err)
	}
	if e.Error.Code != "invalid_api_key" || !strings.Contains(e.Error.Message, "api_key") {
		t.Fatalf("错误信封不符: %+v", e.Error)
	}

	// 错误密钥
	rr = doWithHeaders(t, s, http.MethodGet, "/v1/models", map[string]string{"Authorization": "Bearer wrong"})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("错误密钥应为 401，实际 %d", rr.Code)
	}

	// Bearer 正确
	rr = doWithHeaders(t, s, http.MethodGet, "/v1/models", map[string]string{"Authorization": "Bearer sk-test-key"})
	if rr.Code != http.StatusOK {
		t.Fatalf("Bearer 正确应 200，实际 %d body=%s", rr.Code, rr.Body.String())
	}

	// x-api-key 正确（大小写不敏感的头名由标准库处理）
	rr = doWithHeaders(t, s, http.MethodGet, "/v1/models", map[string]string{"x-api-key": "sk-test-key"})
	if rr.Code != http.StatusOK {
		t.Fatalf("x-api-key 应 200，实际 %d", rr.Code)
	}

	// 前缀相同但不同长度/内容的密钥必须拒绝（防"看起来像"的误配）。
	rr = doWithHeaders(t, s, http.MethodGet, "/v1/models", map[string]string{"Authorization": "Bearer sk-test-ke"})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("截短的密钥应 401，实际 %d", rr.Code)
	}
}

// 未配置 api_key 时按本机模式放行（启动横幅已警告）。
func TestModelsNoGatewayAuthByDefault(t *testing.T) {
	cat := &fakeCatalog{models: []model.Model{{ID: "m1"}}}
	s := newCatalogServer(t, cat, nil)
	if s.opts.Config.APIKey != "" {
		t.Fatalf("默认配置不应有 api_key: %q", s.opts.Config.APIKey)
	}
	rr := doWithHeaders(t, s, http.MethodGet, "/v1/models", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("本机模式应 200，实际 %d", rr.Code)
	}
}

// 非 GET 方法统一回 JSON 404 not_found（方法不匹配不再返回纯文本 405，§18.3）。
func TestModelsRejectsPost(t *testing.T) {
	s := newCatalogServer(t, &fakeCatalog{}, nil)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/models", strings.NewReader("{}"))
	s.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("POST 应为 404，实际 %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), `"code":"not_found"`) {
		t.Fatalf("应为 JSON not_found: %s", rr.Body.String())
	}
}

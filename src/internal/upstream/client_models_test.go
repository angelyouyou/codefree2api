// client_models_test.go 用**真实抓包体**验证 E-03 的解析（R-19，2026-12-10）。
//
// 这里的样例不是猜的：它就是 `GET /api/acbackend/modelmgr/v1/clients/codefree-o/versions/1.9.0`
// 在真实云端、真实签名下的原样响应（只做了 JSON 紧凑化，字段一个没删）。
// 因此这些断言同时是"字段语义对不对"的证据：maxTokens=窗口、maxTotalTokens=窗口+输出、
// thinking 为 null 表示不支持思维链。

package upstream

import (
	"context"
	"net/http"
	"testing"
)

// realClientModelsPayload 是 2026-12-10 的真实响应体（5 个模型）。
const realClientModelsPayload = `{"data":[{"modelName":"GLM-5.3-TokenPlan","displayName":"GLM-5.3","protocols":["chat","responses"],"modelTags":[],"thinking":{"switchable":false,"efforts":[{"value":"low","label":"轻度"},{"value":"high","label":"中度"},{"value":"max","label":"高"}],"defaultEffort":"low"},"manufacturer":"deepseek","modelProvider":"glm","configFrom":"internal","maxTokens":184000,"modelType":"chat","maxOutputTokens":16000,"maxTotalTokens":200000,"accessMode":"UNIFIED"},{"modelName":"DeepSeek-V4.1-Flash-1017-TokenPlan","displayName":"DeepSeek-V4.1-Flash-1017","protocols":["chat"],"modelTags":["new"],"tagItems":[{"text":"new","color":"#7C3AED","backgroundOpacity":0.1}],"thinking":{"switchable":true,"efforts":[{"value":"low","label":"轻度"},{"value":"high","label":"中度"},{"value":"xhigh","label":"高"},{"value":"max","label":"极高"}],"defaultEffort":"low"},"manufacturer":"deepseek","modelProvider":"deepseek","configFrom":"internal","maxTokens":184000,"modelType":"multimodal","maxOutputTokens":16000,"maxTotalTokens":200000,"accessMode":"UNIFIED"},{"modelName":"Qwen3.8-27B-TokenPlan","displayName":"Qwen3.8-27B（多模态）","protocols":["chat"],"modelTags":[],"thinking":{"switchable":true,"efforts":[{"value":"low","label":"低"},{"value":"medium","label":"中"},{"value":"xhigh","label":"高"}],"defaultEffort":"low"},"manufacturer":"deepseek","modelProvider":"qwen","configFrom":"internal","maxTokens":184000,"modelType":"multimodal","maxOutputTokens":16000,"maxTotalTokens":200000,"accessMode":"UNIFIED"},{"modelName":"TeleXing4.0-29B-A4B","displayName":"TeleXing4.0-29B-A4B-Unlimited","protocols":["chat"],"modelTags":[],"manufacturer":"deepseek","modelProvider":"","configFrom":"internal","maxTokens":232000,"modelType":"chat","maxOutputTokens":24000,"maxTotalTokens":256000,"accessMode":"LEGACY"},{"modelName":"Xing4.1-Preview","displayName":"Xing4.1-Preview-Unlimited","protocols":["chat","responses"],"modelTags":[],"manufacturer":"deepseek","modelProvider":"","configFrom":"internal","maxTokens":917504,"modelType":"chat","maxOutputTokens":131072,"maxTotalTokens":1048576,"accessMode":"LEGACY"}],"optResult":0}`

// 真实体：5 个模型、字段映射逐项核对。
func TestParseClientModelsRealPayload(t *testing.T) {
	models, err := ParseClientModels([]byte(realClientModelsPayload))
	if err != nil {
		t.Fatalf("解析真实响应失败: %v", err)
	}
	if len(models) != 5 {
		t.Fatalf("应得 5 个模型，实际 %d: %+v", len(models), models)
	}
	// ctx 是**总**窗口（maxTotalTokens），in 是输入上限（maxTokens），out 是最大输出。
	// 上一版把 maxTokens 当 ctx 断言（184000/232000/917504），导致 /v1/models 的
	// context_window 比原版小一截、max_input_tokens 永远缺失，见 discover.go 的注释。
	want := []realPayloadWant{
		{"GLM-5.3-TokenPlan", "GLM-5.3", "glm", 200000, 184000, 16000, true, false},
		{"DeepSeek-V4.1-Flash-1017-TokenPlan", "DeepSeek-V4.1-Flash-1017", "deepseek", 200000, 184000, 16000, true, true},
		{"Qwen3.8-27B-TokenPlan", "Qwen3.8-27B（多模态）", "qwen", 200000, 184000, 16000, true, true},
		// modelProvider 为空（只有 manufacturer=deepseek）：映射退化到 manufacturer 而不是丢掉供应商。
		{"TeleXing4.0-29B-A4B", "TeleXing4.0-29B-A4B-Unlimited", "deepseek", 256000, 232000, 24000, false, false},
		{"Xing4.1-Preview", "Xing4.1-Preview-Unlimited", "deepseek", 1048576, 917504, 131072, false, false},
	}
	for i, w := range want {
		assertRealPayloadModel(t, i, models[i], w)
	}
}

// realPayloadWant 是真实响应里每个模型要核对的字段集合。
type realPayloadWant struct {
	id       string
	name     string
	provider string
	ctx      int
	in       int
	out      int
	reason   bool
	image    bool
}

// assertRealPayloadModel 逐字段核对一个真实响应模型；字段分开断言，
// 保留原有期望值且不把七个判断压进一个 || 链。
func assertRealPayloadModel(t *testing.T, index int, got DiscoveredModel, want realPayloadWant) {
	t.Helper()
	if got.ID != want.id {
		t.Errorf("第 %d 个模型 ID 应为 %q，实际 %q", index, want.id, got.ID)
	}
	if got.Name != want.name {
		t.Errorf("第 %d 个模型展示名应为 %q，实际 %q", index, want.name, got.Name)
	}
	if got.Provider != want.provider {
		t.Errorf("第 %d 个模型供应商应为 %q，实际 %q", index, want.provider, got.Provider)
	}
	if got.ContextWindow != want.ctx {
		t.Errorf("第 %d 个模型总窗口应为 %d，实际 %d", index, want.ctx, got.ContextWindow)
	}
	if got.MaxInputTokens != want.in {
		t.Errorf("第 %d 个模型输入上限应为 %d，实际 %d", index, want.in, got.MaxInputTokens)
	}
	if got.MaxOutputTokens != want.out {
		t.Errorf("第 %d 个模型最大输出应为 %d，实际 %d", index, want.out, got.MaxOutputTokens)
	}
	if got.Reasoning != want.reason {
		t.Errorf("第 %d 个模型 Reasoning 应为 %t，实际 %t", index, want.reason, got.Reasoning)
	}
	if got.Image != want.image {
		t.Errorf("第 %d 个模型 Image 应为 %t，实际 %t", index, want.image, got.Image)
	}
}

// 真实体里所有模型都声明了 chat，因此 Tools 全为 true。
//
// 这条以前断言的是**相反**的结论（protocols 没写 tools 就不许报 true）。翻案的依据是实测：
// 带 tools 参数请求 5 个模型都回 200，DeepSeek/GLM/Qwen/Xing 直接返回 tool_calls，
// 原版 `/v1/models` 对 5 个模型也全报 tools=true。照旧规则会让客户端把工具面板整个关掉。
func TestParseClientModelsRealPayloadToolsSupported(t *testing.T) {
	models, err := ParseClientModels([]byte(realClientModelsPayload))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range models {
		if !m.Tools {
			t.Errorf("%s 支持 chat 协议（实测接受 tools 参数），应标成支持工具调用", m.ID)
		}
	}
}

// 空 data（E-02 的真实形状就是空数组）→ ErrNoModels，调用方据此保留现有目录。
func TestParseClientModelsEmpty(t *testing.T) {
	for _, raw := range []string{``, `null`, `{"providers":[],"optResult":0}`, `{"data":[],"optResult":0}`, `{"data":null}`} {
		if _, err := ParseClientModels([]byte(raw)); err != ErrNoModels {
			t.Errorf("%q 应返回 ErrNoModels，实际 %v", raw, err)
		}
	}
}

// 顶层裸数组与 result 包裹也要接受（上游换包装不能让目录功能失效）。
func TestParseClientModelsTolerantWrappers(t *testing.T) {
	bare := `[{"modelName":"m-1","maxTokens":1000,"maxOutputTokens":10},{"modelName":"m-2"}]`
	models, err := ParseClientModels([]byte(bare))
	if err != nil || len(models) != 2 {
		t.Fatalf("裸数组解析失败: %v %+v", err, models)
	}
	// 只有 maxTokens/maxOutputTokens 时：总窗口 = 两者相加，输入上限 = maxTokens。
	if models[0].ContextWindow != 1010 || models[0].MaxInputTokens != 1000 || models[0].MaxOutputTokens != 10 {
		t.Errorf("裸数组字段丢失: %+v", models[0])
	}

	wrapped := `{"result":{"data":[{"modelName":"m-3"}]}}`
	models, err = ParseClientModels([]byte(wrapped))
	if err != nil || len(models) != 1 || models[0].ID != "m-3" {
		t.Fatalf("result 包裹解析失败: %v %+v", err, models)
	}
}

// 同 ID 重复只保留一条；空 modelName 直接丢弃（不生成空 ID 的幽灵模型）。
func TestParseClientModelsDedupeAndSkipEmpty(t *testing.T) {
	raw := `{"data":[{"modelName":"a","displayName":"A"},{"modelName":"a","displayName":"A2"},{"displayName":"孤儿"}]}`
	models, err := ParseClientModels([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].Name != "A" {
		t.Fatalf("去重/跳过空 ID 不符: %+v", models)
	}
}

// maxTokens 缺失时，输入上限用 maxTotalTokens-maxOutputTokens 兜底；总窗口仍是 maxTotalTokens。
func TestParseClientModelsContextFallback(t *testing.T) {
	raw := `{"data":[{"modelName":"m","maxTotalTokens":200000,"maxOutputTokens":16000}]}`
	models, err := ParseClientModels([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if models[0].ContextWindow != 200000 {
		t.Errorf("总窗口应取 maxTotalTokens=200000，实际 %d", models[0].ContextWindow)
	}
	if models[0].MaxInputTokens != 184000 {
		t.Errorf("输入上限应回退到 200000-16000=184000，实际 %d", models[0].MaxInputTokens)
	}
}

// FetchClientModels：路径拼对、缺版本号明确报错。
func TestFetchClientModelsHTTP(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(realClientModelsPayload))
	})
	c := newClient(t, srv.URL, nil)
	models, err := c.FetchClientModels(context.Background())
	if err != nil {
		t.Fatalf("拉取失败: %v", err)
	}
	if len(models) != 5 {
		t.Fatalf("应得 5 个模型，实际 %d", len(models))
	}
	if want := PathClientVersions + "9.9.9"; (*seen)[0].Path != want {
		t.Fatalf("路径应为 %s，实际 %s", want, (*seen)[0].Path)
	}

	noVer := newClient(t, srv.URL, func(o *Options) { o.ClientVersion = "" })
	if _, err := noVer.FetchClientModels(context.Background()); err == nil {
		t.Fatal("缺版本号应报错，而不是请求 …/versions/")
	}
}

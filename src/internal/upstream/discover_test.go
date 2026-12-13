// discover_test.go 用"几种可能的真实包装"喂 ParseProviders，确认容错解析不会崩、不会丢字段。
//
// 注意：这些样例是**推测的**形状（E-02 响应未实测，§5.1 E-02 备注）。测试的价值不在于
// "猜对了上游"，而在于"无论上游给哪一种，我们都不会 panic、不会静默返回空"。

package upstream

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// 形状 A：{data:[{id, models:[{model, context_length}]}]}
func TestParseProvidersNestedData(t *testing.T) {
	raw := []byte(`{"data":[{"id":"p1","name":"供应商1","models":[
		{"model":"deepseek-v4","name":"DeepSeek V4","context_length":128000,"max_tokens":8192,
		 "capabilities":{"reasoning":true,"tools":true}},
		{"id":"glm-5","context_length":200000}
	]}]}`)
	models, err := ParseProviders(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("应得 2 个模型，实际 %d: %+v", len(models), models)
	}
	assertNestedDataModel(t, models[0])
	if models[1].ID != "glm-5" {
		t.Errorf("第二项 ID 应为 glm-5，实际 %q", models[1].ID)
	}
	if models[1].ContextWindow != 200000 {
		t.Errorf("第二项窗口应为 200000，实际 %d", models[1].ContextWindow)
	}
}

// assertNestedDataModel 逐字段核对形状 A 首个模型的标识、窗口与能力位。
// 每个字段单独断言，既保留原有期望值，也避免一个长 || 表达式把复杂度顶高。
func assertNestedDataModel(t *testing.T, got DiscoveredModel) {
	t.Helper()
	if got.ID != "deepseek-v4" {
		t.Errorf("模型 ID 应为 deepseek-v4，实际 %q", got.ID)
	}
	if got.Name != "DeepSeek V4" {
		t.Errorf("模型展示名应为 DeepSeek V4，实际 %q", got.Name)
	}
	if got.ContextWindow != 128000 {
		t.Errorf("上下文窗口应为 128000，实际 %d", got.ContextWindow)
	}
	if got.MaxOutputTokens != 8192 {
		t.Errorf("最大输出应为 8192，实际 %d", got.MaxOutputTokens)
	}
	if !got.Reasoning {
		t.Errorf("capabilities.reasoning 应被识别: %+v", got)
	}
	if !got.Tools {
		t.Errorf("capabilities.tools 应被识别: %+v", got)
	}
	if got.Provider != "p1" {
		t.Errorf("供应商应为 p1，实际 %q", got.Provider)
	}
}

// 形状 B：{providers:[{code, modelList:["id-only"]}]} —— 纯字符串模型条目也要接受。
func TestParseProvidersStringModels(t *testing.T) {
	raw := []byte(`{"providers":[{"code":"srd","modelList":["deepseek-v4","glm-5"]}]}`)
	models, err := ParseProviders(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(models) != 2 || models[0].ID != "deepseek-v4" || models[0].Provider != "srd" {
		t.Fatalf("结果不符: %+v", models)
	}
	if models[0].Name != models[0].ID {
		t.Errorf("缺展示名时应回填 ID，实际 %q", models[0].Name)
	}
}

// 形状 C：顶层裸模型数组。
func TestParseProvidersBareArray(t *testing.T) {
	raw := []byte(`[{"model":"m1","display_name":"模型一"},{"id":"m2"}]`)
	models, err := ParseProviders(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(models) != 2 || models[0].Name != "模型一" || models[1].ID != "m2" {
		t.Fatalf("结果不符: %+v", models)
	}
}

// 形状 D：{result:{items:[{models:[…]}]}} —— 常见于统一响应包装。
func TestParseProvidersResultEnvelope(t *testing.T) {
	raw := []byte(`{"code":0,"result":{"items":[{"provider_id":"px","models":[{"model":"m3"}]}]}}`)
	models, err := ParseProviders(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(models) != 1 || models[0].ID != "m3" || models[0].Provider != "px" {
		t.Fatalf("结果不符: %+v", models)
	}
}

// 形状 E：顶层直接给 models 数组。
func TestParseProvidersTopLevelModels(t *testing.T) {
	raw := []byte(`{"models":[{"model":"m4","supports_tools":true}]}`)
	models, err := ParseProviders(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(models) != 1 || !models[0].Tools {
		t.Fatalf("supports_tools 应被识别: %+v", models)
	}
}

// 同一模型挂在两个供应商下：去重且合并能力位。
func TestParseProvidersDedupe(t *testing.T) {
	raw := []byte(`{"providers":[
		{"id":"a","models":[{"model":"dup","capabilities":{"tools":true}}]},
		{"id":"b","models":[{"model":"DUP","context_length":32000,"capabilities":{"reasoning":true}}]}
	]}`)
	models, err := ParseProviders(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(models) != 1 {
		t.Fatalf("应去重为 1 个，实际 %d: %+v", len(models), models)
	}
	m := models[0]
	if m.Provider != "a" {
		t.Errorf("应保留首次出现的 provider，实际 %q", m.Provider)
	}
	if !m.Tools || !m.Reasoning || m.ContextWindow != 32000 {
		t.Errorf("合并后能力/窗口不全: %+v", m)
	}
}

// 无法识别的形状：明确报 ErrNoModels，让调用方回退兜底表。
func TestParseProvidersUnrecognized(t *testing.T) {
	for _, raw := range []string{``, `null`, `{}`, `{"foo":"bar"}`, `[]`, `"just a string"`, `{"data":[]}`} {
		if _, err := ParseProviders([]byte(raw)); !errors.Is(err, ErrNoModels) {
			t.Errorf("%q 应为 ErrNoModels，实际 %v", raw, err)
		}
	}
}

// 空 ID 的条目要被丢弃，而不是产生一个空模型名（会让上游 400）。
func TestParseProvidersSkipsEmptyIDs(t *testing.T) {
	raw := []byte(`{"data":[{"models":[{"name":""},{"model":""},{"model":"ok"}]}]}`)
	models, err := ParseProviders(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(models) != 1 || models[0].ID != "ok" {
		t.Fatalf("应只保留有效条目: %+v", models)
	}
}

// FetchProviders 走完整 HTTP 链路（签名 + 解析）。
func TestFetchProvidersHTTP(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"p1","models":[{"model":"m1","context_length":64000}]}]}`))
	})
	c := newClient(t, srv.URL, nil)
	models, err := c.FetchProviders(context.Background())
	if err != nil {
		t.Fatalf("FetchProviders 失败: %v", err)
	}
	if len(models) != 1 || models[0].ID != "m1" {
		t.Fatalf("结果不符: %+v", models)
	}
	if (*seen)[0].Path != PathProviders {
		t.Errorf("路径应为 %s，实际 %s", PathProviders, (*seen)[0].Path)
	}
}

// 上游 500 时错误信息要能指到"目录不可用"，便于上层回退。
func TestFetchProvidersUpstreamError(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	})
	c := newClient(t, srv.URL, nil)
	_, err := c.FetchProviders(context.Background())
	if err == nil || !contains(err.Error(), "拉取模型供应商目录失败") {
		t.Fatalf("错误应标明目录拉取失败: %v", err)
	}
}

// E-03 探测：命中 2xx 即成功；版本为空时明确报错而不是请求 …/versions/。
func TestFetchClientVersion(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{}`))
	})
	c := newClient(t, srv.URL, nil)
	if err := c.FetchClientVersion(context.Background()); err != nil {
		t.Fatalf("探测应成功: %v", err)
	}
	if want := PathClientVersions + "9.9.9"; (*seen)[0].Path != want {
		t.Fatalf("路径应为 %s，实际 %s", want, (*seen)[0].Path)
	}

	noVer := newClient(t, srv.URL, func(o *Options) { o.ClientVersion = "" })
	if err := noVer.FetchClientVersion(context.Background()); err == nil {
		t.Fatal("缺版本号应报错")
	}
}

// contains 是 strings.Contains 的薄封装，避免为一行断言引入 import。
func contains(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

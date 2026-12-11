// discover.go 负责拉取上游模型目录（§5.1 E-02/E-03）。
//
// 2026-12-10 实测结论（R-19，真实云端、真实签名）：
//
//	E-02 `/modelproviders/v1/providers` → 200 `{"providers":[],"optResult":0}`（**空列表**，
//	     没有供应商，因此也拿不到模型）；
//	E-03 `/modelmgr/v1/clients/codefree-o/versions/<version>` → 200
//	     `{"data":[{modelName,displayName,protocols,thinking,maxTokens,maxOutputTokens,…}],"optResult":0}`，
//	     这才是**模型目录的真实来源**（实测 5 个模型）。
//
// 所以主路径是 E-03，E-02 作为兜底；两者都解析不出时返回错误，由调用方回退内置兜底表。
// 解析仍然"容错"：接受裸数组 / {data:[]} / {providers:[]} / {result:{…}} 几种包装，
// 解析不出的字段退化为零值——上游换个包装不该让网关起不来。
package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// DiscoveredModel 是从上游发现的单个模型。
type DiscoveredModel struct {
	// ID 是模型标识（用于请求体 `model` 字段）。
	ID string
	// Name 是展示名（上游没给就与 ID 相同）。
	Name string
	// Provider 是供应商标识（E-03 的 `modelProvider`，缺失时退到 `manufacturer`）。
	Provider string
	// ContextWindow 是**总**上下文窗口（输入 + 输出），单位 token；0 表示上游未提供。
	ContextWindow int
	// MaxInputTokens 是输入上限，0 表示上游未提供。
	MaxInputTokens int
	// MaxOutputTokens 是最大输出，0 表示上游未提供。
	MaxOutputTokens int
	// Reasoning 报告是否支持思维链。
	Reasoning bool
	// Tools 报告是否支持工具调用。
	Tools bool
}

// ErrNoModels 表示上游连通但没解析出任何模型。
var ErrNoModels = errors.New("上游未返回可识别的模型列表")

// clientModelEntry 是 E-03 `data[]` 的真实字段形状（2026-12-10 实测）。
//
// 全字段都在真实响应里出现过，但解析时仍然允许缺失：
// 上游随时可能加/减字段，少一个不该让整条目录失效。
type clientModelEntry struct {
	ModelName       string   `json:"modelName"`
	DisplayName     string   `json:"displayName"`
	Protocols       []string `json:"protocols"`
	ModelType       string   `json:"modelType"`
	ModelProvider   string   `json:"modelProvider"`
	Manufacturer    string   `json:"manufacturer"`
	MaxTokens       int      `json:"maxTokens"`
	MaxOutputTokens int      `json:"maxOutputTokens"`
	MaxTotalTokens  int      `json:"maxTotalTokens"`
	// Thinking 为空（JSON `null`）表示该模型不支持思维链。
	Thinking *struct {
		Switchable bool `json:"switchable"`
		Efforts    []struct {
			Value string `json:"value"`
			Label string `json:"label"`
		} `json:"efforts"`
	} `json:"thinking"`
}

// clientVersionsPayload 是 E-03 的响应包装（实测 `{"data":[…],"optResult":0}`）。
type clientVersionsPayload struct {
	Data []clientModelEntry `json:"data"`
	// Result 覆盖少数网关会在外面再包一层的形态。
	Result struct {
		Data []clientModelEntry `json:"data"`
	} `json:"result"`
}

// FetchClientModels 拉取 E-03 客户端版本端点并解析出模型目录（主路径）。
func (c *Client) FetchClientModels(ctx context.Context) ([]DiscoveredModel, error) {
	if strings.TrimSpace(c.clientVersion) == "" {
		return nil, errors.New("未配置 client_version，无法拉取模型目录")
	}
	var raw json.RawMessage
	if err := c.DoJSON(ctx, Request{Method: "GET", Path: PathClientVersions + c.clientVersion}, &raw); err != nil {
		return nil, fmt.Errorf("拉取客户端模型目录失败：%w", err)
	}
	return ParseClientModels(raw)
}

// ParseClientModels 解析 E-03 的响应体。导出以便用真实抓包样例测试。
func ParseClientModels(raw []byte) ([]DiscoveredModel, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, ErrNoModels
	}
	var payload clientVersionsPayload
	entries := []clientModelEntry(nil)
	if err := json.Unmarshal(raw, &payload); err == nil {
		entries = append(entries, payload.Data...)
		entries = append(entries, payload.Result.Data...)
	}
	if len(entries) == 0 {
		// 顶层裸数组也接受（不同客户端版本见过这种形状）。
		var bare []clientModelEntry
		if err := json.Unmarshal(raw, &bare); err == nil {
			entries = bare
		}
	}
	models := make([]DiscoveredModel, 0, len(entries))
	for _, e := range entries {
		if dm, ok := e.toDiscovered(); ok {
			models = append(models, dm)
		}
	}
	if len(models) == 0 {
		return nil, ErrNoModels
	}
	return dedupeModels(models), nil
}

// toDiscovered 把 E-03 条目映射成 DiscoveredModel。
//
// 字段语义按实测对齐（2026-12-10 复核）：`maxTokens` 是**输入**窗口（184000），
// `maxTotalTokens` 是总窗口（200000 = 184000 + 16000），`maxOutputTokens` 是最大输出。
// 原版的 `/v1/models` 也是这么摆的：`context_window`=200000、`max_input_tokens`=184000。
// 上一版把 184000 直接当 `context_window` 输出，客户端会按 184000 做预算（比真实上限少 16000），
// 且 `max_input_tokens` 一直是缺的——两个字段一起改正。
func (e clientModelEntry) toDiscovered() (DiscoveredModel, bool) {
	id := strings.TrimSpace(e.ModelName)
	if id == "" {
		return DiscoveredModel{}, false
	}
	out := DiscoveredModel{
		ID:       id,
		Name:     firstNonEmpty(e.DisplayName, id),
		Provider: firstNonEmpty(e.ModelProvider, e.Manufacturer),
		// 总窗口优先取 maxTotalTokens，缺失时用"输入+输出"拼出来；
		// 输入上限优先取 maxTokens，缺失时用"总窗口-输出"倒推。
		ContextWindow:   firstPositive(e.MaxTotalTokens, e.MaxTokens+e.MaxOutputTokens),
		MaxInputTokens:  firstPositive(e.MaxTokens, e.MaxTotalTokens-e.MaxOutputTokens),
		MaxOutputTokens: firstPositive(e.MaxOutputTokens),
	}
	// thinking 非 null 即视为"支持思维链"；switchable 只影响客户端能不能关它。
	if e.Thinking != nil {
		out.Reasoning = e.Thinking.Switchable || len(e.Thinking.Efforts) > 0
	}
	// 工具调用：实测 5 个模型带 tools 参数都回 200（DeepSeek/GLM/Qwen/Xing 直接返回 tool_calls，
	// TeleXing 选择用文字回答但请求本身被接受），原版 `/v1/models` 对 5 个模型也都报 tools=true。
	// 所以判据是"支持 chat 协议即支持工具调用"，而不是等上游在 protocols 里写 tools
	//（上游从不写，照旧规则会让所有模型都报 tools=false，客户端据此把工具面板关掉）。
	for _, p := range e.Protocols {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "chat", "tools", "function_call":
			out.Tools = true
		}
	}
	return out, true
}

// providersPayload 覆盖 E-02 可能的几种包装。
type providersPayload struct {
	Data      []providerEntry `json:"data"`
	Providers []providerEntry `json:"providers"`
	Items     []providerEntry `json:"items"`
	Models    []any           `json:"models"`
	Result    struct {
		Data      []providerEntry `json:"data"`
		Providers []providerEntry `json:"providers"`
		Items     []providerEntry `json:"items"`
		Models    []any           `json:"models"`
	} `json:"result"`
}

// providerEntry 是一个供应商；模型可能挂在 `models` 或 `modelList` 下。
type providerEntry struct {
	ID         string `json:"id"`
	Code       string `json:"code"`
	Name       string `json:"name"`
	ProviderID string `json:"provider_id"`
	Models     []any  `json:"models"`
	ModelList  []any  `json:"modelList"`
}

// modelEntry 是模型条目的宽松表示（对象形态）。
type modelEntry struct {
	ID              string `json:"id"`
	Model           string `json:"model"`
	Name            string `json:"name"`
	DisplayName     string `json:"display_name"`
	ContextWindow   int    `json:"context_window"`
	ContextLength   int    `json:"context_length"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	MaxTokens       int    `json:"max_tokens"`
	Capabilities    struct {
		Reasoning *bool `json:"reasoning"`
		Tools     *bool `json:"tools"`
	} `json:"capabilities"`
	SupportsReasoning *bool `json:"supports_reasoning"`
	SupportsTools     *bool `json:"supports_tools"`
}

// FetchProviders 拉取 E-02 供应商目录并摊平成模型列表。
func (c *Client) FetchProviders(ctx context.Context) ([]DiscoveredModel, error) {
	var raw json.RawMessage
	if err := c.DoJSON(ctx, Request{Method: "GET", Path: PathProviders}, &raw); err != nil {
		return nil, fmt.Errorf("拉取模型供应商目录失败：%w", err)
	}
	return ParseProviders(raw)
}

// ParseProviders 解析 E-02 的响应体。导出以便用固定样例测试（不必起 HTTP 服务）。
func ParseProviders(raw []byte) ([]DiscoveredModel, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, ErrNoModels
	}

	var payload providersPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		// 也可能是顶层裸数组（供应商数组或模型数组），下面继续尝试。
		payload = providersPayload{}
	}

	models := make([]DiscoveredModel, 0, 8)

	// ① 供应商条目里挂模型。
	for _, p := range payload.entries() {
		providerID := firstNonEmpty(p.ID, p.Code, p.ProviderID, p.Name)
		for _, m := range append(append([]any{}, p.Models...), p.ModelList...) {
			if dm, ok := decodeModelEntry(m, providerID); ok {
				models = append(models, dm)
			}
		}
	}
	// ② 顶层/结果里直接给模型数组。
	for _, m := range append(append([]any{}, payload.Models...), payload.Result.Models...) {
		if dm, ok := decodeModelEntry(m, ""); ok {
			models = append(models, dm)
		}
	}
	if len(models) > 0 {
		return dedupeModels(models), nil
	}

	// ③ 顶层裸数组：先按供应商数组试，再按模型数组试。
	var providers []providerEntry
	if err := json.Unmarshal(raw, &providers); err == nil && len(providers) > 0 {
		for _, p := range providers {
			providerID := firstNonEmpty(p.ID, p.Code, p.ProviderID, p.Name)
			for _, m := range append(append([]any{}, p.Models...), p.ModelList...) {
				if dm, ok := decodeModelEntry(m, providerID); ok {
					models = append(models, dm)
				}
			}
		}
		if len(models) > 0 {
			return dedupeModels(models), nil
		}
	}

	var entries []any
	if err := json.Unmarshal(raw, &entries); err == nil {
		for _, m := range entries {
			if dm, ok := decodeModelEntry(m, ""); ok {
				models = append(models, dm)
			}
		}
	}
	if len(models) == 0 {
		return nil, ErrNoModels
	}
	return dedupeModels(models), nil
}

// entries 汇总所有可能的供应商容器字段。
func (p providersPayload) entries() []providerEntry {
	out := make([]providerEntry, 0, len(p.Data)+len(p.Providers)+len(p.Items)+
		len(p.Result.Data)+len(p.Result.Providers)+len(p.Result.Items))
	out = append(out, p.Data...)
	out = append(out, p.Providers...)
	out = append(out, p.Items...)
	out = append(out, p.Result.Data...)
	out = append(out, p.Result.Providers...)
	out = append(out, p.Result.Items...)
	return out
}

// decodeModelEntry 把宽松的模型条目转成 DiscoveredModel。
//
// 纯字符串条目（`["deepseek-v4"]`）也算合法：有些目录接口只给 ID 列表。
func decodeModelEntry(v any, providerID string) (DiscoveredModel, bool) {
	switch t := v.(type) {
	case string:
		id := strings.TrimSpace(t)
		if id == "" {
			return DiscoveredModel{}, false
		}
		return DiscoveredModel{ID: id, Name: id, Provider: providerID}, true
	case map[string]any:
		raw, err := json.Marshal(t)
		if err != nil {
			return DiscoveredModel{}, false
		}
		var entry modelEntry
		if err := json.Unmarshal(raw, &entry); err != nil {
			return DiscoveredModel{}, false
		}
		id := firstNonEmpty(entry.Model, entry.ID, entry.Name)
		if id == "" {
			return DiscoveredModel{}, false
		}
		out := DiscoveredModel{
			ID:              id,
			Name:            firstNonEmpty(entry.DisplayName, entry.Name, id),
			Provider:        providerID,
			ContextWindow:   firstPositive(entry.ContextLength, entry.ContextWindow),
			MaxOutputTokens: firstPositive(entry.MaxTokens, entry.MaxOutputTokens),
		}
		if entry.Capabilities.Reasoning != nil {
			out.Reasoning = *entry.Capabilities.Reasoning
		} else if entry.SupportsReasoning != nil {
			out.Reasoning = *entry.SupportsReasoning
		}
		if entry.Capabilities.Tools != nil {
			out.Tools = *entry.Capabilities.Tools
		} else if entry.SupportsTools != nil {
			out.Tools = *entry.SupportsTools
		}
		return out, true
	default:
		return DiscoveredModel{}, false
	}
}

// dedupeModels 按 ID 去重并保持首次出现顺序（同一模型可能挂在多个供应商下）。
func dedupeModels(in []DiscoveredModel) []DiscoveredModel {
	seen := make(map[string]int, len(in))
	out := make([]DiscoveredModel, 0, len(in))
	for _, m := range in {
		key := strings.ToLower(m.ID)
		if idx, ok := seen[key]; ok {
			if out[idx].ContextWindow == 0 {
				out[idx].ContextWindow = m.ContextWindow
			}
			if out[idx].MaxOutputTokens == 0 {
				out[idx].MaxOutputTokens = m.MaxOutputTokens
			}
			out[idx].Reasoning = out[idx].Reasoning || m.Reasoning
			out[idx].Tools = out[idx].Tools || m.Tools
			continue
		}
		seen[key] = len(out)
		out = append(out, m)
	}
	return out
}

// FetchClientVersion 调用 E-03（客户端版本/模型管理）。
//
// 路径末段是版本号，所以这里只做**连通性探测**：拿到 2xx 说明版本号被接受。
// 响应体结构未实测，不解析模型——避免把猜测写进生产路径。
func (c *Client) FetchClientVersion(ctx context.Context) error {
	if c.clientVersion == "" {
		return errors.New("未配置 client_version，无法探测 E-03")
	}
	resp, err := c.Do(ctx, Request{Method: "GET", Path: PathClientVersions + c.clientVersion})
	if err != nil {
		return fmt.Errorf("探测客户端版本端点失败：%w", err)
	}
	_ = resp.Body.Close()
	return nil
}

// firstNonEmpty 返回第一个非空（去空白后）字符串。
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// firstPositive 返回第一个正数（0 视为"未提供"）。
func firstPositive(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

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
	// Image 报告是否支持图片输入（E-03 的 `modelType == "multimodal"`）。
	Image bool
}

// ErrNoModels 表示上游连通但没解析出任何模型。
var ErrNoModels = errors.New("上游未返回可识别的模型列表")

// 模型协议名（小写后比较）。
//
// 上游从不把 tools 写进 protocols（见 toDiscovered 的说明），所以这三个值就是
// "该模型可当 chat 用"的全部判据；散在 switch 里容易漏改其中一个。
const (
	protocolChat         = "chat"
	protocolTools        = "tools"
	protocolFunctionCall = "function_call"
)

// modelTypeMultimodal 是 E-03 条目里"多模态（可接图片输入）"的 modelType 取值。
//
// 上游用 modelType 区分纯文本（chat）与多模态（multimodal）：DeepSeek-V4.1-Flash-1017
// 与 Qwen3.8-27B 的 modelType 都是 multimodal。早先解析时把这个字段读进来却没有使用，
// 于是 `/v1/models` 与控制台一律报 image=false，多模态模型在客户端里被当成纯文本。
const modelTypeMultimodal = "multimodal"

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
	if isEmptyModelPayload(raw) {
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
	// thinking 非 null 即视为"支持思维链"；上游 LEGACY 模式下（如 TeleXing4.0-29B-A4B / Xing4.1-Preview）
	// 省略 thinking 字段，按已知模型家族兜底标记为支持推理。
	if e.Thinking != nil {
		out.Reasoning = e.Thinking.Switchable || len(e.Thinking.Efforts) > 0
	} else {
		out.Reasoning = isKnownReasoningModel(id)
	}
	// 工具调用：实测 5 个模型带 tools 参数都回 200（DeepSeek/GLM/Qwen/Xing 直接返回 tool_calls，
	// TeleXing 选择用文字回答但请求本身被接受），原版 `/v1/models` 对 5 个模型也都报 tools=true。
	// 所以判据是"支持 chat 协议即支持工具调用"，而不是等上游在 protocols 里写 tools
	//（上游从不写，照旧规则会让所有模型都报 tools=false，客户端据此把工具面板关掉）。
	for _, p := range e.Protocols {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case protocolChat, protocolTools, protocolFunctionCall:
			out.Tools = true
		}
	}
	// 多模态：modelType 是唯一判据（protocols 不区分文本/图片）。
	out.Image = strings.EqualFold(strings.TrimSpace(e.ModelType), modelTypeMultimodal)
	return out, true
}

// isKnownReasoningModel 兜底识别上游 E-03 未下发 thinking 字段但实测支持推理的模型家族。
func isKnownReasoningModel(id string) bool {
	return strings.HasPrefix(id, "TeleXing") || strings.HasPrefix(id, "Xing")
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
	if isEmptyModelPayload(raw) {
		return nil, ErrNoModels
	}

	// ① + ② 标准包装：供应商条目挂模型，或顶层/result 里直接给模型数组。
	// 先试包装形态；解析失败时 payload 退化为零值，下面继续按裸数组尝试。
	if models := modelsFromPayload(parseProvidersPayload(raw)); len(models) > 0 {
		return dedupeModels(models), nil
	}

	// ③ 顶层裸数组：先按供应商数组试。
	if models := modelsFromProviders(decodeProviderArray(raw)); len(models) > 0 {
		return dedupeModels(models), nil
	}

	// ④ 再按模型数组试（纯字符串或对象都可以）。
	models := modelsFromAny(decodeAnyArray(raw), "")
	if len(models) == 0 {
		return nil, ErrNoModels
	}
	return dedupeModels(models), nil
}

// isEmptyModelPayload 报告响应体是否为空/JSON null；这两种都算"没有目录"。
func isEmptyModelPayload(raw []byte) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed == "" || trimmed == "null"
}

// parseProvidersPayload 解析标准包装；解析失败时返回零值，让调用方继续尝试裸数组。
//
// 不把错误往上抛是 E-02 的容错约定：上游换个包装不应该让网关起不来。
func parseProvidersPayload(raw []byte) providersPayload {
	var payload providersPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return providersPayload{}
	}
	return payload
}

// modelsFromPayload 汇总标准包装里所有可能的模型来源，保持"供应商在前、散装在后"的原顺序。
func modelsFromPayload(p providersPayload) []DiscoveredModel {
	models := modelsFromProviders(p.entries())
	models = append(models, modelsFromAny(p.Models, "")...)
	models = append(models, modelsFromAny(p.Result.Models, "")...)
	return models
}

// modelsFromProviders 把供应商数组摊平成模型列表。
func modelsFromProviders(providers []providerEntry) []DiscoveredModel {
	var models []DiscoveredModel
	for _, p := range providers {
		models = append(models, modelsFromProvider(p)...)
	}
	return models
}

// modelsFromProvider 解析一个供应商；模型可能挂在 `models` 或 `modelList` 下，两个都收。
func modelsFromProvider(p providerEntry) []DiscoveredModel {
	providerID := firstNonEmpty(p.ID, p.Code, p.ProviderID, p.Name)
	entries := make([]any, 0, len(p.Models)+len(p.ModelList))
	entries = append(entries, p.Models...)
	entries = append(entries, p.ModelList...)
	return modelsFromAny(entries, providerID)
}

// modelsFromAny 逐条解析宽松模型条目；解析不出的条目直接跳过而不是让整批失败。
func modelsFromAny(entries []any, providerID string) []DiscoveredModel {
	models := make([]DiscoveredModel, 0, len(entries))
	for _, m := range entries {
		if dm, ok := decodeModelEntry(m, providerID); ok {
			models = append(models, dm)
		}
	}
	return models
}

// decodeProviderArray 尝试把顶层裸数组解析成供应商数组；失败返回 nil。
func decodeProviderArray(raw []byte) []providerEntry {
	var providers []providerEntry
	if err := json.Unmarshal(raw, &providers); err != nil {
		return nil
	}
	return providers
}

// decodeAnyArray 尝试把顶层裸数组解析成任意模型条目数组；失败返回 nil。
func decodeAnyArray(raw []byte) []any {
	var entries []any
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil
	}
	return entries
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
		return decodeStringModel(t, providerID)
	case map[string]any:
		return decodeObjectModel(t, providerID)
	default:
		return DiscoveredModel{}, false
	}
}

// decodeStringModel 处理"目录只给 ID 列表"的形态：ID 同时充当展示名。
func decodeStringModel(s, providerID string) (DiscoveredModel, bool) {
	id := strings.TrimSpace(s)
	if id == "" {
		return DiscoveredModel{}, false
	}
	return DiscoveredModel{ID: id, Name: id, Provider: providerID}, true
}

// decodeObjectModel 处理对象形态。
//
// 借道 json.Marshal → json.Unmarshal 而不是手写字段映射：条目来自 `[]any`，
// 直接转成结构体能复用 modelEntry 的 json tag 与零值语义，也避免每个字段都判一次类型。
func decodeObjectModel(obj map[string]any, providerID string) (DiscoveredModel, bool) {
	raw, err := json.Marshal(obj)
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
	return DiscoveredModel{
		ID:              id,
		Name:            firstNonEmpty(entry.DisplayName, entry.Name, id),
		Provider:        providerID,
		ContextWindow:   firstPositive(entry.ContextLength, entry.ContextWindow),
		MaxOutputTokens: firstPositive(entry.MaxTokens, entry.MaxOutputTokens),
		Reasoning:       firstOptionalBool(entry.Capabilities.Reasoning, entry.SupportsReasoning),
		Tools:           firstOptionalBool(entry.Capabilities.Tools, entry.SupportsTools),
	}, true
}

// firstOptionalBool 取第一个显式给出的布尔值；都没给时按 false。
//
// 必须区分"指针为 nil（上游未提供）"与"指针指向 false（上游明确说不支持）"，
// 所以不能把两个字段直接 OR 起来。
func firstOptionalBool(preferred, fallback *bool) bool {
	if preferred != nil {
		return *preferred
	}
	if fallback != nil {
		return *fallback
	}
	return false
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

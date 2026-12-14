// anthropic.go 实现 Anthropic Messages 兼容面（§6.3）：
//
//	POST /v1/messages
//	POST /v1/messages/count_tokens
//
// 转换策略：**Anthropic 入参 → OpenAI Chat 规范 → 上游**，响应再转回 Anthropic 形状。
// 不直接拿 Anthropic 结构打上游，是因为上游只认 chat completions，
// 中间多一层规范格式让 Responses/Messages 两条入口共用同一套上游调用与错误处理。
//
// 流式状态机（§6.3）：
//
//	message_start → content_block_start(thinking|text|tool_use)
//	              → content_block_delta(...) → content_block_stop
//	              → message_delta{stop_reason, usage} → message_stop
//
// 每个 content block 必须**成对**出现 start/stop：Anthropic SDK 用 index 组装内容，
// 少一个 stop 就会让客户端一直等（表现为"回复中途卡住"）。

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// anthropicVersion 是回应 `anthropic-version` 头的默认值。
//
// Anthropic 要求客户端声明版本；缺省时回填一个已知值，避免客户端因为
// 响应头里没有版本而拒绝解析。
const anthropicVersion = "2023-06-01"

// anthropicRequest 是 `/v1/messages` 的入参。
type anthropicRequest struct {
	// Model 是模型名（可能带别名/大小写差异）。
	Model string `json:"model"`
	// MaxTokens 是必填上限（Anthropic 协议要求）。
	MaxTokens int `json:"max_tokens"`
	// System 是顶层系统提示，可以是字符串或内容块数组。
	System json.RawMessage `json:"system"`
	// Messages 是对话消息（role 仅 user/assistant）。
	Messages []anthropicMessage `json:"messages"`
	// Stream 为真时以 SSE 返回。
	Stream bool `json:"stream"`
	// Temperature/TopP/TopK 是采样参数。
	Temperature *float64 `json:"temperature"`
	TopP        *float64 `json:"top_p"`
	TopK        *int     `json:"top_k"`
	// StopSequences 是停止串。
	StopSequences []string `json:"stop_sequences"`
	// Tools 是工具定义。
	Tools []anthropicTool `json:"tools"`
	// ToolChoice 是工具选择策略。
	ToolChoice *anthropicToolChoice `json:"tool_choice"`
	// Thinking 是扩展思考配置（本网关透传为 reasoning 开关）。
	Thinking json.RawMessage `json:"thinking"`
}

// anthropicMessage 是一条消息。
type anthropicMessage struct {
	// Role 是 user 或 assistant。
	Role string `json:"role"`
	// Content 可以是字符串或内容块数组。
	Content json.RawMessage `json:"content"`
}

// anthropicBlock 是一个内容块。
type anthropicBlock struct {
	// Type 是 text/image/tool_use/tool_result/thinking。
	Type string `json:"type"`
	// Text 是文本内容。
	Text string `json:"text"`
	// Source 是图片源。
	Source *anthropicImageSource `json:"source"`
	// ID/Name/Input 是 tool_use 的调用信息。
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	// ToolUseID 是 tool_result 对应的调用 id。
	ToolUseID string `json:"tool_use_id"`
	// Content 是 tool_result 的内层内容（字符串或块数组）。
	Content json.RawMessage `json:"content"`
	// IsError 标记 tool_result 是否为错误结果。
	IsError bool `json:"is_error"`
	// Thinking 是 thinking 块的文本。
	Thinking string `json:"thinking"`
}

// anthropicImageSource 是图片源。
type anthropicImageSource struct {
	// Type 是 base64 或 url。
	Type string `json:"type"`
	// MediaType 是 MIME。
	MediaType string `json:"media_type"`
	// Data 是 base64 数据。
	Data string `json:"data"`
	// URL 是远程地址。
	URL string `json:"url"`
}

// anthropicTool 是工具定义。
type anthropicTool struct {
	// Name 是工具名。
	Name string `json:"name"`
	// Description 是说明。
	Description string `json:"description"`
	// InputSchema 是 JSON Schema。
	InputSchema json.RawMessage `json:"input_schema"`
}

// anthropicToolChoice 是工具选择策略。
type anthropicToolChoice struct {
	// Type 是 auto/any/tool/none。
	Type string `json:"type"`
	// Name 是 type=tool 时的工具名。
	Name string `json:"name"`
	// DisableParallelToolUse 关闭并行调用。
	DisableParallelToolUse bool `json:"disable_parallel_tool_use"`
}

// anthropicUsage 是 Anthropic 形状的用量。
type anthropicUsage struct {
	// InputTokens 是输入 token。
	InputTokens int `json:"input_tokens"`
	// OutputTokens 是输出 token。
	OutputTokens int `json:"output_tokens"`
}

// handleAnthropicMessages 处理 `POST /v1/messages`。
func (s *Server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request) {
	if !s.requireGatewayAuth(w, r) {
		return
	}
	if s.opts.Chat == nil {
		s.writeAnthropicError(w, http.StatusNotImplemented, "api_error", "本进程未接上游 chat 能力")
		return
	}

	req, ok := s.decodeAnthropicRequest(w, r)
	if !ok {
		return
	}
	resolved, ok := s.resolveAnthropicModel(w, req.Model)
	if !ok {
		return
	}

	// 与 chat 面同一处判断：本地没有凭据时，客户端该做的是去控制台登录，
	// 而不是收到一个"上游签名失败"式的含糊错误（§18.3）。
	if s.authMissing(r.Context()) {
		s.writeAnthropicError(w, http.StatusBadGateway, "api_error",
			"尚未登录 CodeFree：请打开控制台完成授权后再试")
		return
	}

	payload, err := anthropicToChat(req, resolved)
	if err != nil {
		s.writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	sessionID := r.Header.Get("x-session-affinity")
	trace := s.beginTrace()
	defer s.finishTrace(r, trace, "anthropic", resolved)

	// 同 chat 面：闸门覆盖到流结束，避免流式长尾绕过并发上限。
	release, ok := s.acquireFor(w, r)
	if !ok {
		trace.fail(http.StatusServiceUnavailable, "server_busy")
		return
	}
	defer release()

	body, err := s.opts.Chat.Chat(r.Context(), payload, resolved, sessionID, traceID(r))
	if err != nil {
		trace.fail(upstreamErrorStatus(err), err.Error())
		s.writeAnthropicUpstreamError(w, err)
		return
	}
	defer func() { _ = body.Close() }()

	if req.Stream {
		s.streamAnthropic(w, body, resolved, trace)
		return
	}
	s.writeAnthropicOnce(w, body, resolved, trace)
}

// decodeAnthropicRequest 读取并校验 `/v1/messages` 入参；返回 false 表示已写错误响应。
//
// 校验顺序与错误文案固定（§6.3）：model → max_tokens → messages。
// max_tokens 不能猜默认值——猜大可能被上游计费/截断，猜小会静默缩短回答。
func (s *Server) decodeAnthropicRequest(w http.ResponseWriter, r *http.Request) (*anthropicRequest, bool) {
	var req anthropicRequest
	if err := decodeJSONBody(r, chatRequestLimit, &req); err != nil {
		s.writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, false
	}
	if strings.TrimSpace(req.Model) == "" {
		s.writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "缺少 model 字段")
		return nil, false
	}
	// Anthropic 协议里 max_tokens 必填；缺失时不能猜一个值（猜大可能被上游计费/截断）。
	if req.MaxTokens <= 0 {
		s.writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "max_tokens 必填且必须为正整数")
		return nil, false
	}
	if len(req.Messages) == 0 {
		s.writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "messages 不能为空")
		return nil, false
	}
	return &req, true
}

// resolveAnthropicModel 解析模型名；未知模型按 Anthropic 面语义回 400。
func (s *Server) resolveAnthropicModel(w http.ResponseWriter, name string) (string, bool) {
	resolved, err := s.resolveModel(name)
	if err == nil {
		return resolved, true
	}
	status := http.StatusInternalServerError
	code := "api_error"
	if errors.Is(err, errModelNotFound) {
		// 原版 Anthropic 面对未知模型回 400 invalid_request_error（不是 404 not_found_error）：
		// 客户端据此提示"换模型"，与 chat 面的 400 语义一致。
		status, code = http.StatusBadRequest, "invalid_request_error"
	}
	s.writeAnthropicError(w, status, code, err.Error())
	return "", false
}

// handleAnthropicCountTokens 处理 `/v1/messages/count_tokens`。
//
// 本地没有 tokenizer（Anthropic 的 tokenizer 未公开），按 ~4 字符/token 估算，
// 与原版行为对齐。**这是估算**：响应里不写任何"精确"暗示。
func (s *Server) handleAnthropicCountTokens(w http.ResponseWriter, r *http.Request) {
	if !s.requireGatewayAuth(w, r) {
		return
	}
	var req anthropicRequest
	if err := decodeJSONBody(r, chatRequestLimit, &req); err != nil {
		s.writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	text := anthropicFlattenText(&req)
	writeJSON(w, http.StatusOK, map[string]any{"input_tokens": approximateTokens(text)})
}

// approximateTokens 按 4 字符/token 估算（中文按 1 字符≈1 token 更接近实际，
// 但统一按字符数/4 会让中文严重低估，因此对非 ASCII 字符按 1 token 计）。
func approximateTokens(s string) int {
	if s == "" {
		return 0
	}
	ascii, other := 0, 0
	for _, r := range s {
		if r < 128 {
			ascii++
		} else {
			other++
		}
	}
	tokens := (ascii+3)/4 + other
	if tokens == 0 {
		tokens = 1
	}
	return tokens
}

// anthropicFlattenText 把 system + messages 拼成用于估算的纯文本。
func anthropicFlattenText(req *anthropicRequest) string {
	var b strings.Builder
	b.WriteString(systemText(req.System))
	for _, m := range req.Messages {
		b.WriteString(blocksText(m.Content))
	}
	return b.String()
}

// systemText 提取 system 字段的文本（字符串或块数组）。
func systemText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var blocks []anthropicBlock
	if err := json.Unmarshal(raw, &blocks); err == nil {
		var b strings.Builder
		for _, blk := range blocks {
			if blk.Type == "text" || blk.Type == "" {
				b.WriteString(blk.Text)
			}
		}
		return b.String()
	}
	return ""
}

// blocksText 提取内容块数组里的文本。
func blocksText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var blocks []anthropicBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return ""
	}
	var b strings.Builder
	for _, blk := range blocks {
		switch blk.Type {
		case "text", "":
			b.WriteString(blk.Text)
		case "tool_result":
			b.WriteString(blocksText(blk.Content))
		}
	}
	return b.String()
}

// writeAnthropicOnce 把上游非流式响应转成 Anthropic message。
func (s *Server) writeAnthropicOnce(w http.ResponseWriter, body io.Reader, model string, trace *requestTrace) {
	raw, err := io.ReadAll(io.LimitReader(body, maxUpstreamResponseBytes))
	if err != nil {
		trace.fail(http.StatusBadGateway, upstreamReadFailedPrefix+err.Error())
		s.writeAnthropicError(w, http.StatusBadGateway, "api_error", upstreamReadFailedPrefix+err.Error())
		return
	}
	var up upstreamCompletion
	if err := json.Unmarshal(raw, &up); err != nil {
		trace.fail(http.StatusBadGateway, upstreamInvalidJSONMessage)
		s.writeAnthropicError(w, http.StatusBadGateway, "api_error", upstreamInvalidJSONMessage)
		return
	}

	content, stopReason := anthropicContentBlocks(&up)
	usage := anthropicUsageFromRaw(up.Usage)
	trace.addAnthropicUsage(usage.InputTokens, usage.OutputTokens)

	out := map[string]any{
		fieldID:           messageIDPrefix + newShortID(),
		fieldType:         "message",
		fieldRole:         "assistant",
		fieldModel:        model,
		fieldContent:      content,
		fieldStopReason:   stopReason,
		fieldStopSequence: nil,
		fieldUsage:        usage,
	}
	writeJSON(w, http.StatusOK, out)
}

// anthropicContentBlocks 把上游首个候选转成 Anthropic content 数组与 stop_reason。
func anthropicContentBlocks(up *upstreamCompletion) ([]map[string]any, string) {
	content := []map[string]any{}
	if len(up.Choices) == 0 {
		return content, "end_turn"
	}
	choice := up.Choices[0]
	msg := choice.Message
	if reasoning := firstNonNil(msg.ReasoningContent, msg.Reasoning, msg.ReasonContent); reasoning != "" {
		// signature 在 Claude 的 schema 里是必填字段（SDK 会把它原样回传）。
		// 我们的"思维链"是上游 reasoning_content，Upstream 没有可验签的签名，
		// 所以给一个**确定性**占位串：同一段 thinking 永远得到同一个 signature，
		// 既满足 schema，又不会让客户端因为"签名变了"而判缓存失效。
		content = append(content, map[string]any{
			fieldType: "thinking", fieldThinking: reasoning, fieldSignature: thinkingSignature(reasoning),
		})
	}
	if msg.Content != nil && *msg.Content != "" {
		content = append(content, map[string]any{fieldType: "text", fieldText: *msg.Content})
	}
	stopReason := anthropicStopReason(deref(choice.FinishReason))
	if calls := anthropicToolUseBlocks(msg.ToolCalls); len(calls) > 0 {
		content = append(content, calls...)
		// 有 tool_use 时 stop_reason 必须是 tool_use，否则 SDK 不会执行工具。
		stopReason = "tool_use"
	}
	return content, stopReason
}

// anthropicToolUseBlocks 把 OpenAI tool_calls 转成 Anthropic tool_use 块。
func anthropicToolUseBlocks(raw json.RawMessage) []map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var calls []struct {
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &calls); err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(calls))
	for _, c := range calls {
		var input any = map[string]any{}
		if c.Function.Arguments != "" {
			if err := json.Unmarshal([]byte(c.Function.Arguments), &input); err != nil {
				// 参数不是合法 JSON 时保留原文，别把工具调用整个丢掉。
				input = map[string]any{"_raw": c.Function.Arguments}
			}
		}
		out = append(out, map[string]any{
			fieldType: "tool_use", fieldID: c.ID, fieldName: c.Function.Name, fieldInput: input,
		})
	}
	return out
}

// anthropicUsageFromRaw 把上游 usage 转成 Anthropic usage。
func anthropicUsageFromRaw(raw json.RawMessage) anthropicUsage {
	if len(raw) == 0 {
		return anthropicUsage{}
	}
	var u struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	}
	_ = json.Unmarshal(raw, &u)
	return anthropicUsage{InputTokens: u.PromptTokens, OutputTokens: u.CompletionTokens}
}

// anthropicStopReason 映射上游 finish_reason。
func anthropicStopReason(finish string) string {
	switch finish {
	case "tool_calls", "function_call":
		return "tool_use"
	case "length":
		return "max_tokens"
	case "stop", "":
		return "end_turn"
	default:
		// 未知原因按 end_turn 处理（Anthropic 只接受有限的几个值，给未知值会让 SDK 报错）。
		return "end_turn"
	}
}

// writeAnthropicError 按 Anthropic 形状写错误体。
func (s *Server) writeAnthropicError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		fieldType:  "error",
		fieldError: map[string]any{fieldType: code, fieldMessage: message},
	})
}

// writeAnthropicUpstreamError 把上游错误翻译成 Anthropic 错误。
func (s *Server) writeAnthropicUpstreamError(w http.ResponseWriter, err error) {
	var ue *UpstreamError
	if !errors.As(err, &ue) {
		s.writeAnthropicError(w, http.StatusBadGateway, "api_error", err.Error())
		return
	}
	switch {
	case ue.Unauthorized:
		// 与原版一致：Anthropic 面把上游鉴权失败归为 api_error（不是 authentication_error），
		// 因为对客户端而言这是"服务端上游故障"，不是它自己的密钥有问题。
		s.writeAnthropicError(w, http.StatusBadGateway, "api_error",
			"上游授权失败，请在控制台重新登录后重试（详情："+ue.Message+"）")
	case ue.RateLimited:
		s.writeAnthropicError(w, http.StatusTooManyRequests, "rate_limit_error",
			"上游限流，请稍后重试（详情："+ue.Message+"）")
	default:
		code := "api_error"
		if ue.Status == http.StatusBadRequest {
			code = "invalid_request_error"
		}
		status := ue.Status
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		s.writeAnthropicError(w, status, code, ue.Error())
	}
}

// deref 取指针值，nil 返回空串。
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// decodeJSONBody 读取并解析 JSON 请求体，带大小上限。
func decodeJSONBody(r *http.Request, limit int64, out any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return fmt.Errorf("读取请求体失败：%w", err)
	}
	if int64(len(raw)) > limit {
		return fmt.Errorf("请求体超过 %d 字节上限", limit)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return errors.New("请求体为空")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("请求体不是合法 JSON：%w", err)
	}
	return nil
}

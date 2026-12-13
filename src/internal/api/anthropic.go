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
	"crypto/sha256"
	"encoding/base64"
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

// anthropicToChat 把 Anthropic 请求转成 chat completions 请求体。
func anthropicToChat(req *anthropicRequest, model string) (map[string]any, error) {
	msgs := make([]any, 0, len(req.Messages)+1)
	// system 合并成单条：上游对多条 system 的行为未验证，合并是唯一稳妥做法。
	if txt := systemText(req.System); txt != "" {
		msgs = append(msgs, map[string]any{fieldRole: roleSystem, fieldContent: txt})
	}
	for i := range req.Messages {
		converted, err := anthropicMessageToChat(&req.Messages[i])
		if err != nil {
			return nil, fmt.Errorf("第 %d 条消息：%w", i+1, err)
		}
		msgs = append(msgs, converted...)
	}

	payload := map[string]any{
		fieldModel:     model,
		fieldMessages:  msgs,
		fieldMaxTokens: req.MaxTokens,
		fieldStream:    req.Stream,
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		payload["top_p"] = *req.TopP
	}
	if req.TopK != nil {
		// Anthropic 的 top_k 上游未必支持；放进去让上游自行忽略（透传优先于丢弃）。
		payload["top_k"] = *req.TopK
	}
	if len(req.StopSequences) > 0 {
		payload["stop"] = req.StopSequences
	}
	if len(req.Tools) > 0 {
		payload["tools"] = anthropicToolsToChat(req.Tools)
	}
	if tc := anthropicToolChoiceToChat(req.ToolChoice); tc != nil {
		payload["tool_choice"] = tc
	}
	return payload, nil
}

// anthropicMessageToChat 把一条消息转成 1..n 条 chat 消息。
//
// 一条 assistant 消息里可能同时有文本与 tool_use（→ 1 条带 tool_calls 的消息），
// 一条 user 消息里可能有多个 tool_result（→ n 条 role:"tool" 消息）。
func anthropicMessageToChat(m *anthropicMessage) ([]any, error) {
	role := strings.TrimSpace(m.Role)
	if role != "user" && role != "assistant" {
		return nil, fmt.Errorf("role 只能是 user 或 assistant，收到 %q", role)
	}

	// content 是纯字符串：直接返回，最常见路径。
	var text string
	if err := json.Unmarshal(m.Content, &text); err == nil {
		return []any{map[string]any{fieldRole: role, fieldContent: text}}, nil
	}

	var blocks []anthropicBlock
	if err := json.Unmarshal(m.Content, &blocks); err != nil {
		return nil, errors.New("content 必须是字符串或内容块数组")
	}

	parts, err := anthropicBlocksToChat(blocks)
	if err != nil {
		return nil, err
	}
	return assembleAnthropicMessage(role, parts), nil
}

// anthropicChatParts 按"输出消息 / 文本 / 多模态块 / 工具调用"分组保存转换中间结果。
//
// 分组而不是边转边拼：tool_result 必须先作为独立 role:"tool" 消息输出，
// 而同一条的 tool_use/text 要合并成一条 assistant 消息，两者顺序不能混。
type anthropicChatParts struct {
	// toolResults 是已可直接输出的 role:"tool" 消息（来自 tool_result 块）。
	toolResults []any
	// texts 汇总文本块，用于压缩成单条字符串内容。
	texts []string
	// contentParts 是多模态数组（文本 + 图片），仅在有图片时才最终采用。
	contentParts []any
	// toolCalls 是 assistant 的 tool_use 列表。
	toolCalls []any
}

// anthropicBlocksToChat 把内容块数组按类型转成 chat 消息素材。
func anthropicBlocksToChat(blocks []anthropicBlock) (anthropicChatParts, error) {
	var parts anthropicChatParts
	for _, blk := range blocks {
		switch blk.Type {
		case "", fieldText:
			parts.texts = append(parts.texts, blk.Text)
			if blk.Text != "" {
				parts.contentParts = append(parts.contentParts, map[string]any{fieldType: "text", fieldText: blk.Text})
			}
		case "image":
			url, err := anthropicImageURL(blk.Source)
			if err != nil {
				return anthropicChatParts{}, err
			}
			parts.contentParts = append(parts.contentParts,
				map[string]any{fieldType: "image_url", fieldImageURL: map[string]any{fieldURL: url}})
		case "tool_use":
			parts.toolCalls = append(parts.toolCalls, anthropicToolUseCall(blk))
		case "tool_result":
			// tool_result 必须单独成一条 role:"tool" 消息，且必须在 user 消息之前排好序。
			parts.toolResults = append(parts.toolResults, anthropicToolResultMessage(blk))
		case fieldThinking:
			// 历史 thinking 块不回传上游：上游的 reasoning 是输出而非输入，
			// 回传会让模型把自己的思考当成用户输入。
			continue
		default:
			return anthropicChatParts{}, fmt.Errorf("不支持的内容块类型 %q", blk.Type)
		}
	}
	return parts, nil
}

// assembleAnthropicMessage 把分组素材拼成最终 chat 消息，保持原转换优先级。
//
// 优先级：assistant tool_calls > 多模态数组（>1 块）> 纯文本 > 只有 tool_result > 空消息。
func assembleAnthropicMessage(role string, parts anthropicChatParts) []any {
	out := parts.toolResults
	if len(parts.toolCalls) > 0 {
		msg := map[string]any{fieldRole: "assistant", fieldToolCalls: parts.toolCalls}
		if joined := strings.Join(parts.texts, ""); joined != "" {
			msg["content"] = joined
		} else {
			msg["content"] = ""
		}
		out = append(out, msg)
		return out
	}
	if len(parts.contentParts) > 1 {
		// 多块且有图片：走 OpenAI 多模态数组。
		out = append(out, map[string]any{fieldRole: role, fieldContent: parts.contentParts})
		return out
	}
	if len(parts.texts) > 0 {
		out = append(out, map[string]any{fieldRole: role, fieldContent: strings.Join(parts.texts, "")})
		return out
	}
	if len(out) > 0 {
		// 只有 tool_result：已经作为 role:"tool" 发出，无需再补空消息。
		return out
	}
	return []any{map[string]any{fieldRole: role, fieldContent: ""}}
}

// anthropicImageURL 把 image 块压成 OpenAI 可接受的 URL（远程地址或 data URL）。
func anthropicImageURL(src *anthropicImageSource) (string, error) {
	if src == nil {
		return "", errors.New("image 块缺少 source")
	}
	if src.URL != "" {
		return src.URL, nil
	}
	if src.Data == "" {
		return "", errors.New("image 块既无 url 也无 data")
	}
	mediaType := src.MediaType
	if mediaType == "" {
		mediaType = "image/png"
	}
	return "data:" + mediaType + ";base64," + src.Data, nil
}

// anthropicToolUseCall 把 tool_use 块转成 chat 的 tool_calls 项。
func anthropicToolUseCall(blk anthropicBlock) map[string]any {
	input := "{}"
	if len(blk.Input) > 0 {
		input = string(blk.Input)
	}
	return map[string]any{
		fieldID:       blk.ID,
		fieldType:     "function",
		fieldFunction: map[string]any{fieldName: blk.Name, fieldArguments: input},
	}
}

// anthropicToolResultMessage 把 tool_result 块转成独立的 role:"tool" 消息。
func anthropicToolResultMessage(blk anthropicBlock) map[string]any {
	content := blocksText(blk.Content)
	if blk.IsError {
		content = "错误：" + content
	}
	return map[string]any{
		fieldRole:       "tool",
		fieldToolCallID: blk.ToolUseID,
		fieldContent:    content,
	}
}

// anthropicToolsToChat 把 Anthropic 工具定义转成 OpenAI function 定义。
func anthropicToolsToChat(tools []anthropicTool) []any {
	out := make([]any, 0, len(tools))
	for _, t := range tools {
		fn := map[string]any{fieldName: t.Name}
		if t.Description != "" {
			fn["description"] = t.Description
		}
		if len(t.InputSchema) > 0 {
			fn["parameters"] = t.InputSchema
		} else {
			fn["parameters"] = map[string]any{fieldType: "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{fieldType: "function", fieldFunction: fn})
	}
	return out
}

// anthropicToolChoiceToChat 把 Anthropic 的 tool_choice 映射成 OpenAI 的。
func anthropicToolChoiceToChat(tc *anthropicToolChoice) any {
	if tc == nil {
		return nil
	}
	switch tc.Type {
	case "auto":
		return "auto"
	case "any":
		// Anthropic 的 any = 必须调用某个工具，对应 OpenAI 的 required。
		return "required"
	case "none":
		return "none"
	case "tool":
		if tc.Name == "" {
			return "required"
		}
		return map[string]any{fieldType: "function", fieldFunction: map[string]any{fieldName: tc.Name}}
	default:
		return nil
	}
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

// streamAnthropic 把上游流转换为 Anthropic SSE 事件。
func (s *Server) streamAnthropic(w http.ResponseWriter, body io.Reader, model string, trace *requestTrace) {
	flusher, ok := beginSSEStream(w)
	if !ok {
		s.writeAnthropicError(w, http.StatusInternalServerError, "api_error", "当前连接不支持流式输出")
		return
	}

	id := messageIDPrefix + newShortID()
	// message_start 必须第一个发出：SDK 靠它建会话，缺了会一直阻塞。
	writeAnthropicMessageStart(w, flusher, id, model)

	state := &anthropicStreamState{w: w, f: flusher}
	reader := newChunkReader(body)
	var finish string
	var usage anthropicUsage

	for {
		chunk, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			abortAnthropicStream(w, flusher, trace, state, err)
			return
		}
		finish, usage = trackAnthropicChunk(chunk, finish, usage, trace)
		if err := state.delta(chunk); err != nil {
			return
		}
	}

	state.closeBlock()
	writeAnthropicStop(w, flusher, state.sawTool, finish, usage)
}

// writeAnthropicMessageStart 写 message_start 事件（必须是流的第一条）。
func writeAnthropicMessageStart(w io.Writer, flusher http.Flusher, id, model string) {
	_ = writeAnthropicEvent(w, flusher, "message_start", map[string]any{
		fieldType: "message_start",
		fieldMessage: map[string]any{
			fieldID: id, fieldType: "message", fieldRole: "assistant", fieldModel: model,
			fieldContent: []any{}, fieldStopReason: nil, fieldStopSequence: nil,
			// 输入用量要等上游终片才有；先给 0，最终在 message_delta 里补。
			fieldUsage: anthropicUsage{},
		},
	})
}

// trackAnthropicChunk 从上游分片累积 finish_reason 与 usage。
func trackAnthropicChunk(chunk *chatChunk, finish string, usage anthropicUsage, trace *requestTrace) (string, anthropicUsage) {
	if len(chunk.Usage) > 0 {
		usage = anthropicUsageFromRaw(chunk.Usage)
		trace.addAnthropicUsage(usage.InputTokens, usage.OutputTokens)
	}
	if chunk.Delta.FinishReason != "" {
		finish = chunk.Delta.FinishReason
	}
	return finish, usage
}

// abortAnthropicStream 在流中途失败时关闭当前块并发 error 事件（流内唯一的报错机制）。
func abortAnthropicStream(w io.Writer, flusher http.Flusher, trace *requestTrace, state *anthropicStreamState, err error) {
	trace.errText = err.Error()
	state.closeBlock()
	_ = writeAnthropicEvent(w, flusher, "error", map[string]any{
		fieldType:  "error",
		fieldError: map[string]any{fieldType: "api_error", fieldMessage: "上游流中断：" + err.Error()},
	})
}

// writeAnthropicStop 写 message_delta 与 message_stop 两条收尾事件。
//
// 上游没给 finish_reason 但出现过工具调用时，兜底 stop_reason=tool_use：
// SDK 只有看到它才会去执行工具。
func writeAnthropicStop(w io.Writer, flusher http.Flusher, sawTool bool, finish string, usage anthropicUsage) {
	stop := anthropicStopReason(finish)
	if finish == "" && sawTool {
		stop = "tool_use"
	}
	_ = writeAnthropicEvent(w, flusher, "message_delta", map[string]any{
		fieldType:  "message_delta",
		fieldDelta: map[string]any{fieldStopReason: stop, fieldStopSequence: nil},
		fieldUsage: usage,
	})
	_ = writeAnthropicEvent(w, flusher, "message_stop", map[string]any{fieldType: "message_stop"})
}

// anthropicStreamState 维护当前打开的 content block。
type anthropicStreamState struct {
	// w/f 是输出端。
	w interface{ Write([]byte) (int, error) }
	f http.Flusher
	// index 是当前块序号。
	index int
	// open 标记是否有未关闭的块。
	open bool
	// kind 是当前块类型（thinking/text/tool_use）。
	kind string
	// sawTool 标记是否出现过工具调用（用于兜底 stop_reason）。
	sawTool bool
	// think 累积本块思维链文本，关闭时用来算 signature。
	think strings.Builder
	// toolIndex 记录 tool_use 块的序号（供参数增量使用）。
	toolIndex map[int]bool
}

// delta 处理一个上游分片。
func (st *anthropicStreamState) delta(chunk *chatChunk) error {
	// 思维链先于文本：但若文本已经开始，思维链的后续增量要新开一个块。
	if chunk.Delta.Reasoning != "" {
		if st.kind != "thinking" {
			st.closeBlock()
			if err := st.start("thinking", map[string]any{fieldType: "thinking", fieldThinking: ""}); err != nil {
				return err
			}
		}
		st.think.WriteString(chunk.Delta.Reasoning)
		return writeAnthropicEvent(st.w, st.f, "content_block_delta", map[string]any{
			fieldType: "content_block_delta", fieldIndex: st.index,
			fieldDelta: map[string]any{fieldType: "thinking_delta", fieldThinking: chunk.Delta.Reasoning},
		})
	}
	if chunk.Delta.Content != "" {
		if st.kind != "text" {
			st.closeBlock()
			if err := st.start("text", map[string]any{fieldType: "text", fieldText: ""}); err != nil {
				return err
			}
		}
		return writeAnthropicEvent(st.w, st.f, "content_block_delta", map[string]any{
			fieldType: "content_block_delta", fieldIndex: st.index,
			fieldDelta: map[string]any{fieldType: "text_delta", fieldText: chunk.Delta.Content},
		})
	}
	if len(chunk.Delta.ToolCalls) > 0 {
		return st.toolDelta(chunk.Delta.ToolCalls)
	}
	return nil
}

// toolDelta 把上游 tool_calls 增量转成 Anthropic tool_use 块事件。
func (st *anthropicStreamState) toolDelta(raw json.RawMessage) error {
	var calls []struct {
		Index    *int   `json:"index"`
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &calls); err != nil {
		return nil
	}
	for _, c := range calls {
		// 首个带 name 的增量开启新块；后续增量只发参数。
		if c.Function.Name != "" {
			st.closeBlock()
			st.sawTool = true
			if err := st.start("tool_use", map[string]any{
				fieldType: "tool_use", fieldID: c.ID, fieldName: c.Function.Name, fieldInput: map[string]any{},
			}); err != nil {
				return err
			}
		} else if !st.sawTool {
			continue
		}
		if c.Function.Arguments != "" {
			if err := writeAnthropicEvent(st.w, st.f, "content_block_delta", map[string]any{
				fieldType: "content_block_delta", fieldIndex: st.index,
				fieldDelta: map[string]any{fieldType: "input_json_delta", "partial_json": c.Function.Arguments},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// start 打开一个新块。
func (st *anthropicStreamState) start(kind string, block map[string]any) error {
	st.kind = kind
	st.open = true
	return writeAnthropicEvent(st.w, st.f, "content_block_start", map[string]any{
		fieldType: "content_block_start", fieldIndex: st.index, "content_block": block,
	})
}

// closeBlock 关闭当前块并递增序号。
func (st *anthropicStreamState) closeBlock() {
	if !st.open {
		return
	}
	// thinking 块在 stop 之前必须补一条 signature_delta，否则 Claude SDK 认为
	// 这个思考块不完整（schema 要求 thinking 块带 signature）。
	if st.kind == "thinking" {
		_ = writeAnthropicEvent(st.w, st.f, "content_block_delta", map[string]any{
			fieldType: "content_block_delta", fieldIndex: st.index,
			fieldDelta: map[string]any{fieldType: "signature_delta", fieldSignature: thinkingSignature(st.think.String())},
		})
	}
	_ = writeAnthropicEvent(st.w, st.f, "content_block_stop", map[string]any{
		fieldType: "content_block_stop", fieldIndex: st.index,
	})
	st.open = false
	st.kind = ""
	st.think.Reset()
	st.index++
}

// thinkingSignature 生成 thinking 块的占位签名。
//
// 为什么是"占位"而不是真签名：signature 是 Anthropic 用来校验"思考块确实由模型产生"的
// 不透明串，只有 Anthropic 自己能签。我们转发的 thinking 来自上游 DeepSeek 的
// reasoning_content，没有对应签名；但 Claude 的 schema 把 signature 当必填字段，
// 缺了 SDK 会报错，所以给一个确定性占位：sha256(文本) 的 base64。
// 我们自己的入站转换会忽略 signature（历史 thinking 不回传上游），因此它只影响 schema 校验。
func thinkingSignature(thinking string) string {
	sum := sha256.Sum256([]byte(thinking))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// writeAnthropicEvent 写一条带 event: 名的 SSE 事件。
func writeAnthropicEvent(w io.Writer, flusher http.Flusher, event string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(sseEventPrefix + event + "\ndata: " + string(raw) + sseFrameSuffix)); err != nil {
		return err
	}
	flusher.Flush()
	return nil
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

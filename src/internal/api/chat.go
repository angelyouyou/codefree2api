// chat.go 实现 `POST /v1/chat/completions`（OpenAI 兼容）。
//
// 三个设计决定：
//
//  1. **请求体透传**：只改 `model`（别名解析），其余字段原样送给上游，
//     不设白名单——§5.1.1 实测上游接受未知字段，裁剪只会丢掉我们还没验证的参数。
//  2. **归一化集中在上游解读处**（sse.go），本文件只负责"怎么发给客户端"。
//  3. **上游失败要能读懂**：406/401 映射成"重新登录"，429 映射成"限流"，
//     其余按上游状态码透传，绝不把 `{"Status":406,...}` 原样丢给 OpenAI 客户端。

package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// readRandom 读满给定字节的随机数（单测可替换以模拟稠源失效）。
var readRandom = rand.Read

// ChatBackend 是 chat 上游调用能力（由 cmd/server 注入，api 不 import upstream）。
type ChatBackend interface {
	// Chat 发起一次 chat 调用，返回响应体；stream=true 时体为 SSE 流。
	// 调用方负责 Close。
	// traceID 作为上游 X-Trace-Id 透传，不同接口可用同一个值对账。
	Chat(ctx context.Context, payload map[string]any, model, sessionID, traceID string) (io.ReadCloser, error)
}

// UpstreamError 是上游失败的结构化描述。
//
// api 层不认识 upstream.APIError（分层约束），装配层把状态码/类别翻译成本类型；
// 这样"上游 406 要提示重新登录"这类判断只写一次，且单测无需起假上游。
type UpstreamError struct {
	// Status 是上游 HTTP 状态码。
	Status int
	// Message 是上游给的可读信息（可能为空）。
	Message string
	// Unauthorized 表示凭据失效（401/403/406）。
	Unauthorized bool
	// RateLimited 表示上游限流（429）。
	RateLimited bool
	// RetryAfter 是上游给的退避秒数（原始字符串，可能为空）。
	RetryAfter string
}

// upstreamMessageView 是上游非流式 chat 响应里的 message 视图。
//
// 三个兼容面（chat/responses/anthropic）读的是同一份上游 JSON，
// 集中定义避免三处匿名结构体字段名漂移——漏读一个 reasoning 别名就会让
// 某个面的思维链静默消失。
type upstreamMessageView struct {
	// Role 是上游回报的角色（通常 assistant）。
	Role string `json:"role"`
	// Content 是正文；上游可能给 null。
	Content *string `json:"content"`
	// ReasoningContent/Reasoning/ReasonContent 是思维链的三个别名（N-02）。
	ReasoningContent *string `json:"reasoning_content"`
	Reasoning        *string `json:"reasoning"`
	ReasonContent    *string `json:"reason_content"`
	// ToolCalls 是工具调用原始 JSON。
	ToolCalls json.RawMessage `json:"tool_calls"`
}

// upstreamCompletion 是上游非流式 chat 响应的归一化视图。
//
// 只声明网关实际消费的字段：未知字段原样忽略，避免把上游协议当成稳定契约。
type upstreamCompletion struct {
	// ID 是上游给的 completion id。
	ID string `json:"id"`
	// Created 是上游给的 Unix 秒；0 表示缺失，由调用方回填。
	Created int64 `json:"created"`
	// Choices 是候选列表；网关只消费第一个（n=1）。
	Choices []struct {
		// Message 是本候选的回复。
		Message upstreamMessageView `json:"message"`
		// FinishReason 是结束原因，中间态可能为 null。
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	// Usage 是上游用量原始 JSON，按各面自己的形状转换。
	Usage json.RawMessage `json:"usage"`
}

// chatArchivedToolCall 是流式工具调用留档时的合并累加器。
//
// 上游把一次 function call 拆成 name/arguments 多个分片，响应历史需要还原成
// 可读的最终形状，而不是把分片原样堆在详情里。
type chatArchivedToolCall struct {
	ID        string
	Type      string
	Name      string
	Arguments strings.Builder
}

// Error 实现 error。
func (e *UpstreamError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("上游返回 HTTP %d：%s", e.Status, e.Message)
	}
	return fmt.Sprintf("上游返回 HTTP %d", e.Status)
}

// chatRequestLimit 是入站 chat 请求体上限。
//
// 8 MiB：长对话 + 内联图片（base64）能到几 MB，但再大就不是正常请求，
// 不设限等于把内存交给客户端决定。
const chatRequestLimit = 8 << 20

// handleChatCompletions 处理 `POST /v1/chat/completions`。
func (s *Server) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if !s.requireGatewayAuth(w, r) {
		return
	}
	if s.opts.Chat == nil {
		s.writeError(w, http.StatusNotImplemented, "chat_unavailable", "本进程未接上游 chat 能力")
		return
	}

	payload, err := decodeChatPayload(r)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	requested, _ := payload["model"].(string)
	resolved, ok := s.resolveOpenAIModel(w, requested)
	if !ok {
		return
	}
	// 先判"有没有凭据"再打上游：没有凭据时上游只会回一个含糊的签名/鉴权错误，
	// 而用户真正要做的是登录。原版同样在校验完模型后立刻回 upstream_auth_required。
	if s.authMissing(r.Context()) {
		s.writeErrorTyped(w, http.StatusBadGateway, "upstream_error", "upstream_auth_required",
			"尚未登录 CodeFree：请打开控制台完成授权后再试")
		return
	}
	// 语义校验放在鉴权之后：与原版顺序一致，未登录用户先被告知去登录。
	if err := validateChatPayload(payload); err != nil {
		s.writeErrorParam(w, http.StatusBadRequest, "invalid_request_error", "messages", err.Error())
		return
	}
	payload["model"] = resolved
	trace := s.beginTrace()
	defer s.finishTrace(r, trace, "chat", resolved)

	stream, _ := payload["stream"].(bool)
	sessionID := r.Header.Get("x-session-affinity")

	// 闸门覆盖“发起上游请求 → 读完响应体”全区间：流式的长尾才是主要占用。
	release, ok := s.acquireFor(w, r)
	if !ok {
		trace.fail(http.StatusServiceUnavailable, "server_busy")
		return
	}
	defer release()

	body, err := s.opts.Chat.Chat(r.Context(), payload, resolved, sessionID, traceID(r))
	if err != nil {
		trace.fail(upstreamErrorStatus(err), err.Error())
		s.writeUpstreamError(w, r, err)
		return
	}
	defer func() { _ = body.Close() }()

	s.serveChatResponse(w, r, body, resolved, stream, trace)
}

// serveChatResponse 按 stream 选择流式或非流式写出。
func (s *Server) serveChatResponse(w http.ResponseWriter, r *http.Request, body io.Reader, model string, stream bool, trace *requestTrace) {
	if stream {
		s.streamChat(w, r, body, model, trace)
		return
	}
	s.writeChatOnce(w, body, model, trace)
}

// decodeChatPayload 读取并解析入站 JSON；保留全部未知字段。
func decodeChatPayload(r *http.Request) (map[string]any, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, chatRequestLimit+1))
	if err != nil {
		return nil, fmt.Errorf("读取请求体失败：%w", err)
	}
	if len(raw) > chatRequestLimit {
		return nil, fmt.Errorf("请求体超过 %d 字节上限", chatRequestLimit)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, errors.New("请求体为空")
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("请求体不是合法 JSON：%w", err)
	}
	return payload, nil
}

// validateChatPayload 做"语义校验"（字段在不在、类型对不对），与解析分开。
//
// 分开的理由是错误码：`invalid_json` 只该表示"读不出 JSON"，语义错误要给
// 客户端一个能据此改请求的码（§18.3）。调用时机也有讲究——原版在鉴权判断之后
// 才校验 messages，所以未登录时先看到的是"去登录"而不是"messages 缺失"。
func validateChatPayload(payload map[string]any) error {
	messages, ok := payload["messages"]
	if !ok {
		return errors.New("缺少 messages 字段")
	}
	if _, ok := messages.([]any); !ok {
		return errors.New("messages 必须是数组")
	}
	// 空数组不是"没带 messages"，而是"带了但没内容"：上游会把它当自由补全，
	// 回一段与对话无关的正文（实测），所以必须在这里挡住，与 Anthropic 面的
	// `len(req.Messages)==0` 保持一致。
	if len(messages.([]any)) == 0 {
		return errors.New("messages 不能为空")
	}
	return nil
}

// streamChat 把上游流按 OpenAI 事件格式转给客户端。
//
// 事件序列：首片（含 role）→ 若干内容/思维链增量 → finish_reason → usage 终片 → [DONE]。
// 上游没发 [DONE] 时**不补** [DONE]：截断必须让客户端看得见（ErrStreamTruncated）。
func (s *Server) streamChat(w http.ResponseWriter, r *http.Request, body io.Reader, model string, trace *requestTrace) {
	flusher, ok := s.beginChatSSE(w)
	if !ok {
		return
	}

	id := newChatID()
	created := s.now().Unix()
	roleSent := false
	var usage json.RawMessage
	finish := ""
	var content, reasoning strings.Builder
	toolCalls := map[int]*chatArchivedToolCall{}

	reader := newChunkReader(body)
	for {
		chunk, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.failChatStream(w, flusher, trace, err)
			return
		}
		if len(chunk.Usage) > 0 {
			usage = chunk.Usage
			trace.addUsage(chunk.Usage)
		}
		delta := chatDeltaForChunk(chunk, &roleSent)
		if chunk.Delta.FinishReason != "" {
			finish = chunk.Delta.FinishReason
		}
		content.WriteString(chunk.Delta.Content)
		reasoning.WriteString(chunk.Delta.Reasoning)
		mergeChatToolCalls(toolCalls, chunk.Delta.ToolCalls)
		// 上游终片（choices:[]）也要发：客户端靠它拿 usage（N-05）。
		if !chunk.HasChoices && len(chunk.Usage) == 0 {
			continue
		}
		if err := writeSSEEvent(w, flusher, chatStreamEvent(id, model, created, chunk, delta)); err != nil {
			// 客户端断开：不必再写，直接结束（记录在请求日志里）。
			return
		}
	}

	// 上游若只给了 usage 而没给 finish_reason（正常情况两者都有），补一个收尾片。
	s.finishChatStream(w, flusher, id, model, created, usage, finish)
	trace.linkResponse(id, s.persistChatStream(id, model, created, content.String(), reasoning.String(), finish, usage, toolCalls))
}

// mergeChatToolCalls 把一片 tool_calls 增量并入累加器；非法 JSON 直接忽略。
func mergeChatToolCalls(dst map[int]*chatArchivedToolCall, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var deltas []struct {
		Index    int    `json:"index"`
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &deltas); err != nil {
		return
	}
	for _, d := range deltas {
		call := dst[d.Index]
		if call == nil {
			call = &chatArchivedToolCall{}
			dst[d.Index] = call
		}
		if d.ID != "" {
			call.ID = d.ID
		}
		if d.Type != "" {
			call.Type = d.Type
		}
		if d.Function.Name != "" {
			call.Name += d.Function.Name
		}
		call.Arguments.WriteString(d.Function.Arguments)
	}
}

// persistChatStream 留档流式 chat 的最终消息；正文由增量拼接，工具调用按 index 合并。
func (s *Server) persistChatStream(id, model string, created int64, content, reasoning, finish string, usage json.RawMessage, calls map[int]*chatArchivedToolCall) bool {
	message := map[string]any{fieldRole: "assistant", "content": content}
	if reasoning != "" {
		message["reasoning_content"] = reasoning
	}
	if len(calls) > 0 {
		indexes := make([]int, 0, len(calls))
		for index := range calls {
			indexes = append(indexes, index)
		}
		sort.Ints(indexes)
		out := make([]any, 0, len(indexes))
		for _, index := range indexes {
			call := calls[index]
			out = append(out, map[string]any{
				"id": call.ID, "type": call.Type,
				"function": map[string]any{"name": call.Name, "arguments": call.Arguments.String()},
			})
		}
		message["tool_calls"] = out
	}
	if finish == "" {
		finish = "stop"
	}
	archived := map[string]any{
		fieldID: id, fieldObject: "chat.completion", fieldCreated: created, fieldModel: model,
		fieldChoices: []any{map[string]any{
			fieldIndex: 0, fieldMessage: message, fieldFinishReason: finish,
		}},
	}
	if len(usage) > 0 {
		archived["usage"] = usage
	}
	return s.persistChatResponse(id, model, archived)
}

// persistChatResponse 把 Chat 最终响应写入本地留档，供「响应历史」查看。
//
// 只存响应正文，不存请求体：Chat 请求可能内联大体积 base64 图片，存请求体会
// 让 7 天留档库迅速膨胀；请求摘要仍在 requests 表里，二者职责分开。
func (s *Server) persistChatResponse(id, model string, response map[string]any) bool {
	if id == "" || response == nil {
		return false
	}
	return s.persistResponse(id, model, "", map[string]any{}, response)
}

// writeChatOnce 处理非流式：把上游 JSON 归一化成标准 completion 形状。
func (s *Server) writeChatOnce(w http.ResponseWriter, body io.Reader, model string, trace *requestTrace) {
	raw, err := io.ReadAll(io.LimitReader(body, maxUpstreamResponseBytes))
	if err != nil {
		trace.fail(http.StatusBadGateway, upstreamReadFailedPrefix+err.Error())
		s.writeError(w, http.StatusBadGateway, "upstream_read_failed", upstreamReadFailedPrefix+err.Error())
		return
	}
	var up upstreamCompletion
	if err := json.Unmarshal(raw, &up); err != nil {
		trace.fail(http.StatusBadGateway, upstreamInvalidJSONMessage)
		s.writeError(w, http.StatusBadGateway, "upstream_invalid_json", upstreamInvalidJSONMessage)
		return
	}
	trace.addUsage(up.Usage)

	message, finish := chatCompletionMessage(&up)

	created := up.Created
	if created == 0 {
		created = s.now().Unix()
	}
	out := map[string]any{
		fieldID:      newChatID(),
		fieldObject:  "chat.completion",
		fieldCreated: created,
		fieldModel:   model,
		fieldChoices: []any{map[string]any{
			fieldIndex: 0, fieldMessage: message, fieldFinishReason: finish,
		}},
	}
	if len(up.Usage) > 0 {
		out["usage"] = up.Usage
	}
	writeJSON(w, http.StatusOK, out)
	trace.linkResponse(out[fieldID].(string), s.persistChatResponse(out[fieldID].(string), model, out))
}

// chatCompletionMessage 把上游首个候选压成 OpenAI completion 的 message 与 finish_reason。
//
// 缺 choices 时给空 assistant 消息 + "stop"：客户端拿到"模型没说话"比拿到 500 更好排障。
func chatCompletionMessage(up *upstreamCompletion) (map[string]any, string) {
	message := map[string]any{fieldRole: "assistant", fieldContent: ""}
	finish := "stop"
	if len(up.Choices) == 0 {
		return message, finish
	}
	choice := up.Choices[0]
	if choice.Message.Content != nil {
		message["content"] = *choice.Message.Content
	}
	if reasoning := firstNonNil(choice.Message.ReasoningContent, choice.Message.Reasoning, choice.Message.ReasonContent); reasoning != "" {
		message["reasoning_content"] = reasoning
	}
	if len(choice.Message.ToolCalls) > 0 {
		message["tool_calls"] = choice.Message.ToolCalls
	}
	if choice.FinishReason != nil && *choice.FinishReason != "" {
		finish = *choice.FinishReason
	}
	return message, finish
}

// beginChatSSE 设置 chat 流式响应的头并写出 200；返回 false 表示连接不支持流式。
//
// 头在 WriteHeader 之前设置，之后 flush 一次让客户端立刻进入"接收中"状态。
func (s *Server) beginChatSSE(w http.ResponseWriter) (http.Flusher, bool) {
	flusher, ok := beginSSEStream(w)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, "stream_unsupported", "当前连接不支持流式输出")
		return nil, false
	}
	flusher.Flush()
	return flusher, true
}

// chatDeltaForChunk 组装本片的 delta；first 为真时补上 role（N-03：只发一次）。
func chatDeltaForChunk(chunk *chatChunk, roleSent *bool) map[string]any {
	delta := map[string]any{}
	if !*roleSent {
		delta["role"] = "assistant"
		*roleSent = true
	}
	if chunk.Delta.Content != "" {
		delta["content"] = chunk.Delta.Content
	}
	if chunk.Delta.Reasoning != "" {
		delta["reasoning_content"] = chunk.Delta.Reasoning
	}
	if len(chunk.Delta.ToolCalls) > 0 {
		delta["tool_calls"] = chunk.Delta.ToolCalls
	}
	return delta
}

// chatStreamEvent 组装一条 chat.completion.chunk 事件。
//
// 终片（choices 为空）只带 usage：N-05 的上游形状要原样转给客户端。
func chatStreamEvent(id, model string, created int64, chunk *chatChunk, delta map[string]any) map[string]any {
	choices := []any{}
	if chunk.HasChoices {
		choices = append(choices, map[string]any{
			fieldIndex:        0,
			fieldDelta:        delta,
			fieldFinishReason: nullableFinish(chunk.Delta.FinishReason),
		})
	}
	event := map[string]any{
		fieldID:      id,
		fieldObject:  "chat.completion.chunk",
		fieldCreated: created,
		fieldModel:   model,
		fieldChoices: choices,
	}
	if len(chunk.Usage) > 0 {
		event["usage"] = chunk.Usage
	}
	return event
}

// failChatStream 在流已经写出 200 后报告读取失败：只能发 error 事件，不能再改状态码。
func (s *Server) failChatStream(w http.ResponseWriter, flusher http.Flusher, trace *requestTrace, err error) {
	trace.errText = err.Error()
	if s.opts.Logger != nil {
		s.opts.Logger.Warn("上游流读取失败", "err", err)
	}
	_ = writeSSEEvent(w, flusher, map[string]any{
		fieldError: map[string]any{fieldType: "upstream_stream_error", fieldMessage: err.Error()},
	})
}

// finishChatStream 补发收尾片并写下 [DONE]。
//
// 上游只给 usage 没给 finish_reason 时补一个 "stop" 收尾：客户端靠 finish_reason
// 判断"这一轮结束了"，缺失会让它继续等。
func (s *Server) finishChatStream(w http.ResponseWriter, flusher http.Flusher, id, model string, created int64, usage json.RawMessage, finish string) {
	if finish == "" && len(usage) > 0 {
		_ = writeSSEEvent(w, flusher, map[string]any{
			fieldID: id, fieldObject: "chat.completion.chunk", fieldCreated: created, fieldModel: model,
			fieldChoices: []any{map[string]any{fieldIndex: 0, fieldDelta: map[string]any{}, fieldFinishReason: "stop"}},
		})
	}
	_, _ = w.Write([]byte(sseDoneFrame))
	flusher.Flush()
}

// errModelNotFound 表示请求的模型不在目录里（对应 HTTP 404）。
var errModelNotFound = errors.New("模型不存在")

// resolveOpenAIModel 解析 OpenAI 兼容面的模型名并写错误响应；返回 false 表示已写响应。
//
// 空 model 回 model_required，目录里没有回 model_not_found（都是 400 + param=model）；
// 其它解析错误才是 500。chat 与 responses 两面共用这套映射，避免错误码漂移。
func (s *Server) resolveOpenAIModel(w http.ResponseWriter, name string) (string, bool) {
	if strings.TrimSpace(name) == "" {
		// 与原版同码：model_required + param=model（§18.3）。
		s.writeErrorParam(w, http.StatusBadRequest, "model_required", "model", "缺少 model 字段")
		return "", false
	}
	resolved, err := s.resolveModel(name)
	if err == nil {
		return resolved, true
	}
	if errors.Is(err, errModelNotFound) {
		// 原版对"目录里没有这个模型"回 400 而不是 404：语义是"请求参数不合法"，
		// 客户端据此提示用户换模型，而不是去修 URL。
		s.writeErrorParam(w, http.StatusBadRequest, "model_not_found", "model", err.Error())
		return "", false
	}
	s.writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
	return "", false
}

// resolveModel 把入参模型名（可能是别名/大小写不同）解析成 canonical ID。
//
// 目录未装配时直接透传入参：没有目录就没有"模型不存在"的依据，
// 让上游去判断比本网关瞎抦更不会错。
func (s *Server) resolveModel(name string) (string, error) {
	if s.opts.Catalog == nil {
		return strings.TrimSpace(name), nil
	}
	m, err := s.opts.Catalog.Resolve(name)
	if err != nil {
		return "", fmt.Errorf("%w：%s", errModelNotFound, name)
	}
	return m.ID, nil
}

// upstreamErrorStatus 返回 writeUpstreamError 将写入的状态码。
//
// 单独抽出来是为了让请求摘要里的 status 与客户端实际收到的一致；
// 两处各写一份 switch 迟早会漂移。
func upstreamErrorStatus(err error) int {
	var ue *UpstreamError
	if !errors.As(err, &ue) {
		return http.StatusBadGateway
	}
	switch {
	case ue.Unauthorized:
		return http.StatusBadGateway
	case ue.RateLimited:
		return http.StatusTooManyRequests
	default:
		if ue.Status >= 400 && ue.Status <= 599 {
			return ue.Status
		}
		return http.StatusBadGateway
	}
}

// writeUpstreamError 把上游错误翻译成 OpenAI 形状的响应。
//
// 鉴权失败分两种（与原版逐字段一致，见 §18.3）：
//   - 本地根本没有可用凭据 → `upstream_auth_required`（用户要做的第一件事是登录）；
//   - 本地有凭据但上游/刷新不认 → `upstream_auth_refresh_failed`（凭据失效）。
//
// 区分依据是 AuthInfo（授权快照）而不是上游文案：上游对不同原因回的都是 401/406，
// 只有本地才知道"我们到底有没有带凭据"。
func (s *Server) writeUpstreamError(w http.ResponseWriter, r *http.Request, err error) {
	var ue *UpstreamError
	if !errors.As(err, &ue) {
		s.writeErrorTyped(w, http.StatusBadGateway, "upstream_error", "upstream_error", err.Error())
		return
	}
	switch {
	case ue.Unauthorized:
		code := "upstream_auth_refresh_failed"
		if s.authMissing(r.Context()) {
			code = "upstream_auth_required"
		}
		s.writeErrorTyped(w, http.StatusBadGateway, "upstream_error", code,
			"上游授权失败，请在控制台重新登录后重试（详情："+ue.Message+"）")
	case ue.RateLimited:
		// 没有上游值时给 1 秒：总比不给头强，客户端会自己退避。
		retry := ue.RetryAfter
		if retry == "" {
			retry = "1"
		}
		w.Header().Set("Retry-After", retry)
		s.writeError(w, http.StatusTooManyRequests, "upstream_rate_limited",
			"上游限流，请稍后重试（详情："+ue.Message+"）")
	default:
		status := ue.Status
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		s.writeErrorTyped(w, status, "upstream_error", "upstream_error", ue.Error())
	}
}

// authMissing 报告"本地当前没有可用上游凭据"。
//
// 只有明确处于未授权态才算 missing；`expired` 不算——过期凭据仍可尝试刷新，
// 刷新失败才是 refresh_failed。AuthInfo 未装配时按"有凭据但被拒"处理（更保守）。
func (s *Server) authMissing(ctx context.Context) bool {
	if s.opts.AuthInfo == nil {
		return false
	}
	switch s.opts.AuthInfo(ctx).Status {
	case "", "unauthenticated", "missing":
		return true
	default:
		return false
	}
}

// nullableFinish 把空完成原因转成 null（OpenAI 的中间片就是 null）。
func nullableFinish(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// writeSSEEvent 把对象序列化后写成一条 SSE 事件。
func writeSSEEvent(w io.Writer, flusher http.Flusher, event any) error {
	return writeSSEFrame(w, flusher, "", event)
}

// writeSSENamedEvent 写带 `event:` 行的 SSE 帧。
//
// Responses 流的 OpenAI 官方格式是“event: <type>\ndata: <json>”，SDK 按事件名分派；
// 只发 data 行时，按规范解析的客户端（以及我们的控制台）会把事件当成 message。
// chat 流不同——它本来就没有事件名，不能共用这条路径（加 event 行会破坏 chat 解析）。
func writeSSENamedEvent(w io.Writer, flusher http.Flusher, name string, event any) error {
	return writeSSEFrame(w, flusher, name, event)
}

// writeSSEFrame 是两条 SSE 写出路径的共用实现；name 为空时只写 data 行。
func writeSSEFrame(w io.Writer, flusher http.Flusher, name string, event any) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if name != "" {
		if _, err := w.Write([]byte("event: " + name + "\n")); err != nil {
			return err
		}
	}
	if _, err := w.Write([]byte(sseDataPrefix)); err != nil {
		return err
	}
	if _, err := w.Write(raw); err != nil {
		return err
	}
	if _, err := w.Write([]byte(sseFrameSuffix)); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

// newChatID 生成对外 id（N-07：本网关自行生成前缀，不冒充上游 id）。
func newChatID() string { return chatCompletionIDPrefix + newShortID() }

// newShortID 生成 16 位十六进制随机串。
func newShortID() string {
	const hex = "0123456789abcdef"
	var buf [16]byte
	var raw [8]byte
	if _, err := readRandom(raw[:]); err != nil {
		// 熵源不可用时退化为时间戳：id 只用于关联，不承担安全职责。
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	for i, b := range raw {
		buf[i*2] = hex[b>>4]
		buf[i*2+1] = hex[b&0x0f]
	}
	return string(buf[:])
}

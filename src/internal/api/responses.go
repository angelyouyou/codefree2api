// responses.go 实现 OpenAI Responses 兼容面（§6.4）：
//
//	POST   /v1/responses
//	GET    /v1/responses/{id}
//	DELETE /v1/responses/{id}
//
// 与 Anthropic 面一样走"Responses 入参 → Chat 规范 → 上游"，但多两件事：
//
//  1. **链式上下文**：`previous_response_id` 指向一条已留档的 response。
//     取回该条的**请求体**（其中已含当时完整对话）+ 它的**答复**，再拼上本次 input。
//     不复用更早的祖先条目：父请求体本身就是全量历史，拼祖先会重复上下文。
//  2. **留档**：`store:true` 时把请求与响应写 SQLite，供 GET/DELETE 与后续链式追问。
//     留档的是**上游请求体**而非客户端原始请求，这样下一次追问无需重跑转换。
//
// 输出形状对齐 §6.4 的 v1.3 实测定稿字段集（含非标准的便捷字段 `output_text`）。

package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"codefree2api/internal/contract"
)

// ResponseStore 是 Responses 留档所需的最小存储能力（由 *store.Store 实现）。
type ResponseStore interface {
	// Put 写入一条留档（同 ID 覆盖）。
	Put(resp contract.StoredResponse) error
	// Get 读取一条留档。
	Get(id string) (contract.StoredResponse, bool, error)
	// Chain 返回从链首到指定 id 的条目序列。
	Chain(id string) ([]contract.StoredResponse, error)
	// Delete 删除一条留档。
	Delete(id string) error
}

// responsesRequest 是 `/v1/responses` 的入参。
type responsesRequest struct {
	// Model 是模型名。
	Model string `json:"model"`
	// Input 可以是字符串或 items 数组。
	Input json.RawMessage `json:"input"`
	// Instructions 是顶层系统提示。
	Instructions string `json:"instructions"`
	// Stream 为真时以 SSE 返回。
	Stream bool `json:"stream"`
	// Store 为真时留档（并允许链式追问）。
	Store bool `json:"store"`
	// PreviousResponseID 指向父 response。
	PreviousResponseID string `json:"previous_response_id"`
	// MaxOutputTokens 是输出上限。
	MaxOutputTokens int `json:"max_output_tokens"`
	// Temperature/TopP 是采样参数。
	Temperature *float64 `json:"temperature"`
	TopP        *float64 `json:"top_p"`
	// Tools 是工具定义。
	Tools json.RawMessage `json:"tools"`
	// ToolChoice 是工具选择策略。
	ToolChoice json.RawMessage `json:"tool_choice"`
	// Reasoning 是推理强度配置（{"effort":"low|medium|high"}），映射为 chat 的 reasoning_effort。
	Reasoning json.RawMessage `json:"reasoning"`
	// ParallelToolCalls 透传。
	ParallelToolCalls *bool `json:"parallel_tool_calls"`
	// Metadata 是附加元数据（原样存回响应）。
	Metadata json.RawMessage `json:"metadata"`
}

// responseItem 是 input 数组里的一个条目。
type responseItem struct {
	// Type 是 message/function_call/function_call_output/reasoning。
	Type string `json:"type"`
	// Role 是 message 的角色。
	Role string `json:"role"`
	// Content 是 message 的内容（字符串或块数组）。
	Content json.RawMessage `json:"content"`
	// CallID 是 function_call(_output) 的调用 id。
	CallID string `json:"call_id"`
	// Name 是 function_call 的函数名。
	Name string `json:"name"`
	// Arguments 是 function_call 的参数 JSON 文本。
	Arguments string `json:"arguments"`
	// Output 是 function_call_output 的结果。
	Output json.RawMessage `json:"output"`
	// Summary 是 reasoning 条目的摘要（本网关不消费，仅避免解析失败）。
	Summary json.RawMessage `json:"summary"`
}

// handleResponses 处理 `POST /v1/responses`。
func (s *Server) handleResponses(w http.ResponseWriter, r *http.Request) {
	if !s.requireGatewayAuth(w, r) {
		return
	}
	if s.opts.Chat == nil {
		s.writeError(w, http.StatusNotImplemented, "responses_unavailable", "本进程未接上游 chat 能力")
		return
	}

	req, ok := s.decodeResponsesRequest(w, r)
	if !ok {
		return
	}
	resolved, ok := s.resolveOpenAIModel(w, req.Model)
	if !ok {
		return
	}

	// 与 chat 面同一处判断：先看有没有凭据，再谈请求体细节（原版顺序相同）。
	if s.authMissing(r.Context()) {
		s.writeErrorTyped(w, http.StatusBadGateway, "upstream_error", "upstream_auth_required",
			"尚未登录 CodeFree：请打开控制台完成授权后再试")
		return
	}

	payload, err := s.responsesToChat(req, resolved)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	sessionID := r.Header.Get("x-session-affinity")
	trace := s.beginTrace()
	defer s.finishTrace(r, trace, "responses", resolved)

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

	respID := responseIDPrefix + newShortID()
	if req.Stream {
		s.streamResponses(w, body, req, resolved, respID, payload, trace)
		return
	}
	s.writeResponsesOnce(w, body, req, resolved, respID, payload, trace)
}

// decodeResponsesRequest 读取并校验 `/v1/responses` 入参；返回 false 表示已写错误响应。
//
// 校验顺序固定为 JSON → model → input：与 chat 面一致，先让客户端改对最外层字段，
// 再谈内容转换；input 缺失用 invalid_request_error + param=input（§6.4）。
func (s *Server) decodeResponsesRequest(w http.ResponseWriter, r *http.Request) (*responsesRequest, bool) {
	var req responsesRequest
	if err := decodeJSONBody(r, chatRequestLimit, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return nil, false
	}
	if strings.TrimSpace(req.Model) == "" {
		// 与原版同码：model_required + param=model（§18.3）。
		s.writeErrorParam(w, http.StatusBadRequest, "model_required", "model", "缺少 model 字段")
		return nil, false
	}
	if len(req.Input) == 0 {
		s.writeErrorParam(w, http.StatusBadRequest, "invalid_request_error", "input", "缺少 input 字段")
		return nil, false
	}
	return &req, true
}

// writeResponsesOnce 处理非流式响应，并按需留档。
func (s *Server) writeResponsesOnce(w http.ResponseWriter, body io.Reader, req *responsesRequest, model, respID string, payload map[string]any, trace *requestTrace) {
	raw, err := io.ReadAll(io.LimitReader(body, maxUpstreamResponseBytes))
	if err != nil {
		trace.fail(http.StatusBadGateway, upstreamReadFailedPrefix+err.Error())
		s.writeError(w, http.StatusBadGateway, "upstream_read_failed", upstreamReadFailedPrefix+err.Error())
		return
	}
	var up upstreamCompletion
	if err := json.Unmarshal(raw, &up); err != nil {
		s.writeError(w, http.StatusBadGateway, "upstream_invalid_json", upstreamInvalidJSONMessage)
		return
	}

	items, outputText, status := responsesNonStreamOutput(&up)
	out := responsesBaseResponse(s.now().Unix(), req, model, respID, status)
	out["output"] = items
	// 非标准便捷字段：§6.4 的控制台"任务调用视图"依赖它。
	out["output_text"] = outputText
	out["usage"] = responsesUsage(up.Usage)
	trace.addUsage(up.Usage)

	writeJSON(w, http.StatusOK, out)

	if req.Store {
		trace.linkResponse(respID, s.persistResponse(respID, model, req.PreviousResponseID, payload, out))
	}
}

// responsesBaseResponse 组装非流式 Responses 响应的公共字段。
//
// status 只影响 status 与 incomplete_details 两处；流式终帧手写同一份形状，
// 两处必须保持字段集一致，避免客户端在流式/非流式入口看到不同字段。
func responsesBaseResponse(createdAt int64, req *responsesRequest, model, respID, status string) map[string]any {
	out := map[string]any{
		fieldID:                 respID,
		fieldObject:             "response",
		fieldCreatedAt:          createdAt,
		fieldStatus:             status,
		fieldError:              nil,
		"incomplete_details":    nil,
		fieldModel:              model,
		fieldParallelToolCalls:  true,
		fieldPreviousResponseID: nullableString(req.PreviousResponseID),
		fieldStore:              req.Store,
	}
	if status == "incomplete" {
		out["incomplete_details"] = map[string]any{fieldReason: "max_output_tokens"}
	}
	if req.ParallelToolCalls != nil {
		out["parallel_tool_calls"] = *req.ParallelToolCalls
	}
	if len(req.Metadata) > 0 {
		out["metadata"] = req.Metadata
	}
	return out
}

// responsesNonStreamOutput 把上游首个候选转成 Responses 的 output 条目、正文与状态。
func responsesNonStreamOutput(up *upstreamCompletion) ([]any, string, string) {
	if len(up.Choices) == 0 {
		return nil, "", "completed"
	}
	choice := up.Choices[0]
	msg := choice.Message
	reasoning := firstNonNil(msg.ReasoningContent, msg.Reasoning, msg.ReasonContent)
	outputText := ""
	if msg.Content != nil {
		outputText = *msg.Content
	}
	status := "completed"
	if deref(choice.FinishReason) == "length" {
		status = "incomplete"
	}
	var items []any
	if item := responsesMessageItem(outputText, reasoning); item != nil {
		items = append(items, item)
	}
	items = append(items, responsesFunctionItems(msg.ToolCalls)...)
	return items, outputText, status
}

// responsesMessageItem 组装 output 里的 message 条目；无内容时返回 nil。
func responsesMessageItem(text, reasoning string) map[string]any {
	if text == "" && reasoning == "" {
		return nil
	}
	content := []any{}
	if text != "" {
		content = append(content, map[string]any{
			fieldType: "output_text", fieldText: text, "annotations": []any{},
		})
	}
	item := map[string]any{
		fieldID: messageIDPrefix + newShortID(), fieldType: "message", fieldRole: "assistant",
		fieldStatus: "completed", fieldContent: content,
	}
	return item
}

// responsesFunctionItems 把上游 tool_calls 转成 function_call 输出条目。
func responsesFunctionItems(raw json.RawMessage) []any {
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
	out := make([]any, 0, len(calls))
	for _, c := range calls {
		out = append(out, map[string]any{
			fieldID: functionCallIDPrefix + newShortID(), fieldType: "function_call", fieldStatus: "completed",
			fieldCallID: c.ID, fieldName: c.Function.Name, fieldArguments: c.Function.Arguments,
		})
	}
	return out
}

// responsesUsage 把上游 usage 转成 Responses 形状。
func responsesUsage(raw json.RawMessage) map[string]any {
	var u struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		TotalTokens         int `json:"total_tokens"`
		PromptTokensDetails struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &u)
	}
	total := u.TotalTokens
	if total == 0 {
		total = u.PromptTokens + u.CompletionTokens
	}
	return map[string]any{
		"input_tokens":          u.PromptTokens,
		"input_tokens_details":  map[string]any{"cached_tokens": u.PromptTokensDetails.CachedTokens},
		"output_tokens":         u.CompletionTokens,
		"output_tokens_details": map[string]any{"reasoning_tokens": u.CompletionTokensDetails.ReasoningTokens},
		"total_tokens":          total,
	}
}

// handleResponseByID 处理 `GET /v1/responses/{id}`。
func (s *Server) handleResponseByID(w http.ResponseWriter, r *http.Request) {
	if !s.requireGatewayAuth(w, r) {
		return
	}
	if s.opts.ResponseStore == nil {
		s.writeError(w, http.StatusNotImplemented, "responses_store_unavailable", "未启用留档存储")
		return
	}
	id := r.PathValue("id")
	stored, ok, err := s.opts.ResponseStore.Get(id)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if !ok {
		s.writeError(w, http.StatusNotFound, "response_not_found", "response 不存在："+id)
		return
	}
	var out responseDetail
	if err := json.Unmarshal([]byte(stored.ResponseJSON), &out); err != nil {
		s.writeError(w, http.StatusInternalServerError, "store_corrupt", "留档内容已损坏")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleDeleteResponse 处理 `DELETE /v1/responses/{id}`。
func (s *Server) handleDeleteResponse(w http.ResponseWriter, r *http.Request) {
	if !s.requireGatewayAuth(w, r) {
		return
	}
	if s.opts.ResponseStore == nil {
		s.writeError(w, http.StatusNotImplemented, "responses_store_unavailable", "未启用留档存储")
		return
	}
	id := r.PathValue("id")
	if _, ok, err := s.opts.ResponseStore.Get(id); err != nil {
		s.writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	} else if !ok {
		s.writeError(w, http.StatusNotFound, "response_not_found", "response 不存在："+id)
		return
	}
	if err := s.opts.ResponseStore.Delete(id); err != nil {
		s.writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, deleteResponse{ID: id, Object: "response.deleted", Deleted: true})
}

// responseDetail 是留档响应的原样透传。
//
// 为什么是 map 而不是强类型：详情端点展示的是上游协议响应（Responses 或 Chat
// Completions 都可能写入），字段随协议版本变化；前端只做 JSON 展示与复制。
// 列表契约仍然用 consoleHistoryItem 收敛，不要把两者混成一个类型。
type responseDetail map[string]any

// deleteResponse 是删除留档记录的响应体。
type deleteResponse struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Deleted bool   `json:"deleted"`
}

// persistResponse 留档一次响应；失败只记日志，不影响已经返回给客户端的结果。
// 返回 true 表示留档成功，调用方据此把请求摘要关联到这条留档。
func (s *Server) persistResponse(id, model, prev string, payload map[string]any, response any) bool {
	if s.opts.ResponseStore == nil {
		return false
	}
	reqJSON, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	respJSON, err := json.Marshal(response)
	if err != nil {
		return false
	}
	rec := contract.StoredResponse{
		ID:                 id,
		CreatedAt:          s.now(),
		Model:              model,
		RequestJSON:        string(reqJSON),
		ResponseJSON:       string(respJSON),
		PreviousResponseID: prev,
	}
	if err := s.opts.ResponseStore.Put(rec); err != nil {
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("响应留档失败", "id", id, "err", err)
		}
		return false
	}
	return true
}

// decodeStoredMessages 从留档的上游请求体里取出 messages。
func decodeStoredMessages(requestJSON string) []any {
	var payload struct {
		Messages []any `json:"messages"`
	}
	if err := json.Unmarshal([]byte(requestJSON), &payload); err != nil {
		return nil
	}
	return payload.Messages
}

// storedAssistantMessage 从留档的响应体里还原一条 assistant 消息。
func storedAssistantMessage(responseJSON string) map[string]any {
	var resp storedResponse
	if err := json.Unmarshal([]byte(responseJSON), &resp); err != nil {
		return nil
	}
	text := storedResponseText(&resp)
	calls := storedResponseToolCalls(&resp)
	if text == "" && len(calls) == 0 {
		return nil
	}
	msg := map[string]any{fieldRole: "assistant", fieldContent: text}
	if len(calls) > 0 {
		msg["tool_calls"] = calls
	}
	return msg
}

// storedResponse 是留档响应体的最小视图（只取还原对话需要的字段）。
type storedResponse struct {
	// OutputText 是非标准便捷字段，优先用它，缺省再从 output 块里拼。
	OutputText string `json:"output_text"`
	// Output 是响应条目数组。
	Output []storedResponseItem `json:"output"`
}

// storedResponseItem 是留档 output 数组里的一项。
type storedResponseItem struct {
	// Type 是 message/function_call/reasoning。
	Type string `json:"type"`
	// Content 是 message 的内容块。
	Content []storedContentBlock `json:"content"`
	// CallID/Name/Arguments 是 function_call 的调用信息。
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// storedContentBlock 是 message 内容块的文本视图。
type storedContentBlock struct {
	// Type 是 output_text 等块类型。
	Type string `json:"type"`
	// Text 是块文本。
	Text string `json:"text"`
}

// storedResponseText 取留档响应的正文：优先 output_text，缺失时拼 output_text 块。
func storedResponseText(resp *storedResponse) string {
	if resp.OutputText != "" {
		return resp.OutputText
	}
	var b strings.Builder
	for _, item := range resp.Output {
		for _, block := range item.Content {
			if block.Type == "output_text" {
				b.WriteString(block.Text)
			}
		}
	}
	return b.String()
}

// storedResponseToolCalls 从留档响应的 output 里还原 assistant.tool_calls。
func storedResponseToolCalls(resp *storedResponse) []any {
	var calls []any
	for _, item := range resp.Output {
		if item.Type != "function_call" {
			continue
		}
		calls = append(calls, map[string]any{
			fieldID: item.CallID, fieldType: "function",
			fieldFunction: map[string]any{fieldName: item.Name, fieldArguments: item.Arguments},
		})
	}
	return calls
}

// rawToText 把 JSON 字符串/数字/对象压成文本（function_call_output.output 可能是任意值）。
func rawToText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", errors.New("output 不是合法 JSON")
	}
	if object, ok := v.(map[string]any); ok {
		if text, ok := object["content"].(string); ok {
			return text, nil
		}
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// nullableString 把空串转成 nil（OpenAI 的 previous_response_id 缺省是 null）。
func nullableString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

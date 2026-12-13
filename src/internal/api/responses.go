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
	"fmt"
	"io"
	"net/http"
	"strings"

	"codefree2api/internal/store"
)

// ResponseStore 是 Responses 留档所需的最小存储能力（由 store.Store 实现）。
type ResponseStore interface {
	// Put 写入一条留档（同 ID 覆盖）。
	Put(resp store.StoredResponse) error
	// Get 读取一条留档。
	Get(id string) (store.StoredResponse, bool, error)
	// Chain 返回从链首到指定 id 的条目序列。
	Chain(id string) ([]store.StoredResponse, error)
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

// responsesToChat 把 Responses 请求转成 chat completions 请求体。
func (s *Server) responsesToChat(req *responsesRequest, model string) (map[string]any, error) {
	msgs, err := s.responsesHistoryMessages(req)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(req.Instructions) != "" {
		// instructions 放在最前面：它等价于系统提示，顺序错会被当成后置修正。
		msgs = append([]any{map[string]any{fieldRole: roleSystem, fieldContent: req.Instructions}}, msgs...)
	}

	input, err := responseInputToChat(req.Input)
	if err != nil {
		return nil, err
	}
	msgs = append(msgs, input...)

	payload := map[string]any{
		fieldModel:    model,
		fieldMessages: msgs,
		fieldStream:   req.Stream,
	}
	if err := applyResponsesOptions(payload, req); err != nil {
		return nil, err
	}
	return payload, nil
}

// responsesHistoryMessages 还原 previous_response_id 指向的完整历史。
//
// 父请求体本身已是全量对话，只取链尾一条再拼父答复即可；拼祖先会重复上下文。
// 未启用留档存储时明确报错，而不是静默丢掉历史让模型"失忆"。
func (s *Server) responsesHistoryMessages(req *responsesRequest) ([]any, error) {
	if strings.TrimSpace(req.PreviousResponseID) == "" {
		return nil, nil
	}
	if s.opts.ResponseStore == nil {
		return nil, errors.New("previous_response_id 需要启用留档存储（当前未装配）")
	}
	chain, err := s.opts.ResponseStore.Chain(req.PreviousResponseID)
	if err != nil {
		return nil, fmt.Errorf("读取 previous_response_id 失败：%w", err)
	}
	if len(chain) == 0 {
		return nil, fmt.Errorf("previous_response_id %q 不存在", req.PreviousResponseID)
	}
	prev := chain[len(chain)-1]
	msgs := decodeStoredMessages(prev.RequestJSON)
	if reply := storedAssistantMessage(prev.ResponseJSON); reply != nil {
		msgs = append(msgs, reply)
	}
	return msgs, nil
}

// applyResponsesOptions 把 Responses 的采样/工具参数追加到 chat 请求体。
//
// 逐项只在客户端显式给出时写入：缺省值交给上游，避免网关替客户端做决定。
func applyResponsesOptions(payload map[string]any, req *responsesRequest) error {
	if req.MaxOutputTokens > 0 {
		payload["max_tokens"] = req.MaxOutputTokens
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		payload["top_p"] = *req.TopP
	}
	if req.ParallelToolCalls != nil {
		payload["parallel_tool_calls"] = *req.ParallelToolCalls
	}
	return applyResponsesTools(payload, req)
}

// applyResponsesTools 转换并写入 tools 与 tool_choice。
//
// tools 转换失败必须整体失败：静默丢弃会让模型"看起来能用工具但永远不调用"。
func applyResponsesTools(payload map[string]any, req *responsesRequest) error {
	if len(req.Tools) > 0 {
		converted, err := convertResponseTools(req.Tools)
		if err != nil {
			return err
		}
		if len(converted) > 0 {
			payload["tools"] = converted
		}
	}
	if len(req.ToolChoice) == 0 {
		return nil
	}
	var choice any
	if err := json.Unmarshal(req.ToolChoice, &choice); err != nil {
		return fmt.Errorf("tool_choice 不是合法 JSON：%w", err)
	}
	payload["tool_choice"] = choice
	return nil
}

// responseInputToChat 把 input（字符串或 items 数组）转成 chat 消息。
func responseInputToChat(raw json.RawMessage) ([]any, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		if strings.TrimSpace(text) == "" {
			return nil, errors.New("input 不能为空字符串")
		}
		return []any{map[string]any{fieldRole: "user", fieldContent: text}}, nil
	}

	var items []responseItem
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, errors.New("input 必须是字符串或条目数组")
	}
	if len(items) == 0 {
		return nil, errors.New("input 数组不能为空")
	}

	out := make([]any, 0, len(items))
	for i, item := range items {
		msg, ok, err := responseItemToChat(item, i)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, msg)
		}
	}
	return out, nil
}

// responseItemToChat 转换 input 数组里的一项；ok 为 false 表示该类型不产出消息
// （历史 reasoning 是输出而非输入，回传会让模型把自己的思考当成用户输入）。
func responseItemToChat(item responseItem, index int) (map[string]any, bool, error) {
	switch item.Type {
	case "", fieldMessage:
		return responseMessageItem(item, index)
	case "function_call":
		// 客户端把历史工具调用回传时，要还原成 assistant.tool_calls。
		return map[string]any{
			fieldRole: "assistant",
			fieldToolCalls: []any{map[string]any{
				fieldID: item.CallID, fieldType: "function",
				fieldFunction: map[string]any{fieldName: item.Name, fieldArguments: item.Arguments},
			}},
		}, true, nil
	case "function_call_output":
		text, err := rawToText(item.Output)
		if err != nil {
			return nil, false, fmt.Errorf("input 第 %d 项：%w", index+1, err)
		}
		return map[string]any{
			fieldRole: "tool", fieldToolCallID: item.CallID, fieldContent: text,
		}, true, nil
	case "reasoning":
		return nil, false, nil
	default:
		return nil, false, fmt.Errorf("input 第 %d 项类型 %q 不支持", index+1, item.Type)
	}
}

// responseMessageItem 把 message 条目转成 chat 消息（role 缺省按 user 处理）。
func responseMessageItem(item responseItem, index int) (map[string]any, bool, error) {
	role := item.Role
	if role == "" {
		role = "user"
	}
	content, err := responseContentToChat(item.Content)
	if err != nil {
		return nil, false, fmt.Errorf("input 第 %d 项：%w", index+1, err)
	}
	return map[string]any{fieldRole: role, fieldContent: content}, true, nil
}

// responseContentToChat 把 message.content（字符串或块数组）压成 chat content。
//
// 纯文本压成字符串（上游最稳），含图片时保留数组形状。
func responseContentToChat(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}
	var blocks []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL string `json:"image_url"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, errors.New("content 必须是字符串或内容块数组")
	}
	var texts []string
	var parts []any
	for _, b := range blocks {
		switch b.Type {
		case "input_text", "output_text", "text", "":
			texts = append(texts, b.Text)
			parts = append(parts, map[string]any{fieldType: "text", fieldText: b.Text})
		case "input_image":
			url := b.ImageURL
			if url == "" {
				return nil, errors.New("input_image 缺少 image_url")
			}
			parts = append(parts, map[string]any{fieldType: "image_url", fieldImageURL: map[string]any{fieldURL: url}})
		default:
			return nil, fmt.Errorf("内容块类型 %q 不支持", b.Type)
		}
	}
	if len(parts) == len(texts) {
		// 全是文本：压成字符串。
		return strings.Join(texts, ""), nil
	}
	return parts, nil
}

// convertResponseTools 把 Responses 的工具定义转成 chat function 定义。
//
// Responses 的 function 工具是扁平的（name/parameters 在顶层），与 chat 的
// `{type:function,function:{...}}` 不同；内置工具（web_search 等）上游无对应能力。
func convertResponseTools(raw json.RawMessage) ([]any, error) {
	var tools []struct {
		Type        string          `json:"type"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	}
	if err := json.Unmarshal(raw, &tools); err != nil {
		return nil, fmt.Errorf("tools 不是合法数组：%w", err)
	}
	out := make([]any, 0, len(tools))
	for _, t := range tools {
		if t.Type != "" && t.Type != "function" {
			// 内置工具（web_search/file_search/computer_use…）需要上游支持，
			// 静默丢弃会让模型"看起来能用但永远不调用"，因此明确报错。
			return nil, fmt.Errorf("内置工具 %q 不受支持，仅支持 type=function", t.Type)
		}
		fn := map[string]any{fieldName: t.Name}
		if t.Description != "" {
			fn["description"] = t.Description
		}
		if len(t.Parameters) > 0 {
			fn["parameters"] = t.Parameters
		} else {
			fn["parameters"] = map[string]any{fieldType: "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{fieldType: "function", fieldFunction: fn})
	}
	return out, nil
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
	// 非标准便捷字段：§6.4 的控制台"Responses 测试视图"依赖它。
	out["output_text"] = outputText
	out["usage"] = responsesUsage(up.Usage)
	trace.addUsage(up.Usage)

	writeJSON(w, http.StatusOK, out)

	if req.Store {
		s.persistResponse(respID, model, req.PreviousResponseID, payload, out)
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

// streamResponses 把上游流转换成 Responses 事件流（§6.4）。
func (s *Server) streamResponses(w http.ResponseWriter, body io.Reader, req *responsesRequest, model, respID string, payload map[string]any, trace *requestTrace) {
	flusher, ok := beginSSEStream(w)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, "stream_unsupported", "当前连接不支持流式输出")
		return
	}
	state := newResponsesStreamState(s, w, flusher, req, model, respID, trace)
	state.writeCreated()
	state.run(newChunkReader(body))
	state.finish(payload)
}

// responsesStreamState 维护一次 Responses 流式输出的全部可变状态。
//
// 拆成状态对象而不是在函数里堆局部变量：事件序号、已打开条目、工具调用状态
// 要被"读片"与"收尾"两个阶段共享；写成一个超大函数最容易出现 seq 重复或漏发 done。
type responsesStreamState struct {
	// srv 用于收尾留档与时钟。
	srv *Server
	// w/flusher 是下游输出端。
	w       http.ResponseWriter
	flusher http.Flusher
	// req 是原始入参（收尾留档要复用 previous_response_id/store）。
	req *responsesRequest
	// model/respID 是本条响应的对外标识。
	model  string
	respID string
	// trace 记录流中读到的用量与错误。
	trace *requestTrace
	// created 是响应创建时间（Unix 秒）。
	created int64
	// itemID 固定给消息条目的 id（与 output_index 0 对应）。
	itemID string
	// seq 是下一条事件的 sequence_number。
	seq int
	// text/reasoning 累积正文与思维链。
	text      strings.Builder
	reasoning strings.Builder
	// itemOpen 标记 message 条目是否已发过 output_item.added。
	itemOpen bool
	// toolStates 跟踪每个工具调用已发出的信息：index → 状态。
	// Responses 要求每个 function_call 先 added、再 arguments.delta、最后 done。
	toolStates map[int]*responsesToolState
	// usage 是上游终片的用量原始 JSON。
	usage json.RawMessage
	// finishReason 是上游给的结束原因（中间片为空）。
	finishReason string
}

// newResponsesStreamState 初始化流式状态；消息 id 在这里一次定好，保证 added/done 一致。
func newResponsesStreamState(s *Server, w http.ResponseWriter, flusher http.Flusher, req *responsesRequest, model, respID string, trace *requestTrace) *responsesStreamState {
	return &responsesStreamState{
		srv: s, w: w, flusher: flusher, req: req, model: model, respID: respID, trace: trace,
		created: s.now().Unix(), itemID: messageIDPrefix + newShortID(),
		toolStates: map[int]*responsesToolState{},
	}
}

// emit 写一条事件并递增序号。
//
// 所有事件都从这里走：sequence_number 只在一个地方生成，调用点不再手写，
// 否则新增一条事件时极容易忘记 seq++ 而让 SDK 判序号断裂。
func (st *responsesStreamState) emit(event map[string]any) {
	event["sequence_number"] = st.seq
	name, _ := event[fieldType].(string)
	_ = writeSSENamedEvent(st.w, st.flusher, name, event)
	st.seq++
}

// writeCreated 写 response.created（流的第一条事件）。
func (st *responsesStreamState) writeCreated() {
	st.emit(map[string]any{
		fieldType: "response.created",
		fieldResponse: map[string]any{
			fieldID: st.respID, fieldObject: "response", fieldCreatedAt: st.created, fieldStatus: "in_progress",
			fieldModel: st.model, fieldOutput: []any{}, fieldError: nil, "incomplete_details": nil,
			fieldParallelToolCalls: true, fieldPreviousResponseID: nullableString(st.req.PreviousResponseID),
			fieldStore: st.req.Store,
		},
	})
}

// run 读上游流直到结束；读失败时发 error 事件（流已开，无法再改状态码）。
func (st *responsesStreamState) run(reader *chunkReader) {
	for {
		chunk, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			st.emit(map[string]any{
				fieldType: "error", "code": "upstream_stream_error", fieldMessage: err.Error(),
			})
			return
		}
		st.absorb(chunk)
		st.emitChunk(chunk)
	}
}

// absorb 累积分片里的终态信息（用量、finish_reason），与事件写出解耦。
func (st *responsesStreamState) absorb(chunk *chatChunk) {
	if len(chunk.Usage) > 0 {
		st.usage = chunk.Usage
		st.trace.addUsage(chunk.Usage)
	}
	if chunk.Delta.FinishReason != "" {
		st.finishReason = chunk.Delta.FinishReason
	}
}

// emitChunk 按"思维链 → 工具调用 → 正文"的顺序写出一片的增量事件。
//
// 顺序与原实现一致：同一片里同时带工具与正文时，客户端先看到工具事件。
func (st *responsesStreamState) emitChunk(chunk *chatChunk) {
	// 思维链走独立事件名：Responses 的 reasoning 文本与 output_text 是两类增量。
	if chunk.Delta.Reasoning != "" {
		st.emitReasoning(chunk.Delta.Reasoning)
	}
	// 工具调用增量：这是之前缺的一块，SDK 靠它才能边读边执行。
	if len(chunk.Delta.ToolCalls) > 0 {
		st.emitToolDeltas(chunk.Delta.ToolCalls)
	}
	if chunk.Delta.Content != "" {
		st.emitContent(chunk.Delta.Content)
	}
}

// emitReasoning 累积并写出一条 reasoning_text.delta。
func (st *responsesStreamState) emitReasoning(delta string) {
	st.reasoning.WriteString(delta)
	st.emit(map[string]any{
		fieldType: "response.reasoning_text.delta", fieldDelta: delta,
		fieldItemID: st.itemID, fieldOutputIndex: 0, fieldContentIndex: 0,
	})
}

// emitContent 按需先补 output_item.added，再写 output_text.delta。
func (st *responsesStreamState) emitContent(delta string) {
	if !st.itemOpen {
		// output_item.added 必须先于任何 delta：SDK 靠它建条目。
		st.emit(map[string]any{
			fieldType: "response.output_item.added", fieldOutputIndex: 0,
			fieldItem: map[string]any{
				fieldID: st.itemID, fieldType: "message", fieldRole: "assistant",
				fieldStatus: "in_progress", fieldContent: []any{},
			},
		})
		st.itemOpen = true
	}
	st.text.WriteString(delta)
	st.emit(map[string]any{
		fieldType: "response.output_text.delta", fieldDelta: delta,
		fieldItemID: st.itemID, fieldOutputIndex: 0, fieldContentIndex: 0,
	})
}

// emitToolDeltas 逐项处理上游 tool_calls 增量。
func (st *responsesStreamState) emitToolDeltas(raw json.RawMessage) {
	for _, tc := range parseResponseToolDeltas(raw) {
		st.applyToolDelta(tc)
	}
}

// applyToolDelta 处理单个工具增量的"首片建条目 / 后续补参数"。
func (st *responsesStreamState) applyToolDelta(tc responseToolDelta) {
	state, exists := st.toolStates[tc.Index]
	if !exists {
		state = &responsesToolState{
			itemID: functionCallIDPrefix + newShortID(), outputIndex: len(st.toolStates) + 1,
			callID: tc.ID, name: tc.Function.Name,
		}
		st.toolStates[tc.Index] = state
		st.writeToolAdded(state)
	}
	// 后续增量可能只带 arguments，不带 id/name；补上更全的值。
	if tc.ID != "" {
		state.callID = tc.ID
	}
	if tc.Function.Name != "" {
		state.name = tc.Function.Name
	}
	if tc.Function.Arguments != "" {
		state.args.WriteString(tc.Function.Arguments)
		st.emit(map[string]any{
			fieldType: "response.function_call_arguments.delta", fieldItemID: state.itemID,
			fieldOutputIndex: state.outputIndex, fieldDelta: tc.Function.Arguments,
		})
	}
}

// writeToolAdded 写第一个工具调用增量对应的 output_item.added。
func (st *responsesStreamState) writeToolAdded(state *responsesToolState) {
	st.emit(map[string]any{
		fieldType: "response.output_item.added", fieldOutputIndex: state.outputIndex,
		fieldItem: map[string]any{
			fieldID: state.itemID, fieldType: "function_call", fieldStatus: "in_progress",
			fieldCallID: state.callID, fieldName: state.name, fieldArguments: "",
		},
	})
}

// finish 写出各条目的 done、response.completed 与 [DONE]，最后按需留档。
func (st *responsesStreamState) finish(payload map[string]any) {
	status := "completed"
	if st.finishReason == "length" {
		status = "incomplete"
	}
	items := st.completeItems()
	final := map[string]any{
		fieldID: st.respID, fieldObject: "response", fieldCreatedAt: st.created, fieldStatus: status,
		fieldModel: st.model, fieldOutput: items, fieldOutputText: st.text.String(),
		fieldError: nil, fieldParallelToolCalls: true,
		fieldPreviousResponseID: nullableString(st.req.PreviousResponseID), fieldStore: st.req.Store,
		fieldUsage: responsesUsage(st.usage),
	}
	if status == "incomplete" {
		final["incomplete_details"] = map[string]any{fieldReason: "max_output_tokens"}
	} else {
		final["incomplete_details"] = nil
	}
	st.emit(map[string]any{fieldType: "response.completed", fieldResponse: final})
	_, _ = st.w.Write([]byte(sseDoneFrame))
	st.flusher.Flush()

	if st.req.Store {
		st.srv.persistResponse(st.respID, st.model, st.req.PreviousResponseID, payload, final)
	}
}

// completeItems 收尾已打开的消息/思维链/工具条目，写各自的 output_item.done 并返回 output 数组。
func (st *responsesStreamState) completeItems() []any {
	var items []any
	if st.itemOpen || st.text.Len() > 0 {
		item := responsesMessageItem(st.text.String(), st.reasoning.String())
		item["id"] = st.itemID
		st.emit(map[string]any{
			fieldType: "response.output_item.done", fieldOutputIndex: 0, fieldItem: item,
		})
		items = append(items, item)
	}
	if st.reasoning.Len() > 0 {
		items = append(items, map[string]any{
			fieldID: reasoningIDPrefix + newShortID(), fieldType: "reasoning", fieldStatus: "completed",
			"summary": []any{map[string]any{fieldType: "summary_text", fieldText: st.reasoning.String()}},
		})
	}
	// 工具调用收尾：按 output_index 排序保证与 added 一致，每个都要 done。
	for _, idx := range sortedToolIndexes(st.toolStates) {
		state := st.toolStates[idx]
		item := map[string]any{
			fieldID: state.itemID, fieldType: "function_call", fieldStatus: "completed",
			fieldCallID: state.callID, fieldName: state.name, fieldArguments: state.args.String(),
		}
		st.emit(map[string]any{
			fieldType: "response.output_item.done", fieldOutputIndex: state.outputIndex, fieldItem: item,
		})
		items = append(items, item)
	}
	return items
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
	var out json.RawMessage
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
	writeJSON(w, http.StatusOK, map[string]any{
		fieldID: id, fieldObject: "response.deleted", "deleted": true,
	})
}

// persistResponse 留档一次响应；失败只记日志，不影响已经返回给客户端的结果。
func (s *Server) persistResponse(id, model, prev string, payload map[string]any, response any) {
	if s.opts.ResponseStore == nil {
		return
	}
	reqJSON, err := json.Marshal(payload)
	if err != nil {
		return
	}
	respJSON, err := json.Marshal(response)
	if err != nil {
		return
	}
	rec := store.StoredResponse{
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
	}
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
	if text, ok := v.(map[string]any)["content"]; ok {
		if s, ok := text.(string); ok {
			return s, nil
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

// responsesToolState 是一个正在流式生成的 function_call 条目。
type responsesToolState struct {
	// itemID 是对外的 fc_ 标识。
	itemID string
	// outputIndex 是它在 output 数组中的下标（0 预留给 message）。
	outputIndex int
	// callID 是上游的调用 id。
	callID string
	// name 是函数名。
	name string
	// args 累积参数增量。
	args strings.Builder
}

// responseToolDelta 是上游 tool_calls 增量里的一项。
type responseToolDelta struct {
	// Index 是工具调用下标。
	Index int `json:"index"`
	// ID 是调用 id（通常只在首片出现）。
	ID string `json:"id"`
	// Function 包含名字与参数增量。
	Function struct {
		// Name 是函数名。
		Name string `json:"name"`
		// Arguments 是参数的部分 JSON 文本。
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// parseResponseToolDeltas 解析上游 tool_calls 增量；形状异常时返回空切片。
func parseResponseToolDeltas(raw json.RawMessage) []responseToolDelta {
	var out []responseToolDelta
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// sortedToolIndexes 返回已出现的工具下标（升序）。
func sortedToolIndexes(states map[int]*responsesToolState) []int {
	out := make([]int, 0, len(states))
	for k := range states {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

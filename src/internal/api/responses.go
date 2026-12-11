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

	var req responsesRequest
	if err := decodeJSONBody(r, chatRequestLimit, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.Model) == "" {
		// 与原版同码：model_required + param=model（§18.3）。
		s.writeErrorParam(w, http.StatusBadRequest, "model_required", "model", "缺少 model 字段")
		return
	}
	if len(req.Input) == 0 {
		s.writeErrorParam(w, http.StatusBadRequest, "invalid_request_error", "input", "缺少 input 字段")
		return
	}

	resolved, err := s.resolveModel(req.Model)
	if err != nil {
		if errors.Is(err, errModelNotFound) {
			// 与 chat 面同约定：未知模型是"参数不合法"（400 + param=model），不是"端点不存在"。
			s.writeErrorParam(w, http.StatusBadRequest, "model_not_found", "model", err.Error())
			return
		}
		s.writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}

	// 与 chat 面同一处判断：先看有没有凭据，再谈请求体细节（原版顺序相同）。
	if s.authMissing(r.Context()) {
		s.writeErrorTyped(w, http.StatusBadGateway, "upstream_error", "upstream_auth_required",
			"尚未登录 CodeFree：请打开控制台完成授权后再试")
		return
	}

	payload, err := s.responsesToChat(&req, resolved)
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

	respID := "resp_" + newShortID()
	if req.Stream {
		s.streamResponses(w, body, &req, resolved, respID, payload, trace)
		return
	}
	s.writeResponsesOnce(w, body, &req, resolved, respID, payload, trace)
}

// responsesToChat 把 Responses 请求转成 chat completions 请求体。
func (s *Server) responsesToChat(req *responsesRequest, model string) (map[string]any, error) {
	msgs := make([]any, 0, 8)

	// 链式上下文：父请求体已是全量历史，直接复用；缺它时请求会"失忆"。
	if strings.TrimSpace(req.PreviousResponseID) != "" {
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
		msgs = append(msgs, decodeStoredMessages(prev.RequestJSON)...)
		if reply := storedAssistantMessage(prev.ResponseJSON); reply != nil {
			msgs = append(msgs, reply)
		}
	}

	if strings.TrimSpace(req.Instructions) != "" {
		// instructions 放在最前面：它等价于系统提示，顺序错会被当成后置修正。
		msgs = append([]any{map[string]any{"role": "system", "content": req.Instructions}}, msgs...)
	}

	input, err := responseInputToChat(req.Input)
	if err != nil {
		return nil, err
	}
	msgs = append(msgs, input...)

	payload := map[string]any{
		"model":    model,
		"messages": msgs,
		"stream":   req.Stream,
	}
	if req.MaxOutputTokens > 0 {
		payload["max_tokens"] = req.MaxOutputTokens
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		payload["top_p"] = *req.TopP
	}
	if len(req.Tools) > 0 {
		converted, err := convertResponseTools(req.Tools)
		if err != nil {
			return nil, err
		}
		if len(converted) > 0 {
			payload["tools"] = converted
		}
	}
	if len(req.ToolChoice) > 0 {
		var tc any
		if err := json.Unmarshal(req.ToolChoice, &tc); err != nil {
			return nil, fmt.Errorf("tool_choice 不是合法 JSON：%w", err)
		}
		payload["tool_choice"] = tc
	}
	if req.ParallelToolCalls != nil {
		payload["parallel_tool_calls"] = *req.ParallelToolCalls
	}
	return payload, nil
}

// responseInputToChat 把 input（字符串或 items 数组）转成 chat 消息。
func responseInputToChat(raw json.RawMessage) ([]any, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		if strings.TrimSpace(text) == "" {
			return nil, errors.New("input 不能为空字符串")
		}
		return []any{map[string]any{"role": "user", "content": text}}, nil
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
		switch item.Type {
		case "", "message":
			role := item.Role
			if role == "" {
				role = "user"
			}
			content, err := responseContentToChat(item.Content)
			if err != nil {
				return nil, fmt.Errorf("input 第 %d 项：%w", i+1, err)
			}
			out = append(out, map[string]any{"role": role, "content": content})
		case "function_call":
			// 客户端把历史工具调用回传时，要还原成 assistant.tool_calls。
			out = append(out, map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id": item.CallID, "type": "function",
					"function": map[string]any{"name": item.Name, "arguments": item.Arguments},
				}},
			})
		case "function_call_output":
			text, err := rawToText(item.Output)
			if err != nil {
				return nil, fmt.Errorf("input 第 %d 项：%w", i+1, err)
			}
			out = append(out, map[string]any{
				"role": "tool", "tool_call_id": item.CallID, "content": text,
			})
		case "reasoning":
			// 历史 reasoning 条目不回传（同 Anthropic 面：上游的 reasoning 是输出）。
			continue
		default:
			return nil, fmt.Errorf("input 第 %d 项类型 %q 不支持", i+1, item.Type)
		}
	}
	return out, nil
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
			parts = append(parts, map[string]any{"type": "text", "text": b.Text})
		case "input_image":
			url := b.ImageURL
			if url == "" {
				return nil, errors.New("input_image 缺少 image_url")
			}
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}})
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
		fn := map[string]any{"name": t.Name}
		if t.Description != "" {
			fn["description"] = t.Description
		}
		if len(t.Parameters) > 0 {
			fn["parameters"] = t.Parameters
		} else {
			fn["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{"type": "function", "function": fn})
	}
	return out, nil
}

// writeResponsesOnce 处理非流式响应，并按需留档。
func (s *Server) writeResponsesOnce(w http.ResponseWriter, body io.Reader, req *responsesRequest, model, respID string, payload map[string]any, trace *requestTrace) {
	raw, err := io.ReadAll(io.LimitReader(body, 8<<20))
	if err != nil {
		trace.fail(http.StatusBadGateway, "读取上游响应失败："+err.Error())
		s.writeError(w, http.StatusBadGateway, "upstream_read_failed", "读取上游响应失败："+err.Error())
		return
	}
	var up struct {
		Choices []struct {
			Message struct {
				Content          *string         `json:"content"`
				ReasoningContent *string         `json:"reasoning_content"`
				Reasoning        *string         `json:"reasoning"`
				ReasonContent    *string         `json:"reason_content"`
				ToolCalls        json.RawMessage `json:"tool_calls"`
			} `json:"message"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &up); err != nil {
		s.writeError(w, http.StatusBadGateway, "upstream_invalid_json", "上游响应不是合法 JSON")
		return
	}

	out := map[string]any{
		"id":                   respID,
		"object":               "response",
		"created_at":           s.now().Unix(),
		"status":               "completed",
		"error":                nil,
		"incomplete_details":   nil,
		"model":                model,
		"parallel_tool_calls":  true,
		"previous_response_id": nullableString(req.PreviousResponseID),
		"store":                req.Store,
	}
	if req.ParallelToolCalls != nil {
		out["parallel_tool_calls"] = *req.ParallelToolCalls
	}
	if len(req.Metadata) > 0 {
		out["metadata"] = req.Metadata
	}

	var items []any
	var outputText strings.Builder
	reasoningText := ""
	status := "completed"
	if len(up.Choices) > 0 {
		m := up.Choices[0].Message
		reasoningText = firstNonNil(m.ReasoningContent, m.Reasoning, m.ReasonContent)
		if m.Content != nil {
			outputText.WriteString(*m.Content)
		}
		if fr := deref(up.Choices[0].FinishReason); fr == "length" {
			status = "incomplete"
			out["status"] = status
			out["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
		}
		if msg := responsesMessageItem(outputText.String(), reasoningText); msg != nil {
			items = append(items, msg)
		}
		items = append(items, responsesFunctionItems(m.ToolCalls)...)
	}
	out["output"] = items
	// 非标准便捷字段：§6.4 的控制台"Responses 测试视图"依赖它。
	out["output_text"] = outputText.String()
	out["usage"] = responsesUsage(up.Usage)
	trace.addUsage(up.Usage)

	writeJSON(w, http.StatusOK, out)

	if req.Store {
		s.persistResponse(respID, model, req.PreviousResponseID, payload, out)
	}
}

// responsesMessageItem 组装 output 里的 message 条目；无内容时返回 nil。
func responsesMessageItem(text, reasoning string) map[string]any {
	if text == "" && reasoning == "" {
		return nil
	}
	content := []any{}
	if text != "" {
		content = append(content, map[string]any{
			"type": "output_text", "text": text, "annotations": []any{},
		})
	}
	item := map[string]any{
		"id": "msg_" + newShortID(), "type": "message", "role": "assistant",
		"status": "completed", "content": content,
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
			"id": "fc_" + newShortID(), "type": "function_call", "status": "completed",
			"call_id": c.ID, "name": c.Function.Name, "arguments": c.Function.Arguments,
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
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, "stream_unsupported", "当前连接不支持流式输出")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	created := s.now().Unix()
	itemID := "msg_" + newShortID()
	created_at := map[string]any{
		"id": respID, "object": "response", "created_at": created, "status": "in_progress",
		"model": model, "output": []any{}, "error": nil, "incomplete_details": nil,
		"parallel_tool_calls": true, "previous_response_id": nullableString(req.PreviousResponseID),
		"store": req.Store,
	}
	_ = writeSSEEvent(w, flusher, map[string]any{
		"type": "response.created", "response": created_at, "sequence_number": 0,
	})

	var text strings.Builder
	var reasoning strings.Builder
	itemOpen := false
	seq := 1
	// toolStates 跟踪每个工具调用已发出的信息：index → 状态。
	// Responses 要求每个 function_call 先 added、再 arguments.delta、最后 done。
	toolStates := map[int]*responsesToolState{}

	reader := newChunkReader(body)
	var usage json.RawMessage
	finish := ""
	status := "completed"

	for {
		chunk, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// 流已开，只能发 error 事件让客户端知道回答不完整。
			_ = writeSSEEvent(w, flusher, map[string]any{
				"type": "error", "code": "upstream_stream_error", "message": err.Error(),
				"sequence_number": seq,
			})
			return
		}
		if len(chunk.Usage) > 0 {
			usage = chunk.Usage
			trace.addUsage(chunk.Usage)
		}
		if chunk.Delta.FinishReason != "" {
			finish = chunk.Delta.FinishReason
		}

		// 思维链走独立事件名：Responses 的 reasoning 文本与 output_text 是两类增量。
		if chunk.Delta.Reasoning != "" {
			reasoning.WriteString(chunk.Delta.Reasoning)
			_ = writeSSEEvent(w, flusher, map[string]any{
				"type": "response.reasoning_text.delta", "delta": chunk.Delta.Reasoning,
				"item_id": itemID, "output_index": 0, "content_index": 0, "sequence_number": seq,
			})
			seq++
		}
		// 工具调用增量：这是之前缺的一块，SDK 靠它才能边读边执行。
		if len(chunk.Delta.ToolCalls) > 0 {
			for _, tc := range parseResponseToolDeltas(chunk.Delta.ToolCalls) {
				st, seen := toolStates[tc.Index]
				if !seen {
					st = &responsesToolState{
						itemID: "fc_" + newShortID(), outputIndex: len(toolStates) + 1,
						callID: tc.ID, name: tc.Function.Name,
					}
					toolStates[tc.Index] = st
					_ = writeSSEEvent(w, flusher, map[string]any{
						"type": "response.output_item.added", "output_index": st.outputIndex,
						"sequence_number": seq,
						"item": map[string]any{
							"id": st.itemID, "type": "function_call", "status": "in_progress",
							"call_id": st.callID, "name": st.name, "arguments": "",
						},
					})
					seq++
				}
				// 后续增量可能只带 arguments，不带 id/name；补上更全的值。
				if tc.ID != "" {
					st.callID = tc.ID
				}
				if tc.Function.Name != "" {
					st.name = tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					st.args.WriteString(tc.Function.Arguments)
					_ = writeSSEEvent(w, flusher, map[string]any{
						"type": "response.function_call_arguments.delta", "item_id": st.itemID,
						"output_index": st.outputIndex, "delta": tc.Function.Arguments, "sequence_number": seq,
					})
					seq++
				}
			}
		}
		if chunk.Delta.Content != "" {
			if !itemOpen {
				// output_item.added 必须先于任何 delta：SDK 靠它建条目。
				_ = writeSSEEvent(w, flusher, map[string]any{
					"type": "response.output_item.added", "output_index": 0, "sequence_number": seq,
					"item": map[string]any{
						"id": itemID, "type": "message", "role": "assistant",
						"status": "in_progress", "content": []any{},
					},
				})
				seq++
				itemOpen = true
			}
			text.WriteString(chunk.Delta.Content)
			_ = writeSSEEvent(w, flusher, map[string]any{
				"type": "response.output_text.delta", "delta": chunk.Delta.Content,
				"item_id": itemID, "output_index": 0, "content_index": 0, "sequence_number": seq,
			})
			seq++
		}
	}

	if finish == "length" {
		status = "incomplete"
	}
	var items []any
	if itemOpen || text.Len() > 0 {
		item := responsesMessageItem(text.String(), reasoning.String())
		item["id"] = itemID
		_ = writeSSEEvent(w, flusher, map[string]any{
			"type": "response.output_item.done", "output_index": 0, "sequence_number": seq, "item": item,
		})
		seq++
		items = append(items, item)
	}
	if reasoning.Len() > 0 {
		items = append(items, map[string]any{
			"id": "rs_" + newShortID(), "type": "reasoning", "status": "completed",
			"summary": []any{map[string]any{"type": "summary_text", "text": reasoning.String()}},
		})
	}
	// 工具调用收尾：按 output_index 排序保证与 added 一致，每个都要 done。
	for _, idx := range sortedToolIndexes(toolStates) {
		st := toolStates[idx]
		item := map[string]any{
			"id": st.itemID, "type": "function_call", "status": "completed",
			"call_id": st.callID, "name": st.name, "arguments": st.args.String(),
		}
		_ = writeSSEEvent(w, flusher, map[string]any{
			"type": "response.output_item.done", "output_index": st.outputIndex,
			"sequence_number": seq, "item": item,
		})
		seq++
		items = append(items, item)
	}

	final := map[string]any{
		"id": respID, "object": "response", "created_at": created, "status": status,
		"model": model, "output": items, "output_text": text.String(),
		"error": nil, "parallel_tool_calls": true,
		"previous_response_id": nullableString(req.PreviousResponseID), "store": req.Store,
		"usage": responsesUsage(usage),
	}
	if status == "incomplete" {
		final["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	} else {
		final["incomplete_details"] = nil
	}
	_ = writeSSEEvent(w, flusher, map[string]any{
		"type": "response.completed", "response": final, "sequence_number": seq,
	})
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	flusher.Flush()

	if req.Store {
		s.persistResponse(respID, model, req.PreviousResponseID, payload, final)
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
		"id": id, "object": "response.deleted", "deleted": true,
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
	var resp struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"output"`
	}
	if err := json.Unmarshal([]byte(responseJSON), &resp); err != nil {
		return nil
	}
	text := resp.OutputText
	if text == "" {
		var b strings.Builder
		for _, item := range resp.Output {
			for _, c := range item.Content {
				if c.Type == "output_text" {
					b.WriteString(c.Text)
				}
			}
		}
		text = b.String()
	}
	var calls []any
	for _, item := range resp.Output {
		if item.Type == "function_call" {
			calls = append(calls, map[string]any{
				"id": item.CallID, "type": "function",
				"function": map[string]any{"name": item.Name, "arguments": item.Arguments},
			})
		}
	}
	if text == "" && len(calls) == 0 {
		return nil
	}
	msg := map[string]any{"role": "assistant", "content": text}
	if len(calls) > 0 {
		msg["tool_calls"] = calls
	}
	return msg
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

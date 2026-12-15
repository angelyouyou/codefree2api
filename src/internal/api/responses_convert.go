// responses_convert.go 实现 OpenAI Responses 请求到上游 chat completions 载荷的协议转换。

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// responsesToChat 把 Responses 请求转成 chat completions 请求体。
func (s *Server) responsesToChat(req *responsesRequest, model string) (map[string]any, error) {
	msgs, err := s.responsesHistoryMessages(req)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(req.Instructions) != "" {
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
	if err := applyResponsesReasoning(payload, req); err != nil {
		return err
	}
	return applyResponsesTools(payload, req)
}

// applyResponsesReasoning 把 Responses 的 reasoning.effort 映射为 chat 的 reasoning_effort。
//
// Responses 用对象 `{"effort":"high"}`，Chat Completions 用顶层字符串 `reasoning_effort`；
// 上游对后者宽松透传。空对象/空 effort 视为未指定，不写字段。
func applyResponsesReasoning(payload map[string]any, req *responsesRequest) error {
	if len(req.Reasoning) == 0 {
		return nil
	}
	var reasoning struct {
		Effort string `json:"effort"`
	}
	if err := json.Unmarshal(req.Reasoning, &reasoning); err != nil {
		return fmt.Errorf("reasoning 必须是包含 effort 的对象：%w", err)
	}
	if strings.TrimSpace(reasoning.Effort) != "" {
		payload["reasoning_effort"] = reasoning.Effort
	}
	return nil
}

// applyResponsesTools 转换并写入 tools 与 tool_choice。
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

// responseItemToChat 转换 input 数组里的一项；ok 为 false 表示该类型不产出消息。
func responseItemToChat(item responseItem, index int) (map[string]any, bool, error) {
	switch item.Type {
	case "", fieldMessage:
		return responseMessageItem(item, index)
	case "function_call":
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
		return strings.Join(texts, ""), nil
	}
	return parts, nil
}

// convertResponseTools 把 Responses 的工具定义转成 chat function 定义。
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

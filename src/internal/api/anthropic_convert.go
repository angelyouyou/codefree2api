// anthropic_convert.go 实现 Anthropic Messages 请求到上游 chat completions 载荷的协议转换。

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// anthropicToChat 把 Anthropic 请求转成 chat completions 请求体。
func anthropicToChat(req *anthropicRequest, model string) (map[string]any, error) {
	msgs := make([]any, 0, len(req.Messages)+1)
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
func anthropicMessageToChat(m *anthropicMessage) ([]any, error) {
	role := strings.TrimSpace(m.Role)
	if role != "user" && role != "assistant" {
		return nil, fmt.Errorf("role 只能是 user 或 assistant，收到 %q", role)
	}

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

type anthropicChatParts struct {
	toolResults  []any
	texts        []string
	contentParts []any
	toolCalls    []any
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
			parts.toolResults = append(parts.toolResults, anthropicToolResultMessage(blk))
		case fieldThinking:
			continue
		default:
			return anthropicChatParts{}, fmt.Errorf("不支持的内容块类型 %q", blk.Type)
		}
	}
	return parts, nil
}

// assembleAnthropicMessage 把分组素材拼成最终 chat 消息，保持原转换优先级。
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
		out = append(out, map[string]any{fieldRole: role, fieldContent: parts.contentParts})
		return out
	}
	if len(parts.texts) > 0 {
		out = append(out, map[string]any{fieldRole: role, fieldContent: strings.Join(parts.texts, "")})
		return out
	}
	if len(out) > 0 {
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

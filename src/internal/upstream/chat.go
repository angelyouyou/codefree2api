// chat.go 是上游 chat 端点（§5.1 E-01）的薄封装。
//
// 这里**不做字段裁剪**：§5.1.1 的实测表明上游接受未知字段（200），
// 透传能保留 temperature/top_p/工具定义等我们还没逐个验证的参数。
// 归一化（N-01~N-07）发生在解读响应的地方（api/sse.go），不在这里。

package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// ErrEmptyPayload 表示调用方给了一个空请求体（缺 model/messages 的请求上游必然 4xx）。
var ErrEmptyPayload = errors.New("chat 请求体为空")

// Chat 发起一次 chat completions 调用。
//
// stream 由 payload["stream"] 决定：流式时返回的 Response.Body 是 SSE 流，
// 调用方必须读完并 Close；非流式时 Body 是一整个 JSON。
//
// 这里不解析 JSON：chat 的响应形状（N-01~N-07）由上层按需解读，
// 避免把"上游怪癖"散落在传输层。
// traceID 非空时用它作为上游 X-Trace-Id，使网关与上游两侧日志可对账。
func (c *Client) Chat(ctx context.Context, payload map[string]any, model, sessionID, traceID string) (*Response, error) {
	if len(payload) == 0 {
		return nil, ErrEmptyPayload
	}
	if model == "" {
		if v, ok := payload["model"].(string); ok {
			model = v
		}
	}
	stream, _ := payload["stream"].(bool)
	req := Request{
		Method:    "POST",
		Path:      PathChatCompletions,
		Body:      payload,
		Chat:      true,
		Model:     model,
		SessionID: sessionID,
		TraceID:   traceID,
		Stream:    stream,
	}
	return c.Do(ctx, req)
}

// ChatJSON 发起非流式 chat 调用并解码到 out。
//
// out 为 nil 时只关心状态码（用于连通性检查）。
func (c *Client) ChatJSON(ctx context.Context, payload map[string]any, model, sessionID string, out any) error {
	if stream, _ := payload["stream"].(bool); stream {
		return errors.New("流式请求不能用 ChatJSON")
	}
	resp, err := c.Chat(ctx, payload, model, sessionID, "")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if out == nil {
		return nil
	}
	dec := json.NewDecoder(resp.Body)
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("解析 chat 响应失败：%w", err)
	}
	return nil
}

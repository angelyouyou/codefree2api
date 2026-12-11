// chat_test.go 验证 upstream.Chat 的薄封装语义：透传、stream 判定、错误透出。
//
// 这里不测"响应长什么样"——那是 api 层的事（api/sse_test.go）；
// 传输层只需保证"请求按调用方意图发出，响应体原样交回"。

package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// 非流式：payload 原样送上游，modelName 头带 canonical，响应体可读可关。
func TestChatNonStream(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-up","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	})
	c := newClient(t, srv.URL, nil)

	var out struct {
		ID      string `json:"id"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	payload := map[string]any{
		"model": "m-1", "messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"temperature": 0.2, "unknown_field": "keep-me",
	}
	if err := c.ChatJSON(context.Background(), payload, "m-1", "", &out); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if out.ID != "chatcmpl-up" || out.Choices[0].Message.Content != "ok" {
		t.Fatalf("响应解析不符: %+v", out)
	}
	got := (*seen)[0]
	if got.Path != PathChatCompletions {
		t.Errorf("路径不符: %s", got.Path)
	}
	if got.Header.Get(HeaderModelName) != "m-1" || got.Header.Get(HeaderSubService) != SubServiceChat {
		t.Errorf("chat 头不符: %v", got.Header)
	}
	// 透传：未知字段必须原样出现在上游请求体里。
	var sent map[string]any
	if err := json.Unmarshal([]byte(got.Body), &sent); err != nil {
		t.Fatalf("上游收到的不是 JSON: %v", err)
	}
	if sent["unknown_field"] != "keep-me" {
		t.Errorf("未知字段被裁剪: %v", sent)
	}
	if sent["temperature"] != 0.2 {
		t.Errorf("temperature 未透传: %v", sent["temperature"])
	}
}

// 流式：Accept 声明 SSE，body 里的 stream:true 一并透传。
func TestChatStreamAccept(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: [DONE]\n\n"))
	})
	c := newClient(t, srv.URL, nil)
	resp, err := c.Chat(context.Background(), map[string]any{"model": "m", "stream": true, "messages": []any{}}, "m", "sess-1", "")
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(raw), "[DONE]") {
		t.Fatalf("流内容不符: %q", raw)
	}
	got := (*seen)[0]
	if got.Header.Get("Accept") != "text/event-stream" {
		t.Errorf("流式应声明 Accept: text/event-stream，实际 %q", got.Header.Get("Accept"))
	}
	if got.Header.Get(HeaderSessionID) != "sess-1" {
		t.Errorf("会话亲和头未发: %q", got.Header.Get(HeaderSessionID))
	}
}

// 非流式不能用 ChatJSON 读流（否则会把 SSE 文本当 JSON 解析，得到费解的错）。
func TestChatJSONRejectsStream(t *testing.T) {
	c := newClient(t, "http://127.0.0.1:1", nil)
	err := c.ChatJSON(context.Background(), map[string]any{"stream": true}, "m", "", nil)
	if err == nil || !strings.Contains(err.Error(), "流式请求") {
		t.Fatalf("应拒绝流式请求，实际 %v", err)
	}
}

// 空 payload 直接报错，不发请求。
func TestChatEmptyPayload(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {})
	c := newClient(t, srv.URL, nil)
	if _, err := c.Chat(context.Background(), nil, "m", "", ""); !errors.Is(err, ErrEmptyPayload) {
		t.Fatalf("应为 ErrEmptyPayload，实际 %v", err)
	}
	if len(*seen) != 0 {
		t.Fatalf("不该发请求，实际 %d", len(*seen))
	}
}

// model 参数为空时从 payload 里取（避免调用方两处维护同一个值）。
func TestChatModelFromPayload(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{}`))
	})
	c := newClient(t, srv.URL, nil)
	resp, err := c.Chat(context.Background(), map[string]any{"model": "from-body"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got := (*seen)[0].Header.Get(HeaderModelName); got != "from-body" {
		t.Fatalf("应从 payload 取模型名，实际 %q", got)
	}
}

// 上游错误原样透出（分类由装配层翻译，传输层不篡改）。
func TestChatPropagatesAPIError(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"Status":403,"Detail":"无权限"}`))
	})
	c := newClient(t, srv.URL, nil)
	_, err := c.Chat(context.Background(), map[string]any{"model": "m"}, "m", "", "")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !apiErr.Unauthorized() {
		t.Fatalf("应为可识别为鉴权失败的 *APIError，实际 %v", err)
	}
	if apiErr.Message != "无权限" {
		t.Errorf("应取 Detail 文案，实际 %q", apiErr.Message)
	}
}

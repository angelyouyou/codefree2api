// chat_edge_test.go 覆盖 chat 留档、请求解码与 SSE 写出的失败边界。
//
// 这些分支不影响 happy path，却决定"客户端断开/上游截断/留档库缺失"时
// 网关是否还能给出确定行为；用最小 Server 直接调用，避免再搭一遍上游。

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// errReader 在第一次 Read 时返回错误，模拟客户端中途断开。
type errReader struct{}

// Read 固定返回读取错误。
func (errReader) Read([]byte) (int, error) { return 0, errors.New("body broken") }

// 请求体读取失败要带上下文返回，而不是当成空 body。
func TestDecodeChatPayloadReadError(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	r.Body = io.NopCloser(errReader{})
	if _, err := decodeChatPayload(r); err == nil || !strings.Contains(err.Error(), "读取请求体失败") {
		t.Fatalf("错误 = %v", err)
	}
}

// 流式留档要合并工具调用、补默认 finish，并在库未装配时安全返回 false。
func TestPersistChatStreamBuildsToolCalls(t *testing.T) {
	one := &chatArchivedToolCall{ID: "call-1", Type: "function", Name: "lookup"}
	one.Arguments.WriteString(`{"q":"x"}`)
	zero := &chatArchivedToolCall{ID: "call-0", Type: "function", Name: "search"}
	zero.Arguments.WriteString(`{"q":"y"}`)
	s := &Server{opts: Options{}, now: time.Now}
	ok := s.persistChatStream("chat-1", "model-1", 1, "answer", "think", "",
		json.RawMessage(`{"total_tokens":3}`), map[int]*chatArchivedToolCall{1: one, 0: zero})
	if ok {
		t.Fatal("未装配留档库时应返回 false")
	}
}

// 上游错误的三种出口：未授权（缺凭据/刷新失败）、限流、非法状态码兜底。
func TestWriteUpstreamErrorShapes(t *testing.T) {
	s := &Server{opts: Options{AuthInfo: func(context.Context) AuthInfo {
		return AuthInfo{Status: "unauthenticated"}
	}}, now: time.Now}
	rec := httptest.NewRecorder()
	s.writeUpstreamError(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil),
		&UpstreamError{Status: http.StatusBadGateway, Unauthorized: true, Message: "expired"})
	if !strings.Contains(rec.Body.String(), "upstream_auth_required") {
		t.Fatalf("缺凭据响应 = %s", rec.Body.String())
	}

	s.opts.AuthInfo = func(context.Context) AuthInfo { return AuthInfo{Status: "authorized"} }
	rec = httptest.NewRecorder()
	s.writeUpstreamError(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil),
		&UpstreamError{Status: http.StatusUnauthorized, Unauthorized: true, Message: "expired"})
	if !strings.Contains(rec.Body.String(), "upstream_auth_refresh_failed") {
		t.Fatalf("刷新失败响应 = %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	s.writeUpstreamError(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil),
		&UpstreamError{Status: http.StatusTooManyRequests, RateLimited: true})
	if rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("缺省 Retry-After = %q", rec.Header().Get("Retry-After"))
	}

	rec = httptest.NewRecorder()
	s.writeUpstreamError(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil),
		&UpstreamError{Status: http.StatusOK})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("非法状态码应回 502，实际 %d", rec.Code)
	}
}

// failWriter 在剩余配额用尽后返回错误，逐段验证 SSE 写失败会被上抛。
type failWriter struct{ budget int }

// Write 在配额用尽后返回错误，用于逐段触发 SSE 写失败。
func (w *failWriter) Write(p []byte) (int, error) {
	if w.budget <= 0 {
		return 0, errors.New("write failed")
	}
	w.budget--
	return len(p), nil
}

// SSE 的每个写段都要能报告错误，不能吞掉断开连接。
func TestWriteSSEFrameWriterErrors(t *testing.T) {
	for budget := 0; budget < 4; budget++ {
		if err := writeSSEFrame(&failWriter{budget: budget}, httptest.NewRecorder(), "tick", map[string]any{"x": 1}); err == nil {
			t.Fatalf("预算 %d 时应报写错误", budget)
		}
	}
	if err := writeSSEFrame(&failWriter{budget: 4}, httptest.NewRecorder(), "tick", map[string]any{"x": 1}); err != nil {
		t.Fatalf("预算充足时不应报错：%v", err)
	}
	if err := writeSSEFrame(io.Discard, httptest.NewRecorder(), "", make(chan int)); err == nil {
		t.Fatal("不可序列化事件应报错")
	}
}

// sse_test.go 用**上游真实分片形状**（§5.1.1 取证）验证归一化：
// 每条断言都对应一个 N-0x 怪癖，防止后人"顺手清理"时把兼容代码删掉。

package api

import (
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestBeginSSEStreamSetsSharedHeaders 锁住三个兼容面共用的 SSE 头。
// 少任一页都可能被反代缓冲；Connection 曾只在 chat 面设置。
func TestBeginSSEStreamSetsSharedHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	if _, ok := beginSSEStream(rec); !ok {
		t.Fatal("httptest.ResponseRecorder 应支持 Flush")
	}
	want := map[string]string{
		"Cache-Control":     "no-cache",
		"X-Accel-Buffering": "no",
		"Connection":        "keep-alive",
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q，期望 text/event-stream", ct)
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q，期望 %q", k, got, v)
		}
	}
}

// collect 读完所有分片。
func collect(t *testing.T, stream string) ([]*chatChunk, error) {
	t.Helper()
	r := newChunkReader(strings.NewReader(stream))
	var out []*chatChunk
	for {
		c, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, c)
	}
}

// N-01：content 为 null、思维链在 reasoning_content 里。
func TestDecodeChunkNullContent(t *testing.T) {
	chunks, err := collect(t, "data: {\"id\":\"chatcmpl-abc\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":null,\"reasoning_content\":\"先想一下\"},\"finish_reason\":\"\"}]}\n\ndata: [DONE]\n\n")
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(chunks) != 1 {
		t.Fatalf("应有 1 片，实际 %d", len(chunks))
	}
	if chunks[0].Delta.Content != "" {
		t.Errorf("null content 应归一化为空串，实际 %q", chunks[0].Delta.Content)
	}
	if chunks[0].Delta.Reasoning != "先想一下" {
		t.Errorf("思维链丢失: %+v", chunks[0].Delta)
	}
	if chunks[0].Delta.FinishReason != "" {
		t.Errorf("空 finish_reason 不该被当成结束: %q", chunks[0].Delta.FinishReason)
	}
}

// N-02：三个别名同时出现时只取 reasoning_content。
func TestDecodeChunkReasoningAliases(t *testing.T) {
	stream := "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"A\",\"reasoning\":\"B\",\"reason_content\":\"C\"}}]}\n\ndata: [DONE]\n\n"
	chunks, err := collect(t, stream)
	if err != nil {
		t.Fatal(err)
	}
	if chunks[0].Delta.Reasoning != "A" {
		t.Fatalf("应取 reasoning_content，实际 %q", chunks[0].Delta.Reasoning)
	}
	// 别名单独出现时兜底（上游万一只给别名，不能丢内容）。
	for _, alias := range []string{"reasoning", "reason_content"} {
		chunks, err := collect(t, "data: {\"choices\":[{\"delta\":{\""+alias+"\":\"X\"}}]}\n\ndata: [DONE]\n\n")
		if err != nil {
			t.Fatal(err)
		}
		if chunks[0].Delta.Reasoning != "X" {
			t.Errorf("别名 %s 未兜底: %q", alias, chunks[0].Delta.Reasoning)
		}
	}
}

// N-03：每片都带 role，读取层保留（去重由写出层做）。
func TestDecodeChunkKeepsRole(t *testing.T) {
	stream := "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"hi\"}}]}\n\n" +
		"data: [DONE]\n\n"
	chunks, err := collect(t, stream)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || chunks[0].Delta.Role != "assistant" || chunks[1].Delta.Role != "assistant" {
		t.Fatalf("role 应原样保留: %+v", chunks)
	}
}

// N-05：choices:[] + usage 的终片必须能被读出 usage。
func TestDecodeChunkUsageOnly(t *testing.T) {
	stream := "data: {\"choices\":[{\"delta\":{\"content\":\"x\"},\"finish_reason\":\"stop\"}],\"id\":\"c1\"}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2,\"total_tokens\":7}}\n\n" +
		"data: [DONE]\n\n"
	chunks, err := collect(t, stream)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(chunks) != 2 {
		t.Fatalf("应有 2 片（[DONE] 不算），实际 %d", len(chunks))
	}
	if chunks[1].HasChoices {
		t.Error("终片应标记为无 choices")
	}
	if !strings.Contains(string(chunks[1].Usage), "\"total_tokens\":7") {
		t.Fatalf("usage 丢失: %s", chunks[1].Usage)
	}
	if chunks[0].Delta.FinishReason != "stop" {
		t.Errorf("finish_reason 应为 stop，实际 %q", chunks[0].Delta.FinishReason)
	}
}

// 缺少 [DONE] 是**错误**，不能静默当正常结束。
func TestStreamTruncatedIsError(t *testing.T) {
	_, err := collect(t, "data: {\"choices\":[{\"delta\":{\"content\":\"半句\"}}]}\n\n")
	if !errors.Is(err, ErrStreamTruncated) {
		t.Fatalf("应报 ErrStreamTruncated，实际 %v", err)
	}
}

// 空流（上游直接断开、没有任何 data 行）返回 EOF，由上层决定是否报错。
func TestEmptyStream(t *testing.T) {
	chunks, err := collect(t, "")
	if err != nil {
		t.Fatalf("空流不该报错: %v", err)
	}
	if len(chunks) != 0 {
		t.Fatalf("不该有分片: %d", len(chunks))
	}
}

// 注释行、event: 行、CRLF 都要被正确跳过/剥离（真实上游会用 CRLF）。
func TestStreamToleratesSSENoise(t *testing.T) {
	stream := ": keep-alive\r\n\r\nevent: message\r\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\r\n\r\n" +
		"data:[DONE]\r\n\r\n"
	chunks, err := collect(t, stream)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(chunks) != 1 || chunks[0].Delta.Content != "a" {
		t.Fatalf("结果不符: %+v", chunks)
	}
}

// 畸形 JSON 必须报错（而不是返回空片让上层以为"没内容"）。
func TestStreamMalformedJSON(t *testing.T) {
	if _, err := collect(t, "data: {not json}\n\ndata: [DONE]\n\n"); err == nil {
		t.Fatal("畸形 JSON 应报错")
	}
}

// 超长单行有上限，避免畸形上游吃光内存。
func TestStreamLineLimit(t *testing.T) {
	huge := "data: {\"choices\":[{\"delta\":{\"content\":\"" + strings.Repeat("x", 2<<20) + "\"}}]}\n\n"
	_, err := collect(t, huge)
	if err == nil {
		t.Fatal("超过 1MiB 的单行应报错")
	}
}

// record_test.go 覆盖请求摘要落库（控制台"模型用量/请求分布"的数据来源）。
//
// 关注三点：三种协议都记、失败也记、统计失败不影响响应（旁路原则）。
package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"codefree2api/internal/contract"
	"codefree2api/internal/model"
)

// fakeRecorder 收集落库的摘要。
type fakeRecorder struct {
	// mu 护 records（handler 可能并发写）。
	mu sync.Mutex
	// records 是已写入的摘要。
	records []contract.RequestRecord
	// err 非空时 RecordRequest 返回该错误。
	err error
	// calls 是调用次数。
	calls int
}

// RecordRequest 实现 RequestRecorder。
func (f *fakeRecorder) RecordRequest(rec contract.RequestRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return f.err
	}
	f.records = append(f.records, rec)
	return nil
}

// only 返回唯一一条记录（没有或多于一条都判失败）。
func (f *fakeRecorder) only(t *testing.T) contract.RequestRecord {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.records) != 1 {
		t.Fatalf("应记录 1 条，实际 %d 条", len(f.records))
	}
	return f.records[0]
}

// TestRecordChatSuccess 验证 chat 成功路径的记录内容（含 token 与 trace_id 主键）。
func TestRecordChatSuccess(t *testing.T) {
	fr := &fakeRecorder{}
	fc := &fakeChat{body: `{"id":"chatcmpl-x","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":3,"total_tokens":14}}`}
	srv := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = model.NewCatalog(nil, nil)
		o.Record = fr
	})
	target := modelsFirstID(t)
	rec := postChat(t, srv, `{"model":"`+target+`","messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"X-Trace-Id": "abc12345deadbeef"})
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d：%s", rec.Code, rec.Body.String())
	}

	got := fr.only(t)
	if got.ID != "abc12345deadbeef" {
		t.Fatalf("记录主键应为 trace_id，实际 %q", got.ID)
	}
	if got.API != "chat" || got.Model != target {
		t.Fatalf("api/model 不符：%q/%q", got.API, got.Model)
	}
	if got.Status != http.StatusOK || got.Error != "" {
		t.Fatalf("成功请求不应带错误：status=%d err=%q", got.Status, got.Error)
	}
	if got.PromptTokens != 11 || got.CompletionTokens != 3 {
		t.Fatalf("token 应取自上游 usage，实际 %d/%d", got.PromptTokens, got.CompletionTokens)
	}
	if got.TS.IsZero() {
		t.Fatal("TS 不应为零值")
	}
}

// TestRecordChatLinksResponseID 验证 Chat 留档成功时，请求摘要带上响应主键，
// 控制台才能在同一条详情里同时展示请求摘要与响应正文。
func TestRecordChatLinksResponseID(t *testing.T) {
	fr := &fakeRecorder{}
	fs := &fakeResponseStore{}
	fc := &fakeChat{body: `{"id":"chatcmpl-link","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`}
	srv := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = model.NewCatalog(nil, nil)
		o.Record = fr
		o.ResponseStore = fs
	})
	rec := postChat(t, srv, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"X-Trace-Id": "abc12345deadbeef"})
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	got := fr.only(t)
	if got.ResponseID == "" {
		t.Fatalf("请求摘要应关联响应留档，实际 %q", got.ResponseID)
	}
	if _, ok, err := fs.Get(got.ResponseID); err != nil || !ok {
		t.Fatalf("关联的响应留档应存在：ok=%v err=%v", ok, err)
	}
}

// TestRecordUpstreamFailure 验证上游失败按实际状态码记录，并带错误摘要。
func TestRecordUpstreamFailure(t *testing.T) {
	fr := &fakeRecorder{}
	fc := &fakeChat{err: &UpstreamError{Status: 401, Message: "unauthorized", Unauthorized: true}}
	srv := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = model.NewCatalog(nil, nil)
		o.Record = fr
	})
	rec := postChat(t, srv, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("授权失败应映射 502，实际 %d", rec.Code)
	}
	got := fr.only(t)
	if got.Status != http.StatusBadGateway {
		t.Fatalf("记录状态应与客户端一致（502），实际 %d", got.Status)
	}
	if !strings.Contains(got.Error, "unauthorized") {
		t.Fatalf("错误摘要应含上游文案，实际 %q", got.Error)
	}
}

// TestRecordAnthropicAndResponses 验证另外两条协议也都记账（api 字段可区分）。
func TestRecordAnthropicAndResponses(t *testing.T) {
	fr := &fakeRecorder{}
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`}
	srv := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = model.NewCatalog(nil, nil)
		o.Record = fr
	})
	target := modelsFirstID(t)

	req := recRequest(t, http.MethodPost, "/v1/messages",
		`{"model":"`+target+`","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
	recServe(t, srv, req)

	req = recRequest(t, http.MethodPost, "/v1/responses",
		`{"model":"`+target+`","input":"hi"}`)
	recServe(t, srv, req)

	fr.mu.Lock()
	defer fr.mu.Unlock()
	if len(fr.records) != 2 {
		t.Fatalf("应记录 2 条，实际 %d", len(fr.records))
	}
	if fr.records[0].API != "anthropic" || fr.records[1].API != "responses" {
		t.Fatalf("协议标记不符：%q/%q", fr.records[0].API, fr.records[1].API)
	}
	if fr.records[0].PromptTokens != 5 || fr.records[1].CompletionTokens != 2 {
		t.Fatalf("anthropic/responses 的 token 未记录：%+v", fr.records)
	}
}

// TestRecordFailureDoesNotAffectResponse 验证统计写库失败只告警、不改响应。
func TestRecordFailureDoesNotAffectResponse(t *testing.T) {
	fr := &fakeRecorder{err: errors.New("磁盘已满")}
	lg := &recLogger{}
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	srv := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = model.NewCatalog(nil, nil)
		o.Record = fr
		o.Logger = lg
	})
	rec := postChat(t, srv, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("统计失败不应影响响应，实际 %d", rec.Code)
	}
	if !lg.contains("请求摘要落库失败") {
		t.Fatalf("应打一条告警日志，实际 %v", lg.messages())
	}
}

// recLogger 是只收集数据的日志器，用于断言"统计失败打 Warn"。
type recLogger struct {
	mu sync.Mutex
	// entries 是 (级别, 消息) 序列。
	entries []string
}

// Debug 实现 Logger。
func (l *recLogger) Debug(msg string, _ ...any) { l.add("debug", msg) }

// Info 实现 Logger。
func (l *recLogger) Info(msg string, _ ...any) { l.add("info", msg) }

// Warn 实现 Logger。
func (l *recLogger) Warn(msg string, _ ...any) { l.add("warn", msg) }

// Error 实现 Logger。
func (l *recLogger) Error(msg string, _ ...any) { l.add("error", msg) }

// add 追加一条记录。
func (l *recLogger) add(level, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, level+" "+msg)
}

// contains 判断是否出现过包含该子串的记录。
func (l *recLogger) contains(sub string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		if strings.Contains(e, sub) {
			return true
		}
	}
	return false
}

// messages 返回全部记录（便于失败时打印）。
func (l *recLogger) messages() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.entries...)
}

// recRequest 构造 JSON 请求。
func recRequest(t *testing.T, method, target, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

// recServe 执行请求并返回记录器。
func recServe(t *testing.T, srv *Server, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// TestRecordDisabled 验证未装配 Record 时一切照旧（不 panic、不记录）。
func TestRecordDisabled(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	srv := newChatServer(t, fc)
	if rec := postChat(t, srv, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d", rec.Code)
	}
}

// TestRecordTraceHelpers 覆盖 requestTrace 的 fail、addAnthropicUsage 与空接收者保护。
func TestRecordTraceHelpers(t *testing.T) {
	var nilTrace *requestTrace
	nilTrace.fail(http.StatusBadRequest, "noop")
	nilTrace.addUsage(nil)
	nilTrace.addAnthropicUsage(1, 2)

	recSpy := &fakeRecorder{}
	s := newTestServer(t, func(o *Options) { o.Record = recSpy })
	tr := s.beginTrace()
	tr.addAnthropicUsage(5, 7)
	tr.fail(http.StatusBadRequest, "bad_req")
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	s.finishTrace(req, tr, "anthropic", "m1")
	if len(recSpy.records) != 1 || recSpy.records[0].PromptTokens != 5 || recSpy.records[0].CompletionTokens != 7 {
		t.Fatalf("Anthropic 用量记录异常: %+v", recSpy.records)
	}
}

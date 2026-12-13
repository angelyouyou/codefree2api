// limiter_test.go 覆盖并发闸门（UC-CHAT-09）、追踪 ID 贯通（UC-CHAT-05/§5.2 H-14）
// 与 429 的 Retry-After（UC-CHAT-08）。

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// waitForSignal 在 timeout 内等待 ch 关闭；超时即按 msg 失败。
func waitForSignal(t *testing.T, ch <-chan struct{}, timeout time.Duration, msg string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(timeout):
		t.Fatal(msg)
	}
}

// assertSignalAbsent 断言 ch 在 timeout 内没有关闭；提前关闭即按 msg 失败。
func assertSignalAbsent(t *testing.T, ch <-chan struct{}, timeout time.Duration, msg string) {
	t.Helper()
	select {
	case <-ch:
		t.Fatal(msg)
	case <-time.After(timeout):
	}
}

// acquireReleaseAsync 在后台排队取名额，取到后立即释放；取名额失败时把错误
// 交给主 goroutine 断言（goroutine 里只做阻塞与清理）。
func acquireReleaseAsync(l *Limiter, done chan struct{}, errs chan<- error) {
	defer close(done)
	r3, err := l.Acquire(context.Background())
	if err != nil {
		errs <- err
	}
	if r3 != nil {
		r3()
	}
}

// waitForLimiterIdle 轮询等待在途数归零；超过 3s 仍非零即失败。
func waitForLimiterIdle(t *testing.T, l *Limiter) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for l.Active() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := l.Active(); got != 0 {
		t.Fatalf("断开后名额未释放，在途 %d", got)
	}
}

// streamUntilClosed 发起一次流式请求并读到第一块数据；ctx 取消后返回并关闭 done。
func streamUntilClosed(ctx context.Context, url, body string, done chan<- struct{}) {
	defer close(done)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	buf := make([]byte, 64)
	_, _ = resp.Body.Read(buf)
}

// 上限为 0/负数 → 不限流（返回 nil，方法在 nil 上也安全）。
func TestLimiterDisabled(t *testing.T) {
	for _, n := range []int{0, -1} {
		l := NewLimiter(n)
		if l != nil {
			t.Fatalf("%d 应返回 nil（不限制）", n)
		}
		release, err := l.Acquire(context.Background())
		if err != nil || release == nil {
			t.Fatalf("nil 闸门也必须可用: %v", err)
		}
		release()
		if l.Capacity() != 0 || l.Active() != 0 {
			t.Errorf("nil 闸门统计应为 0")
		}
	}
}

// 名额用尽时排队等待；释放后放行；活性计数正确。
func TestLimiterQueues(t *testing.T) {
	l := NewLimiter(2)
	if l.Capacity() != 2 {
		t.Fatalf("上限应为 2")
	}
	r1, err := l.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r2, err := l.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if l.Active() != 2 {
		t.Fatalf("在途应为 2，实际 %d", l.Active())
	}

	// 第三个：必须阻塞，直到有人释放。
	done := make(chan struct{})
	errs := make(chan error, 1)
	go acquireReleaseAsync(l, done, errs)
	assertSignalAbsent(t, done, 80*time.Millisecond, "名额已满时第三个请求不该立即通过")
	r1()
	waitForSignal(t, done, 2*time.Second, "释放后排队请求未被唤醒")
	select {
	case err := <-errs:
		t.Errorf("排队后被 ctx 取消: %v", err)
	default:
	}
	r2()
	if l.Active() != 0 {
		t.Fatalf("全部释放后应为 0，实际 %d", l.Active())
	}
}

// ctx 结束时 Acquire 返回错误，且不泄漏名额。
func TestLimiterContextCancel(t *testing.T) {
	l := NewLimiter(1)
	hold, err := l.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.Acquire(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("应为 context.Canceled，实际 %v", err)
	}
	if l.Active() != 1 {
		t.Fatalf("取消不该改变在途数，实际 %d", l.Active())
	}
	hold()
	if l.Active() != 0 {
		t.Fatalf("释放后应为 0")
	}
}

// 重复释放不 panic、不把计数打成负数。
func TestLimiterDoubleRelease(t *testing.T) {
	l := NewLimiter(1)
	release, _ := l.Acquire(context.Background())
	release()
	release()
	if l.Active() != 0 {
		t.Fatalf("重复释放后计数应为 0，实际 %d", l.Active())
	}
}

// trace ID：客户端合法值被沿用并回显；非法值被替换；缺省时生成 16 hex。
func TestTraceIDMiddleware(t *testing.T) {
	s := newTestServer(t, nil)
	cases := []struct{ name, in, want string }{
		{"沿用客户端值", "0123456789abcdef", "0123456789abcdef"},
		{"大写归一化", "0123456789ABCDEF", "0123456789abcdef"},
		{"短值不合法", "abc", ""},
		{"非十六进制", "zzzzzzzzzzzzzzzz", ""},
		{"过长", strings.Repeat("a", 33), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
			if c.in != "" {
				req.Header.Set("X-Trace-Id", c.in)
			}
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			got := rec.Header().Get("X-Trace-Id")
			if c.want != "" {
				if got != c.want {
					t.Fatalf("应回显 %q，实际 %q", c.want, got)
				}
				return
			}
			if len(got) != 16 {
				t.Fatalf("不合法输入应替换为 16 hex，实际 %q", got)
			}
			for _, ch := range got {
				if !strings.ContainsRune("0123456789abcdef", ch) {
					t.Fatalf("生成的 trace id 非十六进制: %q", got)
				}
			}
		})
	}
}

// 追踪 ID 一路传到 ChatBackend（装配层再写进上游 X-Trace-Id）。
func TestTraceIDReachesBackend(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newChatServer(t, fc)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("X-Trace-Id", "fedcba9876543210")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if fc.gotTrace != "fedcba9876543210" {
		t.Fatalf("追踪 ID 未传到后端: %q", fc.gotTrace)
	}
	if rec.Header().Get("X-Trace-Id") != "fedcba9876543210" {
		t.Errorf("响应头应回显追踪 ID: %q", rec.Header().Get("X-Trace-Id"))
	}
}

// 429 必须带 Retry-After；有上游值用上游值，没有则给 1。
func TestRateLimitRetryAfter(t *testing.T) {
	cases := []struct {
		name string
		ue   *UpstreamError
		want string
	}{
		{"带上游值", &UpstreamError{Status: 429, Message: "slow", RateLimited: true, RetryAfter: "7"}, "7"},
		{"无上游值", &UpstreamError{Status: 429, Message: "slow", RateLimited: true}, "1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newChatServer(t, &fakeChat{err: c.ue})
			rec := postChat(t, s, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`, nil)
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("应为 429，实际 %d", rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != c.want {
				t.Fatalf("Retry-After 应为 %q，实际 %q", c.want, got)
			}
			var out map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			if out["error"].(map[string]any)["code"] != "upstream_rate_limited" {
				t.Errorf("错误码不符: %v", out)
			}
		})
	}
}

// 并发闸门真的接在 chat 路径上：上限 1 时第二个请求排队，且都能成功。
func TestChatRespectsLimiter(t *testing.T) {
	gate := make(chan struct{})
	entered := make(chan struct{}, 4)
	fc := &blockingChat{gate: gate, entered: entered,
		body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = catalogNil()
		o.Limiter = NewLimiter(1)
	})

	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rec := postChat(t, s, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`, nil)
			codes[i] = rec.Code
		}(i)
	}
	// 第一个进入上游；第二个应被闸门挡住（不进入上游）。
	<-entered
	assertSignalAbsent(t, entered, 100*time.Millisecond, "上限为 1 时不该有第二个请求同时进入上游")
	close(gate)
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Fatalf("第 %d 个请求应为 200，实际 %d", i+1, c)
		}
	}
}

// 客户端在流中断开：handler 返回、名额释放、上游响应体被关闭。
func TestStreamClientDisconnectReleasesSlot(t *testing.T) {
	fc := &fakeChat{body: "", ctxReader: true, started: make(chan struct{}), closed: make(chan struct{})}
	s := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = catalogNil()
		o.Limiter = NewLimiter(1)
	})

	body := `{"model":"` + modelsFirstID(t) + `","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(body)).WithContext(ctx)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	// 用真实 HTTP 客户端，确保断开发生在"读到一半"。
	done := make(chan struct{})
	go streamUntilClosed(ctx, srv.URL+"/v1/chat/completions", body, done)

	// 等上游读取开始，再断开。
	waitForSignal(t, fc.started, 3*time.Second, "上游读取未开始")
	cancel()
	waitForSignal(t, done, 4*time.Second, "客户端断开后 handler 未返回（疑似 goroutine 泄漏）")
	waitForSignal(t, fc.closed, 3*time.Second, "上游响应体未关闭（连接会泄漏）")
	// 名额必须归还，否则后续请求会被永久堵死。
	waitForLimiterIdle(t, s.opts.Limiter)
	if _, ok := req.Context().Value(traceIDKey{}).(string); ok {
		t.Fatal("直接构造的请求不应带 trace 上下文")
	}
}

// catalogNil 返回未装配的上游目录（走内置兜底表）。
func catalogNil() Catalog { return nil }

// blockingChat 在上游调用处阻塞，直到 gate 关闭；用于观察闸门行为。
type blockingChat struct {
	// gate 关闭后放行。
	gate chan struct{}
	// entered 每次进入上游时投递一次，容量足够。
	entered chan struct{}
	// body 是放行后返回的响应体。
	body string
	// calls 是调用次数。
	calls atomic.Int64
}

// Chat 实现 ChatBackend。
func (b *blockingChat) Chat(_ context.Context, _ map[string]any, _, _, _ string) (io.ReadCloser, error) {
	b.calls.Add(1)
	b.entered <- struct{}{}
	<-b.gate
	return io.NopCloser(strings.NewReader(b.body)), nil
}

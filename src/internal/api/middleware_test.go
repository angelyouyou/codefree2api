// middleware_test.go 覆盖请求日志中间件：状态分级、字段内容、凭据不外泄、
// /healthz 降级到 debug，以及 Flush 透传（SSE 前提）。

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// captured 记录假日志器收到的每条 (级别, 消息, 字段) 三元组。
type captured struct {
	mu    sync.Mutex
	level string
	msg   string
	kv    []any
	lines []string
}

// log 把一次调用压平成可断言的字符串。
func (c *captured) log(level, msg string, kv []any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.level, c.msg, c.kv = level, msg, kv
	c.lines = append(c.lines, level+"|"+msg)
}

// Debug 实现 Logger。
func (c *captured) Debug(msg string, kv ...any) { c.log("debug", msg, kv) }

// Info 实现 Logger。
func (c *captured) Info(msg string, kv ...any) { c.log("info", msg, kv) }

// Warn 实现 Logger。
func (c *captured) Warn(msg string, kv ...any) { c.log("warn", msg, kv) }

// Error 实现 Logger。
func (c *captured) Error(msg string, kv ...any) { c.log("error", msg, kv) }

// field 取字段值（kv 是成对切片）。
func (c *captured) field(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := 0; i+1 < len(c.kv); i += 2 {
		if k, _ := c.kv[i].(string); k == key {
			return c.kv[i+1], true
		}
	}
	return nil, false
}

// newLoggedServer 复用 server_test.go 的 newTestServer，只把日志器换成本用例的假实现。
func newLoggedServer(t *testing.T, lg Logger) *Server {
	t.Helper()
	return newTestServer(t, func(o *Options) { o.Logger = lg })
}

// 2xx 记 info、4xx 记 warn、5xx 记 error，且 /healthz 即使 503 也只记 debug 之外的合适级别。
func TestRequestLogLevels(t *testing.T) {
	cases := []struct {
		name    string
		handler http.Handler
		target  string
		want    string
		msg     string
	}{
		{"ok", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }), "/x", "info", "请求完成"},
		{"bad", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(400) }), "/x", "warn", "请求被拒绝"},
		{"boom", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) }), "/x", "error", "请求失败"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lg := &captured{}
			s := newLoggedServer(t, lg)
			h := s.withRequestLog(c.handler)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", c.target, nil))
			if lg.level != c.want || lg.msg != c.msg {
				t.Fatalf("级别/消息不符：%s|%s，期望 %s|%s", lg.level, lg.msg, c.want, c.msg)
			}
		})
	}
}

// 日志字段必须齐全且不含查询串（query 里可能带 key）。
func TestRequestLogFieldsAndNoQuery(t *testing.T) {
	lg := &captured{}
	s := newLoggedServer(t, lg)
	h := s.withRequestLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello")
	}))
	req := httptest.NewRequest("GET", "/v1/models?api_key=SUPER-SECRET", nil)
	req.Header.Set("Authorization", "Bearer SUPER-SECRET")
	req.RemoteAddr = "192.0.2.10:54321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if path, _ := lg.field("path"); path != "/v1/models" {
		t.Errorf("path 应剔除查询串，实际 %v", path)
	}
	if remote, _ := lg.field("remote"); remote != "192.0.2.10" {
		t.Errorf("remote 应去掉端口，实际 %v", remote)
	}
	if auth, _ := lg.field("auth"); auth != "bearer" {
		t.Errorf("auth 只应记录凭据类型，实际 %v", auth)
	}
	if b, _ := lg.field("bytes"); b != 5 {
		t.Errorf("bytes 应为 5，实际 %v", b)
	}
	if _, ok := lg.field("request_id"); !ok {
		t.Error("缺少 request_id")
	}
	if rec.Header().Get("X-Request-Id") == "" {
		t.Error("响应应带 X-Request-Id")
	}
	// 全量字段里不能出现凭据原文。
	for i := 0; i+1 < len(lg.kv); i += 2 {
		if s, ok := lg.kv[i+1].(string); ok && strings.Contains(s, "SUPER-SECRET") {
			t.Fatalf("凭据泄漏到日志字段 %v: %s", lg.kv[i], s)
		}
	}
}

// /healthz 是高频轮询，必须降到 debug：默认 info 级别下不应刷屏。
func TestHealthzLoggedAtDebug(t *testing.T) {
	lg := &captured{}
	s := newLoggedServer(t, lg)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if lg.level != "debug" || lg.msg != "健康检查" {
		t.Fatalf("/healthz 应记 debug，实际 %s|%s", lg.level, lg.msg)
	}
	if status, _ := lg.field("status"); status != rec.Code {
		t.Errorf("记录的 status 应与实际响应一致：%v vs %d", status, rec.Code)
	}
}

// 包装器必须透传 Flush，否则 SSE 会被缓冲到请求结束才吐出。
func TestStatusRecorderFlushes(t *testing.T) {
	rec := httptest.NewRecorder()
	sr := &statusRecorder{ResponseWriter: rec, status: 200}
	sr.WriteHeader(200)
	if _, err := sr.Write([]byte("data: 1\n\n")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	sr.Flush()
	if !rec.Flushed {
		t.Fatal("Flush 未透传到底层 ResponseWriter，SSE 会被缓冲")
	}
	if sr.Unwrap() != http.ResponseWriter(rec) {
		t.Fatal("Unwrap 应返回原始 ResponseWriter")
	}
	if sr.bytes != len("data: 1\n\n") {
		t.Errorf("bytes 统计不符: %d", sr.bytes)
	}
}

// 未配置 Logger 时不应改变行为（也不能 panic）。
func TestNilLoggerIsNoop(t *testing.T) {
	s := newLoggedServer(t, nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable && rec.Code != http.StatusOK {
		t.Fatalf("无日志器时响应异常: %d", rec.Code)
	}
}

// 请求 ID 每次都不同，且是 16 位十六进制。
func TestRequestIDFormat(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 64; i++ {
		id := newRequestID()
		if len(id) != 16 {
			t.Fatalf("长度应为 16，实际 %q", id)
		}
		if strings.Trim(id, "0123456789abcdef") != "" {
			t.Fatalf("应为十六进制，实际 %q", id)
		}
		if seen[id] {
			t.Fatalf("出现重复请求 ID: %q", id)
		}
		seen[id] = true
	}
}

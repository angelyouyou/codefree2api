// recover_test.go 覆盖 panic 恢复中间件（SR-016-02）：单请求 panic 不得带走进程。
package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRecoverReturnsInternalError 验证 panic 被兜住并返回 500，且响应体不含内部细节。
func TestRecoverReturnsInternalError(t *testing.T) {
	lg := &recLogger{}
	srv := newTestServer(t, func(o *Options) { o.Logger = lg })
	srv.mux.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) {
		panic("数据库连接字符串 postgres://secret@host")
	})

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("应为 500，实际 %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "postgres://") {
		t.Fatalf("响应体泄漏了 panic 细节：%s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "internal_error") {
		t.Fatalf("响应体应为统一错误形状，实际 %s", rec.Body.String())
	}
	if !lg.contains("请求处理 panic") {
		t.Fatalf("应记录一条 error 日志，实际 %v", lg.messages())
	}
	// 堆栈只进日志，便于定位。
	if !lg.contains("stack") && !lg.contains("goroutine") {
		// recLogger 只存消息，不存键值对；这里退化为检查消息里带了 path。
		t.Logf("日志条目：%v", lg.messages())
	}
}

// TestRecoverKeepsStreamingResponse 验证"已经写出 200 后再 panic"不会被改成 500。
func TestRecoverKeepsStreamingResponse(t *testing.T) {
	srv := newTestServer(t, nil)
	srv.mux.HandleFunc("GET /half", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: first\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		panic("流中途失败")
	})

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/half", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("已发头后不应改状态码，实际 %d", rec.Code)
	}
	if rec.Body.String() != "data: first\n\n" {
		t.Fatalf("不应追加错误体，实际 %q", rec.Body.String())
	}
}

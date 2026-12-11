// middleware.go 提供请求日志中间件与响应状态捕获。
//
// 三条原则：
//  1. **不记查询串与请求体**——控制台与客户端都可能把 key 放进 query/body；
//  2. **/healthz 降到 debug**——控制台每 3 秒轮询一次，落到 info 会把日志刷成噪声；
//  3. **缓存状态码但不改变响应**——包装器必须原样透传 Flush（SSE 依赖），
//     否则 /v1/chat/completions 的流式输出会被缓冲住。

package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

// traceIDKey 是追踪 ID 的 context 键（私有类型，避免与上游包碰键）。
type traceIDKey struct{}

// traceID 返回本次请求的追踪 ID；上下文缺失时临时生成一个。
//
// 它同时用作上游 X-Trace-Id 与响应头 X-Trace-Id，
// 让“客户端报错→网关日志→上游请求”三者能串起来。
func traceID(r *http.Request) string {
	if v, ok := r.Context().Value(traceIDKey{}).(string); ok && v != "" {
		return v
	}
	return newRequestID()
}

// withTraceID 选定本次请求的追踪 ID：优先采用客户端传入的合法值。
//
// 只接受 8~32 位十六进制：任意长度的自由文本会直接进入上游头，
// 既是注入面，也会让上游日志混乱。不合法时静默生成新值。
func withTraceID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := sanitizeTraceID(r.Header.Get("X-Trace-Id"))
		if id == "" {
			id = newRequestID()
		}
		w.Header().Set("X-Trace-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), traceIDKey{}, id)))
	})
}

// sanitizeTraceID 校验并归一化追踪 ID；不合法时返回空串。
func sanitizeTraceID(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) < 8 || len(raw) > 32 {
		return ""
	}
	for _, c := range raw {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return ""
		}
	}
	return strings.ToLower(raw)
}

// Logger 是 api 包需要的最小日志能力。
//
// 刻意定义为接口而不是直接依赖 internal/logging：核心包只依赖抽象，
// 具体实现由 cmd/server 注入（与 §14.2 的分层约束一致，也便于测试塞假日志器）。
type Logger interface {
	// Debug 输出调试级记录（如每次 /healthz 轮询）。
	Debug(msg string, kv ...any)
	// Info 输出常规记录（2xx/3xx 请求摘要）。
	Info(msg string, kv ...any)
	// Warn 输出警告（4xx）。
	Warn(msg string, kv ...any)
	// Error 输出错误（5xx）。
	Error(msg string, kv ...any)
}

// withRequestLog 在 mux 外套一层请求日志。
//
// 放在 Handler() 里而不是每个 handler 内：一处覆盖全部路由（含 404/405），
// 且新增路由时不会忘记加日志。
func (s *Server) withRequestLog(next http.Handler) http.Handler {
	if s.opts.Logger == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := s.now()
		requestID := newRequestID()
		w.Header().Set("X-Request-Id", requestID)

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		elapsed := s.now().Sub(start)
		fields := []any{
			"request_id", requestID,
			"trace_id", traceID(r),
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"bytes", rec.bytes,
			"duration_ms", float64(elapsed.Microseconds()) / 1000,
			"remote", remoteHost(r.RemoteAddr),
			"auth", authState(r),
		}
		switch {
		case r.URL.Path == "/healthz":
			// 健康检查是高频轮询，且 503 在"库/授权未就绪"时是**预期**结果，
			// 记成 error 会每 3 秒刷一条假警报；真实故障由各组件自己的日志负责。
			s.opts.Logger.Debug("健康检查", fields...)
		case rec.status >= http.StatusInternalServerError:
			s.opts.Logger.Error("请求失败", fields...)
		case rec.status >= http.StatusBadRequest:
			s.opts.Logger.Warn("请求被拒绝", fields...)
		default:
			s.opts.Logger.Info("请求完成", fields...)
		}
	})
}

// authState 只记录"是否带凭据"，绝不记录凭据本身。
func authState(r *http.Request) string {
	switch {
	case r.Header.Get("Authorization") != "":
		return "bearer"
	case r.Header.Get("X-Api-Key") != "":
		return "api-key"
	default:
		return "none"
	}
}

// remoteHost 去掉端口，避免把源端口写进日志（无意义且每次不同）。
func remoteHost(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

// newRequestID 生成 16 位十六进制请求 ID（8 字节随机）。
//
// 不用 UUID：本项目只需要"同一请求的日志行能串起来"，16 hex 足够且更短。
func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// 熵源异常时退化为时间戳，宁可重复也不能 panic。
		return "t" + time.Now().UTC().Format("150405.000000")
	}
	return hex.EncodeToString(b[:])
}

// statusRecorder 记录状态码与响应字节数，同时透传 Flush/Unwrap。
//
// Go 1.20+ 的 http.ResponseController 通过 Unwrap 找到真实 ResponseWriter，
// 因此这里实现 Unwrap 后，SSE 的 Flush 与后续可能的 Hijack 仍能工作。
type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

// WriteHeader 记录首次状态码并透传（重复调用由底层忽略，这里也不覆盖首次值）。
func (r *statusRecorder) WriteHeader(code int) {
	if !r.wroteHeader {
		r.status = code
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(code)
}

// Write 记录字节数；未显式写头时按 200 计。
func (r *statusRecorder) Write(p []byte) (int, error) {
	if !r.wroteHeader {
		r.wroteHeader = true
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += n
	return n, err
}

// Flush 透传到底层 writer，保证 SSE 不被中间件缓冲。
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap 让 http.ResponseController 能取到原始 ResponseWriter。
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// withRecover 兜住 handler 里的 panic，避免单个请求把整个进程带走。
//
// 两层注意：
//  1. **已经写出响应头时不能再改状态码**——流式请求可能已经发了半截，
//     这时只记日志并结束，让客户端按"流被截断"处理（比伪造一个 500 更诚实）；
//  2. **绝不把 panic 值写进响应体**——栈和内部路径属于服务端信息，
//     响应只给固定的 internal_error，细节进日志。
func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 没开日志时外层不会有 statusRecorder；这里补一层，否则无法判断"头是否已发出"。
		if _, ok := w.(interface{ Written() bool }); !ok {
			w = &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		}
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			// http.ErrAbortHandler 是标准库约定的"主动断开"，不算故障，按原语义继续 panic。
			if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(rec)
			}
			if s.opts.Logger != nil {
				s.opts.Logger.Error("请求处理 panic", "panic", fmt.Sprint(rec),
					"path", r.URL.Path, "trace_id", traceID(r), "stack", string(debug.Stack()))
			}
			if sr, ok := w.(interface{ Written() bool }); ok && sr.Written() {
				// 已经发过响应：无法改状态码，直接终止本次处理。
				return
			}
			s.writeError(w, http.StatusInternalServerError, "internal_error", "服务内部错误，请重试；若持续出现请查看日志")
		}()
		next.ServeHTTP(w, r)
	})
}

// Written 报告是否已写出响应头（withRecover 用它决定能不能改状态码）。
func (r *statusRecorder) Written() bool { return r.wroteHeader }

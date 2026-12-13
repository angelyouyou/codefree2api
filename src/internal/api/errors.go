// errors.go 负责"未命中任何路由"时的响应，以及与 OpenAI 客户端约定的错误信封细节。
//
// 为什么需要这一层：Go 1.22 的 ServeMux 对未知路径回纯文本 "404 page not found"、
// 对方法不匹配回 405 空体。参考实现（codefree2api-windows-amd64）统一回
// `{"error":{"code":"not_found",...,"param":null}}` 404。两边的差异对人是小事，
// 对 SDK 是大事：按 JSON 取 code 的客户端拿到纯文本会抛解析异常，而不是"接口不存在"。
// 因此这里把 mux 的 404/405 兜底改写成与原版同形状的 JSON，并在改写点顺带实现
// 控制台深链接的 SPA 回退（原版 GET /console/<任意> 都回 index.html）。
//
// 只在 404/405 上介入：这两个状态由 mux 自己写，永远不会承载流式响应，
// 所以不需要缓冲整个响应体。

package api

import (
	"net/http"
	"path"
	"strings"
)

// writeErrorParam 输出带 param 字段的 OpenAI 风格错误。
//
// param 是"哪个请求字段有问题"的机器可读提示（原版对 model 相关错误给 "model"，
// 其余给 null）。http.Error 风格的纯文本无法表达它，故单独出一个写入口。
func (s *Server) writeErrorParam(w http.ResponseWriter, status int, code, param, message string) {
	writeJSON(w, status, errorResponse{
		Error: errorBody{
			Message: message,
			Type:    "invalid_request_error",
			Code:    code,
			Param:   &param,
		},
	})
}

// writeErrorTyped 输出指定 type 的错误体（param 为 null）。
//
// 原版按"错误归谁"区分 type：客户端用错参数是 invalid_request_error，
// 上游/服务端问题分别是 upstream_error / server_error。只按 status 猜不出来，
// 所以让调用方显式给 type。
func (s *Server) writeErrorTyped(w http.ResponseWriter, status int, typ, code, message string) {
	writeJSON(w, status, errorResponse{
		Error: errorBody{Message: message, Type: typ, Code: code},
	})
}

// handleUnknownRoute 处理"路径没有注册"的 404。
//
// 规则（与原版对齐，见《设计文档》§18.3）：
//   - GET/HEAD 且路径在 /console/ 下（/console/api/ 亦然）→ 回 index.html（SPA 深链接）；
//   - 其余 → JSON 404 not_found。
//
// 原版把未注册的 /console/api/model、/console/api/request 也交给前端路由，
// 因此这里不排除 /console/api/ 前缀；"已注册但方法不对"由 405 分支单独处理。
func (s *Server) handleUnknownRoute(w http.ResponseWriter, r *http.Request) {
	if s.opts.Console != nil &&
		(r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		isConsoleSPAPath(r.URL.Path) {
		serveAsset(w, r, s.opts.Console, "index.html")
		return
	}
	s.writeError(w, http.StatusNotFound, "not_found", "接口不存在")
}

// isConsoleSPAPath 判断路径是否应回退到控制台入口页。
//
// 先 Clean 再比对：`/console/../app.js` 这类穿越路径 Clean 后落在 /console/ 之外，
// 必须走 404 而不是拿到一张 index.html——回退只该覆盖"前端路由"，不该覆盖"越界路径"。
func isConsoleSPAPath(raw string) bool {
	clean := path.Clean(raw)
	if !strings.HasPrefix(clean, "/console/") {
		return false
	}
	// 带扩展名的是静态资源，不是前端路由：未命中必须 404。
	// 否则 app.js 缺失时浏览器会把 index.html 当 JavaScript 执行，
	// 表现为整页白屏且控制台只报语法错误，很难定位。
	return path.Ext(clean) == ""
}

// unknownRouteWriter 把 mux 写出的 404/405 改写成 JSON（或 SPA 回退）。
//
// ResponseWriter 的包装必须同时覆盖 WriteHeader 与 Write：mux 先 WriteHeader(404)
// 再 Write("404 page not found")，只改前者会留下半截纯文本。
type unknownRouteWriter struct {
	http.ResponseWriter
	srv *Server
	req *http.Request
	// rewritten 表示已经由 handleUnknownRoute 写过响应，后续 Write 必须丢弃。
	rewritten bool
}

// WriteHeader 拦截 mux 自己写的 404/405；业务处理器写的 JSON 404 原样放行。
func (w *unknownRouteWriter) WriteHeader(status int) {
	if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	// 业务处理器（如 /v1/responses/{id} 找不到记录）会先设 JSON Content-Type 再写 404，
	// 这类响应已经是约定的错误信封，不能再被通用 not_found 覆盖掉具体 code。
	if ct := w.ResponseWriter.Header().Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "text/plain") {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	// 405 只在"路径已注册、方法不对"时出现，属于"接口不存在"；404 才是"路径没注册"。
	methodMismatch := status == http.StatusMethodNotAllowed

	w.rewritten = true
	// mux 已经设了 text/plain 的 Content-Type，写 JSON 前必须清掉，否则浏览器按纯文本显示。
	w.ResponseWriter.Header().Del("Content-Type")
	w.ResponseWriter.Header().Del("Content-Length")
	if methodMismatch {
		w.srv.writeError(w.ResponseWriter, http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	w.srv.handleUnknownRoute(w.ResponseWriter, w.req)
}

// Write 在改写后丢弃 mux 的原始纯文本；未改写时透传。
func (w *unknownRouteWriter) Write(b []byte) (int, error) {
	if w.rewritten {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

// Flush 透传给底层 ResponseWriter。
//
// 必须显式实现：SSE 处理器用 `w.(http.Flusher)` 判断"连接能不能流式输出"，
// 包装器不转发这个方法会让流式端点误判为不支持，直接回 500。
func (w *unknownRouteWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap 让 http.ResponseController 能拿到底层 writer（超时/读体等控制仍可用）。
func (w *unknownRouteWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// withUnknownRouteJSON 把 mux 的 404/405 改写接到路由外层。
//
// 位置在 withRecover 内、mux 外：panic 兜底仍然先于它生效，
// 而它只关心"没人处理的请求"，不参与正常请求路径。
func (s *Server) withUnknownRouteJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&unknownRouteWriter{ResponseWriter: w, srv: s, req: r}, r)
	})
}

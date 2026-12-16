// auth.go 暴露控制台的登录入口与 OAuth 回调端点（§6.2 契约）。
//
// 端点：
//
//	POST /auth/codefree/start            → {authorization_url, state, callback_url}
//	GET  /auth/codefree/status?state=    → {completed}
//	POST /auth/codefree/complete         → {state, input} 粘贴回调 URL 或授权码完成登录
//	POST /auth/codefree/logout           → {status}
//	GET  /oauth2callback                 → 浏览器回调页（HTML）
//	GET  /login/oauth-srdcloud-redirect  → 旧回调地址（保留兼容）
//
// 设计取舍：
//   - 本层不 import internal/auth，只依赖 AuthControl 接口：api 包的职责是 HTTP 语义
//     （状态码、JSON 形状、HTML 回调页），凭据与 PKCE 状态由 cmd/server 适配注入。
//   - 回调页返回 **HTML** 而不是 JSON：用户是在浏览器里看到它的，JSON 会显示成一串花括号。
//   - 回调页不回显 code/state/token：URL 会被写进浏览器历史与代理日志。
//   - 为什么还要 /auth/codefree/complete：授权页不一定能把浏览器送回本机回调地址
//     （例如页面只显示回调 URL、或用户换了浏览器），原版客户端同样支持"粘贴回来"。

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"

	"codefree2api/internal/product"
)

// AuthControl 是控制台登录所需的授权编排能力（由 cmd/server 适配 internal/auth）。
type AuthControl interface {
	// Start 创建登录会话，返回浏览器应打开的授权地址与该会话的 state。
	// localBase 形如 http://127.0.0.1:7864，网关据此拼出本机回调地址。
	Start(localBase string) (authorizationURL string, state string, err error)
	// CallbackURL 返回该 state 对应的本机回调地址（控制台展示用）。
	CallbackURL(state string) (string, bool)
	// Completed 报告该 state 的登录是否已完成（供前端轮询）。
	Completed(state string) bool
	// Complete 用回调参数完成登录并持久化凭据。
	Complete(ctx context.Context, state, code string) error
	// CompleteByRandomCode 在上游回调没带 state 时按 randomCode 完成登录。
	CompleteByRandomCode(ctx context.Context, randomCode, code string) error
	// CompleteInput 用用户粘贴的回调 URL 或授权码完成登录。
	CompleteInput(ctx context.Context, state, input string) error
	// Logout 删除本地凭据。
	Logout(ctx context.Context) error
}

// authStartResponse 是 /auth/codefree/start 的响应体。
type authStartResponse struct {
	// AuthorizationURL 是浏览器应打开的地址。
	AuthorizationURL string `json:"authorization_url"`
	// State 是本次登录的 state（前端用它轮询 status、也在粘贴回调 URL 时回传）。
	State string `json:"state"`
	// CallbackURL 是编码进 state 的本机回调地址（回调没自动跳到本机时用得上）。
	CallbackURL string `json:"callback_url,omitempty"`
}

// authCompleteRequest 是 /auth/codefree/complete 的请求体。
type authCompleteRequest struct {
	// State 是发起登录时拿到的 state。
	State string `json:"state"`
	// Input 是用户粘贴的内容：完整回调 URL 或裸授权码。
	Input string `json:"input"`
}

// authStatusResponse 是 /auth/codefree/status 的响应体。
type authStatusResponse struct {
	// Completed 表示登录是否已完成（state 被消费后为 true）。
	Completed bool `json:"completed"`
}

// authLogoutResponse 是 /auth/codefree/logout 的响应体。
type authLogoutResponse struct {
	// Status 恒为 "ok"；登出失败会走错误响应。
	Status string `json:"status"`
}

// handleAuthStart 创建登录会话并返回授权地址。
func (s *Server) handleAuthStart(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		s.writeError(w, http.StatusNotImplemented, "auth_unavailable", "本进程未启用交互式登录")
		return
	}
	authURL, state, err := s.auth.Start(localBaseURL(r))
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "auth_start_failed", err.Error())
		return
	}
	resp := authStartResponse{AuthorizationURL: authURL, State: state}
	if cb, ok := s.auth.CallbackURL(state); ok {
		resp.CallbackURL = cb
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleAuthComplete 处理"粘贴回调 URL / 授权码"完成登录。
//
// 这条路径不依赖浏览器能否访问本机端口：用户把授权页给出的地址整串贴回来即可。
func (s *Server) handleAuthComplete(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		s.writeError(w, http.StatusNotImplemented, "auth_unavailable", "本进程未启用交互式登录")
		return
	}
	var req authCompleteRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_body", "请求体不是合法 JSON")
		return
	}
	if strings.TrimSpace(req.State) == "" {
		s.writeError(w, http.StatusBadRequest, "missing_state", "缺少 state 参数")
		return
	}
	if strings.TrimSpace(req.Input) == "" {
		s.writeError(w, http.StatusBadRequest, "missing_input", "请粘贴回调地址或授权码")
		return
	}
	if err := s.auth.CompleteInput(r.Context(), req.State, req.Input); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		s.writeError(w, status, "auth_complete_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, authStatusResponse{Completed: true})
}

// handleAuthStatus 报告某次登录是否已完成。
func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		s.writeError(w, http.StatusNotImplemented, "auth_unavailable", "本进程未启用交互式登录")
		return
	}
	state := r.URL.Query().Get("state")
	if state == "" {
		s.writeError(w, http.StatusBadRequest, "missing_state", "缺少 state 参数")
		return
	}
	writeJSON(w, http.StatusOK, authStatusResponse{Completed: s.auth.Completed(state)})
}

// handleAuthLogout 删除本地凭据。
func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		s.writeError(w, http.StatusNotImplemented, "auth_unavailable", "本进程未启用交互式登录")
		return
	}
	if err := s.auth.Logout(r.Context()); err != nil {
		s.writeError(w, http.StatusInternalServerError, "logout_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, authLogoutResponse{Status: "ok"})
}

// handleOAuthCallback 处理上游回调：校验 state、换 token、给用户一个可读结果页。
func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		s.writeCallbackPage(w, http.StatusNotImplemented, false, "本进程未启用交互式登录")
		return
	}
	q := r.URL.Query()
	// 上游拒绝授权时带 error=access_denied：这是用户操作（点了拒绝），不是服务故障。
	if e := q.Get("error"); e != "" {
		desc := strings.TrimSpace(q.Get("error_description"))
		msg := "上游拒绝了本次授权"
		if desc != "" {
			msg += "：" + desc
		}
		s.writeCallbackPage(w, http.StatusOK, false, msg)
		return
	}
	state := q.Get("state")
	code := q.Get("code")
	// 真实上游回调只带 code + 我们自己的 randomCode，不带 state（见 §5.3 实测）。
	// state 缺失时按 randomCode 定位会话，否则真实浏览器流程永远 400。
	var err error
	if strings.TrimSpace(state) == "" {
		err = s.auth.CompleteByRandomCode(r.Context(), q.Get("randomCode"), code)
	} else {
		err = s.auth.Complete(r.Context(), state, code)
	}
	if err != nil {
		// 把失败原因写进日志：浏览器侧只看到一张错误页，排障必须能从服务端看到"哪一步失败"。
		// 错误信息由 auth 层构造，里面只有上游状态码与上游返回的短文本，不含 code/token。
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("CodeFree 授权回调失败", "err", err.Error(), "path", r.URL.Path)
		}
		status := http.StatusBadRequest
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		s.writeCallbackPage(w, status, false, err.Error())
		return
	}
	s.writeCallbackPage(w, http.StatusOK, true, "登录成功，可以关闭此页面返回控制台")
}

// localBaseURL 依据当前请求推导本机基础地址（scheme + host:port）。
//
// 只信任 Host 里的地址：反向代理场景下 Host 可能被改写，但网关的回调端点
// 只服务于同机浏览器，推导出的地址还会再过一遍 auth 层的回环校验
// （非本机地址会被拒绝并报错，而不是静默使用）。
func localBaseURL(r *http.Request) string {
	host := r.Host
	if host == "" {
		host = "127.0.0.1"
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + host
}

// writeCallbackPage 输出一个极简结果页（无外部资源、无内联脚本注入点）。
func (s *Server) writeCallbackPage(w http.ResponseWriter, status int, ok bool, message string) {
	title := "登录失败"
	accent := "#b42318"
	if ok {
		title = "登录成功"
		accent = "#067647"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	// html.EscapeString 处理 message：错误信息里可能带上游返回的文本。
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8">
<title>%s · %s</title>
<style>
body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;background:#f6f7f9;color:#1f2328;
display:flex;align-items:center;justify-content:center;height:100vh;margin:0}
.card{background:#fff;border:1px solid #e5e7eb;border-radius:12px;padding:32px 40px;max-width:520px;
box-shadow:0 8px 24px rgba(16,24,40,.06)}
h1{font-size:20px;margin:0 0 12px;color:%s}
p{margin:0;line-height:1.7;color:#4a5056;word-break:break-word}
.tip{margin-top:16px;font-size:13px;color:#8a9099}
</style></head>
<body><div class="card"><h1>%s</h1><p>%s</p>
<p class="tip">本页面不会展示授权码或令牌；确认结果后可直接关闭。</p></div></body></html>`,
		html.EscapeString(title), product.ProductID, accent, html.EscapeString(title), html.EscapeString(message))
}

// writeError 输出统一错误响应（与既有 API 的错误形状一致）。
func (s *Server) writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorResponse{Error: errorBody{Message: message, Type: "invalid_request_error", Code: code}})
}

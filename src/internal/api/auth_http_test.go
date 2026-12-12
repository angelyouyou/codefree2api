// auth_http_test.go 覆盖控制台登录端点的 HTTP 语义：状态码、JSON 形状、回调页 HTML、
// 以及"上游拒绝授权"与"state 失效"两类用户可见结果。

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeAuth 是可编排的 AuthControl 桩。
type fakeAuth struct {
	startURL      string
	startState    string
	startErr      error
	callbackURL   string
	completed     map[string]bool
	completeErr   error
	inputErr      error
	logoutErr     error
	gotRedirect   string
	gotState      string
	gotCode       string
	gotRandomCode string
	gotInput      string
	logoutCalls   int
}

// Start 记录回调基础地址并返回预设值。
func (f *fakeAuth) Start(localBase string) (string, string, error) {
	f.gotRedirect = localBase
	return f.startURL, f.startState, f.startErr
}

// CallbackURL 返回预设的本机回调地址。
func (f *fakeAuth) CallbackURL(string) (string, bool) {
	if f.callbackURL == "" {
		return "", false
	}
	return f.callbackURL, true
}

// Completed 查询预设集合。
func (f *fakeAuth) Completed(state string) bool { return f.completed[state] }

// Complete 记录参数并返回预设错误。
func (f *fakeAuth) Complete(_ context.Context, state, code string) error {
	f.gotState, f.gotCode = state, code
	if f.completeErr != nil {
		return f.completeErr
	}
	f.completed[state] = true
	return nil
}

// CompleteByRandomCode 记录 randomCode 并返回预设错误。
func (f *fakeAuth) CompleteByRandomCode(_ context.Context, randomCode, code string) error {
	f.gotRandomCode, f.gotCode = randomCode, code
	if f.completeErr != nil {
		return f.completeErr
	}
	f.completed[f.startState] = true
	return nil
}

// CompleteInput 记录粘贴内容并返回预设错误。
func (f *fakeAuth) CompleteInput(_ context.Context, state, input string) error {
	f.gotState, f.gotInput = state, input
	if f.inputErr != nil {
		return f.inputErr
	}
	f.completed[state] = true
	return nil
}

// Logout 记录调用次数。
func (f *fakeAuth) Logout(context.Context) error {
	f.logoutCalls++
	return f.logoutErr
}

// newAuthServer 构造一个带 AuthControl 的测试服务器。
func newAuthServer(t *testing.T, fa *fakeAuth) *Server {
	t.Helper()
	return newTestServer(t, func(o *Options) { o.AuthControl = fa })
}

// POST /auth/codefree/start 返回授权地址与 state，回调基础地址取自请求 Host。
func TestAuthStartHandler(t *testing.T) {
	fa := &fakeAuth{
		startURL:    "https://up.example/login/oauth/authorize?x=1",
		startState:  "st-1",
		callbackURL: "http://example.com/oauth2callback?from=codefree-o&randomCode=ab12",
	}
	s := newAuthServer(t, fa)

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/auth/codefree/start", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	var body authStartResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if body.AuthorizationURL != fa.startURL || body.State != "st-1" {
		t.Fatalf("响应不符: %+v", body)
	}
	// 传给编排层的是"scheme://host"，回调路径由 auth 层拼（state 里编码）。
	if fa.gotRedirect != "http://example.com" {
		t.Fatalf("回调基础地址应为 http://example.com，实际 %q", fa.gotRedirect)
	}
	if body.CallbackURL != fa.callbackURL {
		t.Fatalf("响应应带 callback_url，实际 %+v", body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("Content-Type 应为 JSON，实际 %q", ct)
	}
}

// 粘贴回调 URL 完成登录：200 + completed=true，且把 state 与原文交给编排器。
func TestAuthCompleteHandler(t *testing.T) {
	fa := &fakeAuth{completed: map[string]bool{}}
	s := newAuthServer(t, fa)
	payload := `{"state":"st-7","input":"http://127.0.0.1:7864/oauth2callback?code=abc"}`
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/auth/codefree/complete", strings.NewReader(payload)))
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if fa.gotState != "st-7" || !strings.Contains(fa.gotInput, "code=abc") {
		t.Fatalf("未把粘贴内容交给编排器: state=%q input=%q", fa.gotState, fa.gotInput)
	}
	var body authStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if !body.Completed {
		t.Fatal("完成登录后应返回 completed=true")
	}
}

// 粘贴端点：缺 state / 缺 input 是 400，编排器报错也是 400。
func TestAuthCompleteHandlerErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload string
		err     error
	}{
		{"缺 state", `{"input":"code"}`, nil},
		{"缺 input", `{"state":"st"}`, nil},
		{"非法 JSON", `{`, nil},
		{"编排失败", `{"state":"st","input":"x"}`, errors.New("没有找到授权码")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fa := &fakeAuth{completed: map[string]bool{}, inputErr: tc.err}
			s := newAuthServer(t, fa)
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/auth/codefree/complete", strings.NewReader(tc.payload)))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("状态码应为 400，实际 %d（%s）", rec.Code, rec.Body.String())
			}
		})
	}
}

// 启动失败（如 redirect 校验不过）应返回 500 + 可读信息，而不是 200 + 空地址。
func TestAuthStartHandlerError(t *testing.T) {
	fa := &fakeAuth{startErr: errors.New("redirect_uri 指向非本机地址（evil.example.com）")}
	s := newAuthServer(t, fa)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/auth/codefree/start", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("状态码应为 500，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "非本机") {
		t.Fatalf("应透出原因，实际 %s", rec.Body.String())
	}
}

// 未启用 AuthControl 时返回 501（而不是 404/500，便于前端区分"没这功能"）。
func TestAuthEndpointsWhenDisabled(t *testing.T) {
	s := newTestServer(t, nil)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/auth/codefree/start"},
		{http.MethodGet, "/auth/codefree/status?state=x"},
		{http.MethodPost, "/auth/codefree/complete"},
		{http.MethodPost, "/auth/codefree/logout"},
		{http.MethodGet, "/oauth2callback?state=x&code=y"},
		{http.MethodGet, "/login/oauth-srdcloud-redirect?state=x&code=y"},
	} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("%s %s 应为 501，实际 %d", tc.method, tc.path, rec.Code)
		}
	}
}

// status 端点：已完成/未完成/lack state。
func TestAuthStatusHandler(t *testing.T) {
	fa := &fakeAuth{completed: map[string]bool{"done": true}}
	s := newAuthServer(t, fa)

	for _, tc := range []struct {
		query string
		code  int
		want  bool
	}{
		{"?state=done", http.StatusOK, true},
		{"?state=pending", http.StatusOK, false},
		{"", http.StatusBadRequest, false},
	} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/codefree/status"+tc.query, nil))
		if rec.Code != tc.code {
			t.Fatalf("%q 状态码应为 %d，实际 %d", tc.query, tc.code, rec.Code)
		}
		if tc.code != http.StatusOK {
			continue
		}
		var body authStatusResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应不是合法 JSON: %v", err)
		}
		if body.Completed != tc.want {
			t.Fatalf("%q completed 应为 %v，实际 %v", tc.query, tc.want, body.Completed)
		}
	}
}

// 回调成功：HTML 页面 + 200，且不把 code/state 回显到页面。
func TestOAuthCallbackSuccess(t *testing.T) {
	fa := &fakeAuth{completed: map[string]bool{}}
	s := newAuthServer(t, fa)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/login/oauth-srdcloud-redirect?state=st-9&code=secret-code", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("回调页应为 HTML，实际 %q", ct)
	}
	if fa.gotState != "st-9" || fa.gotCode != "secret-code" {
		t.Fatalf("未把回调参数交给编排器: state=%q code=%q", fa.gotState, fa.gotCode)
	}
	if !fa.completed["st-9"] {
		t.Fatal("成功后应标记已完成")
	}
	body := rec.Body.String()
	if strings.Contains(body, "secret-code") || strings.Contains(body, "st-9") {
		t.Fatal("回调页不得回显 code/state")
	}
	if !strings.Contains(body, "登录成功") {
		t.Fatalf("应提示成功: %s", body)
	}
}

// 回调失败（state 失效）：给用户可读页面，不返回 JSON。
func TestOAuthCallbackFailure(t *testing.T) {
	fa := &fakeAuth{completeErr: errors.New("OAuth state 校验失败（可能已过期或被重放），请重新登录")}
	s := newAuthServer(t, fa)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/login/oauth-srdcloud-redirect?state=bad&code=c", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("状态码应为 400，实际 %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "登录失败") || !strings.Contains(body, "重新登录") {
		t.Fatalf("应提示失败原因: %s", body)
	}
}

// 用户点「拒绝授权」：上游带 error=access_denied，应展示为一次正常结束（200），不是服务错误。
func TestOAuthCallbackAccessDenied(t *testing.T) {
	fa := &fakeAuth{}
	s := newAuthServer(t, fa)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/login/oauth-srdcloud-redirect?error=access_denied&error_description=%E7%94%A8%E6%88%B7%E6%8B%92%E7%BB%9D", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("用户拒绝不应是 5xx，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "拒绝") {
		t.Fatalf("应说明是用户拒绝: %s", rec.Body.String())
	}
	if fa.gotCode != "" {
		t.Fatal("用户拒绝时不该尝试换取令牌")
	}
}

// 登出：调用编排器并返回 {"status":"ok"}；失败返回 500。
func TestAuthLogoutHandler(t *testing.T) {
	fa := &fakeAuth{}
	s := newAuthServer(t, fa)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/auth/codefree/logout", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("登出应成功: %d %s", rec.Code, rec.Body.String())
	}
	if fa.logoutCalls != 1 {
		t.Fatalf("应调用一次 Logout，实际 %d", fa.logoutCalls)
	}

	fa2 := &fakeAuth{logoutErr: errors.New("删除授权文件失败")}
	s2 := newAuthServer(t, fa2)
	rec2 := httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/auth/codefree/logout", nil))
	if rec2.Code != http.StatusInternalServerError {
		t.Fatalf("失败应为 500，实际 %d", rec2.Code)
	}
}

// 新回调路径 /oauth2callback 与旧路径行为一致（state 里编码的就是这个路径）。
func TestOAuthCallbackNewPath(t *testing.T) {
	fa := &fakeAuth{completed: map[string]bool{}}
	s := newAuthServer(t, fa)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/oauth2callback?from=codefree-o&randomCode=ab12&state=st-9&code=secret-code", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if fa.gotState != "st-9" || fa.gotCode != "secret-code" {
		t.Fatalf("未把回调参数交给编排器: state=%q code=%q", fa.gotState, fa.gotCode)
	}
}

// 真实上游回调不带 state，只有 code + 我们自己的 randomCode：必须按 randomCode 完成。
//
// 这是 2026-12-11 用真实账号跑出来的行为（§5.3）：上游 `oauth-srdcloud-redirect` 只回传 code，
// 若这里仍要求 state，真实浏览器流程会 400，而只测 state 的用例永远是绿的。
func TestOAuthCallbackWithoutState(t *testing.T) {
	fa := &fakeAuth{completed: map[string]bool{}, startState: "st-real"}
	s := newAuthServer(t, fa)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/oauth2callback?from=codefree-o&randomCode=f75f3a74&code=real-code", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("无 state 的真实回调应成功，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if fa.gotRandomCode != "f75f3a74" || fa.gotCode != "real-code" {
		t.Fatalf("未把 randomCode/code 交给编排器: randomCode=%q code=%q", fa.gotRandomCode, fa.gotCode)
	}
	if !fa.completed["st-real"] {
		t.Fatal("完成后应把对应 state 标记为已完成（控制台靠它轮询）")
	}

	// 没有 state 也没有 randomCode：仍然必须拒绝，不能退化成"随便哪个回调都认"。
	fa2 := &fakeAuth{completed: map[string]bool{}, completeErr: errors.New("state 校验失败")}
	s2 := newAuthServer(t, fa2)
	rec2 := httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/oauth2callback?code=x", nil))
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("既无 state 又无 randomCode 应 400，实际 %d", rec2.Code)
	}
}

// 错误信息里的 HTML 必须被转义（上游错误文本是不可信输入）。
func TestOAuthCallbackEscapesHTML(t *testing.T) {
	fa := &fakeAuth{completeErr: errors.New(`<script>alert("x")</script>`)}
	s := newAuthServer(t, fa)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/login/oauth-srdcloud-redirect?state=s&code=c", nil))
	if strings.Contains(rec.Body.String(), "<script>") {
		t.Fatal("回调页未转义 HTML，存在注入风险")
	}
}

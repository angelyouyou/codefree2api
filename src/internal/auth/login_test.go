// login_test.go 覆盖 PKCE 参数生成、授权地址构造、state 一次性/过期语义与换 token 的成败路径。

package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 生成的 PKCE 参数必须满足 RFC 7636 的长度/字符集要求，且 challenge 是 verifier 的 S256。
func TestNewPKCE(t *testing.T) {
	p, err := NewPKCE()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(p.Verifier); n < 43 || n > 128 {
		t.Fatalf("verifier 长度 %d 超出 RFC 范围 43–128", n)
	}
	for _, r := range p.Verifier + p.State {
		if !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~", r) {
			t.Fatalf("verifier/state 含非法字符 %q", r)
		}
	}
	if p.Challenge != challengeFor(p.Verifier) {
		t.Fatal("challenge 应为 verifier 的 SHA256 base64url")
	}
	if p.Challenge == p.Verifier {
		t.Fatal("challenge 不能等于 verifier")
	}
	// 两次生成必须不同（随机性冒烟检查）。
	p2, _ := NewPKCE()
	if p.State == p2.State || p.Verifier == p2.Verifier {
		t.Fatal("两次生成的参数重复，随机源有问题")
	}
}

// 授权地址必须带上 PKCE 参数且不含 client_secret。
func TestAuthorizeURL(t *testing.T) {
	p, _ := NewPKCE()
	raw, err := authorizeURL("https://example.com/oauth/authorize", p, "cid", "http://127.0.0.1:8080/login/oauth-srdcloud-redirect")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	want := map[string]string{
		"client_id":             "cid",
		"response_type":         "code",
		"redirect_uri":          "http://127.0.0.1:8080/login/oauth-srdcloud-redirect",
		"state":                 p.State,
		"code_challenge":        p.Challenge,
		"code_challenge_method": "S256",
	}
	for k, v := range want {
		if got := q.Get(k); got != v {
			t.Errorf("参数 %s：want %q got %q", k, v, got)
		}
	}
	if q.Has("client_secret") {
		t.Fatal("授权 URL 绝不能包含 client_secret")
	}
}

// 缺 client_id / redirect_uri 时构造授权地址必须失败（而不是发出一个必然被拒的请求）。
func TestAuthorizeURLRequiresParams(t *testing.T) {
	p, _ := NewPKCE()
	if _, err := authorizeURL(DefaultAuthorizeURL, p, "", "http://127.0.0.1:1/cb"); err == nil {
		t.Fatal("缺 client_id 应报错")
	}
	if _, err := authorizeURL(DefaultAuthorizeURL, p, "cid", ""); err == nil {
		t.Fatal("缺 redirect_uri 应报错")
	}
}

// 本机回调基础地址必须是回环地址且带端口，且不该自带路径。
func TestValidateLocalBase(t *testing.T) {
	ok := []string{
		"http://127.0.0.1:8080",
		"http://localhost:18080",
		"http://[::1]:9000",
		"https://127.0.0.1:4443",
		"http://127.0.0.1:8080/",
	}
	for _, s := range ok {
		if err := validateLocalBase(s); err != nil {
			t.Errorf("%q 应合法: %v", s, err)
		}
	}
	bad := []string{
		"http://evil.com:80",       // 非本机
		"http://127.0.0.1",         // 缺端口
		"ftp://127.0.0.1:21",       // 协议不支持
		"http://192.168.1.10:80",   // 局域网地址
		"http://127.0.0.1:8080/cb", // 自带路径（路径由网关拼）
		"not a url",                // 解析失败
	}
	for _, s := range bad {
		if err := validateLocalBase(s); err == nil {
			t.Errorf("%q 应被拒绝", s)
		}
	}
}

// 授权地址必须与原版 1.12 客户端一致：上游 redirect_uri + 编码了本机回调的 state。
func TestStartSessionMatchesVendorShape(t *testing.T) {
	ts := newTokenServer(t, nil)
	f := NewLoginFlow(LoginOptions{ClientID: "cid", TokenURL: ts.URL, Now: newClock().Now, HTTP: ts.Client()})

	authURL, state, err := f.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	assertVendorAuthorizeURL(t, authURL, state)
	assertVendorCallbackState(t, state)
	assertVendorExchangeReusesRedirect(t, f, state, ts)
}

// assertVendorAuthorizeURL 校验授权端点的路径、redirect_uri 与 state 与返回值一致。
func assertVendorAuthorizeURL(t *testing.T, authURL, state string) {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := u.Path, "/login/oauth/authorize"; got != want {
		t.Fatalf("授权端点路径应为 %s（不是 /oauth/authorize，后者在上游是 404），实际 %s", want, got)
	}
	q := u.Query()
	if got := q.Get("redirect_uri"); got != DefaultRedirectURI {
		t.Fatalf("redirect_uri 应为上游已注册地址 %s，实际 %q", DefaultRedirectURI, got)
	}
	if got := q.Get("state"); got != state {
		t.Fatalf("URL 里的 state 与返回值不一致：%q vs %q", got, state)
	}
}

// assertVendorCallbackState 校验 state 是 base64url 编码的本机回调地址，且带 from 与 randomCode。
func assertVendorCallbackState(t *testing.T, state string) {
	t.Helper()
	// state 必须是 base64url 编码的本机回调地址。
	raw, err := decodeState(state)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("state 解出来不是 URL：%q", raw)
	}
	if cb.Scheme != "http" || cb.Host != "127.0.0.1:7864" || cb.Path != LocalCallbackPath {
		t.Fatalf("state 里的回调地址不符：%q", raw)
	}
	if cb.Query().Get("from") != "codefree-o" {
		t.Fatalf("回调地址缺少 from=codefree-o：%q", raw)
	}
	if n := len(cb.Query().Get("randomCode")); n != randomCodeBytes*2 {
		t.Fatalf("randomCode 应为 %d 个十六进制字符，实际 %d（%q）", randomCodeBytes*2, n, raw)
	}
}

// assertVendorExchangeReusesRedirect 校验换 token 时重发同一个 redirect_uri。
func assertVendorExchangeReusesRedirect(t *testing.T, f *LoginFlow, state string, ts *tokenServer) {
	t.Helper()
	// 换 token 时必须重发同一个 redirect_uri。
	if _, err := f.Complete(context.Background(), state, "the-code"); err != nil {
		t.Fatal(err)
	}
	if got := ts.lastForm["redirect_uri"]; got != DefaultRedirectURI {
		t.Fatalf("换 token 时的 redirect_uri 应为 %s，实际 %q", DefaultRedirectURI, got)
	}
}

// 粘贴内容的解析：完整回调 URL、裸授权码、上游拒绝、无授权码。
func TestParseCallbackInput(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		wantState string
		wantCode  string
		wantErr   bool
	}{
		{"完整回调地址", "http://127.0.0.1:7864/oauth2callback?from=codefree-o&randomCode=ab12&state=st&code=the-code", "st", "the-code", false},
		{"带引号的地址", `  "http://x/oauth2callback?code=c1"  `, "", "c1", false},
		{"裸授权码", "  just-a-code  ", "", "just-a-code", false},
		{"上游拒绝", "http://x/oauth2callback?error=access_denied&error_description=nope", "", "", true},
		{"只有地址没有码", "http://x/oauth2callback?state=st", "", "", true},
		{"空输入", "   ", "", "", true},
		{"夹带空白的裸码", "abc def", "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, code, err := ParseCallbackInput(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("应报错，实际 state=%q code=%q", state, code)
				}
				return
			}
			if err != nil {
				t.Fatalf("不该报错：%v", err)
			}
			if state != tc.wantState || code != tc.wantCode {
				t.Fatalf("want (%q,%q) got (%q,%q)", tc.wantState, tc.wantCode, state, code)
			}
		})
	}
}

// 粘贴回调 URL 就能完成登录（不依赖浏览器跳回本机）。
func TestLoginFlowCompleteInput(t *testing.T) {
	ts := newTokenServer(t, nil)
	f := NewLoginFlow(LoginOptions{TokenURL: ts.URL, Now: newClock().Now, HTTP: ts.Client()})
	_, state, err := f.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	pasted := "http://127.0.0.1:7864/oauth2callback?from=codefree-o&randomCode=ab12&code=pasted-code"
	if _, err := f.CompleteInput(context.Background(), state, pasted); err != nil {
		t.Fatalf("粘贴完成失败：%v", err)
	}
	if ts.lastForm["code"] != "pasted-code" {
		t.Fatalf("应提交粘贴得到的授权码，实际 %q", ts.lastForm["code"])
	}
	// 裸授权码也能完成（另起一个会话）。
	_, state2, err := f.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.CompleteInput(context.Background(), state2, "bare-code"); err != nil {
		t.Fatalf("裸授权码完成失败：%v", err)
	}
	// 粘贴内容里的 state 与调用方不一致时必须拒绝（防诱导）。
	_, state3, err := f.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	other := "http://127.0.0.1:7864/oauth2callback?state=someone-else&code=x"
	if _, err := f.CompleteInput(context.Background(), state3, other); !errors.Is(err, ErrStateMismatch) {
		t.Fatalf("state 不一致应报 ErrStateMismatch，实际 %v", err)
	}
}

// 真实上游回调只回传 code + randomCode（不带 state）：必须能靠 randomCode 完成。
//
// 依据 2026-12-11 真实账号实测：上游 `oauth-srdcloud-redirect` 只把 code 拼到本机回调地址上，
// state 不出现。缺这条路径时，浏览器走完授权也会 400。
func TestCompleteByRandomCode(t *testing.T) {
	ts := newTokenServer(t, nil)
	f := NewLoginFlow(LoginOptions{TokenURL: ts.URL, Now: newClock().Now, HTTP: ts.Client()})
	_, state, err := f.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	randomCode := sessionRandomCode(t, f, state)

	usedState, cred, err := f.CompleteByRandomCode(context.Background(), randomCode, "real-code")
	if err != nil {
		t.Fatalf("按 randomCode 完成失败：%v", err)
	}
	assertRandomCodeCompletion(t, usedState, state, cred, ts.lastForm["code"])
	assertRandomCodeIsOneShot(t, f, randomCode)
	assertRandomCodeRejections(t, f)
}

// sessionRandomCode 取出指定会话回调地址里的 randomCode（不存在即失败）。
func sessionRandomCode(t *testing.T, f *LoginFlow, state string) string {
	t.Helper()
	cb, ok := f.CallbackURL(state)
	if !ok {
		t.Fatal("应能查到回调地址")
	}
	randomCode := mustQuery(t, cb, "randomCode")
	if randomCode == "" {
		t.Fatal("回调地址里应有 randomCode")
	}
	return randomCode
}

// assertRandomCodeCompletion 校验按 randomCode 完成时返回被消费的 state、换到令牌并提交回调的 code。
func assertRandomCodeCompletion(t *testing.T, usedState, state string, cred Credential, submittedCode string) {
	t.Helper()
	if usedState != state {
		t.Fatalf("应返回被消费的 state，want %q got %q", state, usedState)
	}
	if cred.AccessToken == "" {
		t.Fatal("应换到令牌")
	}
	if submittedCode != "real-code" {
		t.Fatalf("应提交回调带来的 code，实际 %q", submittedCode)
	}
}

// assertRandomCodeIsOneShot 校验同一个 randomCode 只能使用一次。
func assertRandomCodeIsOneShot(t *testing.T, f *LoginFlow, randomCode string) {
	t.Helper()
	// 一次性：同一个 randomCode 不能再用。
	if _, _, err := f.CompleteByRandomCode(context.Background(), randomCode, "again"); !errors.Is(err, ErrStateMismatch) {
		t.Fatalf("重复使用应报 ErrStateMismatch，实际 %v", err)
	}
}

// assertRandomCodeRejections 校验空 randomCode 与缺 code 的调用都被拒绝。
func assertRandomCodeRejections(t *testing.T, f *LoginFlow) {
	t.Helper()
	// 空 randomCode 必须拒绝，不能"匹配到第一个会话"。
	if _, _, err := f.CompleteByRandomCode(context.Background(), "", "c"); !errors.Is(err, ErrStateMismatch) {
		t.Fatalf("空 randomCode 应报 ErrStateMismatch，实际 %v", err)
	}
	// 没有 code 也要拒绝。
	_, state2, err := f.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	cb2, _ := f.CallbackURL(state2)
	if _, _, err := f.CompleteByRandomCode(context.Background(), mustQuery(t, cb2, "randomCode"), " "); err == nil {
		t.Fatal("缺少 code 应报错")
	}
}

// 上游令牌响应的真实形状必须被接受（2026-12-11 真实账号实测）。
//
// 三个坑一次锁死：标准 OAuth 字段（不是 cf_token）、expires_in 是**字符串**、
// 用户/项目 ID 藏在 info 对象里而不是顶层。
func TestExchangeAcceptsRealTokenShape(t *testing.T) {
	clock := newClock()
	assertRealTokenShapeStringExpiry(t, clock)
	assertRealTokenShapeNumericExpiry(t, clock)
}

// assertRealTokenShapeStringExpiry 校验字符串 expires_in 与 info 对象里的用户/项目 ID 能被解析。
func assertRealTokenShapeStringExpiry(t *testing.T, clock *fakeClock) {
	t.Helper()
	body := `{"access_token":"at-1","expires_in":"7200","token_type":"Bearer","scope":"all",` +
		`"refresh_token":"rt-1","refresh_token_expires_in":"2592000",` +
		`"uid":"user-9","state":"st","id_token":"a.b.c","ori_token":"ori","ori_session_id":"s1",` +
		`"info":{"user_id":"user-9","project_id":"proj-7","nick_name":"n"}}`
	ts := newTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	f := NewLoginFlow(LoginOptions{TokenURL: ts.URL, Now: clock.Now, HTTP: ts.Client()})
	_, state, err := f.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	cred, err := f.Complete(context.Background(), state, "code-1")
	if err != nil {
		t.Fatalf("真实形状的响应应能换取成功：%v", err)
	}
	if cred.AccessToken != "at-1" || cred.RefreshToken != "rt-1" {
		t.Fatalf("令牌解析不符: %+v", cred)
	}
	if cred.UserID != "user-9" || cred.ProjectID != "proj-7" {
		t.Fatalf("应从 info 取到用户/项目 ID，实际 user=%q project=%q", cred.UserID, cred.ProjectID)
	}
	if got, want := cred.AccessTokenExpiresAt, clock.Now().Add(7200*time.Second); !got.Equal(want) {
		t.Fatalf("expires_in 字符串应换算成绝对时间：want %v got %v", want, got)
	}
	if got, want := cred.RefreshTokenExpiresAt, clock.Now().Add(2592000*time.Second); !got.Equal(want) {
		t.Fatalf("refresh_token_expires_in 字符串应换算成绝对时间：want %v got %v", want, got)
	}
}

// assertRealTokenShapeNumericExpiry 校验数字形式的 expires_in 同样被接受。
func assertRealTokenShapeNumericExpiry(t *testing.T, clock *fakeClock) {
	t.Helper()
	// 数字形式的 expires_in 同样接受（两种写法上游都出现过）。
	ts2 := newTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"a","expires_in":60,"info":{"user_id":"u","project_id":"p"}}`))
	})
	f2 := NewLoginFlow(LoginOptions{TokenURL: ts2.URL, Now: clock.Now, HTTP: ts2.Client()})
	_, state2, err := f2.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	cred2, err := f2.Complete(context.Background(), state2, "c")
	if err != nil {
		t.Fatalf("数字 expires_in 也应接受：%v", err)
	}
	if got, want := cred2.AccessTokenExpiresAt, clock.Now().Add(60*time.Second); !got.Equal(want) {
		t.Fatalf("数字 expires_in 应换算成绝对时间：want %v got %v", want, got)
	}
}

// 完整流程：Start → Complete 成功换取凭据。
func TestLoginFlowComplete(t *testing.T) {
	ts := newTokenServer(t, nil)
	clock := newClock()
	f := NewLoginFlow(LoginOptions{ClientID: "cid", TokenURL: ts.URL, Now: clock.Now, HTTP: ts.Client()})

	authURL, err := f.Start("http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	state := mustQuery(t, authURL, "state")
	assertLoginSessionPending(t, f, state)

	cred, err := f.Complete(context.Background(), state, "the-code")
	if err != nil {
		t.Fatalf("完成登录失败: %v", err)
	}
	assertCompletedCredential(t, cred, clock)
	assertExchangeFormShape(t, ts.lastForm)
	assertLoginSessionConsumed(t, f, state)
}

// assertLoginSessionPending 校验 Start 之后恰好有一个待完成会话且 state 处于 pending。
func assertLoginSessionPending(t *testing.T, f *LoginFlow, state string) {
	t.Helper()
	if f.Sessions() != 1 {
		t.Fatalf("应有 1 个待完成会话，实际 %d", f.Sessions())
	}
	if !f.Pending(state) {
		t.Fatal("state 应处于 pending")
	}
}

// assertCompletedCredential 校验换到的凭据内容与 1h 有效期。
func assertCompletedCredential(t *testing.T, cred Credential, clock *fakeClock) {
	t.Helper()
	if cred.AccessToken != "new-token" || cred.RefreshToken != "new-refresh" {
		t.Fatalf("凭据不符: %+v", cred)
	}
	if cred.ClientID != "cid" {
		t.Fatalf("应记录 client_id，实际 %q", cred.ClientID)
	}
	if got := cred.AccessTokenExpiresAt.Sub(clock.Now()); got != time.Hour {
		t.Fatalf("有效期应为 1h，实际 %s", got)
	}
}

// assertExchangeFormShape 校验换 token 表单包含 verifier 与授权码，且不再提交 challenge。
func assertExchangeFormShape(t *testing.T, form map[string]string) {
	t.Helper()
	// 请求表单必须包含 verifier 与授权码。
	if form["grant_type"] != "authorization_code" || form["code"] != "the-code" {
		t.Fatalf("表单不符: %v", form)
	}
	if form["code_verifier"] == "" {
		t.Fatal("必须提交 code_verifier")
	}
	if form["code_challenge"] != "" {
		t.Fatal("换 token 时不该再提交 code_challenge")
	}
}

// assertLoginSessionConsumed 校验会话被消费，且 state 重放被拒绝。
func assertLoginSessionConsumed(t *testing.T, f *LoginFlow, state string) {
	t.Helper()
	// state 一次性：会话已被消费。
	if f.Sessions() != 0 {
		t.Fatalf("完成后会话应清空，实际 %d", f.Sessions())
	}
	if _, err := f.Complete(context.Background(), state, "the-code"); !errors.Is(err, ErrStateMismatch) {
		t.Fatalf("state 重放必须失败，实际 %v", err)
	}
}

// mustQuery 从 URL 里取查询参数（测试辅助）。
func mustQuery(t *testing.T, raw, key string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	v := u.Query().Get(key)
	if v == "" {
		t.Fatalf("URL 缺少参数 %s：%s", key, raw)
	}
	return v
}

// 未知 state 必须拒绝，且不能发出任何上游请求。
func TestLoginFlowRejectsUnknownState(t *testing.T) {
	ts := newTokenServer(t, nil)
	f := NewLoginFlow(LoginOptions{TokenURL: ts.URL, Now: newClock().Now})
	if _, err := f.Complete(context.Background(), "bogus", "code"); !errors.Is(err, ErrStateMismatch) {
		t.Fatalf("应为 ErrStateMismatch，实际 %v", err)
	}
	if atomic.LoadInt32(&ts.calls) != 0 {
		t.Fatal("未知 state 不该请求上游")
	}
}

// 缺 code 的拒绝回调（用户点了"拒绝授权"）应给出明确错误。
func TestLoginFlowRejectsEmptyCode(t *testing.T) {
	ts := newTokenServer(t, nil)
	f := NewLoginFlow(LoginOptions{TokenURL: ts.URL, Now: newClock().Now})
	authURL, err := f.Start("http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Complete(context.Background(), mustQuery(t, authURL, "state"), ""); err == nil {
		t.Fatal("缺 code 应报错")
	}
}

// 超时未完成的会话：Pending 为 false，Complete 报 ErrLoginExpired。
func TestLoginFlowExpiry(t *testing.T) {
	ts := newTokenServer(t, nil)
	clock := newClock()
	f := NewLoginFlow(LoginOptions{TokenURL: ts.URL, Now: clock.Now, TTL: time.Minute})
	authURL, err := f.Start("http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	state := mustQuery(t, authURL, "state")
	clock.Advance(2 * time.Minute)
	if f.Pending(state) {
		t.Fatal("过期会话不应再 pending")
	}
	if _, err := f.Complete(context.Background(), state, "code"); !errors.Is(err, ErrStateMismatch) {
		t.Fatalf("过期会话应校验失败，实际 %v", err)
	}
}

// 未完成会话有上限，防止脚本刷内存。
func TestLoginFlowCap(t *testing.T) {
	f := NewLoginFlow(LoginOptions{Now: newClock().Now})
	for i := 0; i < maxPendingLogins; i++ {
		if _, err := f.Start("http://127.0.0.1:8080"); err != nil {
			t.Fatalf("第 %d 个会话应成功: %v", i, err)
		}
	}
	if _, err := f.Start("http://127.0.0.1:8080"); !errors.Is(err, ErrLoginCapReached) {
		t.Fatalf("超过上限应报 ErrLoginCapReached，实际 %v", err)
	}
}

// 换取令牌返回 401：应提示缺 client_secret（最常见的真实原因）。
func TestLoginFlowExchangeUnauthorized(t *testing.T) {
	ts := newTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
	})
	f := NewLoginFlow(LoginOptions{TokenURL: ts.URL, Now: newClock().Now, HTTP: ts.Client()})
	authURL, err := f.Start("http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Complete(context.Background(), mustQuery(t, authURL, "state"), "code")
	if !errors.Is(err, ErrMissingClientSecret) {
		t.Fatalf("应为 ErrMissingClientSecret，实际 %v", err)
	}
}

// 换取令牌成功但缺 cf_token：必须判失败。
func TestLoginFlowExchangeMissingToken(t *testing.T) {
	ts := newTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"cf_refresh_token":"r"}`))
	})
	f := NewLoginFlow(LoginOptions{TokenURL: ts.URL, Now: newClock().Now, HTTP: ts.Client()})
	authURL, err := f.Start("http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Complete(context.Background(), mustQuery(t, authURL, "state"), "code"); err == nil {
		t.Fatal("缺 cf_token 应失败")
	}
}

// 配置了 client_secret 时才提交（公共客户端不该带）。
func TestLoginFlowSecretOnlyWhenConfigured(t *testing.T) {
	ts := newTokenServer(t, nil)
	f := NewLoginFlow(LoginOptions{TokenURL: ts.URL, Now: newClock().Now, HTTP: ts.Client(), ClientSecret: "s3cret"})
	authURL, _ := f.Start("http://127.0.0.1:8080")
	if _, err := f.Complete(context.Background(), mustQuery(t, authURL, "state"), "code"); err != nil {
		t.Fatal(err)
	}
	if ts.lastForm["client_secret"] != "s3cret" {
		t.Fatalf("应提交 client_secret，实际 %v", ts.lastForm)
	}

	ts2 := newTokenServer(t, nil)
	f2 := NewLoginFlow(LoginOptions{TokenURL: ts2.URL, Now: newClock().Now, HTTP: ts2.Client()})
	authURL2, _ := f2.Start("http://127.0.0.1:8080")
	if _, err := f2.Complete(context.Background(), mustQuery(t, authURL2, "state"), "code"); err != nil {
		t.Fatal(err)
	}
	if _, ok := ts2.lastForm["client_secret"]; ok {
		t.Fatal("未配置 client_secret 时不应提交该字段")
	}
}

// 本机回调地址非回环时 Start 必须拒绝（避免把授权码发到公网）。
func TestLoginFlowRejectsPublicRedirect(t *testing.T) {
	f := NewLoginFlow(LoginOptions{Now: newClock().Now})
	if _, err := f.Start("http://evil.example.com:80"); err == nil {
		t.Fatal("公网回调地址应被拒绝")
	}
	if f.Sessions() != 0 {
		t.Fatal("拒绝后不应留下会话")
	}
}

// TestLoginFlowCompleteInputEdgeCases 覆盖 StartSession、CallbackURL 与 CompleteInput 边界输入。
func TestLoginFlowCompleteInputEdgeCases(t *testing.T) {
	f := NewLoginFlow(LoginOptions{Now: newClock().Now})
	_, state, err := f.StartSession("http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.CallbackURL(state); !ok {
		t.Fatal("已创建的会话应能查到 CallbackURL")
	}
	if _, ok := f.CallbackURL("unknown-state"); ok {
		t.Fatal("未知 state 不应返回 CallbackURL")
	}
	if _, err := f.CompleteInput(context.Background(), state, "   "); err == nil {
		t.Fatal("空输入应报错")
	}
	if _, err := f.CompleteInput(context.Background(), "", "http://127.0.0.1:8080/callback?code=c1&state=bad"); err == nil {
		t.Fatal("未知 state 的完整回调 URL 应报错")
	}
}

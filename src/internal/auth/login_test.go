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
	if f.Sessions() != 1 {
		t.Fatalf("应有 1 个待完成会话，实际 %d", f.Sessions())
	}
	if !f.Pending(state) {
		t.Fatal("state 应处于 pending")
	}

	cred, err := f.Complete(context.Background(), state, "the-code")
	if err != nil {
		t.Fatalf("完成登录失败: %v", err)
	}
	if cred.AccessToken != "new-token" || cred.RefreshToken != "new-refresh" {
		t.Fatalf("凭据不符: %+v", cred)
	}
	if cred.ClientID != "cid" {
		t.Fatalf("应记录 client_id，实际 %q", cred.ClientID)
	}
	if got := cred.AccessTokenExpiresAt.Sub(clock.Now()); got != time.Hour {
		t.Fatalf("有效期应为 1h，实际 %s", got)
	}
	// 请求表单必须包含 verifier 与授权码。
	if ts.lastForm["grant_type"] != "authorization_code" || ts.lastForm["code"] != "the-code" {
		t.Fatalf("表单不符: %v", ts.lastForm)
	}
	if ts.lastForm["code_verifier"] == "" {
		t.Fatal("必须提交 code_verifier")
	}
	if ts.lastForm["code_challenge"] != "" {
		t.Fatal("换 token 时不该再提交 code_challenge")
	}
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

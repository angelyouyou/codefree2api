// client_test.go 的核心手法：让 httptest 服务端**独立重算签名**并与收到的头比对。
// 这样"签名算法写错"不会被同一份错误实现自我印证——服务端只共享 spec，不共享代码。

package upstream

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// testAppID / testSecret 是测试专用值（真实密钥绝不入库）。
const (
	testAppID       = "app-test-0001"
	testSecretPlain = "unit-test-signing-secret"
)

// testSecret 是 testSecretPlain 的 base64 形式——签名器要求 base64，这是接口约定。
func testSecret() string { return base64.StdEncoding.EncodeToString([]byte(testSecretPlain)) }

// verifySignature 按 §5.4 的 spec 独立重算签名（不复用 Signer）。
func verifySignature(method, appID string, ts int64, nonce, secretPlain, got string) bool {
	msg := method + "\n" + appID + "\n" + strconv.FormatInt(ts, 10) + "\n" + nonce
	mac := hmac.New(sha256.New, []byte(secretPlain))
	mac.Write([]byte(msg))
	want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(got))
}

// captureRequest 是被测服务端记录下来的请求快照。
type captureRequest struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Body   string
}

// newSignedServer 起一个服务端：校验签名，记录请求，用 handler 产响应。
func newSignedServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, n int)) (*httptest.Server, *[]captureRequest, *int) {
	t.Helper()
	var mu sync.Mutex
	var seen []captureRequest
	count := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		count++
		n := count
		seen = append(seen, captureRequest{
			Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery,
			Header: r.Header.Clone(), Body: string(body),
		})
		mu.Unlock()

		ts, err := strconv.ParseInt(r.Header.Get(HeaderCfTimestamp), 10, 64)
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"bad_timestamp"}`))
			return
		}
		if !verifySignature(r.Method, r.Header.Get(HeaderCfAppID), ts, r.Header.Get(HeaderCfNonce),
			testSecretPlain, r.Header.Get(HeaderCfSignature)) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"bad_signature"}`))
			return
		}
		handler(w, r, n)
	}))
	t.Cleanup(srv.Close)
	return srv, &seen, &count
}

// newClient 用测试密钥构造指向 srv 的客户端。
func newClient(t *testing.T, base string, mutate func(*Options)) *Client {
	t.Helper()
	o := Options{
		BaseURL:       base,
		AppID:         testAppID,
		SigningSecret: testSecret(),
		Credentials:   staticCredentials{token: "tok-abc", userID: "u-1", projectID: "p-1"},
		ClientVersion: "9.9.9",
	}
	if mutate != nil {
		mutate(&o)
	}
	c, err := New(o)
	if err != nil {
		t.Fatalf("构造客户端失败: %v", err)
	}
	return c
}

// newClientNoCreds 构造一个"没有凭据"的客户端（未登录场景：仍要能拼出合法请求头）。
func newClientNoCreds(t *testing.T, base string) *Client {
	t.Helper()
	c, err := New(Options{BaseURL: base, AppID: testAppID, SigningSecret: testSecret(), ClientVersion: "9.9.9"})
	if err != nil {
		t.Fatalf("构造客户端失败: %v", err)
	}
	return c
}

// 签名头四件套齐全，且服务端能独立复算通过。
func TestDoSignsRequest(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	c := newClient(t, srv.URL, nil)

	var out struct {
		OK bool `json:"ok"`
	}
	if err := c.DoJSON(context.Background(), Request{Method: "GET", Path: PathProviders}, &out); err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	if !out.OK {
		t.Fatal("响应未解码")
	}
	if len(*seen) != 1 {
		t.Fatalf("应收到 1 个请求，实际 %d", len(*seen))
	}
	req := (*seen)[0]
	for _, name := range []string{HeaderCfAppID, HeaderCfTimestamp, HeaderCfNonce, HeaderCfSignature} {
		if req.Header.Get(name) == "" {
			t.Errorf("缺少签名头 %s", name)
		}
	}
	if req.Header.Get(HeaderCfAppID) != testAppID {
		t.Errorf("appID 不符: %s", req.Header.Get(HeaderCfAppID))
	}
	// 时间戳应在最近 1 分钟内（防止实现把毫秒当秒）。
	ts, _ := strconv.ParseInt(req.Header.Get(HeaderCfTimestamp), 10, 64)
	if d := time.Since(time.Unix(ts, 0)); d < -time.Minute || d > time.Minute {
		t.Errorf("时间戳不像 Unix 秒: %s", d)
	}
}

// 每个请求的 nonce 必须不同，否则上游判重放。
func TestDoUsesUniqueNonce(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{}`))
	})
	c := newClient(t, srv.URL, nil)
	for i := 0; i < 5; i++ {
		if err := c.DoJSON(context.Background(), Request{Method: "GET", Path: PathProviders}, nil); err != nil {
			t.Fatalf("第 %d 次请求失败: %v", i, err)
		}
	}
	nonces := map[string]bool{}
	for _, req := range *seen {
		n := req.Header.Get(HeaderCfNonce)
		if nonces[n] {
			t.Fatalf("nonce 重复: %q", n)
		}
		nonces[n] = true
	}
	if len(nonces) != 5 {
		t.Fatalf("应产生 5 个不同 nonce，实际 %d", len(nonces))
	}
}

// chat 请求要带 4 个业务头；非 chat 请求不能带（避免上游对陌生头报错）。
func TestDoChatHeaders(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{}`))
	})
	c := newClient(t, srv.URL, nil)

	if err := c.DoJSON(context.Background(), Request{
		Method: "POST", Path: PathChatCompletions, Chat: true, Model: "deepseek-v4",
		SessionID: "sess-9", Body: map[string]any{"model": "deepseek-v4"},
	}, nil); err != nil {
		t.Fatalf("chat 请求失败: %v", err)
	}
	got := (*seen)[0]
	for name, want := range map[string]string{
		HeaderQuotaSchema:    "1",
		HeaderCodefreeClient: "codefreeo",
		HeaderSubService:     SubServiceChat,
		HeaderModelName:      "deepseek-v4",
		HeaderSessionID:      "sess-9",
		HeaderCfToken:        "tok-abc",
		HeaderUserID:         "u-1",
		HeaderProjectID:      "p-1",
	} {
		if v := got.Header.Get(name); v != want {
			t.Errorf("%s 应为 %q，实际 %q", name, want, v)
		}
	}
	if got.Body == "" || !strings.Contains(got.Body, `"deepseek-v4"`) {
		t.Errorf("请求体未透传: %q", got.Body)
	}
	// 实测（2026-12-12 抓包）真实客户端的 chat 请求不带 Authorization：
	// 只发 X-Cf-Token，避免 JWT 过期后把本来可用的 chat 请求拖下水。
	if v := got.Header.Get(HeaderAuthorization); v != "" {
		t.Errorf("chat 请求不该发 Authorization，实际 %q", v)
	}

	// 非 chat：业务头应缺席。
	if err := c.DoJSON(context.Background(), Request{Method: "GET", Path: PathProviders}, nil); err != nil {
		t.Fatal(err)
	}
	plain := (*seen)[1]
	for _, name := range []string{HeaderQuotaSchema, HeaderCodefreeClient, HeaderSubService, HeaderModelName} {
		if v := plain.Header.Get(name); v != "" {
			t.Errorf("非 chat 请求不该发 %s（实际 %q）", name, v)
		}
	}
}

// 客户端版本头必须恒定发送：实测缺 `Clientversion` 时 chat 端点返回
// 200 `{"retCode":9}`（HTTP 层看不出错，排查成本极高）。R-19 实测结论。
func TestDoAlwaysSendsClientVersion(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{}`))
	})
	c := newClient(t, srv.URL, nil)
	if err := c.DoJSON(context.Background(), Request{Method: "GET", Path: PathProviders}, nil); err != nil {
		t.Fatal(err)
	}
	got := (*seen)[0]
	if v := got.Header.Get(HeaderClientVersion); v != "9.9.9" {
		t.Errorf("Clientversion 应为配置的 9.9.9，实际 %q", v)
	}
	if v := got.Header.Get(HeaderClientType); v != ClientType {
		t.Errorf("Clienttype 应为 %q，实际 %q", ClientType, v)
	}
}

// projectId 缺失时上游判 406：调用方没给身份也必须发默认值 `0`。R-19 实测结论。
func TestDoDefaultsProjectID(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{}`))
	})
	// 没有 Credentials：既无 token 也无身份，仍然要发 projectId=0。
	c := newClientNoCreds(t, srv.URL)
	if err := c.DoJSON(context.Background(), Request{Method: "GET", Path: PathProviders}, nil); err != nil {
		t.Fatal(err)
	}
	got := (*seen)[0]
	if v := got.Header.Get(HeaderProjectID); v != DefaultProjectID {
		t.Errorf("缺身份时 projectId 应为 %q，实际 %q", DefaultProjectID, v)
	}
	if v := got.Header.Get(HeaderUserID); v != "" {
		t.Errorf("没有身份时不该凭空编造 userId，实际 %q", v)
	}
}

// 显式身份里的 projectId 优先于默认值。
func TestDoKeepsExplicitProjectID(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{}`))
	})
	c := newClient(t, srv.URL, nil)
	if err := c.DoJSON(context.Background(), Request{Method: "GET", Path: PathProviders}, nil); err != nil {
		t.Fatal(err)
	}
	if v := (*seen)[0].Header.Get(HeaderProjectID); v != "p-1" {
		t.Errorf("显式 projectId 应优先，实际 %q", v)
	}
}

// 上游 4xx：返回 *APIError，且 body 已读完（连接可复用）。
func TestDoAPIError(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"model is required","code":"invalid_request"}}`))
	})
	c := newClient(t, srv.URL, nil)
	err := c.DoJSON(context.Background(), Request{Method: "POST", Path: PathChatCompletions}, nil)
	if err == nil {
		t.Fatal("应返回错误")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("错误类型应为 *APIError，实际 %T: %v", err, err)
	}
	if apiErr.Status != http.StatusBadRequest || apiErr.Message != "model is required" || apiErr.Code != "invalid_request" {
		t.Fatalf("错误信息不符: %+v", apiErr)
	}
	if apiErr.RequestID == "" {
		t.Error("应带 request ID 便于排障")
	}
	if strings.Contains(err.Error(), "tok-abc") {
		t.Error("错误信息不得包含令牌")
	}
}

// 401/406 都要被识别为鉴权问题（406 是未签名探针的真实返回，§5.1 E-02）。
func TestAPIErrorUnauthorized(t *testing.T) {
	for _, status := range []int{401, 403, 406} {
		e := &APIError{Status: status}
		if !e.Unauthorized() {
			t.Errorf("HTTP %d 应判定为鉴权失败", status)
		}
	}
	if (&APIError{Status: 400}).Unauthorized() {
		t.Error("400 不是鉴权失败")
	}
}

// 429 归类为 ErrRateLimited，便于上层做退避提示而不是当成普通失败。
func TestDoRateLimited(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"too many requests"}`))
	})
	c := newClient(t, srv.URL, nil)
	err := c.DoJSON(context.Background(), Request{Method: "POST", Path: PathChatCompletions}, nil)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("应可 errors.Is(ErrRateLimited)，实际 %v", err)
	}
}

// 缺少密钥时立刻失败，不发任何网络请求。
func TestDoWithoutSecret(t *testing.T) {
	c := newClient(t, "http://127.0.0.1:1", func(o *Options) { o.SigningSecret = "" })
	err := c.DoJSON(context.Background(), Request{Method: "GET", Path: PathProviders}, nil)
	if !errors.Is(err, ErrSignatureMissing) {
		t.Fatalf("应为 ErrSignatureMissing，实际 %v", err)
	}
}

// 未注入凭据时不发 Authorization，也不 panic。
func TestDoWithoutCredentials(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{}`))
	})
	c := newClient(t, srv.URL, func(o *Options) { o.Credentials = nil })
	if err := c.DoJSON(context.Background(), Request{Method: "GET", Path: PathProviders}, nil); err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	if v := (*seen)[0].Header.Get(HeaderAuthorization); v != "" {
		t.Fatalf("无凭据不该发 Authorization，实际 %q", v)
	}
}

// 查询参数按稳定顺序拼接，便于日志与上游缓存命中。
func TestDoQueryStable(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{}`))
	})
	c := newClient(t, srv.URL, nil)
	err := c.DoJSON(context.Background(), Request{
		Method: "GET", Path: PathProviders,
		Query: map[string]string{"b": "2", "a": "1", "c": "x y"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := (*seen)[0].Query, "a=1&b=2&c=x+y"; got != want {
		t.Fatalf("查询串应为 %q，实际 %q", want, got)
	}
}

// context 取消应立即返回，不发出请求。
func TestDoContextCanceled(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{}`))
	})
	c := newClient(t, srv.URL, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := c.DoJSON(ctx, Request{Method: "GET", Path: PathProviders}, nil)
	if err == nil {
		t.Fatal("已取消的 context 应报错")
	}
	if len(*seen) != 0 {
		t.Fatalf("取消后不该发出请求，实际 %d", len(*seen))
	}
}

// 非法 base 地址在构造期就被拒（避免畸形 URL 发出去得到费解的 4xx）。
func TestNewRejectsBadBaseURL(t *testing.T) {
	for _, base := range []string{"ftp://x.example", "no-scheme.example", "://bad"} {
		if _, err := New(Options{BaseURL: base, AppID: testAppID, SigningSecret: testSecret()}); err == nil {
			t.Errorf("%q 应被拒绝", base)
		}
	}
}

// Endpoint 拼接保持路径前缀与 base 的子路径。
func TestEndpoint(t *testing.T) {
	got, err := Endpoint("https://www.srdcloud.cn/", PathProviders)
	if err != nil || got != "https://www.srdcloud.cn"+PathProviders {
		t.Fatalf("拼接结果不符: %q err=%v", got, err)
	}
	if _, err := Endpoint("", PathProviders); err == nil {
		t.Error("空地址应报错")
	}
}

// newRequestID 应稳定产出 16 位小写十六进制且不重复。
func TestNewRequestID(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		id := newRequestID()
		if len(id) != 16 {
			t.Fatalf("长度应为 16，实际 %q", id)
		}
		for _, ch := range id {
			if !strings.ContainsRune("0123456789abcdef", ch) {
				t.Fatalf("出现非十六进制字符: %q", id)
			}
		}
		if seen[id] {
			t.Fatalf("ID 重复: %q", id)
		}
		seen[id] = true
	}
}

// 错误信息提取覆盖三种常见包法。
func TestExtractErrorMessage(t *testing.T) {
	cases := []struct{ body, want string }{
		{`{"error":"plain failure"}`, "plain failure"},
		{`{"error":{"message":"nested msg","code":"E1"}}`, "nested msg"},
		{`{"message":"top level"}`, "top level"},
		{`not json at all`, "not json at all"},
		// 上游真实形状（2026-12-09 实测 406）：PascalCase 的 Status/Detail。
		{`{"Status":406,"Detail":"认证失败,可能原因:鉴权字段未传或鉴权路由不匹配"}`, "认证失败,可能原因:鉴权字段未传或鉴权路由不匹配"},
	}
	for _, c := range cases {
		if got := extractErrorMessage([]byte(c.body)); got != c.want {
			t.Errorf("%s → %q，期望 %q", c.body, got, c.want)
		}
	}
	if got := extractErrorCode([]byte(`{"error":{"code":40001}}`)); got != "40001" {
		t.Errorf("数字错误码应转字符串，实际 %q", got)
	}
}

// 错误日志不能把令牌或整个请求体写进去。
func TestErrorDoesNotLeakSecrets(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	})
	var buf strings.Builder
	c := newClient(t, srv.URL, func(o *Options) { o.Logger = &bufferLogger{buf: &buf} })
	_ = c.DoJSON(context.Background(), Request{
		Method: "POST", Path: PathChatCompletions, Chat: true, Model: "m",
		Body: map[string]any{"messages": []any{map[string]any{"role": "user", "content": "机密内容"}}},
	}, nil)
	logged := buf.String()
	for _, bad := range []string{"tok-abc", testSecretPlain, "机密内容"} {
		if strings.Contains(logged, bad) {
			t.Errorf("日志泄露了 %q：%s", bad, logged)
		}
	}
	if !strings.Contains(logged, "warn") && !strings.Contains(logged, "上游请求失败") {
		t.Errorf("应记录一条告警，实际 %q", logged)
	}
}

// bufferLogger 把日志写进 strings.Builder，供泄露断言。
type bufferLogger struct{ buf *strings.Builder }

// Debug 写入。
func (l *bufferLogger) Debug(msg string, kv ...any) { l.write("debug", msg, kv) }

// Info 写入。
func (l *bufferLogger) Info(msg string, kv ...any) { l.write("info", msg, kv) }

// Warn 写入。
func (l *bufferLogger) Warn(msg string, kv ...any) { l.write("warn", msg, kv) }

// Error 写入。
func (l *bufferLogger) Error(msg string, kv ...any) { l.write("error", msg, kv) }

// write 拼一行。
func (l *bufferLogger) write(level, msg string, kv []any) {
	fmt.Fprintf(l.buf, "%s %s %v\n", level, msg, kv)
}

// 响应体过大时应截断而不是无限读（避免 OOM）。
func TestDoJSONRejectsHugeBody(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pad":"`))
		chunk := strings.Repeat("x", 1<<20)
		for i := 0; i < 10; i++ {
			_, _ = w.Write([]byte(chunk))
		}
		_, _ = w.Write([]byte(`"}`))
	})
	c := newClient(t, srv.URL, nil)
	var out map[string]any
	err := c.DoJSON(context.Background(), Request{Method: "GET", Path: PathProviders}, &out)
	if err == nil {
		t.Fatal("超过 8MiB 的响应应报错而不是静默截断成畸形 JSON")
	}
	if !strings.Contains(err.Error(), "解析上游响应失败") {
		t.Fatalf("错误应说明解析失败: %v", err)
	}
}

// 确保 DoJSON 对 nil out 也能工作（只关心状态时）。
func TestDoJSONNilOut(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = w.Write([]byte(`{"anything":1}`))
	})
	c := newClient(t, srv.URL, nil)
	if err := c.DoJSON(context.Background(), Request{Method: "GET", Path: PathProviders}, nil); err != nil {
		t.Fatalf("nil out 应允许: %v", err)
	}
}

// TestClientAccessorsAndNilSafety 覆盖客户端只读访问器、nil 接收者安全及 nopLogger 方法。
func TestClientAccessorsAndNilSafety(t *testing.T) {
	var nilClient *Client
	if nilClient.ClientVersion() != "" || nilClient.SignerReady() {
		t.Fatal("nil 客户端应安全返回空版本与未就绪状态")
	}
	c, err := New(Options{BaseURL: "https://example.com", AppID: testAppID, SigningSecret: testSecret(), ClientVersion: "1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseURL() != "https://example.com" || c.ClientVersion() != "1.2.3" || !c.SignerReady() {
		t.Fatalf("访问器返回值异常: base=%s ver=%s ready=%v", c.BaseURL(), c.ClientVersion(), c.SignerReady())
	}
	if !strings.HasSuffix(c.ChatEndpoint(), PathChatCompletions) {
		t.Fatalf("ChatEndpoint 应以 %s 结尾，实际 %s", PathChatCompletions, c.ChatEndpoint())
	}
	var nl nopLogger
	nl.Debug("d")
	nl.Info("i")
	nl.Warn("w")
	nl.Error("e")
}

// json 包在本文件被间接使用（body 断言），显式保留引用避免误删 import。
var _ = json.Marshal

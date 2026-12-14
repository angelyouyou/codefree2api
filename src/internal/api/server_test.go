// server_test.go 覆盖 M0 已落地的三条对外契约：/healthz 字段集、/console 资源输出、
// 根路径跳转。用例编号对齐《设计文档》§15（TC-OPS-02、TC-UI-01、TC-SEC-01）。

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/config"
	"codefree2api/web/console"
)

// newTestServer 用最小配置 + 真实内嵌资源构造被测服务。
//
// 刻意使用真实 embed.FS 而不是假文件系统：这样"资产是否真被打进二进制"也一并被测到，
// 与 embed_test.go 形成上下游双保险。
func newTestServer(t *testing.T, mutate func(*Options)) *Server {
	t.Helper()
	cfg := &config.Config{
		ListenAddr:        "127.0.0.1:0",
		BaseURL:           "https://www.srdcloud.cn",
		AuthMode:          config.AuthModeAuto,
		MaxConcurrent:     8,
		ResponseRetention: 168 * time.Hour,
	}
	opts := Options{Config: cfg, Console: console.FS()}
	if mutate != nil {
		mutate(&opts)
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("New 失败: %v", err)
	}
	return srv
}

// do 发起一次请求并返回响应记录。
func do(t *testing.T, srv *Server, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	return rr
}

// decodeHealth 解析 /healthz 响应体为通用 map，便于断言"键是否存在"。
func decodeHealth(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("/healthz 不是合法 JSON: %v\n%s", err, body)
	}
	return m
}

// TC-OPS-02：未接入留档库时必须如实报 degraded + 503，而不是假装健康。
func TestHealthDegradedWhenDatabaseUninitialized(t *testing.T) {
	srv := newTestServer(t, nil)
	rr := do(t, srv, http.MethodGet, "/healthz")

	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("库未初始化时 /healthz 应为 503，实际 %d", rr.Code)
	}
	m := decodeHealth(t, rr.Body.Bytes())
	if m["status"] != "degraded" {
		t.Errorf("status 应为 degraded，实际 %v", m["status"])
	}
	if m["database"] != "uninitialized" {
		t.Errorf("database 应为 uninitialized，实际 %v", m["database"])
	}
	if m["configuration"] != "ok" {
		t.Errorf("configuration 应为 ok，实际 %v", m["configuration"])
	}
}

// TC-OPS-02：库就绪后 200 + status=ok；并发快照与保留期要带上。
func TestHealthOKWhenDatabaseReady(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.DatabaseStatus = func(context.Context) string { return "ok" }
		o.ActiveRequests = func() int { return 3 }
	})
	rr := do(t, srv, http.MethodGet, "/healthz")

	if rr.Code != http.StatusOK {
		t.Fatalf("库就绪时 /healthz 应为 200，实际 %d", rr.Code)
	}
	m := decodeHealth(t, rr.Body.Bytes())
	if m["status"] != "ok" {
		t.Errorf("status 应为 ok，实际 %v", m["status"])
	}
	conc, ok := m["concurrency"].(map[string]any)
	if !ok {
		t.Fatalf("concurrency 缺失或类型错误: %v", m["concurrency"])
	}
	if conc["active"] != float64(3) || conc["limit"] != float64(8) {
		t.Errorf("concurrency 应为 {active:3, limit:8}，实际 %v", conc)
	}
	if m["response_retention"] != "168h0m0s" {
		t.Errorf("response_retention 应为 168h0m0s，实际 %v", m["response_retention"])
	}
}

// TC-OPS-02 / TC-SEC-01：字段集必须覆盖前端消费点，且绝不回显 token。
func TestHealthFieldSetAndNoToken(t *testing.T) {
	const token = "SUPER-SECRET-TOKEN-FOR-TEST"
	srv := newTestServer(t, func(o *Options) {
		o.Config.AuthMode = config.AuthModeEnvironment
		o.Config.AccessToken = token
		o.Config.UserID = "1234567890"
	})
	rr := do(t, srv, http.MethodGet, "/healthz")
	body := rr.Body.String()

	for _, key := range []string{
		"status", "configuration", "database", "auth_mode", "auth_status",
		"auth_user_id", "response_retention", "concurrency",
	} {
		if !strings.Contains(body, `"`+key+`"`) {
			t.Errorf("/healthz 缺少字段 %q：%s", key, body)
		}
	}
	if strings.Contains(body, token) {
		t.Fatalf("/healthz 泄露了 access token：%s", body)
	}

	m := decodeHealth(t, rr.Body.Bytes())
	if m["auth_mode"] != string(config.AuthModeEnvironment) {
		t.Errorf("auth_mode 应为 environment，实际 %v", m["auth_mode"])
	}
	if m["auth_status"] != "environment" {
		t.Errorf("environment 模式且已配置 token 时 auth_status 应为 environment，实际 %v", m["auth_status"])
	}
	if m["auth_user_id"] != "1***0" {
		t.Errorf("auth_user_id 应脱敏为 1***0，实际 %v", m["auth_user_id"])
	}
}

// TC-AUT-01：未配置 api_key 时 gateway_auth_required 必须"缺席"，不能输出 false。
func TestHealthOmitsGatewayAuthWhenDisabled(t *testing.T) {
	srv := newTestServer(t, nil)
	body := do(t, srv, http.MethodGet, "/healthz").Body.String()
	if strings.Contains(body, "gateway_auth_required") {
		t.Fatalf("未开启网关鉴权时不应出现该字段：%s", body)
	}
}

// TC-AUT-03：配置 api_key 后必须输出 gateway_auth_required:true。
func TestHealthReportsGatewayAuthWhenEnabled(t *testing.T) {
	srv := newTestServer(t, func(o *Options) { o.Config.APIKey = "k" })
	body := do(t, srv, http.MethodGet, "/healthz").Body.String()
	if !strings.Contains(body, `"gateway_auth_required":true`) {
		t.Fatalf("开启网关鉴权时应输出 true：%s", body)
	}
}

// TC-OPS-02：授权快照由 auth 包注入时，时间按 RFC3339 输出、用户 ID 仍脱敏。
func TestHealthAuthSnapshotFormatting(t *testing.T) {
	exp := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	srv := newTestServer(t, func(o *Options) {
		o.AuthInfo = func(context.Context) AuthInfo {
			return AuthInfo{Status: "authorized", UserID: "abcdef", ExpiresAt: exp, RefreshExpiresAt: exp.Add(24 * time.Hour)}
		}
	})
	m := decodeHealth(t, do(t, srv, http.MethodGet, "/healthz").Body.Bytes())
	if m["auth_status"] != "authorized" {
		t.Errorf("auth_status 应为 authorized，实际 %v", m["auth_status"])
	}
	if m["auth_user_id"] != "a***f" {
		t.Errorf("auth_user_id 应为 a***f，实际 %v", m["auth_user_id"])
	}
	if m["auth_expires_at"] != "2026-12-09T12:00:00Z" {
		t.Errorf("auth_expires_at 格式错误：%v", m["auth_expires_at"])
	}
	if m["auth_refresh_expires_at"] != "2026-12-10T12:00:00Z" {
		t.Errorf("auth_refresh_expires_at 格式错误：%v", m["auth_refresh_expires_at"])
	}
}

func firstConsoleJSAsset(t *testing.T) string {
	t.Helper()
	for _, n := range console.Names() {
		if strings.HasPrefix(n, "assets/") && strings.HasSuffix(n, ".js") {
			return "/console/" + n
		}
	}
	t.Fatal("console.Names() 缺少 assets/*.js")
	return ""
}

// TC-UI-01：控制台静态资源（含 Vite /console/assets/*.js）都必须能取到，且 MIME 与缓存头正确。
func TestConsoleAssetsServed(t *testing.T) {
	srv := newTestServer(t, nil)
	jsAsset := firstConsoleJSAsset(t)
	cases := []struct {
		target      string
		contentType string
		mustContain string
	}{
		{"/console/", "text/html; charset=utf-8", "<!doctype html>"},
		{"/console/index.html", "text/html; charset=utf-8", "/console/assets/"},
		{jsAsset, "text/javascript; charset=utf-8", ""},
		{"/console/favicon.svg", "image/svg+xml", "<svg"},
		{"/favicon.ico", "image/svg+xml", "<svg"},
	}
	for _, c := range cases {
		rr := do(t, srv, http.MethodGet, c.target)
		if rr.Code != http.StatusOK {
			t.Errorf("%s 状态码应为 200，实际 %d", c.target, rr.Code)
			continue
		}
		if ct := rr.Header().Get("Content-Type"); ct != c.contentType {
			t.Errorf("%s Content-Type 应为 %q，实际 %q", c.target, c.contentType, ct)
		}
		if !strings.Contains(rr.Body.String(), c.mustContain) {
			t.Errorf("%s 内容缺少 %q", c.target, c.mustContain)
		}
		if cc := rr.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s Cache-Control 应为 no-store，实际 %q", c.target, cc)
		}
		if xcto := rr.Header().Get("X-Content-Type-Options"); xcto != "nosniff" {
			t.Errorf("%s 缺少 nosniff", c.target)
		}
	}
}

// TC-SEC-04：带扩展名的静态资源未命中必须 404，不能回退 index.html。
// 回退成 index.html 会让浏览器把 HTML 当 JavaScript 执行（整页白屏，只有一条语法错误），
// 比直接 404 难排查得多。
func TestConsoleAssetMissReturns404(t *testing.T) {
	srv := newTestServer(t, nil)
	for _, target := range []string{
		"/console/unknown.js",
		"/console/embed.go",
		"/console/missing.css",
	} {
		rr := do(t, srv, http.MethodGet, target)
		if rr.Code != http.StatusNotFound {
			t.Errorf("%s 应为 404，实际 %d", target, rr.Code)
			continue
		}
		body := rr.Body.String()
		if strings.Contains(body, "package api") || strings.Contains(body, "embed assets") {
			t.Fatalf("%s 泄露了 Go 源码", target)
		}
		if !strings.Contains(body, `"code":"not_found"`) {
			t.Errorf("%s 应回 JSON not_found: %s", target, body)
		}
	}
}

// TC-SEC-04：只有"无扩展名的前端路由"按 SPA 回退到 index.html（§18.3）。
func TestConsoleSPAFallbackOnlyForRoutes(t *testing.T) {
	srv := newTestServer(t, nil)
	rr := do(t, srv, http.MethodGet, "/console/models")
	if rr.Code != http.StatusOK {
		t.Errorf("/console/models 应按 SPA 回退为 200，实际 %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), "<title>CodeFree 2API</title>") {
		t.Error("/console/models 回退内容不是控制台入口页")
	}
}

// TC-SEC-04：目录穿越不能泄露包内文件。Clean 后落在 /console/ 之外：
// 要么被 mux 规整（3xx），要么 404，绝不能 200 且带 Go 源码。
func TestConsoleRejectsTraversal(t *testing.T) {
	srv := newTestServer(t, nil)
	for _, target := range []string{
		"/console/.",
		"/console/..",
		"/console/../internal/api/server.go",
		"/console/%2e%2e/app.js",
	} {
		rr := do(t, srv, http.MethodGet, target)
		if rr.Code == http.StatusOK && strings.Contains(rr.Body.String(), "package api") {
			t.Fatalf("%s 泄露了 Go 源码", target)
		}
	}
}

// TC-UI-01：/ 与 /console 都要跳到 /console/，否则相对路径资源会 404。
func TestRedirects(t *testing.T) {
	srv := newTestServer(t, nil)
	for _, target := range []string{"/", "/console"} {
		rr := do(t, srv, http.MethodGet, target)
		if rr.Code != http.StatusFound {
			t.Errorf("%s 应为 302，实际 %d", target, rr.Code)
		}
		if loc := rr.Header().Get("Location"); loc != "/console/" {
			t.Errorf("%s 的 Location 应为 /console/，实际 %q", target, loc)
		}
	}
}

// TC-SEC-01：/healthz 只接受 GET；方法不匹配统一回 JSON 404（§18.3，与原版一致）。
func TestHealthMethodNotAllowed(t *testing.T) {
	srv := newTestServer(t, nil)
	rr := do(t, srv, http.MethodPost, "/healthz")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("POST /healthz 应为 404，实际 %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), `"code":"not_found"`) {
		t.Fatalf("应为 JSON not_found: %s", rr.Body.String())
	}
}

// 未挂载控制台时（纯 API 模式），/console 必须 404 而不是 panic。
func TestConsoleDisabled(t *testing.T) {
	srv := newTestServer(t, func(o *Options) { o.Console = nil })
	if rr := do(t, srv, http.MethodGet, "/console/"); rr.Code != http.StatusNotFound {
		t.Errorf("未挂载控制台时 /console/ 应为 404，实际 %d", rr.Code)
	}
}

// New 必须拒绝 nil Config（调用方编程错误，早失败优于运行期 nil 解引用）。
func TestNewRejectsNilConfig(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Fatal("Config 为 nil 时 New 必须返回错误")
	}
}

// 未知路径统一回 JSON 404：SDK 按 JSON 取 code，纯文本会变成解析异常（§18.3）。
//
// 注意 GET /console/<任意> 会回 index.html（前端路由兜底），因此这里只用非控制台路径
// 和一个非 GET 的控制台 API 路径来验证"未注册 = JSON 404"。
func TestUnknownRouteIsJSONNotFound(t *testing.T) {
	srv := newTestServer(t, nil)
	cases := []struct{ method, target string }{
		{http.MethodGet, "/nope"},
		{http.MethodGet, "/v1/models/extra"},
		{http.MethodGet, "/setup.sh/"},
		{http.MethodPost, "/console/api/nope"},
		{http.MethodPost, "/console/api/nope/deeper"},
	}
	for _, c := range cases {
		rr := do(t, srv, c.method, c.target)
		if rr.Code != http.StatusNotFound {
			t.Errorf("%s %s 应为 404，实际 %d", c.method, c.target, rr.Code)
			continue
		}
		if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("%s %s Content-Type 应为 JSON，实际 %q", c.method, c.target, ct)
		}
		var out struct {
			Error struct {
				Code  string  `json:"code"`
				Param *string `json:"param"`
				Type  string  `json:"type"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Errorf("%s %s 不是合法 JSON: %v（%s）", c.method, c.target, err, rr.Body.String())
			continue
		}
		if out.Error.Code != "not_found" || out.Error.Param != nil || out.Error.Type != "invalid_request_error" {
			t.Errorf("%s %s 错误体不符: %s", c.method, c.target, rr.Body.String())
		}
	}
}

// 健康检查里"名称脱敏"与"时间格式化"两条纯函数单独固化，避免重构时退化。
func TestMaskUserIDAndFormatTime(t *testing.T) {
	cases := map[string]string{
		"":          "",
		"a":         "***",
		"ab":        "***",
		"1234":      "1***4",
		"123456789": "1***9",
	}
	for in, want := range cases {
		if got := maskUserID(in); got != want {
			t.Errorf("maskUserID(%q) = %q，期望 %q", in, got, want)
		}
	}
	if got := formatTimePtr(time.Time{}); got != nil {
		t.Errorf("零值时间应输出 null，实际 %q", *got)
	}
	if got := formatTimePtr(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)); got == nil || *got != "2026-01-02T03:04:05Z" {
		t.Errorf("RFC3339 格式化错误：%v", got)
	}
}

// TestMaskAccount 覆盖邮箱、短邮箱、双字/多字用户名及空串的脱敏规则。
func TestMaskAccount(t *testing.T) {
	cases := map[string]string{
		"":                         "",
		"  ":                       "",
		"a@b.com":                  "a***@b.com",
		"ab@b.com":                 "a***@b.com",
		"zhangsan@chinatelecom.cn": "z***n@chinatelecom.cn",
		"张三":                       "张*",
		"alice":                    "a***e",
	}
	for in, want := range cases {
		if got := maskAccount(in); got != want {
			t.Errorf("maskAccount(%q) = %q，期望 %q", in, got, want)
		}
	}
}

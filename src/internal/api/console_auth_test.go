// console_auth_test.go 固定"开了网关鉴权之后，控制台到底还开不开"这一件事（TC-AUT-04）。
//
// 背景（《设计文档》§6.1 / R-04 定论）：原版服务端根本没有实现网关鉴权，
// `gateway_auth_required` 只出现在 setup 脚本的协议槽位里。本实现按"可选鉴权"落地：
// 配了 `api_key` 就校验 `/v1/*`，而控制台页面与控制台 API 保持开放。
//
// 为什么控制台不鉴权：它是本机调试界面，页面由服务端内嵌、请求不带 Authorization，
// 加校验就得再教前端存密钥，收益低于把 `api_key` 配好这个动作本身。
// **代价必须写清楚**：把监听地址暴露到网络时，控制台 API（含别名写入）同样没有鉴权，
// 所以"开鉴权"并不等于"可以安全地暴露 /console"。这条用例的目的就是把现状焊死，
// 避免以后有人以为控制台已经受保护。

package api

import (
	"net/http"
	"strings"
	"testing"
)

// TestConsoleStaysOpenWithGatewayAuth 断言：开了 api_key 后，/v1 要凭据，控制台不要。
func TestConsoleStaysOpenWithGatewayAuth(t *testing.T) {
	// 用 newConsoleServer 而不是裸 newTestServer：控制台 API 需要 ConsoleData，
	// 否则它自己会回 503（"数据层未装配"），那就分不清 503 是缺数据还是被鉴权挡了。
	srv, cat := newConsoleServer(t, nil)
	srv.opts.Config.APIKey = "sk-console-test"
	s := srv
	_ = cat

	// 1) 控制台页面与静态资源不要求凭据（否则用户打开控制台就是 401，等于自断入口）。
	for _, target := range []string{"/console/", "/console/favicon.svg"} {
		r := do(t, s, http.MethodGet, target)
		if r.Code != http.StatusOK {
			t.Fatalf("%s 应为 200（控制台不鉴权），实际 %d", target, r.Code)
		}
	}

	// 2) 健康检查不受网关鉴权影响：它是探活用的，不该被 api_key 挡住。
	// 注意这里不能断言 200——没有上游授权时 /healthz 本就是 503（auth_status=missing），
	// 那是"上游不可用"，与"网关要求密钥"是两回事，所以只断言"不是 401"。
	if r := do(t, s, http.MethodGet, "/healthz"); r.Code == http.StatusUnauthorized {
		t.Fatalf("/healthz 不应要求网关凭据，实际 401")
	}

	// 3) 控制台 API 同样不鉴权——这是有意的取舍，不是漏加（见文件头注释）。
	// 这里必须是 200 而不是"非 401"：数据层已装配，任何非 200 都说明别处坏了。
	for _, target := range []string{"/console/api/aliases", "/console/api/models"} {
		if r := do(t, s, http.MethodGet, target); r.Code != http.StatusOK {
			t.Fatalf("%s 应为 200（控制台 API 不鉴权），实际 %d", target, r.Code)
		}
	}

	// 5) 对照组：/v1/models 必须被挡住，且错误信封可读。
	r := do(t, s, http.MethodGet, "/v1/models")
	if r.Code != http.StatusUnauthorized {
		t.Fatalf("/v1/models 缺凭据应为 401，实际 %d", r.Code)
	}
	if body := r.Body.String(); !strings.Contains(body, "invalid_api_key") {
		t.Fatalf("401 信封应含 invalid_api_key，实际 %s", body)
	}
}

// TestConsoleTestPageRoutesBypassGatewayAuth 断言控制台“测试”页的转发入口不要求凭据。
//
// 页面不持 api_key：这些路径若 401，多轮对话/任务调用页在开了网关鉴权的部署里
// 必然报“请求失败：HTTP 401”。同一个 handler 走 /v1 时仍必须 401——例外只在控制台前缀。
func TestConsoleTestPageRoutesBypassGatewayAuth(t *testing.T) {
	s, _ := newConsoleServer(t, nil)
	s.opts.Config.APIKey = "sk-console-test"

	for _, tc := range []struct{ method, target string }{
		{http.MethodPost, "/console/api/chat/completions"},
		{http.MethodPost, "/console/api/responses"},
		{http.MethodGet, "/console/api/responses/resp_x"},
		{http.MethodDelete, "/console/api/responses/resp_x"},
	} {
		if r := do(t, s, tc.method, tc.target); r.Code == http.StatusUnauthorized {
			t.Fatalf("%s %s 不应要求网关凭据，实际 401：%s", tc.method, tc.target, r.Body.String())
		}
	}
	if r := do(t, s, http.MethodPost, "/v1/chat/completions"); r.Code != http.StatusUnauthorized {
		t.Fatalf("/v1/chat/completions 缺凭据应为 401，实际 %d", r.Code)
	}
}

// TestConsoleAssetAndViteAssetSafety 覆盖 /console/{asset}、/console/assets/{asset} 与路径穿越防护。
func TestConsoleAssetAndViteAssetSafety(t *testing.T) {
	s, _ := newConsoleServer(t, nil)
	if r := do(t, s, http.MethodGet, "/console/favicon.svg"); r.Code != http.StatusOK {
		t.Fatalf("合法根资源应返回 200，实际 %d", r.Code)
	}
	if r := do(t, s, http.MethodGet, "/console/assets/missing.js"); r.Code != http.StatusNotFound {
		t.Fatalf("不存在的 Vite 资源应返回 404，实际 %d", r.Code)
	}
	if r := do(t, s, http.MethodGet, "/console/missing.css"); r.Code != http.StatusNotFound {
		t.Fatalf("不存在的根资源应返回 404，实际 %d", r.Code)
	}
	for _, bad := range []string{"", "/abs.js", "../x.js", "assets/../x.js", `assets\x.js`, "assets/"} {
		if isSafeAssetName(bad) {
			t.Fatalf("非法资源名 %q 应被拒绝", bad)
		}
	}
	uw := &unknownRouteWriter{}
	if uw.Unwrap() != nil {
		t.Fatal("空包装器 Unwrap 应返回 nil")
	}
}

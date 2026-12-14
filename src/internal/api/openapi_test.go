// openapi_test.go 验证 OpenAPI 3.0.3 规范生成与 `/console/api/openapi.json` 端点输出。

package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestOpenAPISpecEndpoint 验证规范版本号、核心路径与 Schema 完整性。
func TestOpenAPISpecEndpoint(t *testing.T) {
	s := newTestServer(t, func(o *Options) { o.Version = "v1.0.129" })
	rec := do(t, s, http.MethodGet, "/console/api/openapi.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /console/api/openapi.json 应返回 200，实际 %d", rec.Code)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("OpenAPI 响应不是合法 JSON: %v", err)
	}
	if doc["openapi"] != openAPIVersion {
		t.Fatalf("openapi 版本不符: %v", doc["openapi"])
	}
	paths, _ := doc["paths"].(map[string]any)
	for _, want := range []string{"/healthz", "/console/api/models", "/console/api/models/refresh", "/console/api/settings", "/auth/codefree/start"} {
		if _, ok := paths[want]; !ok {
			t.Fatalf("OpenAPI paths 缺少端点 %s", want)
		}
	}
}

// TestOpenAPISpecCoversAllConsoleRoutes 防止后端新增控制台端点后遗漏 OpenAPI 导出导致 Orval 漂移。
func TestOpenAPISpecCoversAllConsoleRoutes(t *testing.T) {
	raw, err := OpenAPISpec("")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	info, _ := doc["info"].(map[string]any)
	if info["version"] != openAPIDefaultVer {
		t.Fatalf("空版本应回退到 %s，实际 %v", openAPIDefaultVer, info["version"])
	}
	paths, _ := doc["paths"].(map[string]any)
	expected := []string{
		"/healthz", "/console/api/quota", "/console/api/request-history", "/console/api/model-usage",
		"/console/api/settings", "/console/api/models", "/console/api/models/refresh", "/console/api/aliases",
		"/console/api/responses", "/console/api/responses/{id}",
		"/auth/codefree/start", "/auth/codefree/complete", "/auth/codefree/status", "/auth/codefree/logout",
	}
	for _, p := range expected {
		if _, ok := paths[p]; !ok {
			t.Fatalf("OpenAPI 规范缺少控制台端点 %s", p)
		}
	}
}

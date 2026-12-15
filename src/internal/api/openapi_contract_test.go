// openapi_contract_test.go 验证真实 handler 输出符合由 DTO 生成的 OpenAPI Schema。
//
// 这层测试专门抓“spec 里少一个字段/类型写错，但生成物和 spec 仍然一致”的漂移：
// 它不看生成物，而是直接请求 handler，再按 components.schemas 校验响应 JSON。
package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/contract"
	"codefree2api/internal/model"
)

// openAPIDoc 是测试里加载的完整规范。
type openAPIDoc struct {
	Paths      map[string]any
	Components map[string]any
}

// loadOpenAPIDoc 解析 OpenAPISpec 并返回路径/组件。
func loadOpenAPIDoc(t *testing.T) openAPIDoc {
	t.Helper()
	raw, err := OpenAPISpec("test")
	if err != nil {
		t.Fatalf("生成 OpenAPI 失败：%v", err)
	}
	var doc struct {
		Paths      map[string]any `json:"paths"`
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("OpenAPI 不是合法 JSON：%v", err)
	}
	return openAPIDoc{Paths: doc.Paths, Components: doc.Components.Schemas}
}

// schemaAt 解析 `paths.<path>.<method>.responses.200...schema`。
func (d openAPIDoc) responseSchema(t *testing.T, path, method string) map[string]any {
	t.Helper()
	item, ok := d.Paths[path].(map[string]any)
	if !ok {
		t.Fatalf("缺少路径 %s", path)
	}
	op, ok := item[strings.ToLower(method)].(map[string]any)
	if !ok {
		t.Fatalf("路径 %s 缺少方法 %s", path, method)
	}
	responses, _ := op["responses"].(map[string]any)
	okResp, _ := responses["200"].(map[string]any)
	content, _ := okResp["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	schema, ok := media["schema"].(map[string]any)
	if !ok {
		t.Fatalf("%s %s 缺少 200 JSON schema", method, path)
	}
	return schema
}

// validateOpenAPIValue 按本计划支持的 Schema 子集校验 JSON 值。
//
// 故意不实现完整 JSON Schema：契约测试只关心字段是否存在、类型、nullable、enum；
// 引入完整引擎会让失败信息淹没在正则/组合关键字里。
func validateOpenAPIValue(t *testing.T, schemas map[string]any, schema map[string]any, value any, path string) {
	t.Helper()
	if ref, ok := schema["$ref"].(string); ok {
		name := strings.TrimPrefix(ref, "#/components/schemas/")
		target, exists := schemas[name].(map[string]any)
		if !exists {
			t.Fatalf("%s: $ref 指向不存在的 schema %s", path, name)
		}
		validateOpenAPIValue(t, schemas, target, value, path)
		return
	}
	if allOf, ok := schema["allOf"].([]any); ok {
		for _, sub := range allOf {
			validateOpenAPIValue(t, schemas, sub.(map[string]any), value, path)
		}
		return
	}
	if value == nil {
		if nullable, _ := schema["nullable"].(bool); !nullable {
			t.Fatalf("%s: 不允许 null", path)
		}
		return
	}
	validateOpenAPIEnum(t, schema, value, path)
	validateOpenAPIType(t, schemas, schema, value, path)
}

// validateOpenAPIEnum 只在 schema 声明 enum 时检查取值。
func validateOpenAPIEnum(t *testing.T, schema map[string]any, value any, path string) {
	t.Helper()
	if enum, ok := schema["enum"].([]any); ok {
		found := false
		for _, want := range enum {
			if fmt.Sprint(want) == fmt.Sprint(value) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%s: 值 %v 不在枚举 %v 中", path, value, enum)
		}
	}
}

// validateOpenAPIType 按 schema.type 分派到对象、数组或标量校验。
func validateOpenAPIType(t *testing.T, schemas map[string]any, schema map[string]any, value any, path string) {
	t.Helper()
	switch schema["type"] {
	case "object":
		validateOpenAPIObject(t, schemas, schema, value, path)
	case "array":
		validateOpenAPIArray(t, schemas, schema, value, path)
	default:
		validateOpenAPIScalar(t, schema, value, path)
	}
}

// validateOpenAPIObject 校验必填字段，并递归校验已知属性或 additionalProperties。
func validateOpenAPIObject(t *testing.T, schemas map[string]any, schema map[string]any, value any, path string) {
	t.Helper()
	obj, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%s: 期望 object，实际 %T", path, value)
	}
	if required, _ := schema["required"].([]any); required != nil {
		for _, key := range required {
			if _, exists := obj[fmt.Sprint(key)]; !exists {
				t.Fatalf("%s: 缺少必填字段 %v（实际字段：%v）", path, key, keysOf(obj))
			}
		}
	}
	props, _ := schema["properties"].(map[string]any)
	for key, val := range obj {
		if prop, exists := props[key].(map[string]any); exists {
			validateOpenAPIValue(t, schemas, prop, val, path+"."+key)
			continue
		}
		if additional, ok := schema["additionalProperties"].(map[string]any); ok {
			validateOpenAPIValue(t, schemas, additional, val, path+"."+key)
		}
	}
}

// validateOpenAPIArray 校验数组形状并逐项递归。
func validateOpenAPIArray(t *testing.T, schemas map[string]any, schema map[string]any, value any, path string) {
	t.Helper()
	arr, ok := value.([]any)
	if !ok {
		t.Fatalf("%s: 期望 array，实际 %T", path, value)
	}
	items, _ := schema["items"].(map[string]any)
	for i, item := range arr {
		validateOpenAPIValue(t, schemas, items, item, fmt.Sprintf("%s[%d]", path, i))
	}
}

// validateOpenAPIScalar 校验 string/boolean/integer/number 四种标量。
func validateOpenAPIScalar(t *testing.T, schema map[string]any, value any, path string) {
	t.Helper()
	switch schema["type"] {
	case "string":
		if _, ok := value.(string); !ok {
			t.Fatalf("%s: 期望 string，实际 %T", path, value)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			t.Fatalf("%s: 期望 boolean，实际 %T", path, value)
		}
	case "integer":
		n, ok := value.(float64)
		if !ok || math.Trunc(n) != n {
			t.Fatalf("%s: 期望 integer，实际 %T(%v)", path, value, value)
		}
	case "number":
		if _, ok := value.(float64); !ok {
			t.Fatalf("%s: 期望 number，实际 %T", path, value)
		}
	default:
		t.Fatalf("%s: 未处理的 schema type %v", path, schema["type"])
	}
}

// keysOf 返回 map 键，失败信息里用于快速定位实际字段。
func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// openAPIHandlerCase 描述一个需要按 schema 校验的真实 handler 响应。
type openAPIHandlerCase struct {
	name       string
	path       string
	method     string
	server     func(*testing.T) *Server
	wantStatus int
}

// openAPIHandlerCases 是核心契约测试的端点清单；放在函数外避免测试函数行数超限。
var openAPIHandlerCases = []openAPIHandlerCase{
	{"healthz", "/healthz", http.MethodGet, func(t *testing.T) *Server { return newTestServer(t, nil) }, http.StatusServiceUnavailable},
	{"quota", "/console/api/quota", http.MethodGet, func(t *testing.T) *Server { return newTestServer(t, nil) }, http.StatusOK},
	{"settings", "/console/api/settings", http.MethodGet, func(t *testing.T) *Server { return newTestServer(t, nil) }, http.StatusOK},
	{"models", "/console/api/models", http.MethodGet, func(t *testing.T) *Server {
		srv, _ := newConsoleServer(t, &fakeConsoleData{})
		return srv
	}, http.StatusOK},
	{"aliases", "/console/api/aliases", http.MethodGet, func(t *testing.T) *Server {
		srv, _ := newConsoleServer(t, &fakeConsoleData{})
		return srv
	}, http.StatusOK},
	{"request-history", "/console/api/request-history", http.MethodGet, func(t *testing.T) *Server {
		srv, _ := newConsoleServer(t, &fakeConsoleData{
			records: []contract.RequestRecord{{TS: time.Now().UTC(), Model: "m"}},
		})
		return srv
	}, http.StatusOK},
	{"requests", "/console/api/requests", http.MethodGet, func(t *testing.T) *Server {
		srv, _ := newConsoleServer(t, &fakeConsoleData{
			records: []contract.RequestRecord{{ID: "trace_1", API: "chat", TS: time.Now().UTC(), Model: "m", Status: 200}},
		})
		return srv
	}, http.StatusOK},
	{"model-usage", "/console/api/model-usage", http.MethodGet, func(t *testing.T) *Server {
		srv, _ := newConsoleServer(t, &fakeConsoleData{
			usage: []contract.ModelUsage{{Model: "m", Requests: 1, PromptTokens: 2, CompletionTokens: 3}},
		})
		return srv
	}, http.StatusOK},
	{"responses-list", "/console/api/responses", http.MethodGet, func(t *testing.T) *Server {
		srv, _ := newConsoleServer(t, &fakeConsoleData{responses: []contract.StoredResponse{{
			ID: "resp_1", CreatedAt: time.Now().UTC(), Model: "m",
			ResponseJSON: `{"usage":{"total_tokens":3,"input_tokens":1,"output_tokens":2}}`,
		}}})
		return srv
	}, http.StatusOK},
	{"response-detail", "/console/api/responses/resp_1", http.MethodGet, func(t *testing.T) *Server {
		resp := contract.StoredResponse{
			ID: "resp_1", CreatedAt: time.Now().UTC(), Model: "m",
			ResponseJSON: `{"id":"resp_1","object":"response","output":[]}`,
		}
		return newTestServer(t, func(o *Options) {
			o.Catalog = model.NewCatalog(nil, nil)
			o.ConsoleData = &fakeConsoleData{responses: []contract.StoredResponse{resp}}
			o.ResponseStore = &fakeResponseStore{data: map[string]contract.StoredResponse{resp.ID: resp}}
		})
	}, http.StatusOK},
	{"response-delete", "/console/api/responses/resp_1", http.MethodDelete, func(t *testing.T) *Server {
		resp := contract.StoredResponse{ID: "resp_1", CreatedAt: time.Now().UTC(), Model: "m", ResponseJSON: `{}`}
		return newTestServer(t, func(o *Options) {
			o.Catalog = model.NewCatalog(nil, nil)
			o.ConsoleData = &fakeConsoleData{responses: []contract.StoredResponse{resp}}
			o.ResponseStore = &fakeResponseStore{data: map[string]contract.StoredResponse{resp.ID: resp}}
		})
	}, http.StatusOK},
}

// TestOpenAPIHandlerResponsesMatchSchemas 是核心契约测试：真实请求 → 解析 JSON → 校验 schema。
func TestOpenAPIHandlerResponsesMatchSchemas(t *testing.T) {
	doc := loadOpenAPIDoc(t)
	for _, tc := range openAPIHandlerCases {
		t.Run(tc.name, func(t *testing.T) {
			srv := tc.server(t)
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, nil)
			srv.Handler().ServeHTTP(rr, req)
			if rr.Code != tc.wantStatus {
				t.Fatalf("状态码 = %d，期望 %d；body=%s", rr.Code, tc.wantStatus, rr.Body.String())
			}
			var body any
			if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
				t.Fatalf("响应不是合法 JSON：%v", err)
			}
			schemaPath := tc.path
			if strings.HasPrefix(schemaPath, "/console/api/responses/") {
				schemaPath = "/console/api/responses/{id}"
			}
			schema := doc.responseSchema(t, schemaPath, tc.method)
			validateOpenAPIValue(t, doc.Components, schema, body, tc.name)
		})
	}
}

// TestOpenAPIAuthResponsesMatchSchemas 覆盖需要 AuthControl 的四个授权端点。
func TestOpenAPIAuthResponsesMatchSchemas(t *testing.T) {
	doc := loadOpenAPIDoc(t)
	fa := &fakeAuth{
		startURL:   "https://example.com/auth",
		startState: "state-1",
		completed:  map[string]bool{"state-1": true},
	}
	srv := newAuthServer(t, fa)

	cases := []struct {
		name, method, target, body string
	}{
		{"auth-start", http.MethodPost, "/auth/codefree/start", ""},
		{"auth-status", http.MethodGet, "/auth/codefree/status?state=state-1", ""},
		{"auth-complete", http.MethodPost, "/auth/codefree/complete", `{"state":"state-1","input":"code"}`},
		{"auth-logout", http.MethodPost, "/auth/codefree/logout", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var req *http.Request
			if tc.body == "" {
				req = httptest.NewRequest(tc.method, tc.target, nil)
			} else {
				req = httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
				req.Header.Set("Content-Type", "application/json")
			}
			rr := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rr, req)
			if rr.Code != http.StatusOK {
				t.Fatalf("状态码 = %d，期望 200；body=%s", rr.Code, rr.Body.String())
			}
			var body any
			if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
				t.Fatalf("响应不是合法 JSON：%v", err)
			}
			path := strings.Split(tc.target, "?")[0]
			validateOpenAPIValue(t, doc.Components, doc.responseSchema(t, path, tc.method), body, tc.name)
		})
	}
}

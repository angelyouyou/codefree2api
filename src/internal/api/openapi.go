// openapi.go 导出控制台与认证接口的 OpenAPI 3.0.3 规范，供 `GET /console/api/openapi.json`
// 与前端 Orval 代码生成器共用同一份接口契约。
//
// 字段的唯一来源是 handler DTO（openapi_components.go 注册、openapi_dto_schema.go 生成）；
// 这里只负责把路径与组件拼成文档，不手写任何响应字段。

package api

import (
	"encoding/json"
	"net/http"

	"codefree2api/internal/product"
)

const (
	openAPIVersion     = "3.0.3"
	openAPITitle       = product.DisplayName + " Console API"
	openAPIDescription = "本规范覆盖控制台与授权端点（/healthz、/console/api/*、/auth/codefree/*）。/v1/* 网关协议遵循 OpenAI/Anthropic 兼容契约，不在本文件范围内。"
	openAPIDefaultVer  = "v1.0.0"
	openAPIContentCT   = "application/json; charset=utf-8"
)

// OpenAPISpec 生成格式化的 OpenAPI 3.0.3 JSON 规范字节流。
func OpenAPISpec(version string) ([]byte, error) {
	if version == "" {
		version = openAPIDefaultVer
	}
	doc := map[string]any{
		"openapi": openAPIVersion,
		"info": map[string]any{
			"title":       openAPITitle,
			"version":     version,
			"description": openAPIDescription,
		},
		"paths": buildOpenAPIPaths(),
	}
	schemas, err := buildOpenAPISchemas()
	if err != nil {
		return nil, err
	}
	doc["components"] = map[string]any{"schemas": schemas}
	return json.MarshalIndent(doc, "", "  ")
}

// handleOpenAPISpec 处理 `GET /console/api/openapi.json`，返回实时 OpenAPI 3.0.3 规范。
func (s *Server) handleOpenAPISpec(w http.ResponseWriter, _ *http.Request) {
	ver := openAPIDefaultVer
	if s.opts.Version != "" {
		ver = s.opts.Version
	}
	raw, err := OpenAPISpec(ver)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "openapi_encode_error", err.Error())
		return
	}
	w.Header().Set("Content-Type", openAPIContentCT)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

// buildOpenAPIPaths 汇总所有控制台业务接口与授权端点的 OpenAPI 路径定义。
func buildOpenAPIPaths() map[string]any {
	paths := map[string]any{}
	mergePathMap(paths, openAPISystemPaths())
	mergePathMap(paths, openAPIModelPaths())
	mergePathMap(paths, openAPIHistoryPaths())
	mergePathMap(paths, openAPIAuthPaths())
	return paths
}

// mergePathMap 将子路径集合并入总路径表。
func mergePathMap(dst, src map[string]any) {
	for k, v := range src {
		dst[k] = v
	}
}

// opDef 构造单个 OpenAPI operation 描述，避免在路径表里重复样板结构。
func opDef(tag, opID, summary, respRef string, reqRef string, params []map[string]any) map[string]any {
	op := map[string]any{
		"tags":        []string{tag},
		"operationId": opID,
		"summary":     summary,
		"responses": map[string]any{
			"200": map[string]any{
				"description": "OK",
				"content": map[string]any{
					"application/json": map[string]any{
						"schema": schemaRef(respRef),
					},
				},
			},
		},
	}
	if len(params) > 0 {
		op["parameters"] = params
	}
	if reqRef != "" {
		op["requestBody"] = map[string]any{
			"required": true,
			"content": map[string]any{
				"application/json": map[string]any{
					"schema": schemaRef(reqRef),
				},
			},
		}
	}
	return op
}

// schemaRef 返回 OpenAPI `$ref` 对象。
func schemaRef(name string) map[string]any {
	return map[string]any{"$ref": "#/components/schemas/" + name}
}

// queryParam 构造查询参数定义。
func queryParam(name, typ string, required bool) map[string]any {
	return map[string]any{
		"name":     name,
		"in":       "query",
		"required": required,
		"schema":   map[string]any{"type": typ},
	}
}

// pathParam 构造路径参数定义。
func pathParam(name string) map[string]any {
	return map[string]any{
		"name":     name,
		"in":       "path",
		"required": true,
		"schema":   map[string]any{"type": "string"},
	}
}

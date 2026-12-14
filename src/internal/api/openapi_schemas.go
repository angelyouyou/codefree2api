// openapi_schemas.go 定义控制台 OpenAPI 规范的路径分组与组件 Schema。

package api

// openAPISystemPaths 返回健康检查、额度、统计与系统设置接口路径。
func openAPISystemPaths() map[string]any {
	return map[string]any{
		"/healthz": map[string]any{
			"get": opDef("system", "getHealthz", "网关运行与授权健康状态", "HealthzResponse", "", nil),
		},
		"/console/api/quota": map[string]any{
			"get": opDef("overview", "getQuota", "查询可用 Token 额度", "QuotaResponse", "", []map[string]any{
				queryParam("force", "string", false),
			}),
		},
		"/console/api/request-history": map[string]any{
			"get": opDef("overview", "getRequestHistory", "近 1 小时请求分布", "RequestHistoryResponse", "", nil),
		},
		"/console/api/model-usage": map[string]any{
			"get": opDef("overview", "getModelUsage", "近 24 小时模型用量", "ModelUsageResponse", "", nil),
		},
		"/console/api/settings": map[string]any{
			"get": opDef("settings", "getSettings", "读取系统设置", "SettingsResponse", "", nil),
			"put": opDef("settings", "saveSettings", "保存端口设置", "SettingsResponse", "SaveSettingsRequest", nil),
		},
	}
}

// openAPIModelPaths 返回模型目录、手动同步与别名接口路径。
func openAPIModelPaths() map[string]any {
	return map[string]any{
		"/console/api/models": map[string]any{
			"get": opDef("models", "getModels", "获取控制台模型列表", "ModelsListResponse", "", nil),
		},
		"/console/api/models/refresh": map[string]any{
			"post": opDef("models", "refreshModels", "手动同步上游模型目录", "ModelsRefreshResponse", "", nil),
		},
		"/console/api/aliases": map[string]any{
			"get": opDef("models", "getAliases", "获取模型别名配置", "AliasesResponse", "", nil),
			"put": opDef("models", "saveAliases", "批量更新模型别名", "AliasesResponse", "SaveAliasesRequest", nil),
		},
	}
}

// openAPIHistoryPaths 返回响应历史查询与详情/删除接口路径。
func openAPIHistoryPaths() map[string]any {
	return map[string]any{
		"/console/api/responses": map[string]any{
			"get": opDef("history", "listResponses", "查询响应历史列表", "ResponsesListResponse", "", []map[string]any{
				queryParam("limit", "integer", false),
				queryParam("q", "string", false),
			}),
		},
		"/console/api/responses/{id}": map[string]any{
			"get":    opDef("history", "getResponseDetail", "获取单条响应详情", "ResponseItem", "", []map[string]any{pathParam("id")}),
			"delete": opDef("history", "deleteResponse", "删除单条响应记录", "GenericObject", "", []map[string]any{pathParam("id")}),
		},
	}
}

// openAPIAuthPaths 返回 OAuth/PKCE 授权管理接口路径。
func openAPIAuthPaths() map[string]any {
	return map[string]any{
		"/auth/codefree/start": map[string]any{
			"post": opDef("auth", "startAuth", "发起授权登录会话", "AuthStartResponse", "", nil),
		},
		"/auth/codefree/complete": map[string]any{
			"post": opDef("auth", "completeAuth", "提交回调 URL 或授权码", "GenericObject", "AuthCompleteRequest", nil),
		},
		"/auth/codefree/status": map[string]any{
			"get": opDef("auth", "getAuthStatus", "轮询授权会话状态", "AuthStatusResponse", "", []map[string]any{
				queryParam("state", "string", true),
			}),
		},
		"/auth/codefree/logout": map[string]any{
			"post": opDef("auth", "logoutAuth", "清除本地授权", "GenericObject", "", nil),
		},
	}
}

// buildOpenAPISchemas 汇总 OpenAPI components.schemas 定义。
func buildOpenAPISchemas() map[string]any {
	schemas := map[string]any{
		"GenericObject": map[string]any{"type": "object", "additionalProperties": true},
	}
	mergePathMap(schemas, openAPISystemSchemas())
	mergePathMap(schemas, openAPIModelSchemas())
	mergePathMap(schemas, openAPIHistorySchemas())
	mergePathMap(schemas, openAPIAuthSchemas())
	return schemas
}

// objSchema 构造对象 Schema（减少重复样板）。
func objSchema(props map[string]any, required ...string) map[string]any {
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

// strProp 返回基础类型属性定义。
func strProp(typ string) map[string]any { return map[string]any{"type": typ} }

// nullableStrProp 返回可空字符串属性定义。
func nullableStrProp() map[string]any { return map[string]any{"type": "string", "nullable": true} }

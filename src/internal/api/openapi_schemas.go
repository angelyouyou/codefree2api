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
		"/console/api/quota/upgrade": map[string]any{
			"post": opDef("overview", "upgradeQuota", "升级额度等级", "QuotaUpgradeResponse", "", nil),
		},
		"/console/api/quota/upgrades": map[string]any{
			"get": opDef("overview", "getQuotaUpgrades", "查询额度升级历史", "QuotaUpgradeHistoryResponse", "", []map[string]any{
				queryParam("limit", "integer", false),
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
			"get":    opDef("history", "getResponseDetail", "获取单条响应详情", "ResponseDetail", "", []map[string]any{pathParam("id")}),
			"delete": opDef("history", "deleteResponse", "删除单条响应记录", "DeleteResponse", "", []map[string]any{pathParam("id")}),
		},
		"/console/api/requests": map[string]any{
			"get": opDef("history", "listRequests", "查询最近请求摘要（全部协议）", "RequestsResponse", "", []map[string]any{
				queryParam("limit", "integer", false),
			}),
		},
		"/console/api/requests/{id}": map[string]any{
			"delete": opDef("history", "deleteRequest", "删除单条请求及其响应留档", "DeleteResponse", "", []map[string]any{pathParam("id")}),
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
			"post": opDef("auth", "completeAuth", "提交回调 URL 或授权码", "AuthStatusResponse", "AuthCompleteRequest", nil),
		},
		"/auth/codefree/status": map[string]any{
			"get": opDef("auth", "getAuthStatus", "轮询授权会话状态", "AuthStatusResponse", "", []map[string]any{
				queryParam("state", "string", true),
			}),
		},
		"/auth/codefree/logout": map[string]any{
			"post": opDef("auth", "logoutAuth", "清除本地授权", "AuthLogoutResponse", "", nil),
		},
	}
}

// openapi_components.go 定义各业务域的 OpenAPI JSON Schema。

package api

// openAPISystemSchemas 定义系统健康、额度、统计与设置相关 Schema。
func openAPISystemSchemas() map[string]any {
	return map[string]any{
		"HealthzResponse": objSchema(map[string]any{
			"status": strProp("string"), "version": strProp("string"), "build_time": strProp("string"),
			"platform": strProp("string"), "listen_addr": strProp("string"), "db_status": strProp("string"),
			"auth_status": strProp("string"), "auth_mode": strProp("string"), "auth_user_id": strProp("string"), "auth_account": strProp("string"),
			"auth_expires_at": nullableStrProp(), "auth_refresh_expires_at": nullableStrProp(),
			"api_key_configured": strProp("boolean"), "models_count": strProp("integer"),
			"active_requests": strProp("integer"), "max_concurrency": strProp("integer"),
			"response_retention": strProp("string"),
		}, "status"),
		"QuotaWindow": objSchema(map[string]any{
			"used": strProp("integer"), "limit": strProp("integer"), "remaining": strProp("integer"),
			"reset_at": nullableStrProp(), "in_window": strProp("boolean"),
		}),
		"QuotaResponse": objSchema(map[string]any{
			"status": strProp("string"), "available": strProp("boolean"), "reason": strProp("string"),
			"grade": strProp("string"), "in_working_hours": strProp("boolean"), "working_hours": strProp("string"),
			"timezone": strProp("string"), "fetched_at": nullableStrProp(),
			"five_hour": schemaRef("QuotaWindow"), "seven_day": schemaRef("QuotaWindow"),
		}),
		"RequestHistoryPoint": objSchema(map[string]any{
			"bucket": strProp("string"), "count": strProp("integer"),
		}, "bucket", "count"),
		"RequestHistoryResponse": objSchema(map[string]any{
			"data": map[string]any{"type": "array", "items": schemaRef("RequestHistoryPoint")},
		}),
		"ModelUsageItem": objSchema(map[string]any{
			"model": strProp("string"), "count": strProp("integer"),
		}, "model", "count"),
		"ModelUsageResponse": objSchema(map[string]any{
			"data": map[string]any{"type": "array", "items": schemaRef("ModelUsageItem")},
		}),
		"SettingsResponse": objSchema(map[string]any{
			"configurable": strProp("boolean"), "port_mode": map[string]any{"type": "string", "enum": []string{"auto", "fixed"}},
			"port": strProp("integer"), "listen_addr": strProp("string"), "switched": strProp("boolean"),
			"restart_required": strProp("boolean"), "default_port": strProp("integer"),
			"min_port": strProp("integer"), "max_port": strProp("integer"),
			"version": strProp("string"), "build_time": strProp("string"),
		}, "configurable", "port_mode", "port"),
		"SaveSettingsRequest": objSchema(map[string]any{
			"port_mode": map[string]any{"type": "string", "enum": []string{"auto", "fixed"}},
			"port":      strProp("integer"),
		}, "port_mode", "port"),
	}
}

// openAPIModelSchemas 定义模型目录、刷新与别名 Schema。
func openAPIModelSchemas() map[string]any {
	return map[string]any{
		"ModelCapabilities": objSchema(map[string]any{
			"image": strProp("boolean"), "reasoning": strProp("boolean"), "tools": strProp("boolean"),
		}),
		"ModelInfo": objSchema(map[string]any{
			"id": strProp("string"), "display_name": strProp("string"), "name": strProp("string"),
			"context_window": strProp("integer"), "context_length": strProp("integer"),
			"max_input_tokens": strProp("integer"), "max_output_tokens": strProp("integer"),
			"capabilities": schemaRef("ModelCapabilities"),
		}, "id"),
		"ModelsListResponse": objSchema(map[string]any{
			"object":                     strProp("string"),
			"data":                       map[string]any{"type": "array", "items": schemaRef("ModelInfo")},
			"last_synced_at":             nullableStrProp(),
			"auto_sync_interval_seconds": strProp("integer"),
		}),
		"ModelsRefreshResponse": objSchema(map[string]any{
			"status": strProp("string"), "count": strProp("integer"),
			"synced": strProp("boolean"), "last_synced_at": nullableStrProp(),
		}),
		"AliasesResponse": objSchema(map[string]any{
			"aliases":   map[string]any{"type": "object", "additionalProperties": strProp("string")},
			"supported": map[string]any{"type": "array", "items": strProp("string")},
		}, "aliases"),
		"SaveAliasesRequest": objSchema(map[string]any{
			"aliases": map[string]any{"type": "object", "additionalProperties": strProp("string")},
		}, "aliases"),
	}
}

// openAPIHistorySchemas 定义响应历史列表与详情 Schema。
func openAPIHistorySchemas() map[string]any {
	return map[string]any{
		"ResponseItem": objSchema(map[string]any{
			"id": strProp("string"), "model": strProp("string"), "status": strProp("string"),
			"created_at": strProp("string"), "output_text": strProp("string"), "input_text": strProp("string"),
			"total_tokens": strProp("integer"),
		}, "id"),
		"ResponsesListResponse": objSchema(map[string]any{
			"data": map[string]any{"type": "array", "items": schemaRef("ResponseItem")},
		}),
	}
}

// openAPIAuthSchemas 定义 OAuth/PKCE 授权登录相关 Schema。
func openAPIAuthSchemas() map[string]any {
	return map[string]any{
		"AuthStartResponse": objSchema(map[string]any{
			"auth_url": strProp("string"), "state": strProp("string"), "redirect_uri": strProp("string"),
		}),
		"AuthCompleteRequest": objSchema(map[string]any{
			"state": strProp("string"), "input": strProp("string"),
		}, "state", "input"),
		"AuthStatusResponse": objSchema(map[string]any{
			"status": strProp("string"), "error": strProp("string"),
		}),
	}
}

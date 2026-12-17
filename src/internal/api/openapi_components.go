// openapi_components.go 维护 DTO 到 OpenAPI components.schemas 的注册表。
//
// 字段不在这里手写：schema 由 openapi_dto_schema.go 从 handler DTO 反射生成。
// 这个文件只回答两个问题：哪些类型要成为具名 schema、对外叫什么名字。
package api

// openAPISchemaDef 把 Go 类型映射成一个稳定的 OpenAPI schema 名。
//
// 名字是前端 generated 类型的公共契约，改名等同于破坏性变更；新增类型只追加，
// 不随 Go 的未导出类型名变化。
type openAPISchemaDef struct {
	Name  string
	Value any
}

// openAPISchemaDefs 是 Console/Auth 契约的全部具名类型。
//
// 注册顺序不影响输出（JSON map 序列化时按键排序），但保持“系统 → 模型 → 历史 →
// 授权”的业务顺序，便于 review 时发现漏注册的域。
var openAPISchemaDefs = []openAPISchemaDef{
	{"HealthzResponse", healthResponse{}},
	{"Concurrency", concurrencyInfo{}},
	{"QuotaResponse", quotaView{}},
	{"QuotaSnapshot", QuotaSnapshot{}},
	{"QuotaWindow", QuotaWindowSnapshot{}},
	{"QuotaUpgradeResponse", QuotaUpgradeResult{}},
	{"QuotaUpgradeHistoryResponse", quotaUpgradeHistoryView{}},
	{"QuotaUpgradeRecord", QuotaUpgradeRecord{}},
	{"RequestHistoryPoint", requestHistoryPoint{}},
	{"RequestHistoryResponse", requestHistoryResponse{}},
	{"RequestItem", consoleRequestItem{}},
	{"RequestsResponse", consoleRequestsResponse{}},
	{"ModelUsageItem", modelUsageItem{}},
	{"ModelUsageResponse", modelUsageResponse{}},
	{"SettingsResponse", settingsView{}},
	{"SaveSettingsRequest", settingsRequest{}},
	{"ModelCapabilities", capabilities{}},
	{"ModelInfo", modelItem{}},
	{"ModelsListResponse", modelsResponse{}},
	{"ModelsRefreshResponse", modelsRefreshResponse{}},
	{"AliasesResponse", consoleAliasesResponse{}},
	{"SaveAliasesRequest", consoleAliasesRequest{}},
	{"ResponseItem", consoleHistoryItem{}},
	{"ResponsesListResponse", consoleHistoryResponse{}},
	{"ResponseDetail", responseDetail{}},
	{"DeleteResponse", deleteResponse{}},
	{"AuthStartResponse", authStartResponse{}},
	{"AuthCompleteRequest", authCompleteRequest{}},
	{"AuthStatusResponse", authStatusResponse{}},
	{"AuthLogoutResponse", authLogoutResponse{}},
}

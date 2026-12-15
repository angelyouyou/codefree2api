// records.go 定义跨层共享的持久化记录形状。
//
// 这些结构既不是 HTTP DTO，也不该由 store 独占：api 的端口接口、model 的目录持久化
// 和 store 的 SQL 实现都需要同一组字段。放在中性包后，api 不再 import store，
// model 也不再为了一个结构体把整个 SQLite 实现拖进依赖图。
package contract

import (
	"errors"
	"time"
)

// StoredResponse 是一条 Responses 留档。
type StoredResponse struct {
	// ID 是上游/网关生成的 response id，也是链式追问的引用键。
	ID string
	// CreatedAt 是创建时间（库内以 Unix 毫秒存储）。
	CreatedAt time.Time
	// Model 是规范化后的模型名。
	Model string
	// RequestJSON 是原始请求体（已脱敏后的副本）。
	RequestJSON string
	// ResponseJSON 是完整响应体。
	ResponseJSON string
	// PreviousResponseID 指向父 response；空串表示链首。
	PreviousResponseID string
}

// RequestRecord 是一条上游请求摘要（不含提示词与响应正文）。
type RequestRecord struct {
	// ID 是请求 ID（与日志的 request_id 一致，便于对账）。
	ID string
	// TS 是请求发生时间。
	TS time.Time
	// API 是协议族：chat / responses / anthropic。
	API string
	// Model 是客户端请求的模型名。
	Model string
	// Status 是返回给客户端的状态码。
	Status int
	// LatencyMS 是端到端耗时（毫秒）。
	LatencyMS int64
	// PromptTokens 是上游报告的输入 token 数。
	PromptTokens int
	// CompletionTokens 是上游报告的输出 token 数。
	CompletionTokens int
	// Error 是失败摘要（成功时为空）。
	Error string
	// ResponseID 是关联的响应留档主键；空串表示没有可查看的响应正文。
	ResponseID string
}

// ModelUsage 是按模型聚合的用量。
type ModelUsage struct {
	// Model 是模型名。
	Model string
	// Requests 是请求次数。
	Requests int
	// PromptTokens 是累计输入 token。
	PromptTokens int
	// CompletionTokens 是累计输出 token。
	CompletionTokens int
}

// ModelSpec 是目录条目在库中的形态：ID 作键，JSON 为上游原始条目。
type ModelSpec struct {
	// ID 是模型 ID（`__all__` 是目录汇总行，不参与业务解析）。
	ID string
	// JSON 是上游返回的原始条目 JSON。
	JSON string
	// UpdatedAt 是该条目的写入时间（零值表示由库侧填当前时间）。
	UpdatedAt time.Time
}

// Alias 是一条别名映射。
type Alias struct {
	// Alias 是用户输入的名字（大小写不敏感，落库统一小写）。
	Alias string
	// Target 是 canonical 模型 ID。
	Target string
}

// SummaryModelID 是目录汇总行的保留 ID（对齐原版语义，便于与原库共存）。
const SummaryModelID = "__all__"

// ErrInvalidCursor 表示分页游标格式错误，调用方应映射为 400。
var ErrInvalidCursor = errors.New("分页游标无效")

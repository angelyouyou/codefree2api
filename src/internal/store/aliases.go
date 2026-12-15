// aliases.go 保留 store 包的公开记录名，实际定义在 internal/contract。
//
// 这样既让 api/model 只依赖中性记录包，又避免一次性改掉 store 的既有调用方；
// 类型别名是同一类型，store.Store 仍天然实现以 contract 类型描述的端口接口。
package store

import "codefree2api/internal/contract"

// StoredResponse 是 Responses 留档记录。
type StoredResponse = contract.StoredResponse

// RequestRecord 是一条上游请求摘要。
type RequestRecord = contract.RequestRecord

// ModelUsage 是按模型聚合的用量。
type ModelUsage = contract.ModelUsage

// ModelSpec 是模型目录条目在库中的形态。
type ModelSpec = contract.ModelSpec

// Alias 是一条模型别名映射。
type Alias = contract.Alias

// SummaryModelID 是目录汇总行的保留 ID。
const SummaryModelID = contract.SummaryModelID

// ErrInvalidCursor 表示分页游标格式错误。
var ErrInvalidCursor = contract.ErrInvalidCursor

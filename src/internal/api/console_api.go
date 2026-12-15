// console_api.go 提供控制台（/console）背景页消费的只读数据端点与别名管理端点。
//
// 这些端点与 /v1 协议面分离：它们只服务同源的前端页面，不做网关鉴权，
// 也不出现在 OpenAI/Anthropic 兼容契约里。清单见 §16.2：
//   - GET/PUT /console/api/aliases     别名读写（TC-UI-07、TC-MDL-03/06）
//   - GET     /console/api/responses   响应历史（cursor 分页）
//   - GET     /console/api/requests    最近请求摘要（全部协议）
//   - GET     /console/api/model-usage 近 24h 模型用量
//   - GET     /console/api/request-history 近 1h 请求分布（5min 桶）
//
// 设计取舍：历史/用量数据来自留档库，而留档库是"可选能力"（--data-dir 不可写时
// 网关仍要能跑），因此统一用 ConsoleData 接口注入；未装配时端点返回 503 而不是
// 空数组，避免前端把"没有库"误显示成"没有数据"。
package api

import (
	"codefree2api/internal/contract"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// maxAliasEntries 是单次写入允许的别名条数上限。
//
// 别名表整体替换，过大的载荷通常意味着调用方传错了对象（例如把模型列表塞进来），
// 在入口处挡掉比落库后再排查便宜。
const maxAliasEntries = 200

// maxAliasKeyLen 是别名键的最大字节长度，与前端输入框的合理长度一致。
const maxAliasKeyLen = 64

// maxAliasBodyBytes 是 `PUT /console/api/aliases` 请求体上限。
//
// 别名表整体替换，正常体积在几 KB；超过 64 KiB 通常意味着调用方传错了对象
// （例如把模型列表塞进来），在入口挡掉比落库后再排查便宜。
const maxAliasBodyBytes = 64 << 10

// historyWindow 是"近 1 小时请求分布"的时间窗。
const historyWindow = time.Hour

// historyBucket 是请求分布的桶宽。
const historyBucket = 5 * time.Minute

// ConsoleData 是控制台只读端点依赖的留档库能力（由 *store.Store 实现）。
type ConsoleData interface {
	// ListResponses 按时间倒序分页返回留档。
	ListResponses(limit int, cursor string) ([]contract.StoredResponse, string, error)
	// SearchResponses 按 ID/模型子串过滤留档（时间倒序）。
	SearchResponses(limit int, query string) ([]contract.StoredResponse, error)
	// RequestHistory 返回最近的请求摘要（时间倒序）。
	RequestHistory(limit int) ([]contract.RequestRecord, error)
	// DeleteRequest 删除一条请求摘要及其关联的响应留档；返回是否存在。
	DeleteRequest(id string) (bool, error)
	// ModelUsage 按模型聚合请求与 token 用量。
	ModelUsage() ([]contract.ModelUsage, error)
}

// AliasStore 是可写的别名表能力（由 model.Catalog 实现）。
//
// 单独定义而不并进 Catalog：只读的 /v1/models 不需要写权限，
// 测试里的假目录也就不必为了编一个 SetAlias 而写空实现。
type AliasStore interface {
	// SetAlias 写入/覆盖一条别名。
	SetAlias(alias, target string) error
	// DeleteAlias 删除一条别名，返回它此前是否存在。
	DeleteAlias(alias string) (bool, error)
}

// consoleAliasesRequest 是 `PUT /console/api/aliases` 的载荷。
type consoleAliasesRequest struct {
	// Aliases 是"别名 → canonical 模型 ID"的完整映射（整体替换语义）。
	Aliases map[string]string `json:"aliases"`
}

// consoleAliasesResponse 是 `GET/PUT /console/api/aliases` 的响应体。
//
// 与原版同形（§18.3）：`{"aliases":{...},"supported":[...]}`。
// `supported` 是"可以被打到的 canonical 模型 ID"白名单，前端用它做目标下拉框，
// 避免用户手打出错；它不是别名表的一部分，PUT 时也不接收。
type consoleAliasesResponse struct {
	// Aliases 是别名 → canonical 模型 ID。
	Aliases map[string]string `json:"aliases"`
	// Supported 是目录内全部 canonical 模型 ID（顺序即目录顺序）。
	Supported []string `json:"supported"`
}

// aliasEnvelope 组装别名响应（GET 与 PUT 返回同一形状，前端只需一套解析）。
func (s *Server) aliasEnvelope() consoleAliasesResponse {
	aliases := s.opts.Catalog.Aliases()
	if aliases == nil {
		aliases = map[string]string{}
	}
	models := s.opts.Catalog.List()
	supported := make([]string, 0, len(models))
	for _, m := range models {
		supported = append(supported, m.ID)
	}
	return consoleAliasesResponse{Aliases: aliases, Supported: supported}
}

// consoleHistoryItem 是响应历史的一条记录（字段与 §16.2 契约一致）。
//
// 留档库只保存"已完成"的响应，因此 Status 恒为 completed；
// ExpiresAt 由创建时间 + 保留时长推算，不在库里冗余存储（改保留策略后即刻生效）。
type consoleHistoryItem struct {
	// ID 是 response id。
	ID string `json:"id"`
	// Model 是规范化后的模型名。
	Model string `json:"model"`
	// Status 是响应状态（当前恒为 completed）。
	Status string `json:"status"`
	// CreatedAt 是创建时间（RFC3339，UTC）。
	CreatedAt time.Time `json:"created_at"`
	// ExpiresAt 是留档过期时间；未启用保留策略时为零值（前端显示 --）。
	ExpiresAt time.Time `json:"expires_at"`
	// ParentResponseID 是链式追问的父响应 id，链首为空串。
	ParentResponseID string `json:"parent_response_id"`
	// TotalTokens 是该次响应的总 token 用量（从留档 ResponseJSON.usage 提取；缺失时不返回）。
	TotalTokens *int `json:"total_tokens,omitempty"`
	// InputTokens 是输入 token 数（Responses 的 input_tokens 或 Chat 的 prompt_tokens）。
	InputTokens *int `json:"input_tokens,omitempty"`
	// OutputTokens 是输出 token 数（Responses 的 output_tokens 或 Chat 的 completion_tokens）。
	OutputTokens *int `json:"output_tokens,omitempty"`
}

// consoleHistoryResponse 是 `GET /console/api/responses` 的响应体。
type consoleHistoryResponse struct {
	// Object 固定 "list"，与原版同字段（§18.3）；OpenAI 风格客户端按它判断这是列表。
	Object string `json:"object"`
	// Data 是当前页的记录。
	Data []consoleHistoryItem `json:"data"`
	// NextCursor 是下一页游标；为空表示没有更多。
	//
	// 始终输出该键（空串而不是省略）：原版给的是整数 offset，客户端普遍先看"键在不在"
	// 再决定要不要继续翻页，键消失会被当成"接口不支持分页"。
	//
	// 与原版的差异（有意保留）：原版是整数 offset，我们是留档库给的不透明游标。
	// 字段名一致、客户端只需回传，语义等价。
	NextCursor string `json:"next_cursor"`
}

// requestHistoryPoint 是请求分布图上的一个 5 分钟桶。
type requestHistoryPoint struct {
	// Bucket 是桶起点（RFC3339）。
	Bucket string `json:"bucket"`
	// Count 是该桶内的请求数；空桶为 0。
	Count int `json:"count"`
}

// requestHistoryResponse 是 `GET /console/api/request-history` 的响应体。
type requestHistoryResponse struct {
	// Data 按时间升序排列，固定 12 个桶。
	Data []requestHistoryPoint `json:"data"`
}

// consoleRequestItem 是最近请求摘要的一条记录。
//
// 这是"所有协议"的轻量审计视图：只含状态、模型、token 与耗时，
// 不含提示词和响应正文，因此 Chat Completions 也能安全展示。
type consoleRequestItem struct {
	// ID 是请求 trace id（响应头 X-Request-Id 同值）。
	ID string `json:"id"`
	// API 是协议族：chat / responses / anthropic。
	API string `json:"api" openapi:"enum=chat|responses|anthropic"`
	// Model 是客户端请求解析后的模型名。
	Model string `json:"model"`
	// Status 是返回给客户端的 HTTP 状态码。
	Status int `json:"status"`
	// CreatedAt 是请求开始时间（RFC3339，UTC）。
	CreatedAt time.Time `json:"created_at"`
	// LatencyMS 是端到端耗时（毫秒）。
	LatencyMS int64 `json:"latency_ms"`
	// PromptTokens 是上游报告的输入 token 数。
	PromptTokens int `json:"prompt_tokens"`
	// CompletionTokens 是上游报告的输出 token 数。
	CompletionTokens int `json:"completion_tokens"`
	// TotalTokens 是输入 + 输出 token 数，便于前端直接展示。
	TotalTokens int `json:"total_tokens"`
	// Error 是失败摘要；成功时为空串（保留键，前端无需判空分支）。
	Error string `json:"error"`
	// ResponseID 是关联的响应留档主键；空串表示没有可查看的响应正文。
	ResponseID string `json:"response_id"`
}

// consoleRequestsResponse 是 `GET /console/api/requests` 的响应体。
type consoleRequestsResponse struct {
	// Data 按时间倒序排列。
	Data []consoleRequestItem `json:"data"`
}

// modelUsageItem 是模型用量排行的一条记录。
type modelUsageItem struct {
	// Model 是规范化模型名。
	Model string `json:"model"`
	// Count 是请求数。
	Count int `json:"count"`
	// PromptTokens 是输入 token 总数。
	PromptTokens int `json:"prompt_tokens"`
	// CompletionTokens 是输出 token 总数。
	CompletionTokens int `json:"completion_tokens"`
}

// modelUsageResponse 是 `GET /console/api/model-usage` 的响应体。
type modelUsageResponse struct {
	// Data 是模型用量列表。
	Data []modelUsageItem `json:"data"`
}

// handleConsoleAliases 处理 `GET/PUT /console/api/aliases`。
//
// GET 返回 `{"aliases":{alias:target},"supported":[canonical...]}`；
// PUT 整体替换别名表并返回替换后的同一形状（§18.3）。
// 整体替换而非逐条 CRUD：前端是一张可增删行的表格，一次提交要么全生效要么全不生效，
// 逐条提交会在中途失败时留下"删了一半"的表，用户无法判断最终状态。
func (s *Server) handleConsoleAliases(w http.ResponseWriter, r *http.Request) {
	if s.opts.Catalog == nil {
		s.writeError(w, http.StatusServiceUnavailable, "catalog_unavailable", "模型目录未初始化")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.aliasEnvelope())
	case http.MethodPut:
		s.replaceAliases(w, r)
	default:
		// 与原版一致：方法不匹配也归到 404 not_found（§18.3）。理由是全站只有这一处
		// 会自己写 405，若这里保留 405 而其它端点回 404，客户端就得处理两种"端点不可用"。
		w.Header().Set("Allow", "GET, PUT")
		s.writeError(w, http.StatusNotFound, "not_found", "接口不存在")
	}
}

// replaceAliases 校验并整体替换别名表。
func (s *Server) replaceAliases(w http.ResponseWriter, r *http.Request) {
	writable, ok := s.opts.Catalog.(AliasStore)
	if !ok {
		s.writeError(w, http.StatusServiceUnavailable, "alias_store_unavailable", "模型目录不支持写入别名")
		return
	}

	req, ok := s.readAliasRequest(w, r)
	if !ok {
		return
	}
	desired, ok := s.normalizeAliasTargets(w, req.Aliases)
	if !ok {
		return
	}
	if len(desired) > maxAliasEntries {
		s.writeError(w, http.StatusBadRequest, "too_many_aliases",
			fmt.Sprintf("别名条数 %d 超过上限 %d", len(desired), maxAliasEntries))
		return
	}

	current := s.opts.Catalog.Aliases()
	// 先删后加：若要保留的别名恰好是"换了目标"的旧键，先删再写可避免中间态出现
	// "同一个 key 同时出现在两份列表"的歧义（SetAlias 本身是覆盖语义，这里只为顺序清晰）。
	if !s.deleteStaleAliases(w, writable, current, desired) {
		return
	}
	if !s.writeDesiredAliases(w, writable, current, desired) {
		return
	}

	writeJSON(w, http.StatusOK, s.aliasEnvelope())
}

// readAliasRequest 读取并解析别名替换载荷。
//
// readAliasRequest 读取并解析别名替换载荷（大小上限见 maxAliasBodyBytes）。
func (s *Server) readAliasRequest(w http.ResponseWriter, r *http.Request) (consoleAliasesRequest, bool) {
	var req consoleAliasesRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAliasBodyBytes))
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_body", "读取请求体失败："+err.Error())
		return req, false
	}
	if err := json.Unmarshal(body, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_json", "请求体不是合法 JSON："+err.Error())
		return req, false
	}
	return req, true
}

// normalizeAliasTargets 逐条校验入参并归一化键（小写、去空白）。
//
// 四种拒绝都用 invalid_target + param=aliases：原版只给这一个码（§18.3），
// 具体原因写在 message 里。客户端按 param 高亮输入框，按码决定"能不能重试"，
// 码越少越好判断。
func (s *Server) normalizeAliasTargets(w http.ResponseWriter, raw map[string]string) (map[string]string, bool) {
	desired := make(map[string]string, len(raw))
	for alias, target := range raw {
		key, trimmed := normalizeAliasPair(alias, target)
		if key == "" || trimmed == "" {
			s.writeErrorParam(w, http.StatusBadRequest, "invalid_target", "aliases", "别名与目标模型都不能为空")
			return nil, false
		}
		if len(key) > maxAliasKeyLen || utf8.RuneCountInString(key) != len(key) {
			s.writeErrorParam(w, http.StatusBadRequest, "invalid_target", "aliases",
				fmt.Sprintf("别名 %q 只能用 ASCII 且不超过 %d 字节", alias, maxAliasKeyLen))
			return nil, false
		}
		// 别名与 canonical ID 同名会让"别名优先"变成不可见行为：客户端以为在用模型，
		// 实际被重定向到另一个模型，排查时几乎不可能想到。直接拒绝。
		if !s.aliasTargetIsDistinct(key, trimmed) {
			s.writeErrorParam(w, http.StatusBadRequest, "invalid_target", "aliases",
				fmt.Sprintf("别名 %q 的目标 %q 无效：目标必须是目录内的模型，且不能与别名自身同名", alias, target))
			return nil, false
		}
		desired[key] = trimmed
	}
	return desired, true
}

// normalizeAliasPair 归一化一条别名的键与目标值（键小写，两者都去首尾空白）。
func normalizeAliasPair(alias, target string) (string, string) {
	return strings.ToLower(strings.TrimSpace(alias)), strings.TrimSpace(target)
}

// aliasTargetIsDistinct 判断目标是否为目录内模型、且不与别名自身同名。
func (s *Server) aliasTargetIsDistinct(key, target string) bool {
	m, err := s.opts.Catalog.Resolve(target)
	return err == nil && !strings.EqualFold(m.ID, key)
}

// deleteStaleAliases 删除当前表里已不在目标集合中的别名（按字典序，便于日志复现）。
func (s *Server) deleteStaleAliases(w http.ResponseWriter, writable AliasStore, current, desired map[string]string) bool {
	removed := make([]string, 0, len(current))
	for key := range current {
		if _, keep := desired[key]; !keep {
			removed = append(removed, key)
		}
	}
	sort.Strings(removed)
	for _, key := range removed {
		if _, err := writable.DeleteAlias(key); err != nil {
			s.writeError(w, http.StatusInternalServerError, "alias_write_failed",
				fmt.Sprintf("删除别名 %q 失败：%s", key, err.Error()))
			return false
		}
	}
	return true
}

// writeDesiredAliases 写入目标表里新增或换过目标的别名（同目标跳过，减少无谓落库）。
func (s *Server) writeDesiredAliases(w http.ResponseWriter, writable AliasStore, current, desired map[string]string) bool {
	keys := make([]string, 0, len(desired))
	for key := range desired {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if current[key] == desired[key] {
			continue
		}
		if err := writable.SetAlias(key, desired[key]); err != nil {
			s.writeError(w, http.StatusBadRequest, "alias_write_failed",
				fmt.Sprintf("写入别名 %q 失败：%s", key, err.Error()))
			return false
		}
	}
	return true
}

// handleConsoleResponses 处理 `GET /console/api/responses?limit=&cursor=`。
func (s *Server) handleConsoleResponses(w http.ResponseWriter, r *http.Request) {
	if s.opts.ConsoleData == nil {
		s.writeError(w, http.StatusServiceUnavailable, "history_unavailable", "留档库未启用，无法列出历史")
		return
	}
	limit, err := parsePositiveInt(r.URL.Query().Get("limit"), 20)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_limit", "limit 必须是正整数")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	var (
		rows []contract.StoredResponse
		next string
	)
	if query != "" {
		rows, err = s.opts.ConsoleData.SearchResponses(limit, query)
	} else {
		rows, next, err = s.opts.ConsoleData.ListResponses(limit, strings.TrimSpace(r.URL.Query().Get("cursor")))
	}
	if err != nil {
		// 游标坏是客户端参数错（400）；读库失败才是 500。两者混在一起会让
		// 调用方要么重试无望的坏游标，要么把服务端故障当成自己的请求问题。
		// 500 的错误文案不透 err.Error()——里面可能带表名、SQL 片段或文件路径。
		if errors.Is(err, contract.ErrInvalidCursor) {
			s.writeError(w, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
		} else {
			s.writeError(w, http.StatusInternalServerError, "list_failed", "读取留档失败")
		}
		return
	}
	items := make([]consoleHistoryItem, 0, len(rows))
	for _, row := range rows {
		usage := extractResponseUsage(row.ResponseJSON)
		item := consoleHistoryItem{
			ID:               row.ID,
			Model:            row.Model,
			Status:           "completed",
			CreatedAt:        row.CreatedAt.UTC(),
			ParentResponseID: row.PreviousResponseID,
			TotalTokens:      usage.total,
			InputTokens:      usage.input,
			OutputTokens:     usage.output,
		}
		if retention := s.opts.Config.ResponseRetention; retention > 0 {
			item.ExpiresAt = row.CreatedAt.Add(retention).UTC()
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, consoleHistoryResponse{Object: "list", Data: items, NextCursor: next})
}

// handleConsoleRequests 处理 `GET /console/api/requests?limit=`。
//
// 与响应归档不同，这里返回**全部协议**的请求摘要：Chat 对话不会进 responses 表，
// 但每次转发都会落一条 requests 记录，"最近请求"必须读它才不会永远停在旧 Responses。
func (s *Server) handleConsoleRequests(w http.ResponseWriter, r *http.Request) {
	if s.opts.ConsoleData == nil {
		s.writeError(w, http.StatusServiceUnavailable, "history_unavailable", "留档库未启用，无法列出请求")
		return
	}
	limit, err := parsePositiveInt(r.URL.Query().Get("limit"), 20)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_limit", "limit 必须是正整数")
		return
	}
	rows, err := s.opts.ConsoleData.RequestHistory(limit)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "list_failed", "读取请求摘要失败")
		return
	}
	out := make([]consoleRequestItem, 0, len(rows))
	for _, row := range rows {
		out = append(out, consoleRequestItem{
			ID:               row.ID,
			API:              row.API,
			Model:            row.Model,
			Status:           row.Status,
			CreatedAt:        row.TS.UTC(),
			LatencyMS:        row.LatencyMS,
			PromptTokens:     row.PromptTokens,
			CompletionTokens: row.CompletionTokens,
			TotalTokens:      row.PromptTokens + row.CompletionTokens,
			Error:            row.Error,
			ResponseID:       row.ResponseID,
		})
	}
	writeJSON(w, http.StatusOK, consoleRequestsResponse{Data: out})
}

// handleConsoleDeleteRequest 处理 `DELETE /console/api/requests/{id}`。
//
// 一条历史记录在控制台是一个整体：删除时同时清掉响应正文，避免刷新后
// 摘要还挂着一条已经打不开的详情。
func (s *Server) handleConsoleDeleteRequest(w http.ResponseWriter, r *http.Request) {
	if s.opts.ConsoleData == nil {
		s.writeError(w, http.StatusServiceUnavailable, "history_unavailable", "留档库未启用，无法删除请求")
		return
	}
	id := r.PathValue("id")
	ok, err := s.opts.ConsoleData.DeleteRequest(id)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "delete_failed", "删除请求失败")
		return
	}
	if !ok {
		s.writeError(w, http.StatusNotFound, "request_not_found", "请求记录不存在："+id)
		return
	}
	writeJSON(w, http.StatusOK, deleteResponse{ID: id, Object: "response.deleted", Deleted: true})
}

// responseUsage 是留档响应里可用于列表展示的 token 统计。
type responseUsage struct {
	total  *int
	input  *int
	output *int
}

// extractResponseUsage 从留档响应 JSON 的 usage 字段提取总/输入/输出 token 数。
//
// 兼容 Responses API（input_tokens/output_tokens）与 Chat Completions
// （prompt_tokens/completion_tokens）：历史记录可能由两种端点写入。
func extractResponseUsage(raw string) responseUsage {
	if len(raw) == 0 {
		return responseUsage{}
	}
	var payload struct {
		Usage *struct {
			TotalTokens      int `json:"total_tokens"`
			InputTokens      int `json:"input_tokens"`
			OutputTokens     int `json:"output_tokens"`
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil || payload.Usage == nil {
		return responseUsage{}
	}
	input := payload.Usage.InputTokens
	if input <= 0 {
		input = payload.Usage.PromptTokens
	}
	output := payload.Usage.OutputTokens
	if output <= 0 {
		output = payload.Usage.CompletionTokens
	}
	total := payload.Usage.TotalTokens
	if total <= 0 {
		total = input + output
	}

	out := responseUsage{}
	if total > 0 {
		out.total = &total
	}
	if input > 0 {
		out.input = &input
	}
	if output > 0 {
		out.output = &output
	}
	return out
}

// handleConsoleModelUsage 处理 `GET /console/api/model-usage`。
//
// 返回 `data[]{model,count,prompt_tokens,completion_tokens}`：前端只用 model/count 画条，
// token 列一并给出，便于"用量高但请求少"这类异常一眼可见。
func (s *Server) handleConsoleModelUsage(w http.ResponseWriter, r *http.Request) {
	if s.opts.ConsoleData == nil {
		s.writeError(w, http.StatusServiceUnavailable, "usage_unavailable", "留档库未启用，无法统计用量")
		return
	}
	rows, err := s.opts.ConsoleData.ModelUsage()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "usage_failed", "统计用量失败")
		return
	}
	out := make([]modelUsageItem, 0, len(rows))
	for _, row := range rows {
		out = append(out, modelUsageItem{
			Model:            row.Model,
			Count:            row.Requests,
			PromptTokens:     row.PromptTokens,
			CompletionTokens: row.CompletionTokens,
		})
	}
	writeJSON(w, http.StatusOK, modelUsageResponse{Data: out})
}

// handleConsoleRequestHistory 处理 `GET /console/api/request-history`。
//
// 把请求记录聚合成近 1 小时的 5 分钟桶（共 12 个，按时间升序，空桶补 0）。
// 空桶必须补：前端按数组顺序画柱状图并取首尾做时间轴，缺桶会让时间轴错位。
func (s *Server) handleConsoleRequestHistory(w http.ResponseWriter, r *http.Request) {
	if s.opts.ConsoleData == nil {
		s.writeError(w, http.StatusServiceUnavailable, "history_unavailable", "留档库未启用，无法统计请求分布")
		return
	}
	now := time.Now
	if s.opts.Now != nil {
		now = s.opts.Now
	}
	// 上限取 MaxPageSize 附近即可：1 小时最多也就这么多条有意义的分桶输入，
	// 再多的旧记录会被时间窗过滤掉，多读只是浪费。
	rows, err := s.opts.ConsoleData.RequestHistory(1000)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "history_failed", "统计请求分布失败")
		return
	}

	end := now().UTC().Truncate(historyBucket)
	start := end.Add(-historyWindow + historyBucket)
	counts := make(map[int64]int, int(historyWindow/historyBucket))
	for _, row := range rows {
		ts := row.TS.UTC()
		if ts.Before(start) || ts.After(end.Add(historyBucket)) {
			continue
		}
		slot := ts.Truncate(historyBucket).Unix()
		counts[slot]++
	}

	out := make([]requestHistoryPoint, 0, int(historyWindow/historyBucket))
	for slot := start; !slot.After(end); slot = slot.Add(historyBucket) {
		out = append(out, requestHistoryPoint{
			Bucket: slot.Format(time.RFC3339),
			Count:  counts[slot.Unix()],
		})
	}
	writeJSON(w, http.StatusOK, requestHistoryResponse{Data: out})
}

// parsePositiveInt 解析可选的整数查询参数；空串返回默认值。
func parsePositiveInt(raw string, fallback int) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, errors.New("必须是正整数")
	}
	return n, nil
}

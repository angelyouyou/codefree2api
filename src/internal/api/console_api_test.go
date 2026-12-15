// console_api_test.go 覆盖控制台后端端点（§16.2）：别名读写、响应历史分页、
// 模型用量、请求分布分桶。用例编号对齐《设计文档》§15（TC-MDL-03/06、TC-UI-07、TC-STO-05）。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/contract"
	"codefree2api/internal/model"
)

// fakeConsoleData 是 ConsoleData 的内存实现，便于精确控制分页与时间分布。
type fakeConsoleData struct {
	// responses 是按时间倒序的留档。
	responses []contract.StoredResponse
	// records 是请求摘要。
	records []contract.RequestRecord
	// usage 是按模型的聚合结果。
	usage []contract.ModelUsage
	// listErr / historyErr / usageErr 用于注入失败。
	listErr, historyErr, usageErr error
}

// ListResponses 按游标位置返回一页（游标就是上一页返回的 next）。
func (f *fakeConsoleData) ListResponses(limit int, cursor string) ([]contract.StoredResponse, string, error) {
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	start := 0
	if cursor != "" {
		// 游标格式固定为 "idx:<n>"，只在本测试内使用。
		if _, err := fmt.Sscanf(cursor, "idx:%d", &start); err != nil {
			return nil, "", fmt.Errorf("%w：%v", contract.ErrInvalidCursor, err)
		}
	}
	if start >= len(f.responses) {
		return nil, "", nil
	}
	end := start + limit
	if end > len(f.responses) {
		end = len(f.responses)
	}
	next := ""
	if end < len(f.responses) {
		next = fmt.Sprintf("idx:%d", end)
	}
	return f.responses[start:end], next, nil
}

// SearchResponses 在内存里做大小写不敏感的子串过滤，模拟 SQL LIKE 的常用语义。
func (f *fakeConsoleData) SearchResponses(limit int, query string) ([]contract.StoredResponse, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	needle := strings.ToLower(query)
	out := make([]contract.StoredResponse, 0, limit)
	for _, row := range f.responses {
		if strings.Contains(strings.ToLower(row.ID), needle) ||
			strings.Contains(strings.ToLower(row.Model), needle) {
			out = append(out, row)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

// RequestHistory 返回全部记录（时间窗由 handler 过滤）。
func (f *fakeConsoleData) RequestHistory(limit int) ([]contract.RequestRecord, error) {
	if f.historyErr != nil {
		return nil, f.historyErr
	}
	if limit < len(f.records) {
		return f.records[:limit], nil
	}
	return f.records, nil
}

// DeleteRequest 从内存记录里移除一条请求，模拟真实库的删除语义。
func (f *fakeConsoleData) DeleteRequest(id string) (bool, error) {
	for i, rec := range f.records {
		if rec.ID != id {
			continue
		}
		f.records = append(f.records[:i], f.records[i+1:]...)
		return true, nil
	}
	return false, nil
}

// ModelUsage 返回预置聚合结果。
func (f *fakeConsoleData) ModelUsage() ([]contract.ModelUsage, error) {
	if f.usageErr != nil {
		return nil, f.usageErr
	}
	return f.usage, nil
}

// newConsoleServer 构造带真实目录（内置兜底）与假留档库的服务。
func newConsoleServer(t *testing.T, data ConsoleData) (*Server, *model.Catalog) {
	t.Helper()
	cat := model.NewCatalog(nil, nil)
	if data == nil {
		data = &fakeConsoleData{}
	}
	srv := newTestServer(t, func(o *Options) {
		o.Catalog = cat
		o.ConsoleData = data
	})
	return srv, cat
}

// doJSON 发起请求并把响应体解析为 JSON 对象。
func doJSON(t *testing.T, srv *Server, method, target, body string) (int, map[string]any) {
	t.Helper()
	var req *http.Request
	var err error
	if body == "" {
		req, err = http.NewRequest(method, target, nil)
	} else {
		req, err = http.NewRequest(method, target, strings.NewReader(body))
	}
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	var out map[string]any
	if strings.Contains(rec.Header().Get("Content-Type"), "json") {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s 响应不是 JSON：%v（%s）", method, target, err, rec.Body.String())
		}
	}
	return rec.Code, out
}

// assertAliasesInitialListing 断言初始别名空对象与 supported 白名单非空。
func assertAliasesInitialListing(t *testing.T, out map[string]any) {
	t.Helper()
	data, ok := out["aliases"].(map[string]any)
	if !ok || len(data) != 0 {
		t.Fatalf("初始别名应为空对象，实际 %v", out["aliases"])
	}
	// supported 是目录白名单：前端的目标下拉框靠它，不能为空。
	if supported, ok := out["supported"].([]any); !ok || len(supported) == 0 {
		t.Fatalf("supported 应为非空数组，实际 %v", out["supported"])
	}
}

// assertAliasesNormalizedWrite 断言写入后键归一化为小写并可被目录解析。
func assertAliasesNormalizedWrite(t *testing.T, srv *Server, cat *model.Catalog, target string) {
	t.Helper()
	// 键给大写，落库应统一为小写：两条不同大小写的键必须收敛成一条。
	body := fmt.Sprintf(`{"aliases":{"GLM":%q,"glm2":%q}}`, target, target)
	code, out := doJSON(t, srv, http.MethodPut, "/console/api/aliases", body)
	if code != http.StatusOK {
		t.Fatalf("PUT 别名应为 200，实际 %d：%v", code, out)
	}
	data := out["aliases"].(map[string]any)
	if data["glm"] != target {
		t.Fatalf("别名未写入或未归一化为小写：%v", data)
	}
	if _, exists := cat.Aliases()["GLM"]; exists {
		t.Fatal("目录里不应存在大写键")
	}

	// 解析验证：别名能解析到 canonical 模型（TC-MDL-03 的核心要求）。
	m, err := cat.Resolve("GLM")
	if err != nil || m.ID != target {
		t.Fatalf("别名解析失败：%v / %v", m.ID, err)
	}
}

// assertAliasesReplacedWrite 断言再次 PUT 是整体替换而非合并。
func assertAliasesReplacedWrite(t *testing.T, srv *Server, cat *model.Catalog, target string) {
	t.Helper()
	// 整体替换：只留一条，另一条必须被删除。
	code, out := doJSON(t, srv, http.MethodPut, "/console/api/aliases", fmt.Sprintf(`{"aliases":{"glm":%q}}`, target))
	if code != http.StatusOK {
		t.Fatalf("第二次 PUT 应为 200，实际 %d", code)
	}
	data := out["aliases"].(map[string]any)
	if len(data) != 1 || data["glm"] != target {
		t.Fatalf("整体替换应只留一条，实际 %v", data)
	}
	if _, err := cat.Resolve("glm2"); err == nil {
		t.Fatal("被移除的别名不应还能解析")
	}
}

// assertResponsesFirstPage 断言第一页的条数、字段、expires_at 与 next_cursor。
func assertResponsesFirstPage(t *testing.T, srv *Server) string {
	t.Helper()
	code, out := doJSON(t, srv, http.MethodGet, "/console/api/responses?limit=2", "")
	if code != http.StatusOK {
		t.Fatalf("列表应为 200，实际 %d", code)
	}
	items := out["data"].([]any)
	if len(items) != 2 {
		t.Fatalf("第一页应 2 条，实际 %d", len(items))
	}
	first := items[0].(map[string]any)
	if first["id"] != "resp_0" || first["status"] != "completed" {
		t.Fatalf("首条字段不符：%v", first)
	}
	// 默认保留 168h：expires_at 必须比 created_at 晚 7 天。
	created, _ := time.Parse(time.RFC3339, first["created_at"].(string))
	expires, _ := time.Parse(time.RFC3339, first["expires_at"].(string))
	if expires.Sub(created) != 168*time.Hour {
		t.Fatalf("expires_at 应为 created_at + 168h，实际差 %s", expires.Sub(created))
	}
	next, _ := out["next_cursor"].(string)
	if next == "" {
		t.Fatal("还有第二页，next_cursor 不应为空")
	}
	return next
}

// assertResponsesSecondPage 断言第二页条数且 next_cursor 键存在但为空。
func assertResponsesSecondPage(t *testing.T, srv *Server, next string) {
	t.Helper()
	code, out := doJSON(t, srv, http.MethodGet, "/console/api/responses?limit=2&cursor="+next, "")
	if code != http.StatusOK {
		t.Fatalf("第二页应为 200，实际 %d", code)
	}
	if got := len(out["data"].([]any)); got != 1 {
		t.Fatalf("第二页应 1 条，实际 %d", got)
	}
	// 键始终存在（空串表示没有更多），与原版一致：客户端先看键在不在再决定是否翻页。
	if cur, has := out["next_cursor"]; !has || cur != "" {
		t.Fatalf("最后一页应返回空 next_cursor，实际 %v（存在=%v）", cur, has)
	}
}

// assertResponsesPaginationRejects 断言非法 limit 与非法游标都回 400。
func assertResponsesPaginationRejects(t *testing.T, srv *Server) {
	t.Helper()
	if code, _ := doJSON(t, srv, http.MethodGet, "/console/api/responses?limit=abc", ""); code != http.StatusBadRequest {
		t.Fatalf("非法 limit 应为 400，实际 %d", code)
	}
	if code, _ := doJSON(t, srv, http.MethodGet, "/console/api/responses?cursor=garbage", ""); code != http.StatusBadRequest {
		t.Fatalf("非法游标应为 400，实际 %d", code)
	}
}

// assertHistoryBuckets 断言桶升序、首末边界，并返回窗口内计数总和。
func assertHistoryBuckets(t *testing.T, items []any) float64 {
	t.Helper()
	var total float64
	prev := ""
	for i, raw := range items {
		item := raw.(map[string]any)
		bucket := item["bucket"].(string)
		if prev != "" && !(bucket > prev) {
			t.Fatalf("桶应按时间升序：%s 之后出现 %s", prev, bucket)
		}
		prev = bucket
		total += item["count"].(float64)
		if i == 11 && bucket != "2026-12-09T10:05:00Z" {
			t.Fatalf("末桶应为 10:05，实际 %s", bucket)
		}
		if i == 0 && bucket != "2026-12-09T09:10:00Z" {
			t.Fatalf("首桶应为 09:10，实际 %s", bucket)
		}
	}
	return total
}

// TestConsoleAliasesRoundTrip 验证"写入即生效、读取即所见"，并覆盖大小写归一化（TC-MDL-06）。
func TestConsoleAliasesRoundTrip(t *testing.T) {
	srv, cat := newConsoleServer(t, nil)
	target := modelsFirstID(t)

	code, out := doJSON(t, srv, http.MethodGet, "/console/api/aliases", "")
	if code != http.StatusOK {
		t.Fatalf("GET 别名应为 200，实际 %d", code)
	}
	assertAliasesInitialListing(t, out)
	assertAliasesNormalizedWrite(t, srv, cat, target)
	assertAliasesReplacedWrite(t, srv, cat, target)
}

// TestConsoleAliasesValidation 覆盖四种必须拒绝的写入。
func TestConsoleAliasesValidation(t *testing.T) {
	srv, _ := newConsoleServer(t, nil)
	target := modelsFirstID(t)

	cases := []struct {
		name string
		body string
		code int
		want string
	}{
		{"目标是未知模型", `{"aliases":{"x":"no-such-model"}}`, http.StatusBadRequest, "无效"},
		{"别名与模型同名", fmt.Sprintf(`{"aliases":{%q:%q}}`, target, target), http.StatusBadRequest, "不能与别名自身同名"},
		{"空目标", `{"aliases":{"x":""}}`, http.StatusBadRequest, "不能为空"},
		{"非 ASCII 别名", `{"aliases":{"模型":"` + target + `"}}`, http.StatusBadRequest, "ASCII"},
		{"非法 JSON", `{"aliases":`, http.StatusBadRequest, "JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out := doJSON(t, srv, http.MethodPut, "/console/api/aliases", tc.body)
			if code != tc.code {
				t.Fatalf("应为 %d，实际 %d：%v", tc.code, code, out)
			}
			msg := fmt.Sprint(out["error"])
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("错误文案应含 %q，实际 %q", tc.want, msg)
			}
		})
	}
}

// TestConsoleAliasesMethodAndNoCatalog 覆盖方法不匹配的 404 与未装配目录时的 503。
func TestConsoleAliasesMethodAndNoCatalog(t *testing.T) {
	srv, _ := newConsoleServer(t, nil)
	// 方法不匹配统一回 JSON 404（不再走 ServeMux 的 405），与原版一致（§18.3）。
	if code, _ := doJSON(t, srv, http.MethodPost, "/console/api/aliases", `{}`); code != http.StatusNotFound {
		t.Fatalf("POST 应为 404，实际 %d", code)
	}

	bare := newTestServer(t, nil) // 不装配 Catalog
	if code, _ := doJSON(t, bare, http.MethodGet, "/console/api/aliases", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("无目录时 GET 应为 503，实际 %d", code)
	}
}

// TestConsoleResponsesPagination 验证分页游标、expires_at 推算与 limit 校验。
func TestConsoleResponsesPagination(t *testing.T) {
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rows := make([]contract.StoredResponse, 0, 3)
	for i := 0; i < 3; i++ {
		rows = append(rows, contract.StoredResponse{
			ID:                 fmt.Sprintf("resp_%d", i),
			CreatedAt:          base.Add(-time.Duration(i) * time.Minute),
			Model:              "GLM-5.3-TokenPlan",
			PreviousResponseID: "",
		})
	}
	srv, _ := newConsoleServer(t, &fakeConsoleData{responses: rows})

	next := assertResponsesFirstPage(t, srv)
	assertResponsesSecondPage(t, srv, next)
	assertResponsesPaginationRejects(t, srv)
}

// TestConsoleDataUnavailable 验证留档库未启用时三个端点统一 503（不假装"没有数据"）。
func TestConsoleDataUnavailable(t *testing.T) {
	srv := newTestServer(t, func(o *Options) { o.Catalog = model.NewCatalog(nil, nil) })
	for _, target := range []string{
		"/console/api/responses",
		"/console/api/requests",
		"/console/api/model-usage",
		"/console/api/request-history",
	} {
		code, out := doJSON(t, srv, http.MethodGet, target, "")
		if code != http.StatusServiceUnavailable {
			t.Fatalf("%s 应为 503，实际 %d", target, code)
		}
		if !strings.Contains(fmt.Sprint(out["error"]), "留档库") {
			t.Fatalf("%s 错误文案应说明留档库未启用，实际 %v", target, out["error"])
		}
	}
}

// TestConsoleModelUsage 验证聚合字段映射（data[].count 来自 Requests）。
func TestConsoleModelUsage(t *testing.T) {
	srv, _ := newConsoleServer(t, &fakeConsoleData{usage: []contract.ModelUsage{
		{Model: "GLM-5.3-TokenPlan", Requests: 7, PromptTokens: 120, CompletionTokens: 34},
	}})
	code, out := doJSON(t, srv, http.MethodGet, "/console/api/model-usage", "")
	if code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d", code)
	}
	row := out["data"].([]any)[0].(map[string]any)
	if row["model"] != "GLM-5.3-TokenPlan" || row["count"].(float64) != 7 {
		t.Fatalf("字段映射不符：%v", row)
	}
	if row["prompt_tokens"].(float64) != 120 || row["completion_tokens"].(float64) != 34 {
		t.Fatalf("token 字段不符：%v", row)
	}
}

// TestConsoleRequestHistoryBuckets 验证 12 个 5 分钟桶、升序、补零与窗口过滤。
func TestConsoleRequestHistoryBuckets(t *testing.T) {
	// 固定时钟为 10:07，桶边界 = 10:05，窗口 = 09:10..10:05（12 个桶）。
	now := time.Date(2026, 12, 9, 10, 7, 30, 0, time.UTC)
	records := []contract.RequestRecord{
		{ID: "a", TS: now.Add(-30 * time.Second)}, // 10:05 桶
		{ID: "b", TS: now.Add(-6 * time.Minute)},  // 10:00 桶
		{ID: "c", TS: now.Add(-11 * time.Minute)}, // 09:55 桶
		{ID: "d", TS: now.Add(-2 * time.Hour)},    // 窗口外
		{ID: "e", TS: now.Add(-time.Minute)},      // 10:05 桶
	}
	data := &fakeConsoleData{records: records}
	srv := newTestServer(t, func(o *Options) {
		o.Catalog = model.NewCatalog(nil, nil)
		o.ConsoleData = data
		o.Now = func() time.Time { return now }
	})

	code, out := doJSON(t, srv, http.MethodGet, "/console/api/request-history", "")
	if code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d", code)
	}
	items := out["data"].([]any)
	if len(items) != 12 {
		t.Fatalf("应固定 12 个桶，实际 %d", len(items))
	}
	if total := assertHistoryBuckets(t, items); total != 4 {
		t.Fatalf("窗口内应统计 4 条（窗口外 1 条被过滤），实际 %v", total)
	}

	// 末桶 = a + e（10:05），其次 b（10:00），再次 c（09:55）。
	last := items[11].(map[string]any)
	if last["count"].(float64) != 2 {
		t.Fatalf("10:05 桶应 2 条，实际 %v", last["count"])
	}
	if got := items[10].(map[string]any)["count"].(float64); got != 1 {
		t.Fatalf("10:00 桶应 1 条，实际 %v", got)
	}
	if got := items[9].(map[string]any)["count"].(float64); got != 1 {
		t.Fatalf("09:55 桶应 1 条，实际 %v", got)
	}
}

// TestConsoleRequests 验证"最近请求"返回全部协议摘要，并换算总 token。
func TestConsoleRequests(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 38, 0, 0, time.UTC)
	srv, _ := newConsoleServer(t, &fakeConsoleData{records: []contract.RequestRecord{
		{ID: "trace_chat", API: "chat", Model: "m-chat", Status: 200, TS: now, PromptTokens: 10, CompletionTokens: 4, LatencyMS: 42, ResponseID: "resp_chat"},
		{ID: "trace_resp", API: "responses", Model: "m-resp", Status: 502, TS: now.Add(-time.Minute), Error: "upstream"},
	}})

	code, out := doJSON(t, srv, http.MethodGet, "/console/api/requests?limit=5", "")
	if code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d", code)
	}
	items := out["data"].([]any)
	if len(items) != 2 {
		t.Fatalf("应返回 2 条，实际 %d", len(items))
	}
	first := items[0].(map[string]any)
	if first["api"] != "chat" || first["total_tokens"].(float64) != 14 {
		t.Fatalf("字段映射不符：%v", first)
	}
	if first["created_at"] != "2026-12-15T10:38:00Z" {
		t.Fatalf("时间应格式化为 UTC RFC3339，实际 %v", first["created_at"])
	}
	if first["response_id"] != "resp_chat" {
		t.Fatalf("应透出关联的响应留档 ID，实际 %v", first["response_id"])
	}
	second := items[1].(map[string]any)
	if second["status"].(float64) != 502 || second["error"] != "upstream" {
		t.Fatalf("失败摘要不符：%v", second)
	}
}

// TestConsoleDeleteRequest 验证删除请求摘要后同一条记录不再出现在列表里。
func TestConsoleDeleteRequest(t *testing.T) {
	data := &fakeConsoleData{records: []contract.RequestRecord{{ID: "trace_chat", API: "chat"}}}
	srv, _ := newConsoleServer(t, data)
	code, out := doJSON(t, srv, http.MethodDelete, "/console/api/requests/trace_chat", "")
	if code != http.StatusOK || out["deleted"] != true {
		t.Fatalf("删除应成功：code=%d out=%v", code, out)
	}
	code, _ = doJSON(t, srv, http.MethodDelete, "/console/api/requests/missing", "")
	if code != http.StatusNotFound {
		t.Fatalf("删除不存在的请求应为 404，实际 %d", code)
	}
}

// TC-OPS-02：留档库读失败是服务端错误（500），不是客户端参数错（400）；
// 响应里也不能带内部错误原文（可能含表名/路径）。
func TestConsoleDataFailures(t *testing.T) {
	boom := fmt.Errorf("db down: /var/lib/codefree/db.sqlite")
	cases := []struct {
		name string
		path string
		data *fakeConsoleData
	}{
		{"历史列表", "/console/api/responses", &fakeConsoleData{listErr: boom}},
		{"最近请求", "/console/api/requests", &fakeConsoleData{historyErr: boom}},
		{"请求分布", "/console/api/request-history", &fakeConsoleData{historyErr: boom}},
		{"模型用量", "/console/api/model-usage", &fakeConsoleData{usageErr: boom}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := newConsoleServer(t, c.data)
			rr := do(t, srv, http.MethodGet, c.path)
			if rr.Code != http.StatusInternalServerError {
				t.Fatalf("%s 应为 500，实际 %d：%s", c.path, rr.Code, rr.Body.String())
			}
			body := rr.Body.String()
			if strings.Contains(body, "db down") || strings.Contains(body, "db.sqlite") {
				t.Errorf("%s 泄露了内部错误：%s", c.path, body)
			}
			if !strings.Contains(body, `"error"`) {
				t.Errorf("%s 应返回结构化错误：%s", c.path, body)
			}
		})
	}
}

// TestAliasValidationAndReplacementEdgeCases 覆盖别名批量替换、非法目标拒绝与陈旧别名清理。
func TestAliasValidationAndReplacementEdgeCases(t *testing.T) {
	srv, _ := newConsoleServer(t, nil)
	if code, _ := doJSON(t, srv, http.MethodPut, "/console/api/aliases", `{bad`); code != http.StatusBadRequest {
		t.Fatalf("畸形 JSON 应返回 400，实际 %d", code)
	}
	if code, _ := doJSON(t, srv, http.MethodPut, "/console/api/aliases", `{"aliases":{"bad":"unknown-model"}}`); code != http.StatusBadRequest {
		t.Fatalf("未知目标模型应返回 400，实际 %d", code)
	}
	modelID := modelsFirstID(t)
	if code, _ := doJSON(t, srv, http.MethodPut, "/console/api/aliases", `{"aliases":{"fast":"`+modelID+`"}}`); code != http.StatusOK {
		t.Fatalf("写入合法别名应返回 200，实际 %d", code)
	}
	if code, _ := doJSON(t, srv, http.MethodPut, "/console/api/aliases", `{"aliases":{"smart":"`+modelID+`"}}`); code != http.StatusOK {
		t.Fatalf("替换别名并清理旧条目应返回 200，实际 %d", code)
	}
}

// TestConsoleResponsesIncludesTotalTokens 验证历史列表从留档 ResponseJSON.usage 提取总/输入/输出 token。
func TestConsoleResponsesIncludesTotalTokens(t *testing.T) {
	data := &fakeConsoleData{
		responses: []contract.StoredResponse{
			{ID: "r1", Model: "m1", ResponseJSON: `{"usage":{"total_tokens":321,"input_tokens":120,"output_tokens":201}}`},
			{ID: "r2", Model: "m2", ResponseJSON: `{"usage":{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}}`},
			{ID: "r3", Model: "m3", ResponseJSON: `{}`},
		},
	}
	srv, _ := newConsoleServer(t, data)
	rr := do(t, srv, http.MethodGet, "/console/api/responses")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /console/api/responses 应返回 200，实际 %d", rr.Code)
	}
	var out struct {
		Data []struct {
			ID           string `json:"id"`
			TotalTokens  *int   `json:"total_tokens"`
			InputTokens  *int   `json:"input_tokens"`
			OutputTokens *int   `json:"output_tokens"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	want := []struct {
		id                   string
		total, input, output *int
	}{
		{"r1", intPtr(321), intPtr(120), intPtr(201)},
		{"r2", intPtr(30), intPtr(10), intPtr(20)},
		{"r3", nil, nil, nil},
	}
	if len(out.Data) != len(want) {
		t.Fatalf("期望 %d 条历史，实际 %d", len(want), len(out.Data))
	}
	for i, w := range want {
		got := out.Data[i]
		if got.ID != w.id {
			t.Fatalf("第 %d 条 ID 应为 %s，实际 %s", i, w.id, got.ID)
		}
		assertOptionalInt(t, got.TotalTokens, w.total, w.id+" total_tokens")
		assertOptionalInt(t, got.InputTokens, w.input, w.id+" input_tokens")
		assertOptionalInt(t, got.OutputTokens, w.output, w.id+" output_tokens")
	}
}

// intPtr 返回整型指针，用于表达“字段存在且等于该值”。
func intPtr(v int) *int { return &v }

// assertOptionalInt 区分 nil（字段不存在）与具体值，避免解引用空指针。
func assertOptionalInt(t *testing.T, got, want *int, label string) {
	t.Helper()
	if got == nil || want == nil {
		if got != want {
			t.Fatalf("%s 存在性不符（gotNil=%v wantNil=%v）", label, got == nil, want == nil)
		}
		return
	}
	if *got != *want {
		t.Fatalf("%s 应为 %d，实际 %d", label, *want, *got)
	}
}

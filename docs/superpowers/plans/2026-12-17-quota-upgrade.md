# 控制台额度等级升级 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Status:** ✅ 8 个任务全部完成并通过逐任务审查（2026-12-17），实现提交 `e95eb39..5fa4b16`；全分支最终审查进行中。各任务遗留的 Minor 项记录在 `.superpowers/sdd/progress.md`，留待最终审查处理。

**Goal:** 在控制台完成「确认 → 调上游升级 → 刷新额度 → 记录并展示历史」闭环，并在授权卡未授权/过期时提供跳转。

**Architecture:** `api` 只定义接口与 handler（不 import upstream/store）；`bootstrap.quotaBackend` 编排「上游调用 + SQLite 落库 + 缓存/轮询」，并把上游错误翻译成 api 自有错误类型；前端 `QuotaCard` 通过注入的回调发起升级并展示历史。

**Tech Stack:** Go 1.22+ / modernc.org/sqlite / net/http；React 19 + antd 6 + Orval 生成客户端 + vitest。

## Global Constraints

- `internal/api` 不得 import `internal/upstream` 或 `internal/store`（分层约束，见 `server.go:3`）。
- SQLite 用 `modernc.org/sqlite`，不引 CGO；迁移只追加新版本，不改已发布旧版本（`store/schema.go:6`）。
- 上游升级：`POST /api/aebackend/quota/v1/me/upgrade`，无请求体，带 Bearer，不带 chat 专属头。
- 控制台错误统一用 `Server.writeError`（`{"error":{"message","type","code"}}`）；前端 `customFetch` 从 `error.message` 取文案。
- UI 文案中英双语，`zh-CN`/`en-US` 同步；不新引第三方依赖。
- 每个任务结束必须 `go test` 或 `vitest` 通过后再提交。

---

### Task 1: 上游升级调用（internal/upstream）

**Files:**
- Modify: `src/internal/upstream/client.go`（`APIError` 增加 `Reason`，`failedResponse` 填充）
- Modify: `src/internal/upstream/quota.go`（新增升级路径/类型/方法，抽取 `toQuota`）
- Test: `src/internal/upstream/quota_test.go`

**Interfaces:**
- Produces:
  - `const QuotaUpgradePath = QuotaPath + "/upgrade"`
  - `type QuotaUpgrade struct { Status string; Quota *Quota }`
  - `type QuotaUpgradeError struct { Status int; Code, Reason, Message, RequestID string }`，方法 `Error() string`、`Unauthorized() bool`
  - `func (c *Client) UpgradeQuota(ctx context.Context) (*QuotaUpgrade, error)`
  - `func toQuota(p quotaPayload) *Quota`

- [x] **Step 1: 写失败测试**

在 `src/internal/upstream/quota_test.go` 末尾追加：

```go
func TestUpgradeQuotaSendsPostNoChatHeaders(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"APPLIED","quota":{"level":{"level":"L6","displayName":"L6"},
			"vip":false,"quotaStatus":"ACTIVE","statusReason":null,
			"fiveHour":{"status":"ACTIVE","used":0,"limit":1,"usagePercent":0,"warningPercent":70},
			"sevenDay":{"status":"ACTIVE","used":0,"limit":1,"usagePercent":0,"warningPercent":70},
			"quotaWorkTime":{"timeZone":"Asia/Shanghai","startTime":"08:30","endTime":"17:30"},
			"gradingPending":false,"canUpgrade":false,"nextLevel":null,"nextUpgradeAt":null}}`))
	})
	c := newClient(t, srv.URL, nil)

	up, err := c.UpgradeQuota(context.Background())
	if err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	got := (*seen)[0]
	if got.Method != http.MethodPost || got.Path != QuotaUpgradePath {
		t.Fatalf("请求 = %s %s，期望 POST %s", got.Method, got.Path, QuotaUpgradePath)
	}
	if got.Body != "" {
		t.Fatalf("升级不应带请求体，实际 %q", got.Body)
	}
	if want := "Bearer tok-abc"; got.Header.Get(HeaderAuthorization) != want {
		t.Fatalf("Authorization = %q，期望 %q", got.Header.Get(HeaderAuthorization), want)
	}
	for _, h := range []string{HeaderQuotaSchema, HeaderCodefreeClient, HeaderSubService} {
		if v := got.Header.Get(h); v != "" {
			t.Fatalf("%s = %q，升级端点不应发送 chat 专属头", h, v)
		}
	}
	if up.Status != "APPLIED" || up.Quota == nil || up.Quota.Level.Level != "L6" {
		t.Fatalf("解析结果 = %+v", up)
	}
}

func TestUpgradeQuotaPendingSync(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"PENDING_SYNC"}`))
	})
	up, err := newClient(t, srv.URL, nil).UpgradeQuota(context.Background())
	if err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	if up.Status != "PENDING_SYNC" || up.Quota != nil {
		t.Fatalf("解析结果 = %+v", up)
	}
}

func TestUpgradeQuotaConflict(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"code":"AI_QUOTA_UPGRADE_NOT_AVAILABLE","message":"当前不满足升级条件","reason":"LEVEL_NOT_USER_UPGRADABLE","requestId":"req-1"}`))
	})
	_, err := newClient(t, srv.URL, nil).UpgradeQuota(context.Background())
	var qe *QuotaUpgradeError
	if !errors.As(err, &qe) {
		t.Fatalf("错误 = %v，期望 *QuotaUpgradeError", err)
	}
	if qe.Status != 409 || qe.Code != "AI_QUOTA_UPGRADE_NOT_AVAILABLE" ||
		qe.Reason != "LEVEL_NOT_USER_UPGRADABLE" || qe.RequestID != "req-1" {
		t.Fatalf("错误字段 = %+v", qe)
	}
	if qe.Unauthorized() {
		t.Fatal("409 不应算鉴权错误")
	}
}

func TestUpgradeQuotaUnauthorized(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"unauthorized"}`))
	})
	_, err := newClient(t, srv.URL, nil).UpgradeQuota(context.Background())
	var qe *QuotaUpgradeError
	if !errors.As(err, &qe) || !qe.Unauthorized() {
		t.Fatalf("错误 = %v，期望鉴权类 QuotaUpgradeError", err)
	}
}
```

- [x] **Step 2: 运行测试确认失败**

Run: `cd src && go test ./internal/upstream -run TestUpgradeQuota -v`
Expected: FAIL（`UpgradeQuota` / `QuotaUpgradeError` 未定义）

- [x] **Step 3: 给 `APIError` 增加 `Reason` 并解析**

`client.go` 的 `APIError` 结构加字段：

```go
type APIError struct {
	Status    int
	Code      string
	Reason    string
	Message   string
	RequestID string // 本地生成的追踪 ID（X-Trace-Id），用于日志对账
	// UpstreamRequestID 是上游错误体里的 requestId（如 quota-…），缺失时为空。
	UpstreamRequestID string
}
```

`failedResponse` 里补一行：

```go
	apiErr := &APIError{
		Status:            resp.StatusCode,
		RequestID:         requestID,
		UpstreamRequestID: extractErrorRequestID(raw),
		Code:              extractErrorCode(raw),
		Reason:            extractErrorReason(raw),
		Message:           extractErrorMessage(raw),
	}
```

文件末尾追加：

```go
// extractErrorReason 从错误体里取上游的细分 reason（如 LEVEL_NOT_USER_UPGRADABLE）。
func extractErrorReason(raw []byte) string {
	var env struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return ""
	}
	return strings.TrimSpace(env.Reason)
}

// extractErrorRequestID 取上游错误体里的 requestId（缺失返回空串）。
func extractErrorRequestID(raw []byte) string {
	var env struct {
		RequestID string `json:"requestId"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return ""
	}
	return strings.TrimSpace(env.RequestID)
}
```

- [x] **Step 4: 实现升级类型与方法，并抽取 `toQuota`**

`quota.go` 顶部 import 增加 `"errors"`，追加：

```go
// QuotaUpgradePath 是额度升级端点。
const QuotaUpgradePath = QuotaPath + "/upgrade"

// QuotaUpgrade 是一次升级调用的结果。
type QuotaUpgrade struct {
	Status string
	Quota  *Quota
}

// QuotaUpgradeError 是升级被拒时的结构化错误（HTTP 409 等）。
type QuotaUpgradeError struct {
	Status    int
	Code      string
	Reason    string
	Message   string
	RequestID string
}

// Error 实现 error。
func (e *QuotaUpgradeError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "上游升级失败"
}

// Unauthorized 报告是否为鉴权类错误（与 APIError 同口径）。
func (e *QuotaUpgradeError) Unauthorized() bool {
	return e.Status == 401 || e.Status == 403 || e.Status == 406
}

// quotaUpgradePayload 是升级响应的线格式。
type quotaUpgradePayload struct {
	Status string        `json:"status"`
	Quota  *quotaPayload `json:"quota"`
}

// UpgradeQuota 发起一次等级升级。无请求体，签名方法为 POST。
func (c *Client) UpgradeQuota(ctx context.Context) (*QuotaUpgrade, error) {
	var payload quotaUpgradePayload
	if err := c.DoJSON(ctx, Request{Method: "POST", Path: QuotaUpgradePath, Bearer: true}, &payload); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			reqID := apiErr.UpstreamRequestID
			if reqID == "" {
				reqID = apiErr.RequestID
			}
			return nil, &QuotaUpgradeError{
				Status:    apiErr.Status,
				Code:      apiErr.Code,
				Reason:    apiErr.Reason,
				Message:   apiErr.Message,
				RequestID: reqID,
			}
		}
		return nil, err
	}
	status := payload.Status
	if status == "" {
		status = "APPLIED"
	}
	up := &QuotaUpgrade{Status: status}
	if payload.Quota != nil {
		up.Quota = toQuota(*payload.Quota)
	}
	return up, nil
}
```

把 `FetchQuota` 的构造体抽成 `toQuota`（行为不变）：

```go
// FetchQuota 拉取一次额度。未授权时上游回 401/406，调用方按"需要重新登录"处理。
func (c *Client) FetchQuota(ctx context.Context) (*Quota, error) {
	var payload quotaPayload
	if err := c.DoJSON(ctx, Request{Method: "GET", Path: QuotaPath, Bearer: true}, &payload); err != nil {
		return nil, err
	}
	return toQuota(payload), nil
}

// toQuota 把线格式额度转成对外结构。
func toQuota(payload quotaPayload) *Quota {
	q := &Quota{
		Level:    QuotaLevel{Level: payload.Level.Level, DisplayName: payload.Level.DisplayName},
		VIP:      payload.VIP,
		Status:   payload.QuotaStatus,
		Reason:   payload.StatusReason,
		FiveHour: toQuotaWindow(QuotaPeriodFiveHour, payload.FiveHour),
		SevenDay: toQuotaWindow(QuotaPeriodSevenDay, payload.SevenDay),
		WorkTime: QuotaWorkTime{
			TimeZone:  payload.QuotaWorkTime.TimeZone,
			StartTime: payload.QuotaWorkTime.StartTime,
			EndTime:   payload.QuotaWorkTime.EndTime,
		},
		CanUpgrade:     payload.CanUpgrade,
		GradingPending: payload.GradingPending,
		NextUpgradeAt:  parseQuotaTime(payload.NextUpgradeAt),
	}
	if payload.NextLevel != nil {
		q.NextLevel = &QuotaLevel{Level: payload.NextLevel.Level, DisplayName: payload.NextLevel.DisplayName}
	}
	return q
}
```

- [x] **Step 5: 运行测试确认通过**

Run: `cd src && go test ./internal/upstream -run TestUpgradeQuota -v`
Expected: PASS（4 个用例）

Run: `cd src && go test ./internal/upstream`
Expected: PASS（原有用例无回归）

- [x] **Step 6: 提交**

```bash
git add src/internal/upstream/client.go src/internal/upstream/quota.go src/internal/upstream/quota_test.go
git commit -m "feat(upstream): 支持额度等级升级调用"
```

---

### Task 2: 存储层升级流水（internal/store）

**Files:**
- Modify: `src/internal/store/schema.go`（v3 迁移）
- Create: `src/internal/store/quota_upgrades.go`
- Test: `src/internal/store/quota_upgrades_test.go`

**Interfaces:**
- Produces:
  - `type QuotaUpgradeEntry struct { At time.Time; FromLevel, ToLevel, Status, Reason, Code, RequestID, Source, Message string }`
  - `func (s *Store) RecordQuotaUpgrade(e QuotaUpgradeEntry) (int64, error)`
  - `func (s *Store) UpdateQuotaUpgradeResult(id int64, status, toLevel, message string) error`
  - `func (s *Store) RecentQuotaUpgrades(limit int) ([]QuotaUpgradeEntry, error)`

- [x] **Step 1: 写失败测试**

新建 `src/internal/store/quota_upgrades_test.go`：

```go
package store

import (
	"testing"
	"time"
)

func TestRecordAndRecentQuotaUpgrades(t *testing.T) {
	st := newStore(t, nil)
	at := time.UnixMilli(1_700_000_000_000)
	id, err := st.RecordQuotaUpgrade(QuotaUpgradeEntry{
		At: at, FromLevel: "L4", ToLevel: "L5", Status: "PENDING_SYNC", Source: "console",
	})
	if err != nil || id == 0 {
		t.Fatalf("写入失败: id=%d err=%v", id, err)
	}
	if err := st.UpdateQuotaUpgradeResult(id, "APPLIED", "L5", "ok"); err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	got, err := st.RecentQuotaUpgrades(10)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(got) != 1 || got[0].Status != "APPLIED" || got[0].FromLevel != "L4" || got[0].ToLevel != "L5" {
		t.Fatalf("记录 = %+v", got)
	}
}

func TestRecentQuotaUpgradesLimitAndOrder(t *testing.T) {
	st := newStore(t, nil)
	for i := 0; i < 3; i++ {
		if _, err := st.RecordQuotaUpgrade(QuotaUpgradeEntry{At: time.UnixMilli(int64(i + 1)), Status: "FAILED"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.RecentQuotaUpgrades(2)
	if err != nil || len(got) != 2 {
		t.Fatalf("limit 失效: %v %d", err, len(got))
	}
	if !got[0].At.After(got[1].At) {
		t.Fatalf("未按时间倒序: %+v", got)
	}
}

func TestUpdateQuotaUpgradeMissingID(t *testing.T) {
	st := newStore(t, nil)
	if err := st.UpdateQuotaUpgradeResult(999, "APPLIED", "L5", ""); err == nil {
		t.Fatal("不存在的 id 应报错")
	}
}

func TestQuotaUpgradesMigrationForward(t *testing.T) {
	st := newStore(t, nil)
	assertSchemaVersion(t, st) // newStore 已应用 v3，且版本等于 currentSchemaVersion(3)
	if _, err := st.RecentQuotaUpgrades(1); err != nil {
		t.Fatalf("v3 表不可读: %v", err)
	}
}
```

> `newStore` / `assertSchemaVersion` 均来自 `store_test.go`（同包测试辅助，`newStore(t, nil)` 在临时目录建库并注册 Cleanup）。

- [x] **Step 2: 运行测试确认失败**

Run: `cd src && go test ./internal/store -run 'QuotaUpgrade' -v`
Expected: FAIL（表/方法不存在）

- [x] **Step 3: 加 v3 迁移**

`schema.go`：

```go
var currentSchemaVersion = 3
```

`migrations` 末尾追加：

```go
	// ── v3：额度等级升级流水 ──
	// 每次升级尝试一行；PENDING_SYNC 轮询命中后按 id 更新为 APPLIED。
	`
CREATE TABLE IF NOT EXISTS quota_upgrades (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    ts         INTEGER NOT NULL,
    from_level TEXT    NOT NULL DEFAULT '',
    to_level   TEXT    NOT NULL DEFAULT '',
    status     TEXT    NOT NULL,
    reason     TEXT    NOT NULL DEFAULT '',
    code       TEXT    NOT NULL DEFAULT '',
    request_id TEXT    NOT NULL DEFAULT '',
    source     TEXT    NOT NULL DEFAULT 'console',
    message    TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_quota_upgrades_ts ON quota_upgrades(ts DESC);
`,
```

- [x] **Step 4: 实现 `quota_upgrades.go`**

新建文件：

```go
// quota_upgrades.go 持久化额度升级尝试（表 quota_upgrades，schema v3）。
package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const (
	sqlInsertQuotaUpgrade = `INSERT INTO quota_upgrades
		(ts, from_level, to_level, status, reason, code, request_id, source, message)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`
	sqlUpdateQuotaUpgrade = `UPDATE quota_upgrades
		SET status = ?, to_level = ?, message = ? WHERE id = ?`
	sqlSelectQuotaUpgrades = `SELECT ts, from_level, to_level, status, reason, code, request_id, source, message
		FROM quota_upgrades ORDER BY ts DESC, id DESC LIMIT ?`
)

// QuotaUpgradeEntry 是一次升级尝试。
type QuotaUpgradeEntry struct {
	At        time.Time
	FromLevel string
	ToLevel   string
	Status    string
	Reason    string
	Code      string
	RequestID string
	Source    string
	Message   string
}

// RecordQuotaUpgrade 写入一次尝试并返回自增 id。
func (s *Store) RecordQuotaUpgrade(e QuotaUpgradeEntry) (int64, error) {
	at := e.At
	if at.IsZero() {
		at = s.now()
	}
	source := strings.TrimSpace(e.Source)
	if source == "" {
		source = "console"
	}
	res, err := s.db.Exec(sqlInsertQuotaUpgrade,
		at.UnixMilli(), e.FromLevel, e.ToLevel, e.Status, e.Reason, e.Code, e.RequestID, source, e.Message)
	if err != nil {
		return 0, fmt.Errorf("写入升级流水失败：%w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("读取升级流水 id 失败：%w", err)
	}
	return id, nil
}

// UpdateQuotaUpgradeResult 按 id 回填最终结果。
func (s *Store) UpdateQuotaUpgradeResult(id int64, status, toLevel, message string) error {
	res, err := s.db.Exec(sqlUpdateQuotaUpgrade, status, toLevel, message, id)
	if err != nil {
		return fmt.Errorf("更新升级流水失败：%w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// RecentQuotaUpgrades 返回最近 limit 条，limit 默认 10、上限 50。
func (s *Store) RecentQuotaUpgrades(limit int) ([]QuotaUpgradeEntry, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	rows, err := s.db.Query(sqlSelectQuotaUpgrades, limit)
	if err != nil {
		return nil, fmt.Errorf("读取升级流水失败：%w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []QuotaUpgradeEntry
	for rows.Next() {
		var (
			e  QuotaUpgradeEntry
			ts int64
		)
		if err := rows.Scan(&ts, &e.FromLevel, &e.ToLevel, &e.Status, &e.Reason, &e.Code, &e.RequestID, &e.Source, &e.Message); err != nil {
			return nil, fmt.Errorf("扫描升级流水失败：%w", err)
		}
		e.At = time.UnixMilli(ts)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历升级流水失败：%w", err)
	}
	return out, nil
}

```


> `s.now()` 是现有 `Store` 方法（`models.go` 已用）。若 `sql.ErrNoRows` 未在 `errors` 包外使用，删除未用 import；以 `go vet`/编译结果为准。

- [x] **Step 5: 运行测试确认通过**

Run: `cd src && go test ./internal/store -run 'QuotaUpgrade' -v`
Expected: PASS

Run: `cd src && go test ./internal/store`
Expected: PASS（含迁移前向用例）

- [x] **Step 6: 提交**

```bash
git add src/internal/store/schema.go src/internal/store/quota_upgrades.go src/internal/store/quota_upgrades_test.go
git commit -m "feat(store): 新增额度升级流水表与读写"
```

---

### Task 3: 接入层接口与 handler（internal/api）

**Files:**
- Modify: `src/internal/api/quota.go`（接口、DTO、错误类型、两个 handler）
- Modify: `src/internal/api/server.go`（`Options.QuotaUpgrade` + 两条路由）
- Modify: `src/internal/api/openapi_schemas.go`、`src/internal/api/openapi_components.go`
- Test: `src/internal/api/quota_test.go`（追加）

**Interfaces:**
- Consumes: 无（仅标准库）
- Produces:
  - `type QuotaUpgrader interface { Upgrade(ctx) (QuotaUpgradeResult, error); UpgradeHistory(ctx, limit int) ([]QuotaUpgradeRecord, error) }`
  - `type QuotaUpgradeResult struct { Status string; Quota *QuotaSnapshot }`
  - `type QuotaUpgradeRecord struct { FromLevel, ToLevel, Status, Reason, Message string; CreatedAt time.Time }`
  - `type QuotaUpgradeFailedError struct { Status int; Code, Message string }`
  - `var ErrUpgradeInProgress = errors.New("已有升级在进行")`

- [x] **Step 1: 写失败测试**

在 `src/internal/api/quota_test.go` 追加（复用同包的 `newTestServer(t, mutate)` 与 `do(t, srv, method, path)`）：

```go
type fakeUpgrader struct {
	res     QuotaUpgradeResult
	err     error
	records []QuotaUpgradeRecord
}

func (f *fakeUpgrader) Upgrade(context.Context) (QuotaUpgradeResult, error) { return f.res, f.err }
func (f *fakeUpgrader) UpgradeHistory(context.Context, int) ([]QuotaUpgradeRecord, error) {
	return f.records, nil
}

func withUpgrader(up QuotaUpgrader) func(*Options) {
	return func(o *Options) { o.QuotaUpgrade = up }
}

func TestHandleQuotaUpgradeApplied(t *testing.T) {
	srv := newTestServer(t, withUpgrader(&fakeUpgrader{res: QuotaUpgradeResult{Status: "APPLIED", Quota: &QuotaSnapshot{Level: "L5"}}}))
	rr := do(t, srv, http.MethodPost, "/console/api/quota/upgrade")
	if rr.Code != http.StatusOK {
		t.Fatalf("状态 = %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), `"APPLIED"`) {
		t.Fatalf("body = %s", rr.Body.String())
	}
}

func TestHandleQuotaUpgradePending(t *testing.T) {
	srv := newTestServer(t, withUpgrader(&fakeUpgrader{res: QuotaUpgradeResult{Status: "PENDING_SYNC"}}))
	rr := do(t, srv, http.MethodPost, "/console/api/quota/upgrade")
	if rr.Code != http.StatusAccepted {
		t.Fatalf("状态 = %d，期望 202", rr.Code)
	}
}

func TestHandleQuotaUpgradeErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
		code string
	}{
		{"in_progress", ErrUpgradeInProgress, http.StatusConflict, "upgrade_in_progress"},
		{"unauthorized", fmt.Errorf("%w：x", ErrQuotaUnauthorized), http.StatusUnauthorized, "unauthorized"},
		{"conflict", &QuotaUpgradeFailedError{Status: 409, Code: "upgrade_not_available", Message: "当前不满足升级条件"}, http.StatusConflict, "upgrade_not_available"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := newTestServer(t, withUpgrader(&fakeUpgrader{err: c.err}))
			rr := do(t, srv, http.MethodPost, "/console/api/quota/upgrade")
			if rr.Code != c.want || !strings.Contains(rr.Body.String(), c.code) {
				t.Fatalf("状态=%d body=%s", rr.Code, rr.Body.String())
			}
		})
	}
}

func TestHandleQuotaUpgradeNotConfigured(t *testing.T) {
	srv := newTestServer(t, nil)
	rr := do(t, srv, http.MethodPost, "/console/api/quota/upgrade")
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("状态 = %d", rr.Code)
	}
}

func TestHandleQuotaUpgradesHistory(t *testing.T) {
	srv := newTestServer(t, withUpgrader(&fakeUpgrader{records: []QuotaUpgradeRecord{{FromLevel: "L4", ToLevel: "L5", Status: "APPLIED"}}}))
	rr := do(t, srv, http.MethodGet, "/console/api/quota/upgrades?limit=5")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"L4"`) {
		t.Fatalf("状态=%d body=%s", rr.Code, rr.Body.String())
	}
}
```

- [x] **Step 2: 运行测试确认失败**

Run: `cd src && go test ./internal/api -run 'QuotaUpgrade' -v`
Expected: FAIL（未定义）

- [x] **Step 3: 加接口、DTO、错误类型与 handler**

`quota.go` 追加（import 增加 `strconv`）：

```go
// QuotaUpgrader 执行一次升级并读取升级历史。
type QuotaUpgrader interface {
	Upgrade(ctx context.Context) (QuotaUpgradeResult, error)
	UpgradeHistory(ctx context.Context, limit int) ([]QuotaUpgradeRecord, error)
}

// QuotaUpgradeResult 是控制台升级接口的响应体。
type QuotaUpgradeResult struct {
	Status string         `json:"status"`
	Quota  *QuotaSnapshot `json:"quota,omitempty"`
}

// QuotaUpgradeRecord 是一条升级历史。
type QuotaUpgradeRecord struct {
	FromLevel string    `json:"from_level"`
	ToLevel   string    `json:"to_level"`
	Status    string    `json:"status"`
	Reason    string    `json:"reason,omitempty"`
	Message   string    `json:"message,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// quotaUpgradeHistoryView 是 `GET /console/api/quota/upgrades` 的响应体。
type quotaUpgradeHistoryView struct {
	Items []QuotaUpgradeRecord `json:"items"`
}

// ErrUpgradeInProgress 表示已有升级在进行。
var ErrUpgradeInProgress = errors.New("已有升级在进行")

// QuotaUpgradeFailedError 是 bootstrap 翻译后的升级失败（保留上游状态码与 code）。
type QuotaUpgradeFailedError struct {
	Status  int
	Code    string
	Message string
}

// Error 实现 error。
func (e *QuotaUpgradeFailedError) Error() string { return e.Message }

// handleConsoleQuotaUpgrade 处理 `POST /console/api/quota/upgrade`。
func (s *Server) handleConsoleQuotaUpgrade(w http.ResponseWriter, r *http.Request) {
	if s.opts.QuotaUpgrade == nil {
		s.writeError(w, http.StatusServiceUnavailable, "upgrade_unavailable", "尚未完成授权，无法升级。")
		return
	}
	res, err := s.opts.QuotaUpgrade.Upgrade(r.Context())
	if err != nil {
		s.writeQuotaUpgradeError(w, err)
		return
	}
	status := http.StatusOK
	if res.Status == "PENDING_SYNC" {
		status = http.StatusAccepted
	}
	writeJSON(w, status, res)
}

// writeQuotaUpgradeError 把升级错误映射成控制台错误信封。
func (s *Server) writeQuotaUpgradeError(w http.ResponseWriter, err error) {
	var failed *QuotaUpgradeFailedError
	switch {
	case errors.Is(err, ErrUpgradeInProgress):
		s.writeError(w, http.StatusConflict, "upgrade_in_progress", "升级正在进行，请稍候。")
	case errors.Is(err, ErrQuotaUnauthorized):
		s.writeError(w, http.StatusUnauthorized, "unauthorized", "授权已失效，请重新登录后再试。")
	case errors.As(err, &failed):
		if failed.Status == 0 {
			failed.Status = http.StatusServiceUnavailable
		}
		s.writeError(w, failed.Status, failed.Code, failed.Message)
	default:
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("额度升级失败", "err", err)
		}
		s.writeError(w, http.StatusServiceUnavailable, "upgrade_unavailable", "暂时无法完成升级，请稍后重试。")
	}
}

// handleConsoleQuotaUpgrades 处理 `GET /console/api/quota/upgrades`。
func (s *Server) handleConsoleQuotaUpgrades(w http.ResponseWriter, r *http.Request) {
	if s.opts.QuotaUpgrade == nil {
		writeJSON(w, http.StatusOK, quotaUpgradeHistoryView{Items: []QuotaUpgradeRecord{}})
		return
	}
	limit := 10
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	items, err := s.opts.QuotaUpgrade.UpgradeHistory(r.Context(), limit)
	if err != nil {
		s.writeError(w, http.StatusServiceUnavailable, "upgrade_unavailable", "暂时无法读取升级历史。")
		return
	}
	if items == nil {
		items = []QuotaUpgradeRecord{}
	}
	writeJSON(w, http.StatusOK, quotaUpgradeHistoryView{Items: items})
}
```

`server.go` 的 `Options` 加：

```go
	// QuotaUpgrade 执行额度等级升级并读取历史；nil 表示未装配。
	QuotaUpgrade QuotaUpgrader
```

`routes()` 在 `GET /console/api/quota` 之后加：

```go
	s.mux.HandleFunc("POST /console/api/quota/upgrade", s.handleConsoleQuotaUpgrade)
	s.mux.HandleFunc("GET /console/api/quota/upgrades", s.handleConsoleQuotaUpgrades)
```

- [x] **Step 4: OpenAPI 路径与组件**

`openapi_schemas.go` 的 `openAPISystemPaths` 里，`/console/api/quota` 之后加：

```go
		"/console/api/quota/upgrade": map[string]any{
			"post": opDef("overview", "upgradeQuota", "升级额度等级", "QuotaUpgradeResponse", "", nil),
		},
		"/console/api/quota/upgrades": map[string]any{
			"get": opDef("overview", "getQuotaUpgrades", "查询额度升级历史", "QuotaUpgradeHistoryResponse", "", []map[string]any{
				queryParam("limit", "integer", false),
			}),
		},
```

`openapi_components.go` 的 `openAPISchemaDefs` 追加：

```go
	{"QuotaUpgradeResponse", QuotaUpgradeResult{}},
	{"QuotaUpgradeHistoryResponse", quotaUpgradeHistoryView{}},
	{"QuotaUpgradeRecord", QuotaUpgradeRecord{}},
```

- [x] **Step 5: 运行测试与契约测试**

Run: `cd src && go test ./internal/api -run 'QuotaUpgrade|OpenAPI' -v`
Expected: PASS

Run: `cd src && go test ./internal/api`
Expected: PASS

- [x] **Step 6: 提交**

```bash
git add src/internal/api/quota.go src/internal/api/quota_test.go src/internal/api/server.go src/internal/api/openapi_schemas.go src/internal/api/openapi_components.go
git commit -m "feat(api): 新增额度升级与升级历史端点"
```

---

### Task 4: 装配编排（internal/bootstrap）

**Files:**
- Modify: `src/internal/bootstrap/quota_backend.go`
- Modify: `src/internal/bootstrap/run_startup.go`（`newQuotaBackend` 调用点）
- Test: `src/internal/bootstrap/quota_backend_upgrade_test.go`（新建）

**Interfaces:**
- Consumes: `upstream.UpgradeQuota`、`store.QuotaUpgradeEntry`、`api.QuotaUpgrader`/`api.QuotaUpgradeResult`/`api.QuotaUpgradeRecord`/`api.ErrUpgradeInProgress`/`api.QuotaUpgradeFailedError`
- Produces:
  - `type QuotaUpgradeRecorder interface { RecordQuotaUpgrade(store.QuotaUpgradeEntry) (int64, error); UpdateQuotaUpgradeResult(int64, string, string, string) error; RecentQuotaUpgrades(int) ([]store.QuotaUpgradeEntry, error) }`
  - `func newQuotaBackendWithRecorder(client *upstream.Client, rec QuotaUpgradeRecorder) api.QuotaBackend`

- [x] **Step 1: 写失败测试**

新建 `src/internal/bootstrap/quota_backend_upgrade_test.go`（用 httptest 假上游 + 内存 recorder）：

```go
package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"codefree2api/internal/api"
	"codefree2api/internal/store"
	"codefree2api/internal/upstream"
)

type memRecorder struct {
	mu      sync.Mutex
	entries []store.QuotaUpgradeEntry
	nextID  int64
}

func (m *memRecorder) RecordQuotaUpgrade(e store.QuotaUpgradeEntry) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	e.At = time.UnixMilli(m.nextID)
	m.entries = append(m.entries, e)
	return m.nextID, nil
}
func (m *memRecorder) UpdateQuotaUpgradeResult(id int64, status, toLevel, msg string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.entries {
		if int64(i+1) == id {
			m.entries[i].Status, m.entries[i].ToLevel, m.entries[i].Message = status, toLevel, msg
			return nil
		}
	}
	return errors.New("not found")
}
func (m *memRecorder) RecentQuotaUpgrades(int) ([]store.QuotaUpgradeEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]store.QuotaUpgradeEntry(nil), m.entries...), nil
}

func quotaBody(level string) string {
	return `{"level":{"level":"` + level + `","displayName":"` + level + `"},"vip":false,
	"quotaStatus":"ACTIVE","statusReason":null,
	"fiveHour":{"status":"ACTIVE","used":0,"limit":1,"usagePercent":0,"warningPercent":70},
	"sevenDay":{"status":"ACTIVE","used":0,"limit":1,"usagePercent":0,"warningPercent":70},
	"quotaWorkTime":{"timeZone":"Asia/Shanghai","startTime":"08:30","endTime":"17:30"},
	"gradingPending":false,"canUpgrade":false,"nextLevel":null,"nextUpgradeAt":null}`
}

// newUpgradeServer 起一个假上游并返回指向它的真实客户端（复用 bootstrap 测试辅助）。
func newUpgradeServer(t *testing.T, handler http.HandlerFunc) *upstream.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return newUpstreamTestClient(t, srv.URL)
}

func TestUpgradeAppliedUpdatesCacheAndRecords(t *testing.T) {
	client := newUpgradeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == upstream.QuotaUpgradePath {
			_, _ = w.Write([]byte(`{"status":"APPLIED","quota":` + quotaBody("L5") + `}`))
			return
		}
		_, _ = w.Write([]byte(quotaBody("L4")))
	})
	rec := &memRecorder{}
	qb := newQuotaBackendWithRecorder(client, rec)
	up := qb.(api.QuotaUpgrader)

	res, err := up.Upgrade(context.Background())
	if err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	if res.Status != "APPLIED" || res.Quota == nil || res.Quota.Level != "L5" {
		t.Fatalf("结果 = %+v", res)
	}
	got, _ := rec.RecentQuotaUpgrades(10)
	if len(got) != 1 || got[0].Status != "APPLIED" {
		t.Fatalf("流水 = %+v", got)
	}
}

func TestUpgradeConflictRecordsFailed(t *testing.T) {
	client := newUpgradeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == upstream.QuotaUpgradePath {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"AI_QUOTA_UPGRADE_NOT_AVAILABLE","message":"当前不满足升级条件","reason":"LEVEL_NOT_USER_UPGRADABLE"}`))
			return
		}
		_, _ = w.Write([]byte(quotaBody("L4")))
	})
	rec := &memRecorder{}
	up := newQuotaBackendWithRecorder(client, rec).(api.QuotaUpgrader)

	_, err := up.Upgrade(context.Background())
	var failed *api.QuotaUpgradeFailedError
	if !errors.As(err, &failed) || failed.Status != http.StatusConflict {
		t.Fatalf("错误 = %v", err)
	}
	got, _ := rec.RecentQuotaUpgrades(10)
	if len(got) != 1 || got[0].Status != "FAILED" || got[0].Reason != "LEVEL_NOT_USER_UPGRADABLE" {
		t.Fatalf("流水 = %+v", got)
	}
}
```

- [x] **Step 2: 运行测试确认失败**

Run: `cd src && go test ./internal/bootstrap -run 'Upgrade' -v`
Expected: FAIL（`newQuotaBackendWithRecorder` 未定义）

- [x] **Step 3: 扩展 `quota_backend.go`**

import 增加 `"codefree2api/internal/store"`（若已存在则合并）。追加字段与方法：

```go
// QuotaUpgradeRecorder 是升级流水读写口（*store.Store 实现）。
type QuotaUpgradeRecorder interface {
	RecordQuotaUpgrade(store.QuotaUpgradeEntry) (int64, error)
	UpdateQuotaUpgradeResult(id int64, status, toLevel, message string) error
	RecentQuotaUpgrades(limit int) ([]store.QuotaUpgradeEntry, error)
}

// 升级 PENDING_SYNC 时的轮询参数（字段化便于测试注入）。
const (
	defaultUpgradePollAttempts = 5
	defaultUpgradePollDelay    = 500 * time.Millisecond
)
```

`quotaBackend` 结构体加：

```go
	rec         QuotaUpgradeRecorder
	upgradeMu   sync.Mutex
	upgrading   bool
	pollAttempts int
	pollDelay    time.Duration
```

构造函数：

```go
// newQuotaBackend 保持原语义：无 recorder，仅只读。
func newQuotaBackend(client *upstream.Client) api.QuotaBackend {
	return newQuotaBackendWithRecorder(client, nil)
}

// newQuotaBackendWithRecorder 构造带升级流水的额度通道。
func newQuotaBackendWithRecorder(client *upstream.Client, rec QuotaUpgradeRecorder) api.QuotaBackend {
	if client == nil {
		return nil
	}
	return &quotaBackend{
		client:       client,
		ttl:          quotaCacheTTL,
		rec:          rec,
		pollAttempts: defaultUpgradePollAttempts,
		pollDelay:    defaultUpgradePollDelay,
	}
}
```

追加方法：

```go
// Upgrade 执行一次等级升级：上游调用 → 落库 → 缓存/轮询。
func (q *quotaBackend) Upgrade(ctx context.Context) (api.QuotaUpgradeResult, error) {
	q.upgradeMu.Lock()
	if q.upgrading {
		q.upgradeMu.Unlock()
		return api.QuotaUpgradeResult{}, api.ErrUpgradeInProgress
	}
	q.upgrading = true
	q.upgradeMu.Unlock()
	defer func() {
		q.upgradeMu.Lock()
		q.upgrading = false
		q.upgradeMu.Unlock()
	}()

	before, _ := q.Quota(ctx, false)
	entry := store.QuotaUpgradeEntry{FromLevel: before.Level, ToLevel: before.NextLevel, Status: "PENDING_SYNC", Source: "console"}

	res, err := q.client.UpgradeQuota(ctx)
	if err != nil {
		entry.Status = "FAILED"
		entry.Message = err.Error()
		var qe *upstream.QuotaUpgradeError
		if errors.As(err, &qe) {
			entry.Reason, entry.Code, entry.RequestID = qe.Reason, qe.Code, qe.RequestID
		}
		q.record(entry)
		if qe, ok := err.(*upstream.QuotaUpgradeError); ok && qe.Unauthorized() {
			return api.QuotaUpgradeResult{}, fmt.Errorf("%w：%v", api.ErrQuotaUnauthorized, err)
		}
		if errors.As(err, &qe) {
			return api.QuotaUpgradeResult{}, &api.QuotaUpgradeFailedError{
				Status:  qe.Status,
				Code:    upgradeCodeFor(qe),
				Message: upgradeMessageFor(qe),
			}
		}
		return api.QuotaUpgradeResult{}, err
	}

	entry.Status = res.Status
	id, _ := q.record(entry)

	if res.Status == "APPLIED" {
		return q.finishApplied(ctx, res.Quota, id, entry)
	}
	// PENDING_SYNC：轮询新额度。
	for i := 0; i < q.pollAttempts; i++ {
		if q.pollDelay > 0 {
			select {
			case <-ctx.Done():
				return api.QuotaUpgradeResult{Status: "PENDING_SYNC"}, ctx.Err()
			case <-time.After(q.pollDelay):
			}
		}
		snap, err := q.fetchAndCache(ctx)
		if err != nil {
			continue
		}
		if snap.Level != before.Level {
			q.update(id, "APPLIED", snap.Level, "")
			return api.QuotaUpgradeResult{Status: "APPLIED", Quota: &snap}, nil
		}
	}
	snap, _ := q.Quota(ctx, true)
	return api.QuotaUpgradeResult{Status: "PENDING_SYNC", Quota: &snap}, nil
}

func (q *quotaBackend) finishApplied(ctx context.Context, raw *upstream.Quota, id int64, entry store.QuotaUpgradeEntry) (api.QuotaUpgradeResult, error) {
	var snap api.QuotaSnapshot
	if raw != nil {
		snap = toQuotaSnapshot(raw, time.Now())
		q.mu.Lock()
		q.cached, q.fetchedAt = snap, snap.FetchedAt
		q.mu.Unlock()
	} else {
		var err error
		snap, err = q.fetchAndCache(ctx)
		if err != nil {
			q.update(id, "FAILED", entry.ToLevel, err.Error())
			return api.QuotaUpgradeResult{}, err
		}
	}
	q.update(id, "APPLIED", snap.Level, "")
	return api.QuotaUpgradeResult{Status: "APPLIED", Quota: &snap}, nil
}

func (q *quotaBackend) fetchAndCache(ctx context.Context) (api.QuotaSnapshot, error) {
	raw, err := q.client.FetchQuota(ctx)
	if err != nil {
		return api.QuotaSnapshot{}, err
	}
	snap := toQuotaSnapshot(raw, time.Now())
	q.mu.Lock()
	q.cached, q.fetchedAt = snap, snap.FetchedAt
	q.mu.Unlock()
	return snap, nil
}

func (q *quotaBackend) record(e store.QuotaUpgradeEntry) (int64, error) {
	if q.rec == nil {
		return 0, nil
	}
	return q.rec.RecordQuotaUpgrade(e)
}

func (q *quotaBackend) update(id int64, status, toLevel, msg string) {
	if q.rec == nil || id == 0 {
		return
	}
	_ = q.rec.UpdateQuotaUpgradeResult(id, status, toLevel, msg)
}

// UpgradeHistory 返回升级流水。
func (q *quotaBackend) UpgradeHistory(_ context.Context, limit int) ([]api.QuotaUpgradeRecord, error) {
	if q.rec == nil {
		return nil, nil
	}
	entries, err := q.rec.RecentQuotaUpgrades(limit)
	if err != nil {
		return nil, err
	}
	out := make([]api.QuotaUpgradeRecord, 0, len(entries))
	for _, e := range entries {
		out = append(out, api.QuotaUpgradeRecord{
			FromLevel: e.FromLevel, ToLevel: e.ToLevel, Status: e.Status,
			Reason: e.Reason, Message: e.Message, CreatedAt: e.At,
		})
	}
	return out, nil
}

// upgradeCodeFor / upgradeMessageFor 把上游 reason 翻成稳定 code 与中文文案。
func upgradeCodeFor(e *upstream.QuotaUpgradeError) string {
	if e.Status == http.StatusConflict {
		return "upgrade_not_available"
	}
	return "upgrade_unavailable"
}

func upgradeMessageFor(e *upstream.QuotaUpgradeError) string {
	if e.Message != "" {
		return e.Message
	}
	return "当前不满足升级条件"
}
```

> `upstream.QuotaUpgradeError` 未导出字段访问需确保 `Status/Code/Reason/Message/RequestID` 均导出（Task 1 已如此）。`errors`、`fmt`、`net/http` 已/需 import。

- [x] **Step 4: `run_startup.go` 装配**

把 `Quota: newQuotaBackend(up),` 改为：

```go
		qb := newQuotaBackendWithRecorder(up, quotaUpgradeRecorder(st)),
```

并在 `api.Options` 里（`Quota` 字段旁）加：

```go
		QuotaUpgrade: quotaUpgraderOf(qb),
```

文件内加两个 nil 安全 helper：

```go
// quotaUpgradeRecorder 把 *store.Store 转成 recorder；st 为 nil 时返回 nil 接口（避免 typed-nil）。
func quotaUpgradeRecorder(st *store.Store) QuotaUpgradeRecorder {
	if st == nil {
		return nil
	}
	return st
}

// quotaUpgraderOf 从 QuotaBackend 取升级能力；nil 或未实现时返回 nil。
func quotaUpgraderOf(qb api.QuotaBackend) api.QuotaUpgrader {
	if qb == nil {
		return nil
	}
	up, _ := qb.(api.QuotaUpgrader)
	return up
}
```

并把原 `Quota: newQuotaBackend(up),` 行替换为 `Quota: qb,`。

- [x] **Step 5: 运行测试确认通过**

Run: `cd src && go test ./internal/bootstrap -run 'Upgrade' -v`
Expected: PASS

Run: `cd src && go test ./internal/bootstrap`
Expected: PASS（原有 quota 用例无回归）

- [x] **Step 6: 提交**

```bash
git add src/internal/bootstrap/quota_backend.go src/internal/bootstrap/run_startup.go src/internal/bootstrap/quota_backend_upgrade_test.go
git commit -m "feat(bootstrap): 编排额度升级、落库与轮询"
```

---

### Task 5: 前端生成客户端与文案

**Files:**
- Modify: `src/web/console-src/src/api/client.ts`
- Modify: `src/web/console-src/src/i18n/locales/zh-CN/common.json`
- Modify: `src/web/console-src/src/i18n/locales/en-US/common.json`
- Generated: `src/web/console-src/src/api/generated/**`（`make gen-api`）

**Interfaces:**
- Consumes: OpenAPI（Task 3）
- Produces:
  - `consoleApi.upgradeQuota()` → `Promise<QuotaUpgradeResponse>`
  - `consoleApi.getQuotaUpgrades(limit?)` → `Promise<QuotaUpgradeRecord[]>`
  - i18n keys（下表）

- [x] **Step 1: 重新生成 API 类型**

Run: `make gen-api`
Expected: 生成 `src/web/console-src/src/api/generated/overview/overview.ts` 出现 `upgradeQuota`、`getQuotaUpgrades`，`models/` 出现 `QuotaUpgradeResponse`、`QuotaUpgradeHistoryResponse`、`QuotaUpgradeRecord`。

- [x] **Step 2: 包装客户端**

`client.ts` 顶部 import 追加：

```ts
import { getModelUsage, getQuotaUpgrades, getQuota, getRequestHistory, upgradeQuota } from '@/api/generated/overview/overview';
```

`consoleApi` 内加：

```ts
  upgradeQuota: async () => (await upgradeQuota()).data,
  getQuotaUpgrades: async (limit = 10) => (await getQuotaUpgrades({ limit })).data.items ?? [],
```

- [x] **Step 3: 加中英文案**

`zh-CN/common.json` 的 `overview` 内追加：

```json
    "quotaUpgradeButton": "升级到 {{level}}",
    "quotaUpgradeConfirmTitle": "确认升级等级",
    "quotaUpgradeConfirmBody": "将从 {{from}} 升级到 {{to}}。升级后额度档位会变化且可能不可逆，是否继续？",
    "quotaUpgradeSuccess": "升级成功，当前等级 {{level}}",
    "quotaUpgradePending": "升级已受理，正在同步新等级…",
    "quotaUpgradeHistoryTitle": "升级历史",
    "quotaUpgradeHistoryEmpty": "暂无升级记录",
    "quotaUpgradeStatusApplied": "已生效",
    "quotaUpgradeStatusPending": "同步中",
    "quotaUpgradeStatusFailed": "失败",
```

`en-US/common.json` 的 `overview` 内追加对应英文：

```json
    "quotaUpgradeButton": "Upgrade to {{level}}",
    "quotaUpgradeConfirmTitle": "Confirm level upgrade",
    "quotaUpgradeConfirmBody": "Upgrade from {{from}} to {{to}}. Quota tiers will change and this may be irreversible. Continue?",
    "quotaUpgradeSuccess": "Upgraded successfully to {{level}}",
    "quotaUpgradePending": "Upgrade accepted, syncing the new level…",
    "quotaUpgradeHistoryTitle": "Upgrade history",
    "quotaUpgradeHistoryEmpty": "No upgrade records",
    "quotaUpgradeStatusApplied": "Applied",
    "quotaUpgradeStatusPending": "Pending",
    "quotaUpgradeStatusFailed": "Failed",
```

- [x] **Step 4: 类型检查/构建**

Run: `cd src/web/console-src && npx tsc --noEmit`
Expected: PASS

- [x] **Step 5: 提交**

```bash
git add src/web/console-src/src/api src/web/console-src/src/i18n
git commit -m "feat(console): 生成升级客户端并补充文案"
```

---

### Task 6: QuotaCard 升级交互与历史

**Files:**
- Modify: `src/web/console-src/src/pages/overview/QuotaCard.tsx`
- Test: `src/web/console-src/src/test/quota_upgrade.test.tsx`（新建）

**Interfaces:**
- Consumes: `QuotaUpgradeResponse`/`QuotaUpgradeRecord` 类型
- Produces: `QuotaCard` 新增 props `onUpgrade?: () => Promise<QuotaUpgradeResponse>`、`loadUpgradeHistory?: () => Promise<QuotaUpgradeRecord[]>`

- [x] **Step 1: 写失败测试**

新建 `src/web/console-src/src/test/quota_upgrade.test.tsx`：

```tsx
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { QuotaCard } from '@/pages/overview/QuotaCard';
import type { QuotaUpgradeRecord, QuotaUpgradeResponse } from '@/api/generated/models';

function wrap(ui: React.ReactNode) {
  return render(
    <ThemeProvider>
      <ConfigProvider>
        <AntdApp>{ui}</AntdApp>
      </ConfigProvider>
    </ThemeProvider>,
  );
}

function quotaData(canUpgrade: boolean) {
  return {
    available: true,
    quota: {
      level: 'L5',
      next_level: canUpgrade ? 'L6' : undefined,
      can_upgrade: canUpgrade,
      fetched_at: '2026-12-17T00:11:00Z',
      grading_pending: false,
      five_hour: { period: '5H', status: 'ACTIVE', used: 0, limit: 100, usage_percent: 0, warning_percent: 70 },
      seven_day: { period: '7D', status: 'ACTIVE', used: 0, limit: 100, usage_percent: 0, warning_percent: 70 },
    },
  } as never;
}

afterEach(cleanup);

describe('QuotaCard upgrade', () => {
  it('can_upgrade=false 不显示升级按钮', () => {
    wrap(<QuotaCard quota={quotaData(false)} loading={false} onRefresh={() => {}} />);
    expect(screen.queryByText(/升级到/)).not.toBeInTheDocument();
  });

  it('确认后调用 onUpgrade 并提示成功', async () => {
    const onUpgrade = vi.fn(async (): Promise<QuotaUpgradeResponse> => ({ status: 'APPLIED', quota: { level: 'L6' } }) as never);
    const onRefresh = vi.fn();
    wrap(<QuotaCard quota={quotaData(true)} loading={false} onRefresh={onRefresh} onUpgrade={onUpgrade} />);
    fireEvent.click(screen.getByText('升级到 L6'));
    fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));
    await waitFor(() => expect(onUpgrade).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(onRefresh).toHaveBeenCalled());
  });

  it('PENDING_SYNC 显示同步提示', async () => {
    const onUpgrade = vi.fn(async (): Promise<QuotaUpgradeResponse> => ({ status: 'PENDING_SYNC' }) as never);
    wrap(<QuotaCard quota={quotaData(true)} loading={false} onRefresh={() => {}} onUpgrade={onUpgrade} />);
    fireEvent.click(screen.getByText('升级到 L6'));
    fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));
    await waitFor(() => expect(onUpgrade).toHaveBeenCalled());
  });

  it('展开历史展示记录', async () => {
    const loadUpgradeHistory = vi.fn(async (): Promise<QuotaUpgradeRecord[]> => ([
      { from_level: 'L4', to_level: 'L5', status: 'APPLIED', created_at: '2026-12-17T13:00:00+08:00' },
    ]) as never);
    wrap(<QuotaCard quota={quotaData(false)} loading={false} onRefresh={() => {}} loadUpgradeHistory={loadUpgradeHistory} />);
    fireEvent.click(screen.getByText('升级历史'));
    await waitFor(() => expect(loadUpgradeHistory).toHaveBeenCalled());
    expect(await screen.findByText(/L4/)).toBeInTheDocument();
  });
});
```

> antd 确认按钮文本在不同 locale 下是 `确定`（含空格渲染为 `确 定`）；若断言不到，改用 `screen.getByRole('button', { name: /确/ })`。

- [x] **Step 2: 运行测试确认失败**

Run: `cd src/web/console-src && npx vitest run src/test/quota_upgrade.test.tsx`
Expected: FAIL（未渲染升级按钮/历史）

- [x] **Step 3: 实现 QuotaCard**

修改 import：

```tsx
import { InfoCircleOutlined, ReloadOutlined } from '@ant-design/icons';
import { Alert, App, Button, Card, Col, Collapse, Progress, Row, Space, Tag, Tooltip, Typography } from 'antd';
import { useCallback, useState } from 'react';
import type { QuotaUpgradeRecord, QuotaUpgradeResponse } from '@/api/generated/models';
```

props 增加：

```tsx
interface QuotaCardProps {
  quota: QuotaCardData | null;
  loading: boolean;
  onRefresh: () => void;
  onUpgrade?: () => Promise<QuotaUpgradeResponse>;
  loadUpgradeHistory?: () => Promise<QuotaUpgradeRecord[]>;
}
```

`QuotaCardExtra` 增加 `canUpgrade/nextLevel/upgrading/onUpgradeClick` 并在 `showMeta` 分支渲染按钮：

```tsx
{q.can_upgrade && onUpgradeClick ? (
  <Button type="primary" size="small" loading={upgrading} onClick={onUpgradeClick}>
    {t('overview.quotaUpgradeButton', { level: q.next_level ?? '' })}
  </Button>
) : null}
```

`QuotaCard` 主体改为：

```tsx
export function QuotaCard({ quota, loading, onRefresh, onUpgrade, loadUpgradeHistory }: QuotaCardProps) {
  const { t } = useTranslation();
  const { lang } = useTheme();
  const { message, modal } = App.useApp();
  const [upgrading, setUpgrading] = useState(false);
  const [history, setHistory] = useState<QuotaUpgradeRecord[]>([]);
  const [historyLoading, setHistoryLoading] = useState(false);
  const q: QuotaCardSnapshot = quota?.quota ?? {};
  const isEn = lang === LANG_EN_US;
  const schedule = q.work_start && q.work_end ? `${q.work_start}–${q.work_end}` : '08:30–17:30';
  const statusTag = resolveStatusTag(q, t);
  const ruleInfo = t('overview.quotaRuleInfo');

  const loadHistory = useCallback(async () => {
    if (!loadUpgradeHistory) return;
    setHistoryLoading(true);
    try {
      setHistory(await loadUpgradeHistory());
    } finally {
      setHistoryLoading(false);
    }
  }, [loadUpgradeHistory]);

  const handleUpgrade = useCallback(() => {
    if (!onUpgrade) return;
    const from = q.level ?? '';
    const to = q.next_level ?? '';
    modal.confirm({
      title: t('overview.quotaUpgradeConfirmTitle'),
      content: t('overview.quotaUpgradeConfirmBody', { from, to }),
      onOk: async () => {
        setUpgrading(true);
        try {
          const res = await onUpgrade();
          if (res.status === 'APPLIED') {
            message.success(t('overview.quotaUpgradeSuccess', { level: res.quota?.level ?? to }));
          } else {
            message.info(t('overview.quotaUpgradePending'));
          }
          onRefresh();
          void loadHistory();
        } catch (err) {
          message.error(err instanceof Error ? err.message : String(err));
        } finally {
          setUpgrading(false);
        }
      },
    });
  }, [onUpgrade, modal, message, q.level, q.next_level, t, onRefresh, loadHistory]);

  return (
    <Card
      style={{ height: '100%', minHeight: QUOTA_CARD_MIN_HEIGHT, display: 'flex', flexDirection: 'column' }}
      styles={{
        header: { flexWrap: 'wrap', rowGap: SPACING_SM, columnGap: SPACING_MD, borderBottom: 'none', paddingBottom: 0 },
        body: { flex: 1, display: 'flex', flexDirection: 'column' },
      }}
      title={<div style={{ minWidth: 0 }}><div>{t('overview.quotaTitle')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('overview.quotaSub')}</Typography.Text></div>}
      extra={<QuotaCardExtra quota={quota} q={q} statusTag={statusTag} loading={loading} onRefresh={onRefresh}
        upgrading={upgrading} onUpgradeClick={q.can_upgrade && onUpgrade ? handleUpgrade : undefined} t={t} />}
    >
      {quota && !quota.available ? (
        <QuotaUnavailableAlert quota={quota} t={t} />
      ) : (
        <>
          <Row gutter={GUTTER_MD} style={{ flex: 1 }}>
            <Col {...COL_HALF}><WindowPanel title={t('overview.window5h')} win={q.five_hour} kind="five_hour" isEn={isEn} /></Col>
            <Col {...COL_HALF}><WindowPanel title={t('overview.window7d')} win={q.seven_day} kind="seven_day" isEn={isEn} /></Col>
          </Row>
          <div style={{ display: 'flex', alignItems: 'flex-start', gap: SPACING_SM, marginTop: SPACING_MD }}>
            <Tooltip title={ruleInfo}>
              <InfoCircleOutlined tabIndex={0} aria-label={ruleInfo} style={{ color: 'var(--ui-text-muted)', fontSize: 12, marginTop: 3, cursor: 'help' }} />
            </Tooltip>
            <Typography.Text type="secondary" style={{ display: 'block', fontSize: FONT_SIZE_SM }}>
              {t('overview.quotaNote', { schedule, time: formatLocalShortTime(q.fetched_at, isEn) })}
            </Typography.Text>
          </div>
          {loadUpgradeHistory ? (
            <Collapse
              ghost
              style={{ marginTop: SPACING_SM }}
              onChange={(keys) => { if (keys.length > 0) void loadHistory(); }}
              items={[{
                key: 'history',
                label: t('overview.quotaUpgradeHistoryTitle'),
                children: historyLoading
                  ? <Typography.Text type="secondary">{t('common.loading')}</Typography.Text>
                  : history.length === 0
                    ? <Typography.Text type="secondary">{t('overview.quotaUpgradeHistoryEmpty')}</Typography.Text>
                    : (
                      <Space orientation="vertical" size={SPACING_SM} style={{ width: '100%' }}>
                        {history.map((h, i) => (
                          <Space key={`${h.created_at}-${i}`} size={SPACING_SM} wrap>
                            <Typography.Text>{`${h.from_level} → ${h.to_level}`}</Typography.Text>
                            <Tag color={h.status === 'APPLIED' ? 'success' : h.status === 'PENDING_SYNC' ? 'processing' : 'error'}>
                              {t(`overview.quotaUpgradeStatus${h.status === 'APPLIED' ? 'Applied' : h.status === 'PENDING_SYNC' ? 'Pending' : 'Failed'}`)}
                            </Tag>
                            <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{formatLocalTime(h.created_at)}</Typography.Text>
                          </Space>
                        ))}
                      </Space>
                    ),
              }]}
            />
          ) : null}
        </>
      )}
    </Card>
  );
}
```

`QuotaCardExtra` 签名补：

```tsx
function QuotaCardExtra({ quota, q, statusTag, loading, onRefresh, upgrading, onUpgradeClick, t }: {
  quota: QuotaCardData | null;
  q: QuotaCardSnapshot;
  statusTag: { color: string; text: string };
  loading: boolean;
  onRefresh: () => void;
  upgrading: boolean;
  onUpgradeClick?: () => void;
  t: TFunction;
}) { ... }
```

> `common.loading`（"加载中..."）已在 `common.json` 中存在，可直接使用。

- [x] **Step 4: 运行测试确认通过**

Run: `cd src/web/console-src && npx vitest run src/test/quota_upgrade.test.tsx`
Expected: PASS

Run: `cd src/web/console-src && npx vitest run src/test/quota_card.test.tsx`
Expected: PASS（原用例无回归）

- [x] **Step 5: 提交**

```bash
git add src/web/console-src/src/pages/overview/QuotaCard.tsx src/web/console-src/src/test/quota_upgrade.test.tsx
git commit -m "feat(console): QuotaCard 升级按钮、确认与历史"
```

---

### Task 7: OverviewPage 授权跳转与升级接线

**Files:**
- Modify: `src/web/console-src/src/pages/overview/OverviewPage.tsx`
- Test: `src/web/console-src/src/test/overview_auth_link.test.tsx`（新建）

**Interfaces:**
- Consumes: `consoleApi.upgradeQuota` / `consoleApi.getQuotaUpgrades`
- Produces: `KpiItem.subAction`；`QuotaCard` 收到 `onUpgrade`/`loadUpgradeHistory`

- [x] **Step 1: 写失败测试**

新建 `src/web/console-src/src/test/overview_auth_link.test.tsx`：

```tsx
import { render, screen } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/api/client', () => ({
  consoleApi: {
    getQuota: vi.fn(async () => ({ available: false, reason: 'not_configured' })),
    getRequestHistory: vi.fn(async () => ({ data: [] })),
    getRequests: vi.fn(async () => ({ data: [] })),
    getModelUsage: vi.fn(async () => ({ data: [] })),
    upgradeQuota: vi.fn(),
    getQuotaUpgrades: vi.fn(async () => []),
  },
}));

import { ThemeProvider } from '@/contexts/ThemeContext';
import { OverviewPage } from '@/pages/overview/OverviewPage';

function wrap(ui: React.ReactNode) {
  return render(
    <ThemeProvider>
      <ConfigProvider>
        <AntdApp>{ui}</AntdApp>
      </ConfigProvider>
    </ThemeProvider>,
  );
}

describe('OverviewPage auth link', () => {
  beforeEach(() => { window.location.hash = ''; });

  it('授权过期时显示去授权管理并跳转 #auth', () => {
    wrap(<OverviewPage healthz={{ status: 'ok', auth_status: 'expired' }} />);
    const link = screen.getByText('去授权管理');
    link.click();
    expect(window.location.hash).toBe('#auth');
  });

  it('已授权不显示去授权管理', () => {
    wrap(<OverviewPage healthz={{ status: 'ok', auth_status: 'authorized' }} />);
    expect(screen.queryByText('去授权管理')).not.toBeInTheDocument();
  });
});
```

- [x] **Step 2: 运行测试确认失败**

Run: `cd src/web/console-src && npx vitest run src/test/overview_auth_link.test.tsx`
Expected: FAIL（无链接）

- [x] **Step 3: 实现**

`OverviewPage.tsx`：

`KpiItem` 加字段：

```tsx
interface KpiItem {
  title: string;
  value: string;
  badge: { text: string; color: string };
  sub: string;
  subAction?: { text: string; onClick: () => void };
  icon: ReactNode;
}
```

`StatCard` 渲染 sub 改为：

```tsx
      <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{sub}</Typography.Text>
      {subAction ? (
        <div><Typography.Link onClick={subAction.onClick}>{subAction.text}</Typography.Link></div>
      ) : null}
```

`buildAuthKpi` 返回值加：

```tsx
    subAction: h?.auth_status !== 'authorized'
      ? { text: t('overview.quotaGoAuth'), onClick: () => { window.location.hash = '#auth'; } }
      : undefined,
```

`useOverviewData` 返回增加：

```tsx
  const upgradeQuota = useCallback(async () => consoleApi.upgradeQuota(), []);
  const loadUpgradeHistory = useCallback(async () => (await consoleApi.getQuotaUpgrades(10)) ?? [], []);
```

并加入 return：`return { quota, quotaLoading, traffic, recent, usage, refreshQuota: () => void loadAll(true), upgradeQuota, loadUpgradeHistory };`

组件内解构并传参：

```tsx
  const { quota, quotaLoading, traffic, recent, usage, refreshQuota, upgradeQuota, loadUpgradeHistory } = useOverviewData();
...
        <Col {...PRIMARY_LG}><QuotaCard quota={quota} loading={quotaLoading} onRefresh={refreshQuota}
          onUpgrade={upgradeQuota} loadUpgradeHistory={loadUpgradeHistory} /></Col>
```

- [x] **Step 4: 运行测试确认通过**

Run: `cd src/web/console-src && npx vitest run src/test/overview_auth_link.test.tsx`
Expected: PASS

Run: `cd src/web/console-src && npx vitest run`
Expected: PASS（全量前端）

- [x] **Step 5: 提交**

```bash
git add src/web/console-src/src/pages/overview/OverviewPage.tsx src/web/console-src/src/test/overview_auth_link.test.tsx
git commit -m "feat(console): 授权卡跳转与升级接线"
```

---

### Task 8: 集成与门禁

**Files:**
- Test: `src/internal/bootstrap/quota_upgrade_integration_test.go`（新建，可选但推荐）
- 文档：确认 `docs/analysis/upstream-quota-billing.md` §6.1 已含抓包

**Interfaces:** 无新增。

- [x] **Step 1: 集成测试（handler → bootstrap → SQLite）**

新建 `src/internal/bootstrap/quota_upgrade_integration_test.go`：

```go
package bootstrap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"codefree2api/internal/api"
	"codefree2api/internal/store"
)

func TestUpgradeIntegrationPersistsRow(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "archive.db"), nil)
	if err != nil {
		t.Fatalf("建库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	client := newUpgradeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/aebackend/quota/v1/me/upgrade" {
			_, _ = w.Write([]byte(`{"status":"APPLIED","quota":` + quotaBody("L5") + `}`))
			return
		}
		_, _ = w.Write([]byte(quotaBody("L4")))
	})
	qb := newQuotaBackendWithRecorder(client, st)
	if _, err := qb.(api.QuotaUpgrader).Upgrade(context.Background()); err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	entries, err := st.RecentQuotaUpgrades(10)
	if err != nil || len(entries) != 1 || entries[0].Status != "APPLIED" {
		t.Fatalf("流水 = %+v err=%v", entries, err)
	}
}
```


- [x] **Step 2: 全量 Go 测试**

Run: `cd src && go test ./... -race`
Expected: PASS（或明确记录环境跳过项）

- [x] **Step 3: 前端全量 + 构建**

Run: `cd src/web/console-src && npx vitest run && npm run build`
Expected: PASS

- [x] **Step 4: 生成物一致性**

Run: `make gen-api && git diff --exit-code src/web/console-src/src/api/generated src/internal/api/openapi.json 2>/dev/null; echo $?`
Expected: `0`（无未提交生成差异）

- [x] **Step 5: 提交**

```bash
git add src/internal/bootstrap/quota_upgrade_integration_test.go
git commit -m "test(bootstrap): 额度升级端到端集成用例"
```

---

## 自检记录（作者已核对）

- **Spec 覆盖**：上游协议(Task1)、数据库(Task2)、API(Task3)、装配(Task4)、生成客户端/文案(Task5)、UI 升级(Task6)、授权跳转(Task7)、测试与门禁(Task8) 均有对应任务。
- **占位符扫描**：无 TBD/TODO、无「实现时再定」；引用的 `newTestServer`/`do`/`newStore`/`assertSchemaVersion`/`newUpstreamTestClient` 均已在仓库中核实存在。
- **类型一致性**：`QuotaUpgradeResult/QuotaUpgradeRecord/QuotaUpgradeFailedError/ErrUpgradeInProgress` 在 Task3 定义、Task4 消费；上游 `QuotaUpgrade/QuotaUpgradeError` 在 Task1 定义、Task4 消费，名称一致。

## 已知未验证项

- `200 APPLIED` / `202 PENDING_SYNC` 真实响应体未取得；实现以防御式默认（缺 `status` 视为 APPLIED）与 CLI 语义为准，需在可升级窗口用真实账号复核后再上线成功路径。

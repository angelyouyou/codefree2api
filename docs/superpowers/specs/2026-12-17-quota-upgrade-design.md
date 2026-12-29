# 控制台「上游额度等级升级」设计

**Status:** ✅ 已实现（2026-12-17），提交范围 `e95eb39..5fa4b16`；逐任务审查全部通过，遗留 Minor 见 `.superpowers/sdd/progress.md`。

## 背景

SRD Cloud 的额度按等级（L1…Ln）发放，额度接口 `GET /api/aebackend/quota/v1/me`
已返回 `canUpgrade` / `nextLevel` / `nextUpgradeAt` / `gradingPending`，但本项目只做了
只读展示：`internal/upstream/quota.go` 不发升级请求，`src/internal/api/quota.go` 只有
`GET /console/api/quota`，前端 `QuotaCard` 无升级入口，也没有任何升级留痕。

上游升级接口已抓包确认（见 `docs/analysis/upstream-quota-billing.md` §6.1）：
`POST /api/aebackend/quota/v1/me/upgrade`，无请求体，鉴权头与额度查询同构，错误体是
`{code, reason, message, requestId}`。本机当前 `L5 / canUpgrade=false` 实测回 `409
LEVEL_NOT_USER_UPGRADABLE`，成功路径 `200 APPLIED` / `202 PENDING_SYNC` 尚未取得真实响应。

同时概览页「账号授权」KPI 卡在授权过期/未授权时只显示一句死文案，用户无处可去。

## 目标

- 控制台内完成「确认 → 代升级 → 刷新额度 → 展示历史」闭环。
- 每次升级尝试（成功 / 受理 / 失败）写入 SQLite，可审计、可在卡片内回看。
- 授权过期或未授权时，账号授权卡片提供「去授权管理」链接。
- 保持现有分层：`api` 不直接持有上游客户端与数据库，由 `bootstrap` 装配。

## 非目标

- 不做自动升级、不做定时任务、不判断「是否值得升级」。
- 不改上游 429 / 流内配额帧语义（见分析文档第 7 节的后续项）。
- 不做多账号、不记录上游其它账号的升级。

## 总体架构

```text
QuotaCard (React)
  │ POST /console/api/quota/upgrade           GET /console/api/quota/upgrades
  ▼
api.handleConsoleQuotaUpgrade            api.handleConsoleQuotaUpgrades
  │ opts.QuotaUpgrade.Upgrade(ctx)          │ opts.QuotaUpgrade.UpgradeHistory(ctx, limit)
  ▼
bootstrap.quotaBackend.Upgrade
  ├─ 并发闸门（同一时刻只发一次）
  ├─ upstream.Client.UpgradeQuota(ctx)      → POST /api/aebackend/quota/v1/me/upgrade
  ├─ store.RecordQuotaUpgrade(entry)        → SQLite quota_upgrades
  ├─ APPLIED：回填额度缓存
  └─ PENDING_SYNC：轮询 FetchQuota 5×500ms，命中新等级则抬为 APPLIED
```

`api` 层只新增接口与 handler；`bootstrap` 负责编排与落库；`store` 只做持久化；
`upstream` 只做协议。与 `server.go` 顶部「api 不 import internal/platform、不持存储与上游」
的约束一致。

## 上游层（internal/upstream）

在 `quota.go` 追加：

```go
// QuotaUpgradePath 是升级端点。
const QuotaUpgradePath = QuotaPath + "/upgrade"

// QuotaUpgrade 是一次升级调用的结果。
type QuotaUpgrade struct {
    Status string // "APPLIED" | "PENDING_SYNC"
    Quota  *Quota // APPLIED 时可能随响应带回；缺省为 nil
}

// QuotaUpgradeError 是升级被拒时的结构化错误（HTTP 409 等）。
type QuotaUpgradeError struct {
    Status     int
    Code       string
    Reason     string
    Message    string
    RequestID  string
}

func (c *Client) UpgradeQuota(ctx context.Context) (*QuotaUpgrade, error)
```

- 请求：`Request{Method: "POST", Path: QuotaUpgradePath, Bearer: true}`，**无 body、不带
  chat 专属头**（`Chat:false`），签名消息为 `POST\nappId\nTS\nNonce`。
- `200`：解析 `{status, quota?}`；缺 `status` 时按 `APPLIED` 处理（防御式默认）。
- `202`：解析 `{status:"PENDING_SYNC"}`。
- 非 2xx：把 `{code,reason,message,requestId}` 解析成 `*QuotaUpgradeError`；同时保留
  `APIError.Unauthorized()` 的判定语义（401/403/406 视为未授权）。
- 不改 `FetchQuota`。

## 存储层（internal/store）

### 迁移

`currentSchemaVersion` 由 `2` 改为 `3`，在 `migrations` 末尾追加：

```sql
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
```

- 迁移只 `CREATE TABLE IF NOT EXISTS`，对已存在库安全，复用现有前向迁移测试机制。
- `status` 取值：`APPLIED` / `PENDING_SYNC` / `FAILED`。

### 读写

新文件 `src/internal/store/quota_upgrades.go`：

```go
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

func (s *Store) RecordQuotaUpgrade(e QuotaUpgradeEntry) (int64, error)
func (s *Store) UpdateQuotaUpgradeResult(id int64, status, toLevel, message string) error
func (s *Store) RecentQuotaUpgrades(limit int) ([]QuotaUpgradeEntry, error)
```

- `RecordQuotaUpgrade`：`Source` 空则填 `console`，`At` 零值用 `s.now()`；返回自增 `id`
  供 PENDING 轮询命中后回填。
- `UpdateQuotaUpgradeResult`：按 `id` 更新 `status`/`to_level`/`message`，`id` 不存在返回错误。
- `RecentQuotaUpgrades`：`limit <= 0` 用 10，上限 50，按 `ts DESC, id DESC`。
- 数据量极小，不做自动清理。

## 装配层（internal/bootstrap）

`quota_backend.go` 扩展：

```go
func newQuotaBackend(client *upstream.Client, rec QuotaUpgradeRecorder) api.QuotaBackend
```

- 新增接口 `QuotaUpgradeRecorder`（由 `*store.Store` 实现），为 nil 时跳过落库；
  `client` 为 nil 时仍返回 nil（与现状一致）。
- `quotaBackend` 同时实现 `api.QuotaBackend` 与 `api.QuotaUpgrader`：
  - `Upgrade(ctx)`：
    1. 取升级前快照（命中缓存或现查一次），记录 `from_level`；
    2. 加互斥：若已有升级在进行，直接返回 `ErrUpgradeInProgress`；
    3. 调 `client.UpgradeQuota`；
       - 成功（含 `PENDING_SYNC`）先落库一行（成功置 `APPLIED`/`PENDING_SYNC`）；
       - `*upstream.QuotaUpgradeError` 落库 `FAILED` + `reason/code/request_id` 并返回；
       - 鉴权类错误落库 `FAILED` 并包一层 `api.ErrQuotaUnauthorized`；
       - 其它错误落库 `FAILED` 后原样返回。
    4. `APPLIED`：用返回的 quota（若有）或立即 `FetchQuota` 回填缓存，返回快照。
    5. `PENDING_SYNC`：轮询 `FetchQuota` 最多 5 次、每次间隔 500ms；一旦等级相对
       `from_level` 发生变化，用 `UpdateQuotaUpgradeResult` 把该行改为 `APPLIED` 并回填
       新快照返回；仍无变化则返回 `PENDING_SYNC` + 最新快照，该行保持 `PENDING_SYNC`。
  - `UpgradeHistory(ctx, limit)`：`rec` 为 nil 返回空；否则 `RecentQuotaUpgrades`。

**落库口径**：一次用户操作只写一行。先以 `PENDING_SYNC` 写入；轮询命中后把该行更新为
`APPLIED`（失败路径写 `FAILED`）。这样历史里不会出现同一操作的两条记录。

`run_startup.go` 装配改为：

```go
qb := newQuotaBackend(up, quotaUpgradeRecorder(st))
opts := api.Options{
    Quota:        qb,
    QuotaUpgrade: asQuotaUpgrader(qb), // qb 为 nil 时返回 nil
}
```

辅助函数必须 nil 安全：`qb` 为 nil 时两个接口字段都为 nil，handler 按未装配处理。

## 接入层（internal/api）

### 接口与 DTO

`quota.go` 追加：

```go
type QuotaUpgrader interface {
    Upgrade(ctx context.Context) (QuotaUpgradeResult, error)
    UpgradeHistory(ctx context.Context, limit int) ([]QuotaUpgradeRecord, error)
}

type QuotaUpgradeResult struct {
    Status string         `json:"status"` // APPLIED | PENDING_SYNC
    Quota  *QuotaSnapshot `json:"quota,omitempty"`
}

type QuotaUpgradeRecord struct {
    FromLevel string    `json:"from_level"`
    ToLevel   string    `json:"to_level"`
    Status    string    `json:"status"`
    Reason    string    `json:"reason,omitempty"`
    Message   string    `json:"message,omitempty"`
    CreatedAt time.Time `json:"created_at"`
}

var ErrUpgradeInProgress = errors.New("已有升级在进行")
```

`Options` 增加 `QuotaUpgrade QuotaUpgrader`。

### 路由

`server.go` 的 `routes()` 增加：

```go
s.mux.HandleFunc("POST /console/api/quota/upgrade", s.handleConsoleQuotaUpgrade)
s.mux.HandleFunc("GET /console/api/quota/upgrades", s.handleConsoleQuotaUpgrades)
```

### 契约

`POST /console/api/quota/upgrade`（无请求体）

| 状态 | 响应体 | 场景 |
| --- | --- | --- |
| `200` | `{"status":"APPLIED","quota":{QuotaSnapshot}}` | 立即生效或轮询已同步 |
| `202` | `{"status":"PENDING_SYNC","quota":{...}}` | 受理但未同步到新等级 |
| `409` | `{"error":{"message","type","code"}}` | 不可升级 / 同日已升 / 升级进行中 |
| `401` | `{"error":{"message","type","code"}}` | 鉴权类失败（上游 401/403/406 统一映射为 401） |
| `503` | `{"error":{"message","type","code"}}` | 未装配或上游不可用 |

- 失败沿用项目既有的 `Server.writeError` OpenAI 信封（与 `/auth/*`、`/console/api/models/refresh` 一致），
  不新造 `{code,reason,message}` 形状；前端 `customFetch` 从 `error.message` 取文案。
- 上游 `reason`（如 `LEVEL_NOT_USER_UPGRADABLE`）由后端映射成稳定 `code`：`upgrade_not_available`
  / `upgrade_in_progress` / `upgrade_unavailable` / `unauthorized`；`message` 为中文可执行文案，
  原始 `reason` 只写日志与 `quota_upgrades` 表。
- 失败一律非 2xx（与只读 `GET /console/api/quota` 的 `200 + available:false` 不同：
  升级是命令式动作，状态码要能区分「动作失败」与「展示数据缺失」）。

`GET /console/api/quota/upgrades?limit=10`

```json
{"items":[{"from_level":"L4","to_level":"L5","status":"APPLIED","created_at":"2026-12-17T13:00:00+08:00"}]}
```

未装配时返回 `{"items":[]}`。

### OpenAPI

`openapi_schemas.go` 的 `openAPISystemPaths` 增加上述两条路径；`openapi_components.go`
注册 `QuotaUpgradeResponse`、`QuotaUpgradeHistoryResponse`、`QuotaUpgradeRecord`。
`make gen-api`（`go run ./cmd/openapi` + `npm run gen:api`）重新生成前端类型。

## 前端（console-src）

### QuotaCard

- 新增 props：`onUpgrade?: () => Promise<QuotaUpgradeResult>`、`loadUpgradeHistory?: () => Promise<QuotaUpgradeRecord[]>`。
  由 `OverviewPage` 注入，卡片本身保持可测。
- `extra` 中仅当 `q.can_upgrade` 为真时显示主按钮「升级到 {next_level}」。
- 点击流程：
  1. `Modal.confirm`：标题「确认升级等级」，正文「将从 {from} 升级到 {to}。升级后额度
     档位会变化且可能不可逆，是否继续？」
  2. 确认后按钮进入 loading 并禁用（防重复）；调用 `onUpgrade()`。
  3. `APPLIED`：`message.success`，用返回 `quota` 更新或 `onRefresh(force)`；重新加载历史。
  4. `PENDING_SYNC`：`message.info`「升级已受理，正在同步新等级…」，`onRefresh(force)`。
  5. 异常：`message.error(err.message)`。
- 卡片底部 `Collapse`「升级历史」：首次展开时调用 `loadUpgradeHistory()`，展示
  `from → to`、状态 Tag（APPLIED/PENDING_SYNC/FAILED）、时间；空态一句话。
- 升级进行中收到 `PENDING_SYNC` 后，`can_upgrade` 的展示交由刷新后的快照决定，不自造状态。

### OverviewPage

- `useOverviewData` 增加 `upgradeQuota`、`loadUpgradeHistory`，基于 `consoleApi` 新方法。
- `QuotaCard` 传入 `onUpgrade`、`loadUpgradeHistory`。
- `client.ts` 增加 `upgradeQuota()`、`getQuotaUpgrades(limit)`（Orval 生成后包一层）。

### 授权卡片跳转（附加需求）

- `KpiItem` 增加可选 `subAction?: { text: string; onClick: () => void }`；`StatCard` 在 `sub`
  之后渲染为链接按钮（`Typography.Link`）。
- `buildAuthKpi`：`auth_status !== 'authorized'` 时 `subAction = { text: t('overview.quotaGoAuth'),
  onClick: () => { window.location.hash = '#auth'; } }`；`authorized` 时不设置。
- 复用现有 `overview.quotaGoAuth`（"去授权管理"），与 QuotaCard 的跳转方式一致。

### 文案（i18n）

`zh-CN/en-US` 的 `common.json` 的 `overview` 下新增：

| key | zh-CN | en-US |
| --- | --- | --- |
| `quotaUpgradeButton` | 升级到 {{level}} | Upgrade to {{level}} |
| `quotaUpgradeConfirmTitle` | 确认升级等级 | Confirm level upgrade |
| `quotaUpgradeConfirmBody` | 将从 {{from}} 升级到 {{to}}。升级后额度档位会变化且可能不可逆，是否继续？ | Upgrade from {{from}} to {{to}}. Quota tiers will change and this may be irreversible. Continue? |
| `quotaUpgradeSuccess` | 升级成功，当前等级 {{level}} | Upgraded successfully to {{level}} |
| `quotaUpgradePending` | 升级已受理，正在同步新等级… | Upgrade accepted, syncing the new level… |
| `quotaUpgradeHistoryTitle` | 升级历史 | Upgrade history |
| `quotaUpgradeHistoryEmpty` | 暂无升级记录 | No upgrade records |
| `quotaUpgradeStatusApplied` | 已生效 | Applied |
| `quotaUpgradeStatusPending` | 同步中 | Pending |
| `quotaUpgradeStatusFailed` | 失败 | Failed |

## 错误处理与安全

- **并发闸门**：`quotaBackend` 用互斥标志保证同一时刻只发一次上游升级；第二个请求回
  `409 UPGRADE_IN_PROGRESS`。前端按钮 loading 为第二道防线。
- **幂等**：上游 `409` 表示当前不可升，直接透传 `reason`，不自动重试。
- **失败不污染缓存**：只有成功/受理才更新额度缓存。
- **审计**：`quota_upgrades` 即审计流水；日志脱敏（不打印 token / 签名）。
- **访问边界**：升级只经本地控制台，沿用现有回环访问约束，不新增外部暴露面。

## 测试用例

### Go 单元测试

| 包 | 用例 |
| --- | --- |
| upstream | `UpgradeQuota` 发 `POST`、路径正确、带 Bearer、不带 chat 头、无 body |
| upstream | `200 {status:APPLIED,quota}` → `APPLIED` 且解析出 quota |
| upstream | `202 {status:PENDING_SYNC}` → `PENDING_SYNC` |
| upstream | `409 {code,reason,message,requestId}` → `*QuotaUpgradeError` 字段齐全 |
| upstream | `401` → 可被 `APIError.Unauthorized()` 识别 |
| bootstrap | APPLIED：更新缓存 + 落库 1 行 |
| bootstrap | PENDING：轮询最多 5 次，命中新等级后返回 APPLIED 且该行更新为 APPLIED |
| bootstrap | PENDING 未命中：5 次后返回 PENDING_SYNC，落库仍为 PENDING_SYNC |
| bootstrap | 409：落库 FAILED（带 reason/code/request_id）并返回错误 |
| bootstrap | 并发：两个并发 Upgrade 只触发一次上游调用，另一个得 `ErrUpgradeInProgress` |
| bootstrap | recorder 为 nil：升级成功但不落库、不 panic |
| api | handler APPLIED（200）、PENDING（202）、409、401、未装配（503）、进行中（409）分支 |
| api | `GET /upgrades` 正常返回、未装配返回空列表、limit 解析 |
| store | `RecordQuotaUpgrade` 写入与默认值（source/at），返回有效 id |
| store | `UpdateQuotaUpgradeResult` 按 id 更新 status/to_level/message；不存在的 id 报错 |
| store | `RecentQuotaUpgrades` 排序、limit 默认与上限 |
| store | v2→v3 前向迁移建表成功、旧库数据不丢 |

### 集成测试

`httptest` 假上游 + 真实 `Store`（临时库），走
`handler → bootstrap → mock upstream → SQLite`，断言响应体与库内一行记录一致。

### 前端测试（vitest）

| 文件 | 用例 |
| --- | --- |
| `quota_upgrade.test.tsx`（新） | `can_upgrade=false` 不显示升级按钮 |
| 同上 | `can_upgrade=true` 显示「升级到 Lx」 |
| 同上 | 点击弹确认框；取消不发请求 |
| 同上 | 确认后调用 `onUpgrade`，按钮 loading 且重复点击不重复调用 |
| 同上 | APPLIED → 成功提示 + `onRefresh` 被调用 |
| 同上 | PENDING_SYNC → 同步中提示 + `onRefresh` 被调用 |
| 同上 | 抛错 → 展示错误 message |
| 同上 | 展开「升级历史」懒加载并渲染 from→to/状态/时间；空态 |
| `overview` 相关（改） | `auth_status='expired'` 出现「去授权管理」并可跳转 `#auth`；`authorized` 不出现 |
| `quota_card.test.tsx`（改） | 现有双环/状态用例保持通过，补充升级按钮存在性 |

### 门禁

- `cd src && go test ./... -race`
- `npm --prefix src/web/console-src test`
- `make gen-api` 后前端类型与后端 schema 一致（CI 校验生成物无 diff）
- 新增 opt-in `TestUpgradeQuotaLive`：缺少 `CODEFREE_*` 环境变量即 `t.Skip`；当前账号
  `canUpgrade=false`，只能验证 `409` 路径，成功路径待可升级窗口复核。

## 风险与未验证

- `200 APPLIED` / `202 PENDING_SYNC` 的真实响应体尚未取得（当前不可升级）。实现按
  CLI 语义与防御式默认（缺 `status` 视为 APPLIED）处理，需在可升级窗口用真实账号复核，
  尤其是 `quota` 字段是否存在。
- PENDING 的「同步成功」判定采用「等级相对升级前发生变化」；若上游升级后等级字符串不变
  但额度提升，可能误判为仍 PENDING，届时以刷新后的 `can_upgrade` 兜底展示。
- 升级是否消耗次数、是否可逆未知，UI 明确标注"可能不可逆"。
- 上游 `202` 是否稳定可被 `customFetch` 当成功接收：`202` 属 2xx，已确认可行。

## 改动清单

- 后端：`upstream/quota.go`、`store/schema.go`、`store/quota_upgrades.go`（新）、
  `bootstrap/quota_backend.go`、`bootstrap/run_startup.go`、`api/quota.go`、
  `api/server.go`、`api/openapi_schemas.go`、`api/openapi_components.go` 及对应测试。
- 前端：`pages/overview/QuotaCard.tsx`、`pages/overview/OverviewPage.tsx`、
  `api/client.ts`、`api/generated/**`（生成）、`i18n/locales/{zh-CN,en-US}/common.json`
  及测试。
- 文档：`docs/analysis/upstream-quota-billing.md` §6.1 已补抓包结论。

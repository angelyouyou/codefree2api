# OpenAPI DTO SSOT 方案与实施计划

> **文档版本**：v1.3
> **体系定位**：L2 设计决策 + 实施计划 · 上位 [设计文档](design-and-implementation.md) §16.2 · 关联 [代码质量](code-quality.md) · 索引：[docs/README.md](../README.md)
> **状态**：已实施（阶段 1–4 完成；实施证据见 §6）
> **触发**：代码审计发现 OpenAPI spec 与 handler 实际响应大面积不一致，生成客户端未被业务代码使用

---

## 1. 问题与决策

### 1.1 现状（审计结论）

当前 `internal/api` 声称 OpenAPI 是单一事实来源，但实际存在三层断裂：

1. **spec 手写**：`openapi_components.go` 的字段与 handler DTO 各自维护；
2. **generated 未消费**：Orval 生成物只在 `src/api/client.ts` 里被调用，返回时全部 `.data as 手写类型`；
3. **CI 检查错位**：`scripts/ci/console.sh` 只校验“spec 重新生成后无 diff”，不校验 spec 与 handler 一致。

典型错位：

| 端点 | spec 旧字段 | handler 实际字段 |
| --- | --- | --- |
| `/healthz` | `version/build_time/platform/listen_addr/db_status/models_count/...` | `status/configuration/database/auth_mode/auth_status/concurrency/...` |
| `/console/api/quota` | 扁平 `five_hour/seven_day` | `{available,reason,message,quota:{...}}` |
| `/auth/codefree/start` | `auth_url/redirect_uri` | `authorization_url/callback_url` |
| `/auth/codefree/status` | `status` | `completed` |
| `/console/api/responses` | 只有 `data` | `object/data/next_cursor` |
| `/console/api/settings` | 无 `platform` | 有 `platform` |

### 1.2 决策

采用**方案 A：以 handler DTO 为 SSOT**。

具体含义：

- Go handler 的响应/请求 DTO 是**字段、类型、必填性**的唯一来源；
- OpenAPI 的 `components.schemas` 由 DTO **反射生成**，不再手写；
- OpenAPI 的 `paths`、参数、operationId、状态码仍由 `openapi_schemas.go` 手写，因为路径语义不属于 DTO；
- 前端类型由这份 OpenAPI 经 Orval 生成，业务代码直接消费生成类型；
- 用契约测试验证“真实 handler 输出符合生成的 schema”，而不是只验证“生成物和 spec 一致”。

不采用方案 B（放弃 generated）。原因：项目已有 Orval 管线和前端类型需求，保留生成链路的价值大于删除成本；问题不是“生成”本身，而是**生成源错了**。

### 1.3 目标

- 改一个 handler DTO 字段，`make gen-api` 后前端类型同步变化；不改 DTO 就不会出现“spec 偷偷多/少字段”；
- `src/types/api.ts` 删除，业务代码不再出现 `as 手写类型`；
- 新增/删除字段时，CI 至少有一层会红：DTO 测试、schema refs 测试、handler 契约测试、前端 typecheck；
- 契约范围明确：**Console/Auth API**，不把 `/v1/*` 网关协议伪装成同一份 spec。

### 1.4 非目标

- 不改变任何运行时 JSON 形状、状态码或业务语义；
- 不把 `/v1/chat/completions`、`/v1/responses`、`/v1/messages`、`/setup.sh` 纳入本 spec；
- 不生成 Go 服务端代码，不引入 Huma/kin-openapi 等框架；
- 不在本计划内拆 `cmd/server`、改 SSE 或修历史页搜索；这些按 §8 的顺序另立提交。

---

## 2. 契约边界

OpenAPI 文档标题保持 `CodeFree 2API Console API`，`info.description` 明确写：

> 本规范覆盖控制台与授权端点（`/healthz`、`/console/api/*`、`/auth/codefree/*`）。`/v1/*` 网关协议遵循 OpenAI/Anthropic 兼容契约，不在本文件范围内。

这样可以避免“SSOT”被误解为“全仓所有 HTTP 接口”。`/v1` 的契约继续由设计文档 §7/§8 和协议测试负责。

---

## 3. 设计

### 3.1 分层

```text
handler DTO（Go struct）
        │ 反射
        ▼
components.schemas（OpenAPI）
        │ OpenAPISpec()
        ▼
openapi.json ──Orval──▶ src/api/generated/models/*.ts
        │                         │
        │                         └──业务页面直接 import
        └──契约测试：真实响应 JSON vs schema
```

职责边界：

| 层 | 负责 | 不负责 |
| --- | --- | --- |
| `internal/api/*.go` DTO | 字段、类型、`json` 标签、必填性 | 路径、operationId |
| `openapi_dto_schema.go` | 反射生成 schema、处理 `time.Time`/指针/数组/map/enum | 业务校验 |
| `openapi_schemas.go` | 路径、方法、参数、operationId、引用哪个 schema | 字段定义 |
| `openapi_test.go` | refs 完整性、关键字段、真实响应契约 | 业务逻辑 |
| 前端 generated | 类型消费 | 手写第二份 contract |

### 3.2 DTO 命名与注册

DTO 可以保持未导出（`healthResponse`、`quotaView`），但 OpenAPI schema 名必须稳定、可读。新增一个显式注册表：

```go
type openAPISchemaDef struct {
    Name  string
    Value any
}

var openAPISchemaDefs = []openAPISchemaDef{
    {"HealthzResponse", healthResponse{}},
    {"Concurrency", concurrencyInfo{}},
    {"QuotaResponse", quotaView{}},
    {"QuotaSnapshot", QuotaSnapshot{}},
    {"QuotaWindow", QuotaWindowSnapshot{}},
    {"RequestHistoryPoint", requestHistoryPoint{}},
    {"RequestHistoryResponse", requestHistoryResponse{}},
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
    {"AuthStartResponse", authStartResponse{}},
    {"AuthCompleteRequest", authCompleteRequest{}},
    {"AuthStatusResponse", authStatusResponse{}},
    {"AuthLogoutResponse", authLogoutResponse{}},
}
```

注册表是“schema 名 → Go 类型”的唯一映射。反射遇到已注册的嵌套结构时输出 `$ref`，不再展开，保证生成的 TypeScript 有独立可命名的类型。

### 3.3 反射规则

生成器只支持契约需要的子集，遇到不支持的类型**直接报错**，不静默退化成 `object`：

| Go 类型 | OpenAPI |
| --- | --- |
| `string` | `{"type":"string"}` |
| `bool` | `{"type":"boolean"}` |
| `int` / `int64` | `{"type":"integer"}`，`int64` 加 `format:int64` |
| `float32/64` | `{"type":"number"}` |
| `time.Time` | `{"type":"string","format":"date-time"}` |
| `*T` | 先递归 `T`，再加 `nullable: true` |
| `[]T` | `{"type":"array","items":...}` |
| `map[string]T` | `{"type":"object","additionalProperties":...}` |
| `json.RawMessage` | `{"type":"object","additionalProperties":true}` |
| 已注册 struct | `$ref` |
| 未注册 struct | 内联 object（仅允许出现在非导出辅助类型） |
| `any` / `interface{}` | **报错**，要求改成显式 DTO |

必填性规则：

- 字段没有 `omitempty` → 进入 `required`；
- 字段有 `omitempty` → 可选；
- 指针类型不自动等于可选：`*string` 无 `omitempty` 是“必填但可为 null”，有 `omitempty` 才是“可选且可 null”；
- `time.Time` 不会被当成 null；零值序列化为 `"0001-01-01T00:00:00Z"`，字段语义由 DTO 注释说明。

枚举/格式用显式 struct tag，避免生成器猜：

```go
type settingsView struct {
    PortMode string `json:"port_mode" openapi:"enum=auto|fixed"`
    ...
}
```

支持的最小 tag 语法：`openapi:"enum=a|b;format=..."`；解析失败在测试中报错。**不**从字段名/注释推断枚举。

### 3.4 路径层

`openapi_schemas.go` 保持手写，但每个 operation 必须引用注册表中的 schema 名：

```go
"/healthz": {
    "get": opDef("system", "getHealthz", "...", "HealthzResponse", "", nil),
},
```

删除 `GenericObject` 作为成功响应的兜底：

- `POST /auth/codefree/complete` → `AuthStatusResponse`；
- `POST /auth/codefree/logout` → `AuthLogoutResponse`；
- 只有真正“任意 JSON”的字段才允许 `additionalProperties`。

路径表仍需覆盖所有 console/auth 路由；`TestOpenAPISpecCoversAllConsoleRoutes` 继续保留。

### 3.5 契约测试

三层测试，缺一不可：

1. **生成器单元测试**（`openapi_dto_schema_test.go`）
   - 每个注册类型都能生成；
   - 指针/`omitempty`/`time.Time`/map/数组规则正确；
   - 不支持的类型会报错；
   - 旧错误字段不存在（healthz 无 `version`、quota 有 `quota`、auth 用 `completed`）。

2. **refs 完整性测试**（`openapi_test.go`）
   - 遍历 `paths.*.*.responses.*.content.*.schema.$ref` 与 `requestBody`，每个 `$ref` 都能在 `components.schemas` 找到；
   - 每个 operation 的 200 schema 不是 `GenericObject`。

3. **真实响应契约测试**（`openapi_contract_test.go`）
   - 表驱动：`method + path + 期望 schema 名`；
   - 用 `httptest` 调真实 handler，拿到 JSON 后按 schema 校验 `required`、类型、`nullable`、`enum`；
   - 覆盖至少：healthz、quota、settings、models、aliases、requests、responses、request-history、model-usage、auth start/status/logout；
   - 对 501/503 端点单独构造依赖，测试错误分支不参与 200 schema 校验。

校验器只实现本计划需要的子集（object/array/string/boolean/integer/number/nullable/enum/`$ref`），不要引入完整 JSON Schema 引擎。

### 3.6 前端消费

1. `make gen-api` / `npm run gen:api` 重新生成；
2. 删除 `src/types/api.ts`；
3. 14 个 import 点改为 `@/api/generated/models`；
4. `consoleApi` 去掉所有 `.data as ...`，让 generated 的返回类型直接流出；
5. 页面只保留**展示层**的 `Partial<T>` 或本地 ViewModel，例如 `AboutPage` 接收 `Partial<HealthzResponse>`，不再复制一份接口字段；
6. 测试夹具如果只构造部分字段，用 `Partial<T>` 或工厂函数，不把生成类型改回 optional。

`src/api/client.ts` 的 `apiFetch` 继续服务 Playground 手拼 `/v1/*` 请求；它不属于 console contract 迁移范围。

---

## 4. 需要改动的文件

| 文件 | 动作 |
| --- | --- |
| `src/internal/api/openapi_components.go` | 删除手写 schema，改为注册表 + 生成入口 |
| `src/internal/api/openapi_dto_schema.go` | 新增：反射生成器、tag 解析、类型规则 |
| `src/internal/api/openapi_dto_schema_test.go` | 新增：生成器单测 |
| `src/internal/api/openapi_schemas.go` | 更新 operation 的 schema 引用 |
| `src/internal/api/openapi_test.go` | 增加 refs 完整性、旧字段回归断言 |
| `src/internal/api/openapi_contract_test.go` | 新增：真实响应契约测试 |
| `src/internal/api/console_api.go` | 把 `consoleListResponse` + `map[string]any` 改成 `requestHistoryResponse` / `modelUsageResponse` |
| `src/internal/api/settings.go`、`health.go`、`quota.go`、`auth.go`、`models.go` | 补 `openapi` tag、确认 DTO 字段/omitempty |
| `src/internal/api/models_refresh.go` | 确认 `modelsRefreshResponse` 注册 |
| `src/cmd/openapi/main.go` | 仅注释/行为确认，不新增命令 |
| `src/web/console-src/openapi.json` | 重新生成并提交 |
| `src/web/console-src/src/api/generated/**` | 重新生成并提交 |
| `src/web/console-src/src/types/api.ts` | 删除 |
| `src/web/console-src/src/api/client.ts` | 去掉 cast，返回 generated 类型 |
| 14 个页面/布局 import | 改为 `@/api/generated/models` |
| `scripts/ci/console.sh` | 增加 Go 契约测试；保留 generated diff |
| `docs/design/design-and-implementation.md` §16.2 | 更新“spec 由 DTO 生成”的说明 |

---

## 5. 兼容性与数据形状

- 不改任何 `json` tag，因此线上响应字节不变；
- 唯一允许的运行时改动是把 `consoleListResponse{Data: []any}` 换成显式结构；输出的键与顺序不变（`encoding/json` 按 struct 字段顺序，测试需固定）；
- 可选字段继续保持 `omitempty`，不借迁移把“可选”改成“必填”；
- 新增 schema 的 `required` 只来自 DTO 的真实序列化行为；如果字段可能缺席，必须加 `omitempty` 或改成指针；
- 旧前端缓存的 `openapi.json` 不影响运行，只影响重新生成。

---

## 6. 实施阶段

### 阶段 0：基线与冻结（0.5 天）

**任务**

- 记录当前 `go test ./...`、`npm run typecheck`、`vitest` 基线；
- 把当前 `openapi.json` 与 generated 目录作为一次独立提交（或 stash），确保后续 diff 可读；
- 在本文档状态改为“实施中”。（本轮直接完成，故状态最终为“已实施”）

**验收**

- 工作树干净，能明确区分“生成差异”和“代码差异”。

### 阶段 1：后端 DTO Schema 生成（1–2 天）

**任务**

1. 新增 `openapi_dto_schema.go`，实现 §3.3 规则；
2. 新增注册表，覆盖 §3.2 全部类型；
3. 把 `console_api.go` 的两个 `[]any` 响应换成显式 DTO；
4. 给 `settingsView.PortMode`、`settingsRequest.PortMode`、`QuotaWindowSnapshot` 等补 `openapi` tag；
5. 重写 `openapi_components.go`，删除手写 `objSchema` 字段表；
6. 更新 `openapi_schemas.go` 的 refs；
7. 加生成器单测。

**验收**

- `go test ./internal/api` 通过；
- `go run ./cmd/openapi` 输出合法 JSON；
- `HealthzResponse` 无旧字段；`QuotaResponse` 有 `quota`；`AuthStartResponse` 用 `authorization_url`；`AuthStatusResponse` 用 `completed`；`ResponsesListResponse` 有 `next_cursor`；`SettingsResponse` 有 `platform`。

### 阶段 2：契约测试与 refs 门禁（1 天）

**任务**

1. 增加 `openapi_contract_test.go` 与轻量 schema 校验器；
2. 覆盖 §3.5 的端点表；
3. 增加 refs 完整性测试；
4. 在 `scripts/ci/console.sh` 中加入 `go test ./internal/api -run OpenAPI`；
5. 增加一条“旧字段不得回归”的断言。

**验收**

- 任何 spec 字段与 handler 响应不一致，`go test ./internal/api` 必红；
- `openapi.json` 的每个 `$ref` 都能解析。

### 阶段 3：前端切换到 generated（1–2 天）

**任务**

1. `npm run gen:api` 生成新客户端；
2. 删除 `src/types/api.ts`；
3. 更新 14 个 import；
4. 去掉 `client.ts` 的 cast；
5. 修 `ModelsPage` 中对旧字段 `name/context_length` 的兼容读取（只保留真实 DTO 字段）；
6. 调整测试夹具为 `Partial<T>` 或完整工厂；
7. 保留 `apiFetch` 给 `/v1/*` Playground。

**验收**

- `grep -R "@/types/api" src` 0 命中；
- `grep -R "as HealthzResponse\\|as QuotaResponse\\|as ResponseItem" src` 0 命中；
- `npm run typecheck`、`npm run lint`、`vitest`、`npm run build` 通过；
- 页面行为不变，测试只改类型/夹具，不改业务断言。

### 阶段 4：文档与 CI 收口（0.5 天）

**任务**

- 更新设计文档 §16.2 与 `cmd/openapi` 注释；
- `docs/README.md` 增加本文档条目；
- 更新本文档状态、验收证据和未验边界；
- 在 CI 中确认 `gen:api` diff 与 Go 契约测试都执行。

**验收**

- `python3 scripts/gates/check-layout.py`、`check-traceability.py` 通过；
- 全量 `python3 scripts/ci.py` 无新增失败（覆盖率/复杂度历史红项单独记录，不在本计划内“修绿”）。

---

### 实施证据（2026-12-15）

已在工作树完成以下改动，命令均在仓库根目录或注明目录执行：

| 验证项 | 命令 | 结果 |
| --- | --- | --- |
| Go 全量测试 | `cd src && GOCACHE=/tmp/cf2-gocache go test ./... -count=1` | 全部包通过 |
| OpenAPI 契约/生成器测试 | `cd src && GOCACHE=/tmp/cf2-gocache go test ./internal/api -run OpenAPI -count=1` | 通过 |
| 规范导出 | `cd src && GOCACHE=/tmp/cf2-gocache go run ./cmd/openapi` | 成功，`openapi.json` 确定性输出 |
| 生成器确定性 | 连续两次 `go run ./cmd/openapi` + `npm run gen:api`，比对文件哈希 | 完全一致 |
| 前端类型 | `cd src/web/console-src && npm run typecheck` | 通过 |
| 前端 lint | `cd src/web/console-src && npm run lint` | 通过 |
| 前端单测 | `cd src/web/console-src && npx vitest run` | 6 个文件 / 38 条用例通过 |
| 前端构建 | `cd src/web/console-src && npm run build` | 通过（仅 Vite chunk 体积提示） |
| i18n | `cd src/web/console-src && npm run check:i18n` | 226 键双语对齐 |

关键落地文件：

- `src/internal/api/openapi_components.go`：仅保留 27 个具名类型注册；
- `src/internal/api/openapi_dto_schema.go`：反射生成器，支持 string/bool/int/int64/float/time.Time/指针/切片/map/注册 struct，未知类型报错；
- `src/internal/api/openapi_contract_test.go`：真实 handler 响应 → schema 校验，覆盖 healthz/quota/settings/models/aliases/requests/history/model-usage/responses GET+DELETE/auth 四端点；
- `src/internal/api/openapi_dto_schema_test.go`：必填/omitempty/nullable/ref/enum/宽泛类型报错；
- `src/internal/api/console_api.go`：`requestHistoryPoint/Response`、`modelUsageItem/Response` 替换 `[]any`；
- `src/internal/api/responses.go`：`responseDetail`（有意开放）与 `deleteResponse`（具名）；
- `src/web/console-src/src/api/client.ts`：删除全部 `as 手写类型`；
- `src/web/console-src/src/types/api.ts`：已删除；
- `src/web/console-src/package.json`：`pregen:api` 清空 generated 目录，防止已删除 schema 的陈旧文件残留；
- `scripts/ci/console.sh`：在生成前执行 `go test ./internal/api -run OpenAPI -count=1`。

实现中的两个有意取舍：

1. `ResponseDetail` 仍是 `map[string]any`：该端点透传上游各协议族的原始响应，强类型化会把协议版本差异带进控制台契约；列表仍用 `consoleHistoryItem` 收敛。
2. 前端 `QuotaCard` 的入参使用 `QuotaCardSnapshot`（对 `QuotaSnapshot` 的局部放宽）仅为测试夹具可构造；生产数据仍来自 generated 的 `QuotaResponse`，没有把生成类型改回 optional。

---

## 7. 提交拆分

建议 5 个提交，每个都能单独回滚：

1. `docs: add OpenAPI DTO SSOT plan`
2. `refactor(api): generate OpenAPI schemas from handler DTOs`
3. `test(api): add OpenAPI refs and handler contract tests`
4. `refactor(web): consume generated API types`
5. `chore(ci,docs): enforce OpenAPI contract and update docs`

不要在一个提交里同时改 DTO、生成物、页面 import 和 CI；否则 review 无法判断失败来自 schema 还是页面。

## 8. 与审计建议顺序的关系

本计划只覆盖审计建议的第 1 步。后续按以下顺序另立任务：

1. **本计划**：契约层可信；
2. 抽 `internal/settings`，去掉 `api -> desktop`；
3. 合并 SSE 头、修历史页搜索 effect；
4. 拆 `cmd/server` 为 `bootstrap` + `desktopapp`；
5. 再处理 `model/store` 类型与平台/自启归位。

理由：第 2–5 步都会改 handler 返回类型或装配方式；如果契约层还是假的，后续每步都无法用 typecheck/契约测试兜底。

---

## 9. 风险与回滚

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 反射生成器覆盖不全 | 某些 DTO 生成失败或退化 | 不支持类型直接报错；注册表测试强制覆盖 |
| `omitempty`/指针语义误判 | 生成类型过严/过松 | 以真实 JSON 契约测试为准；字段级断言 |
| `time.Time` 零值 | 生成 `date-time` 但实际是零值字符串 | DTO 注释说明；契约测试只校验类型 |
| 前端 required 变严 | 测试夹具编译失败 | 用 `Partial<T>` 只限展示层；不把生成类型改回 optional |
| 生成物 diff 巨大 | review 困难 | 阶段 0 先独立提交生成基线；阶段拆分 |
| `/v1` 被误纳入 | 范围失控 | §2 明确边界；标题/描述写清 |

回滚策略：每个阶段独立提交；阶段 1 失败可恢复旧 `openapi_components.go`，不影响运行时；阶段 3 失败可保留后端生成、暂不切前端（但不得长期双类型并存）。

---

## 10. 验收清单

- [x] `go test ./...` 通过；
- [x] `go run ./cmd/openapi` 成功；
- [x] `npm run gen:api` 两次输出哈希一致（提交后 `git diff --exit-code openapi.json src/api/generated` 应在 CI 通过）；
- [x] `npm run typecheck` / `lint` / `vitest` / `build` 通过；
- [x] `src/types/api.ts` 已删除；
- [x] `src/api/client.ts` 无 `as 手写类型`；
- [x] `OpenAPI` 每个 `$ref` 可解析；
- [x] healthz/quota/auth/history/settings 五个历史错位点有回归断言；
- [x] `/v1/*` 未纳入 spec，文档边界已写明；
- [x] 本文件状态与修订记录已更新。

---

## 附录 A：修订记录

| 版本 | 日期 | 变化 |
| --- | --- | --- |
| v1.0 | 2026-12-15 | 首版：确定 handler DTO 为 SSOT、反射生成 schema、契约测试与四阶段实施计划 |
| v1.1 | 2026-12-15 | 阶段 1–4 落地：注册表 + 反射生成、真实 handler 契约测试、前端删除手写类型、CI 增加契约门禁；补 §6.5 实施证据 |
| v1.2 | 2026-12-15 | 新增 `/console/api/requests` 的 `RequestItem` / `RequestsResponse` 契约，覆盖全部协议摘要；契约测试与前端生成类型同步 |
| v1.3 | 2026-12-15 | 修正失效的 ADR 相对链接（`adr/` → `../adr/`）；文档版本头从 v1.0 对齐到当前 v1.3 |

## 附录 C：相关文档

- [设计与实现文档](design-and-implementation.md) §16.2 控制台 API
- [代码质量](code-quality.md) 门禁与函数规模
- [工程目录规划](workspace-layout.md) 目录与生成物规则
- [ADR-0001](../adr/0001-go-single-codebase-dual-platform.md) 单仓双平台

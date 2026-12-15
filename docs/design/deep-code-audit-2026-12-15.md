# CodeFree 2API 深度代码审计报告（结项）

> 审计日期：2026-12-15
> 初始基线：`ae2cff7` 加当时未提交的工作树改动
> 整改提交：`6de8adc`、`811d2c0`、`e2441b8`、`b6e1014`
> 报告状态：审计完成；必须修 4/4 关闭；建议重构 4/5 关闭，1 项保留

## 一、结论

项目的模块化基础是成立的：HTTP 协议层、上游客户端、授权生命周期、SQLite 存储、桌面壳各有边界，依赖注入以接口为主，前端也有 dependency-cruiser 分层规则。

真正的问题集中在四处：

1. OpenAPI 声称是 SSOT，但与 handler 实际响应大面积不一致，生成客户端基本没被业务使用；
2. `internal/api` 穿透到 `desktop` / `store` 的具体类型；
3. `cmd/server` 过厚，CLI、装配、生命周期、桌面壳、防火墙混在一起；
4. 若干具体缺陷：SSE 头重复、历史页搜索被空查询覆盖、模型目录同步时间重启丢失。

本轮已把四项全部修掉。必须修项没有部分关闭；建议重构中只剩 `api.Options` 作为
有明确理由的保留项，不再把它算作整改遗漏。

## 二、必须修

### M1 OpenAPI / 生成客户端漂移（已关闭）

**原问题**

`openapi.go` 的注释声称 spec 是唯一事实来源，但 health、quota、auth、history、settings 等响应与 handler 实际结构不一致；前端生成类型也没有被业务代码真正使用。

**处理**

- 以 handler DTO 作为 OpenAPI SSOT，新增 `src/internal/api/openapi_dto_schema.go`；
- 用 `src/internal/api/openapi_contract_test.go` 校验 spec 与 DTO 一致，漂移会直接失败；
- 前端改为消费 `src/web/console-src/src/api/generated/`，不再维护一份手写 `types/api.ts`。

**验证**

`go test ./internal/api` 与前端 `npm run typecheck` 均通过；生成客户端类型已进入页面和 `consoleApi`。

### M2 `internal/api` 越层依赖 `desktop` / `store`（已关闭）

**原问题**

- `server.go` 直接 import `internal/desktop`，`SwitchPort`、`ProbePort`、settings 默认值都使用桌面类型；
- `console_api.go`、`responses.go`、`record.go` 直接使用 `store.*` 记录类型；
- 包边界门禁只检查 `internal/platform`，没有覆盖这条依赖。

**处理**

- 抽出中性包 `src/internal/settings`，`api` 不再 import `internal/desktop`；
- `bootstrap` 负责把桌面设置适配为 `settings.Settings`；
- 新增中性记录包 `src/internal/contract/records.go`，定义 `StoredResponse`、`RequestRecord`、
  `ModelUsage`、`ModelSpec`、`Alias` 与 `ErrInvalidCursor`；
- `store` 用类型别名保留公开名字，`*store.Store` 的方法集不变，仍直接满足 API 端口；
- `api` 的 `ResponseStore`、`ConsoleData`、`RequestRecorder` 全部改用 `contract` 类型
  （`src/internal/api/responses.go:29-39`、`console_api.go:51-63`、`record.go:23-27`）；
- `check-package-boundary.py` 新增直接依赖禁令：`api` 不得 import `desktop`/`store`，
  `model` 不得 import `store`（`scripts/gates/check-package-boundary.py:39-44`）。

**验证**

`grep` 确认 `src/internal/api` 与 `src/internal/model` 生产代码均无 `internal/store`；
包边界门禁 16 个核心包全部通过。

**结论**：`api → desktop` 与 `api → store` 均已关闭。HTTP 层现在只依赖中性记录与端口接口。

### M3 SSE 写出重复、协议头不一致（已关闭）

**原问题**

chat、Anthropic、Responses 三套 SSE 各写一份响应头，`Connection`、`Cache-Control`、`X-Accel-Buffering` 的组合不一致。

**处理**

统一到 `src/internal/api/sse.go` 的 `beginSSEStream`，三套协议共用同一组响应头；解码侧仍复用原有 SSE decoder。

**验证**

`internal/api` 全量测试通过，SSE 相关用例覆盖 chat / Anthropic / Responses 三条路径。

### M4 历史页搜索请求缺陷（已关闭）

**原问题**

搜索输入变化会触发一次带空查询的请求，覆盖掉刚拿到的搜索结果；effect 依赖也不完整。

**处理**

历史页改为客户端过滤已加载行：

- `src/web/console-src/src/pages/history/HistoryPage.tsx:116`
- 过滤逻辑在 `HistoryPage.tsx:118-124`

搜索不再发请求，也不会被空查询覆盖；轮询仍按原间隔刷新。

**验证**

前端 `vitest` 41 例通过，历史页删除、搜索、轮询路径均有覆盖。

## 三、建议重构

### R1 拆分 `cmd/server`（已关闭）

原 `cmd/server` 同时承担参数解析、装配、生命周期、授权编排、桌面壳、防火墙和设置存储。现在：

- `src/cmd/server/main.go` 只保留版本变量、`runtime.LockOSThread`、`bootstrap.Run` 和退出码；
- 启动装配、服务循环、生命周期、授权编排、防火墙移到 `src/internal/bootstrap`；
- 托盘、菜单栏、自检、自启、平台 CGO 移到 `src/internal/desktopapp`；
- 参数消费规则移到 `src/internal/cliargs`。

`cmd/server` 现在只剩 `main.go` 与 Windows 资源段。覆盖率注册表和 CI 门禁路径已同步。

### R2 平台/自启归位（已关闭）

已完成：

- 防火墙命令从 `internal/desktop` 迁入 `internal/platform/firewall.go`，`bootstrap` 只负责打印；
- 自启配置集中到 `src/internal/autostart/config.go`，`launchd.go` 不再 import `internal/desktop`；
- `desktopapp` 只保留平台适配层；
- `internal/desktop` 现在只保留菜单模型与图标资产，不再承担防火墙或自启配置；
- 桌面设置类型移入 `internal/settings`。

自启测试随实现迁到 `src/internal/autostart/config_test.go`，覆盖率注册表中的
`TC-MAC-05`、`TC-WIN-03`、`TC-OPS-08` 已同步。

### R3 `internal/model → internal/store` 类型耦合与同步时间（已关闭）

已完成：

- `src/internal/model/catalog.go:137` 的 `loadStoredModels` 从持久化记录的 `UpdatedAt` 恢复 `lastSyncedAt`；
- 旧库没有可用时间时保持零值，不编造同步时间；
- 新增真实 SQLite 往返测试；
- `model.Persistence` 改用 `contract.ModelSpec` / `contract.Alias`（`catalog.go:94-104`），
  领域层不再 import `store`。

**边界说明**：`contract` 不是 HTTP DTO，而是跨层持久化记录。协议响应结构仍由
`api` 自己定义，二者没有合并。

### R4 前端契约层与数据层（已关闭）

已完成：

- 删除手写 `types/api.ts`，页面改用 generated 类型；
- `consoleApi` 内部改为调用 generated client，不再维护第二套手写请求；
- 历史页搜索改为客户端过滤；
- 新增统一 `src/web/console-src/src/hooks/usePolling.ts`，轮询收敛到 App、Auth、History、Overview 四处；
- 页面隐藏时暂停，恢复可见时立即补一次；授权轮询用 `enabled` 按需启停；
- `ToolsPage` 初始化模型的 effect 去掉 `[model]` 依赖，避免保存模型选择后重复拉取目录；
- 新增 `src/web/console-src/src/test/usePolling.test.tsx` 覆盖立即执行、间隔、卸载清理与可见性恢复。

**保留的实现选择**：`constants/index.ts` 仍是统一出口，`consoleApi` 仍做错误归一化。
两者不影响分层与数据流，作为低风险实现细节保留，不再列为整改项。

### R5 `api.Options` 与路由装配（保留）

`api.Options` 仍有 22 个注入字段，`buildAPIServer` 仍集中组装。它是组合根的依赖参数，
每个字段都有明确用途；继续拆会引入一层转发结构，收益低于迁移成本。当前按
“可接受的技术债”保留，不作为阻塞项，也不声称本轮关闭。

## 四、可接受 / 正面

- `store` 按职责分文件，迁移和查询边界清楚；
- `auth` 的 PKCE、刷新、登出生命周期完整，测试覆盖真实状态转换；
- `upstream` 把错误分类、请求签名、目录发现分开；
- 协议转换（OpenAI / Anthropic / Responses）与 SSE 解码有独立测试；
- 依赖注入以接口为主，没有包循环；
- 前端 dependency-cruiser 0 violations；
- `internal/bootstrap` / `internal/desktopapp` 的拆分让组合根和平台壳不再污染业务包。

## 五、验证与残余风险

本轮实际执行（2026-12-15，提交 `b6e1014`）：

- `go test ./...`：通过；
- `go test -tags desktop ./...`：通过；
- `go vet ./...`：通过；
- Windows amd64、Linux amd64 交叉构建：通过；
- `make lint`：通过；2292 个函数复杂度全绿，重复代码 0.60%；`staticcheck` 未安装，跳过；
- 前端 `typecheck`、`eslint`、`check:i18n`、`lint:deps`、`check:comments`、`vitest`：通过
  （7 个测试文件、41 例）；
- `scripts/ops/coverage.py --run --write docs/reports/coverage.md`：104 条通过，3 条因缺
  PowerShell/macOS 环境跳过，0 失败；
- macOS `.app` 重建：通过；bundle 校验 7/7、`-desktop-selftest` 8/8、打包二进制 `/healthz` 200；
- 新 DMG：`dist/release/codefree2api_0.0.1.1_macos_arm64.dmg`，
  SHA-256 `531564d08031ba2da4edc04b93aed5158f59774d0c32c84bf3dbd22497ca00d1`。

残余风险：

1. `internal/contract` 记录形状仍带持久化语义；替换存储后端时字段映射要一起改，但它不污染 HTTP 协议 DTO；
2. `api.Options` 字段较多，新增依赖的边际成本仍高（明确保留，见 R5）；
3. `constants/index.ts` 仍是一个统一出口，未按 UI/运行时/API 再拆分；
4. `modernc.org/sqlite` 仍是纯 Go 实现，极端并发下的性能没有专项压测。

## 六、CI 防回归

审计发现的问题不能只靠"这次改对了"，已把可静态判定的结构约束接入 CI：

- **M1 / OpenAPI 漂移**：`scripts/ci/console.sh` 先跑 `go test ./internal/api -run 'OpenAPI'`，
  再重新生成 `openapi.json` 与前端客户端，`git diff --exit-code` 发现漂移即失败；
- **M2 / R3 越层依赖**：`check-package-boundary.py` 在 CI 的 `platform-isolation` job 中执行，
  直接 import `store`/`desktop` 即失败；
- **M3 / SSE 协议头**：新增 `scripts/gates/check-audit-regressions.py`，断言
  `beginSSEStream` 只定义一次，`internal/api` 其他生产文件不得再手写 `X-Accel-Buffering`
  或 `text/event-stream`；
- **M4 / 历史搜索**：`src/web/console-src/src/test/pages.test.tsx` 记录搜索前的请求次数，
  输入搜索词后断言请求次数不变，防止空查询或搜索请求覆盖本地过滤；
- **R1 / 入口变厚**：同一守卫断言 `cmd/server` 只有 `main.go`、不超过 80 行、只有
  `func main`，且只 import 标准库与 `internal/bootstrap`；
- **R2 / 归属回退**：同一守卫断言 `platform/firewall.go`、`autostart/config.go` 存在，
  旧的 `desktop/firewall.go` 不得复活，`launchd.go` 不得重新 import `internal/desktop`；
- **R4 / 轮询散落**：同一守卫只允许 `hooks/usePolling.ts` 出现 `setInterval`，并要求
  App / Auth / History / Overview 四个页面继续使用 `usePolling`。

守卫自身带 `--self-test` 负向样本，已接入 `scripts/ci/guard.sh`、`scripts/ci/go-verify.sh`、
`make lint`、`scripts/ci.py --quick` 和 `.github/workflows/reusable-guard.yml`；坏样本必须先被报出，
否则门禁本身失败。

## 七、一句话总结

审计报告已完成，必须修 4 项全部关闭；`cmd/server` 拆分、契约 SSOT、SSE 统一、历史搜索、
同步时间、`contract` 解耦、平台/自启归位和前端轮询收敛都已落地。唯一保留项是
`api.Options`，理由与边界见 R5。

---

## 后续校正（2026-12-15，审计结项后）

本文是审计当时（基线 `ae2cff7`，2292 个函数）的快照，以下事实已变化，正文数字不回改：

- **staticcheck 已安装并接入**：审计时“未安装、跳过”的告警已修复，提交 `ff1a97e`；
  `make lint` 现在会真正执行 staticcheck，而不是静默跳过。
- **函数规模已重新统计**：当前门禁扫描 **2381 个函数**、0 超限、0 豁免；本文的 2292 是审计时点。
- **覆盖率口径已校正**：当前核心包 **91.2%（4889/5362）**、全量 **90.1%（5599/6216）**，
  详见 [代码质量](code-quality.md) 与 [覆盖率报告](../reports/coverage.md)。
- **前端用例数已增至 49 例**：本文的 41 例是审计时点；本轮补了同步 0 新增提示、
  额度失败可操作提示、调试台协议切换、Responses 推理强度/工具/留档与设置页导航替身等覆盖缺口，
  当前 8 个测试文件、49 例通过。

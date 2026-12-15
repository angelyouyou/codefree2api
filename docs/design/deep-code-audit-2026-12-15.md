# CodeFree 2API 深度代码审计报告（结项）

> 审计日期：2026-12-15
> 初始基线：`ae2cff7` 加当时未提交的工作树改动
> 整改提交：`6de8adc`、`811d2c0`、`e2441b8`
> 报告状态：审计完成；必须修 3/4 关闭，1 项部分关闭；建议重构 1/5 关闭，3 项部分完成，1 项保留

## 一、结论

项目的模块化基础是成立的：HTTP 协议层、上游客户端、授权生命周期、SQLite 存储、桌面壳各有边界，依赖注入以接口为主，前端也有 dependency-cruiser 分层规则。

真正的问题集中在四处：

1. OpenAPI 声称是 SSOT，但与 handler 实际响应大面积不一致，生成客户端基本没被业务使用；
2. `internal/api` 穿透到 `desktop` / `store` 的具体类型；
3. `cmd/server` 过厚，CLI、装配、生命周期、桌面壳、防火墙混在一起；
4. 若干具体缺陷：SSE 头重复、历史页搜索被空查询覆盖、模型目录同步时间重启丢失。

本轮已把第 1、3、4 项和大部分第 2 项修掉；`api → store` 的类型级耦合仍是明确的残余项，不能声称整改全部收口。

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

### M2 `internal/api` 越层依赖 `desktop` / `store`（部分关闭）

**原问题**

- `server.go` 直接 import `internal/desktop`，`SwitchPort`、`ProbePort`、settings 默认值都使用桌面类型；
- `console_api.go`、`responses.go`、`record.go` 直接使用 `store.*` 记录类型；
- 包边界门禁只检查 `internal/platform`，没有覆盖这条依赖。

**处理**

- 抽出中性包 `src/internal/settings`，`api` 不再 import `internal/desktop`；
- `bootstrap` 负责把桌面设置适配为 `settings.Settings`；
- `check-package-boundary.py` 增加组合层例外，同时继续强制业务核心包与 `platform` 解耦。

**仍存在的残余**

`api` 仍直接使用 `store` 类型：

- `src/internal/api/console_api.go:17`
- `src/internal/api/responses.go:26`
- `src/internal/api/record.go:15`

这与原报告建议的“API DTO 不复用 store 记录类型”仍有差距。当前没有包循环，测试也通过，但 HTTP 层还不能完全脱离存储实现做替换。

**结论**：`api → desktop` 已关闭；`api → store` 类型耦合保留，作为下一轮重构项。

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

- `src/web/console-src/src/pages/history/HistoryPage.tsx:115`
- 过滤逻辑在 `HistoryPage.tsx:122-127`

搜索不再发请求，也不会被空查询覆盖；轮询仍按原间隔刷新。

**验证**

前端 `vitest` 39 例通过，历史页删除、搜索、轮询路径均有覆盖。

## 三、建议重构

### R1 拆分 `cmd/server`（已关闭）

原 `cmd/server` 同时承担参数解析、装配、生命周期、授权编排、桌面壳、防火墙和设置存储。现在：

- `src/cmd/server/main.go` 只保留版本变量、`runtime.LockOSThread`、`bootstrap.Run` 和退出码；
- 启动装配、服务循环、生命周期、授权编排、防火墙移到 `src/internal/bootstrap`；
- 托盘、菜单栏、自检、自启、平台 CGO 移到 `src/internal/desktopapp`；
- 参数消费规则移到 `src/internal/cliargs`。

`cmd/server` 现在只剩 `main.go` 与 Windows 资源段。覆盖率注册表和 CI 门禁路径已同步。

### R2 平台/自启归位（部分完成）

已完成：

- 自启逻辑集中到 `src/internal/autostart/launchd.go`，可在非 darwin 平台单测；
- `desktopapp` 只保留平台适配层；
- 桌面设置类型移入 `internal/settings`。

仍保留：

- `src/internal/desktop/` 仍有菜单、图标、防火墙实现；
- `desktopapp` 与 `internal/desktop` 的职责还需再收一次，尤其是 firewall 仍偏“桌面”而不是“平台命令生成”。

### R3 `internal/model → internal/store` 类型耦合与同步时间（部分完成）

已完成：

- `src/internal/model/catalog.go:137` 的 `loadStoredModels` 从持久化记录的 `UpdatedAt` 恢复 `lastSyncedAt`；
- 旧库没有可用时间时保持零值，不编造同步时间；
- 新增真实 SQLite 往返测试。

仍保留：

- `model.Persistence` 仍直接使用 `store.ModelSpec` / `store.Alias`（`catalog.go:101-105`）；
- 领域模型与存储 DTO 尚未分离。

### R4 前端契约层与数据层（部分完成）

已完成：

- 删除手写 `types/api.ts`，页面改用 generated 类型；
- `consoleApi` 内部改为调用 generated client，不再维护第二套手写请求；
- 历史页搜索改为客户端过滤。

仍保留：

- 轮询仍分散在 `App.tsx`、`AuthPage.tsx`、`HistoryPage.tsx`、`OverviewPage.tsx`，没有统一 `usePolling`；
- `constants/index.ts` 仍是跨域常量集合；
- `consoleApi` 作为薄封装仍承担错误归一化，是否保留应在契约稳定后再决定。

### R5 `api.Options` 与路由装配（保留）

`api.Options` 仍有约 24 个注入字段，`buildAPIServer` 仍集中组装。它是组合根的依赖参数，每个字段都有明确用途；继续拆会引入一层转发结构。当前按“可接受的技术债”保留，不作为阻塞项。

## 四、可接受 / 正面

- `store` 按职责分文件，迁移和查询边界清楚；
- `auth` 的 PKCE、刷新、登出生命周期完整，测试覆盖真实状态转换；
- `upstream` 把错误分类、请求签名、目录发现分开；
- 协议转换（OpenAI / Anthropic / Responses）与 SSE 解码有独立测试；
- 依赖注入以接口为主，没有包循环；
- 前端 dependency-cruiser 0 violations；
- `internal/bootstrap` / `internal/desktopapp` 的拆分让组合根和平台壳不再污染业务包。

## 五、验证与残余风险

本轮实际执行：

- `go test ./...`：通过；
- `go test -tags desktop ./...`：通过；
- Windows amd64、Linux amd64 交叉构建：通过；
- `go vet ./...`：通过；
- `make lint`：通过；复杂度门禁全绿，重复代码 0.60%；
- 前端 `typecheck`、`eslint`、`check:i18n`、`lint:deps`、`vitest`：通过；
- macOS `.app` 重建、`-desktop-selftest` 8/8、bundle 校验 7/7、打包二进制 `/healthz` 200：通过。

残余风险：

1. `api → store` 类型耦合仍在，替换存储实现时需要改 handler；
2. `internal/model` 仍依赖 `store` DTO，领域层不是完全独立；
3. 前端轮询和常量仍未收敛；
4. `api.Options` 字段较多，新增依赖的边际成本仍高；
5. `modernc.org/sqlite` 仍是纯 Go 实现，极端并发下的性能没有专项压测。

## 六、一句话总结

审计报告已完成，必须修项已关闭 3 项、部分关闭 1 项；`cmd/server` 拆分、契约 SSOT、SSE 统一、历史搜索和同步时间都已落地，剩余工作主要是 `api → store` 类型解耦和前端轮询收敛。

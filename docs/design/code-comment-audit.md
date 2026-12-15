# 代码注释审计（文件头 / 导出符号 / 测试函数）

> **体系定位**：L3 实现规范（含历史批次） · 上位 [设计文档](design-and-implementation.md) §11 · 读者：开发 · 索引：[docs/README.md](../README.md)

> 审计对象：`src/` 下全部 Go 源码（**90 个文件、19455 行**（注释 2716 行、代码 15239 行、空行 1500 行；注释占非空行 **15.1%**）；另含 `src/web/console` 4 个前端资产共 2182 行（注释 56 行），全仓合计 94 文件 / 21637 行 / 注释占比 12.8%。第十五批（2026-12-10，`/setup.sh` 接入 + panic 兜底）新增 5 文件：`internal/setup/{setup,setup_test}.go`、`internal/setup/assets/setup.{sh,ps1}`（内嵌资产，非 Go）、`internal/api/{setup_http,setup_http_test}.go`，`middleware.go` 增 `withRecover`；第十四批（2026-12-10，控制台后端数据面）新增 4 文件：`internal/api/{console_api,record,console_api_test,record_test}.go`。第十二批（Responses 兼容面）新增 2 文件：`internal/api/{responses,responses_test}.go`；第十一批（Anthropic 兼容面）新增 2 文件：`internal/api/{anthropic,anthropic_test}.go`；第十批（chat 端点）新增 6 文件：`internal/api/{chat,sse}.go` 及 2 个用例、`internal/upstream/chat.go` 及 1 个用例；第九批新增上游层 9 文件：`internal/upstream/{sign,client,discover}.go` 及其 3 个用例、`cmd/server/{upstream_wire,upstream_wire_test}.go`、`internal/api/{models_refresh,models_refresh_test}.go`（净增 9）。第八批：PKCE 链路 6 文件：`internal/auth/{pkce,login}*.go` 4 个、`internal/api/auth*.go` 2 个、`cmd/server/authflow*.go` 2 个（净增 6）。第七批：`internal/auth` 5 文件（52 文件 / 9,203 行 / 15.3%）。第六批：47 文件 / 7,770 行 / 注释 1,182 / 15.2%，新增 `internal/platform/singleton*.go` 6 文件。第五批：41 文件 / 7,276 行 / 注释 1,067 / 14.7%，新增 `internal/model` 等 7 文件。第四批：34 文件 / 5,766 行 / 注释 865 / 15.0%，新增 `internal/store` 3 文件。第三批：**31 个文件、4,607 行**（注释 715 行、代码 3,430 行；占比 15.5%），新增 `internal/logging` 2 文件 + `internal/api/middleware.go` 及其用例。更早快照：**27 个文件、3,437 行**，其中注释 548 行、代码 2,576 行、空行 313 行；注释行占比 **15.9%**。首轮 15 文件 2,054 行）
> **口径提示（2026-12-15）**：上面的 90 文件 / 19455 行是**首轮批次快照**，最新第十六批已到
> **147 个 Go 文件 / 34983 行**（注释 6096 行，占非空行 18.9%）；`src/web/console` 四资产已随
> React/Vite 重构移除，现行前端在 `src/web/console-src`。历史批次数字只用于回看，不代表当前规模。
> 第十六批（2026-12-13，函数规模重构）：未新增业务功能，但为把全部函数压到圈复杂度≤10/NBNC≤50，
> 生产代码新增 8 个文件（`cmd/complexity` 2 个、`cmd/server/{args,run_startup,run_serve,run_shutdown,desktop_selftest_common}.go`、
> `internal/api/wire.go`），拆分出大量具名 helper；当前 `docaudit` 扫描 **147 个 Go 文件 / 34983 行（注释 6096 行，占非空行 18.9%）**，
> R1–R4 全绿。口径与门禁见《代码质量门禁》。
> 审计日期：2026-12-10（首轮 2026-12-09；第十五批复核同日）
> 审计触发：用户要求检查"文件头 / 函数头 / 关键定义 / 关键函数流程"四类注释的完善性
> 结论：**首轮发现 36 处违规，全部修复；现由可执行守卫把关，`go test ./internal/docaudit/` 全绿**
> 关联文档：《设计与实现文档》§4.5、§11.1.1、§14.2；《文档审计记录》§8

---

## 1. 审计方法：先用机器取清单，再人工判内容

注释质量有两个维度，混在一起审必然变成"凭感觉"：

| 维度 | 特征 | 本次做法 |
|---|---|---|
| **存在性**（有没有） | 可机械判定：文件有没有头注释、导出符号有没有文档 | 写 AST 守卫 `src/internal/docaudit/docaudit_test.go`，把 4 条硬规则变成断言，一次输出全部违规 |
| **有效性**（讲没讲清） | 不可机械判定：注释是否解释了"为什么"、是否与代码同步 | 人工逐文件通读，重点核对 5 条关键流程（见 §4），并抽查注释与实现是否矛盾 |

只做前者会得到"注释率很高但全是废话"的代码；只做后者会漏掉整片没有注释的导出 API。两者都做，才能既覆盖全面又可复跑。

守卫的四条规则（代码里的编号与本文一致）：

| 规则 | 内容 | 为什么这样定 | 违反时的判定 |
|---|---|---|---|
| R1 文件头 | 每个 `.go` 文件在 `package` 之前必须有注释，且至少一个注释组含**文件名**或 `Package <name>` | 仓库里同名函数很多（`set`/`apply`/`validate`），看 diff 时第一眼要靠文件名定位职责；同时强制"这个文件为什么存在" | 报 `R1 文件头缺失` |
| R2 导出符号 | 导出函数/方法/类型必须有文档；**导出结构体的每个字段**同样 | `Config` 的 17 个字段是跨包契约（`cmd/server` 会读），字段无注释等于让人猜单位与默认值 | 报 `R2 …缺少文档注释` |
| R3 常量/变量 | 导出常量/变量必须有注释，组注释或逐项注释均可 | 默认值、字段名常量是"配置即文档"的关键，但逐个注释 30 条会淹没信息，故允许组注释 | 报 `R3 …缺少注释` |
| R4 测试函数 | `Test*/Benchmark*/Fuzz*` 必须有注释，说明"验证什么" | 测试是最容易被后人误改的地方，没有意图说明就分不清"该改测试"还是"真回归" | 报 `R2/R4 …缺少文档注释` |

两条软约定（不入守卫，人工评审）：

- **S1 写"为什么"，不写"做什么"**：`// 删除文件` 这类复述代码的注释一律不写；必须写的是不变量、取舍、坑（例：`normalize` 为什么去掉末尾 `/`）。
- **S2 关键流程必须有分段说明**：跨 3 步以上的函数，每步一行注释，编号与文档章节对应。

---

## 2. 首轮检查结果：36 处违规

`go test ./src/internal/docaudit/ -run TestCommentRules` 首轮输出（修复前）：

| 类别 | 处数 | 分布 | 严重度 |
|---|---|---|---|
| R1 文件头缺失 | 11 | `config/{env,file,flags,validate}.go`、`config_test.go`、`platform/datadir_{windows,darwin,other}.go`、`platform/datadir_test.go`、`console/embed_test.go` | 中（可维护性） |
| R2 导出字段无文档 | 17 | `Config` 全部 17 个导出字段 | **高**（跨包契约无说明，单位/默认值靠猜） |
| R3 常量无注释 | 3 | `AuthModeAuto/OAuth/Environment`（各自有注释但常量块无组注释——**属守卫过严，已修规则**） | 低（规则缺陷） |
| R4 测试函数无注释 | 5 | `TestInvalidAuthMode`、`TestListenAddrInvalid`、`TestMaxConcurrentInvalid`、`TestRetentionParsing`、`TestEnsureDirEmpty` | 中 |
| **合计** | **36** | | |

其中 R3 那 3 处是我的规则写错了（逐项注释被误判），正确做法是"组注释或逐项注释任一存在即达标"，已改规则而不是改代码——**不能为了让检查通过而写冗余注释**。

修复后：`注释规范检查通过：15 个 Go 文件`（0 违规）；第二批落地后为 `27 个 Go 文件`（0 违规）。

---

## 3. 修复后的量化指标

| 文件 | 总行 | 注释行 | 代码行 | 注释占非空行 | 判断 |
|---|---|---|---|---|---|
| `internal/config/config.go` | 410 | 102 | 275 | 27.1% | 合理（配置契约 + 七步流程） |
| `internal/config/config_test.go` | 557 | 37 | 478 | 7.2% | 合理（表驱动用例以数据为主） |
| `internal/config/env.go` | 57 | 11 | 41 | 21.2% | 合理 |
| `internal/config/file.go` | 123 | 16 | 96 | 14.3% | 合理 |
| `internal/config/flags.go` | 135 | 15 | 110 | 12.0% | 合理 |
| `internal/config/validate.go` | 99 | 12 | 79 | 13.2% | 合理 |
| `internal/docaudit/docaudit_test.go` | 281 | 31 | 227 | 12.0% | 合理（规则文件，逐条说明 + 反证用例） |
| `internal/platform/datadir.go` | 58 | 16 | 36 | 30.8% | 合理（含 0700 安全理由） |
| `internal/platform/datadir_windows.go` | 30 | 6 | 18 | 25.0% | 合理 |
| `internal/platform/datadir_darwin.go` | 25 | 6 | 13 | 31.6% | 合理 |
| ~~`internal/platform/datadir_linux.go`~~ | — | — | — | — | 已删除（ADR-0005：Linux 不再交付） |
| `internal/platform/datadir_other.go` | 24 | 5 | 13 | 27.8% | 合理 |
| `internal/platform/datadir_test.go` | 93 | 10 | 76 | 11.6% | 合理 |
| `web/console/embed.go` | 27 | 12 | 9 | 57.1% | 偏高但正常（短文件，主体就是说明） |
| `web/console/embed_test.go` | 107 | 8 | 89 | 8.2% | 合理 |
| **合计** | **2,054** | **293** | **1,576** | **15.7%** | 注释:代码 ≈ 1:5.4 |

说明：不设"注释率必须 >X%"的硬指标——注释率与复杂度不必然相关，硬指标会诱发凑数注释。这里只记录基线，用于发现"某文件注释率骤降"这种异常。

---

## 4. 逐文件结论：四类注释的覆盖情况

| 文件 | 文件头 | 导出符号/关键定义 | 关键流程注释 | 状态 |
|---|---|---|---|---|
| `config.go` | ✅ 包文档 + §4.1~4.4 依据 | ✅ 包文档、3 个 AuthMode（逐项）、5 个默认值（组）、5 个来源标记（组）、17 个字段名（组）、`Config` 17 字段（逐字段）、`Options` 5 字段（逐字段） | ✅ `LoadWith` 七步逐步编号；`set`/`setBool` 解释"为什么 panic"；`normalize` 解释去尾斜杠；`resolveDataDir` 解释不重复探测 | **合格** |
| `file.go` | ✅ 新增 | ✅ `fileConfig`（含"刻意不含 token"的安全理由） | ✅ 稀疏合并语义、`str` 闭包三段行为、未知键拒绝、相对路径展开 | **合格** |
| `env.go` | ✅ 新增 | ✅ `envSpecs` 结构与两个字段 | ✅ 空值语义、为何部分变量无前缀 | **合格** |
| `flags.go` | ✅ 新增 | ✅ `flagValues` 与 `set` 表 | ✅ `fs.Visit` 判定显式设置的**原因**（否则会盖掉 env/file）、`Usage` 置空原因、`parseRetention` 双写法 | **合格** |
| `validate.go` | ✅ 新增 | ✅ `Validate` 契约（error vs warning） | ✅ 幂等实现方式、非回环告警的安全含义、https 例外、空主机名不算回环 | **合格** |
| `datadir.go` | ✅ 包文档 + §4.3/§9.4 依据 | ✅ `ErrNoDataDir`、3 个导出函数、返回三元组语义 | ✅ 三级探测顺序、`EvalSymlinks` 为何必要、**0700 与 token 同目录的关系** | **合格** |
| `datadir_{windows,darwin,other}.go` | ✅ 新增（置于 `//go:build` 之上） | ✅ `platformDataDir` / `platformSupported` 各一处 | ✅ 各自路径惯例与依据章节；非交付平台明确"能编译不等于支持" | **合格** |
| `embed.go` | ✅ 包文档 + §16.7 依据 | ✅ `FS`/`Asset`/`Names` | ✅ `Names` 必须与 `//go:embed` 同步、缺失只会在运行时 404 | **合格** |
| `config_test.go` | ✅ 新增 | ✅ `harness` 等辅助类型 | ✅ 每个 TC 用例标注"验证什么"，错误路径注明"为何必须失败" | **合格** |
| `datadir_test.go` | ✅ 新增 | — | ✅ 说明"只断言平台无关契约"以避免硬编码路径 | **合格** |
| `embed_test.go` | ✅ 新增 | — | ✅ 说明"为什么这类项目必须测资产完整性" | **合格** |
| `docaudit_test.go` | ✅ 新增 | — | ✅ 四条规则逐条说明 + 自证用例 | **合格** |

---

## 5. 本轮补齐的关键定义注释（节选，展示标准）

`Config` 的 17 个字段从"完全无注释"变为逐字段说明，重点是**单位、默认值、安全语义**——这三样是跨包使用者最容易猜错的：

```go
// ResponseRetention 响应留档保留时长，默认 168h；过期由清理任务删除。
ResponseRetention time.Duration
// MaxConcurrent 上游并发上限，默认 8；超出后排队等待，不直接拒绝。
MaxConcurrent int
// AccessToken 上游访问令牌。只来自环境变量或授权文件，刻意不允许写进 YAML。
AccessToken string
// APIKey 网关自身访问密钥；非空则 /v1 与控制台要求鉴权（gateway_auth_required=true）。
APIKey string
```

**安全相关的不变量必须落到注释里**，否则后人重构时会顺手破坏：`AccessToken` 写着"刻意不允许写进 YAML"，`fileConfig` 写着"刻意不含 access_token/user_id/project_id"，`EnsureDir` 写着"0700 是因为同目录放 token 文件"。这三处互相印证，任何一处被改都会显得突兀。

---

## 6. 关键函数流程的注释覆盖（人工核对）

| 流程 | 位置 | 注释是否讲清"为什么" | 核对结论 |
|---|---|---|---|
| 七步加载流水线 | `LoadWith` | 每步一行，且解释"为何先解析 flag 最后才落库""为何数据目录先于配置文件解析" | ✅ 与 §4.3 一致 |
| 稀疏 YAML 合并 | `file.go` `loadFile` | 解释指针=未出现、空值=未设置、`KnownFields(true)` 防拼错、相对路径基准 | ✅ 与 TC-CFG-06 对应 |
| 相对路径展开 | `isPathField` | 列出 5 个路径字段，说明只对这些字段展开 | ✅ 无遗漏（与 `fileConfig` 中路径字段逐一比对） |
| 显式覆盖判定 | `flags.go` `parseFlags`/`applyFlags` | 解释 `fs.Visit` 的作用与"不做会怎样" | ✅ 与 TC-CFG-03/05 对应 |
| 数据目录定序 | `resolveDataDir` | 解释"只有前面都没给才探测"、"不重复告警"、"先目录后派生路径" | ✅ 与 §4.5 的设计决策一致 |
| 幂等校验 | `Validate` | 解释 `warnings` 每次由 `notes` 重建 | ✅ 与 `TestValidateIdempotentWarnings` 对应 |
| 平台探测 | `DataDir`/`platformDataDir` | 解释三级顺序、回退标记用途 | ✅ 与 §4.3 一致 |
| 资产内嵌 | `embed.go` | 解释前端无构建链 → 资产即运行文件 | ✅ 与 §16.7 一致 |

人工核对中没有发现"注释与实现矛盾"的案例；这也是本轮唯一无法自动化的部分，结论按实际抽查记录，不做推断性表述。

---

## 7. 顺带修掉的两个真实缺陷（非注释问题，但同属代码卫生）

| # | 缺陷 | 后果 | 修复 | 状态 |
|---|---|---|---|---|
| 1 | `internal/config/flags.go` 结构体字段未对齐（`responseRetention` 比同组字段长，其余 12 行缩进少 2 列） | CI 静态检查步骤 `test -z "$(gofmt -l .)"` **必然失败**，红灯指向一个纯格式问题 | `gofmt -w src` | ✅ 已修，`gofmt -l src` 现为空 |
| 2 | `internal/config/config_test.go` 中 `TestPrecedenceMatrix` 的 map 字面量键列未对齐 | 同上 | `gofmt -w src` | ✅ 已修 |

这两处说明"本地 `go vet` 通过 ≠ CI 通过"：`go vet` 不管格式，`gofmt -l` 才是 CI 的判据。因此本轮把 `gofmt -l` 纳入每次验证的固定项。

---

## 8. 守卫本身的可信度：做了防伪验证

一个永远返回"通过"的检查器比没有检查器更危险。因此守卫自带反向用例 `TestGuardDetectsViolations`：

| 用例 | 输入 | 期望 | 结果 |
|---|---|---|---|
| 负向 | 合成源码：无文件头 + 无注释的导出类型 + 无注释的导出字段 + 无注释的导出函数 | 必须报出且**恰好 4 处**，且分别包含 `R1`、`Exported`、`NoDoc`、`NoDocFunc` | ✅ 通过 |
| 正向 | 同一段源码补齐文件头与三处文档注释 | 必须 0 违规（防止规则过严到无法满足） | ✅ 通过 |

另外守卫有两条"自检"防止误判环境：扫描到的 `.go` 文件少于 10 个直接失败（防止在错误目录跑成"通过"）；推导出的 `src/` 必须存在 `go.mod`（防止 `runtime.Caller` 定位漂移）。

---

## 9. 未覆盖与已知局限（如实记录）

| # | 局限 | 说明 | 计划 |
|---|---|---|---|
| 1 | 注释"内容质量"无法自动判定 | 守卫只能保证"存在"；是否讲清 why、是否过期，仍需人工评审 | 每次新增包时人工抽查；首轮 15 文件、第二批 12 个新文件均 100% 通读 |
| 2 | 前端 `app.js`（1,329 行）未纳入本轮 | 该文件属基线控制台改造（§16.9），注释密度与 Go 侧不同标准 | M1 单独一轮：为 7 个视图与 SSE 分帧、Markdown 渲染补段落注释 |
| 3 | 未引入 `golangci-lint` / `revive` | 离线环境不可安装外部工具；且其默认规则与本文规则不完全一致 | 若 CI 允许联网，可改为 `revive -config` 复用同样四条规则 |
| 4 | 守卫不检查注释语言 | 项目约定中文注释，但混入英文不会被拦 | 低优先；如需要可加"注释必须含 CJK 字符"的规则 |
| 5 | 守卫依赖 `runtime.Caller` 定位仓库 | 把 `src/` 单独拷出仓库运行时会因找不到 `go.mod` 而失败（这是刻意失败，不是漏检） | 保持现状 |

---

## 10. 第十五批增量复核（2026-12-10，`/setup.sh` 接入 + panic 兜底）

本轮新增 4 个 Go 文件，逐项核对四类注释（规则口径同 R1~R4）：

| 文件 | 总行 | 注释行 | 代码行 | 注释占非空行 | 判断 |
|---|---|---|---|---|---|
| `internal/setup/setup.go` | 79 | 26 | 46 | 36.1% | 合理（包文档说明"为什么用 embed 而不是重写脚本"；`Render` 只替换一处锚点的取舍写在函数头） |
| `internal/setup/setup_test.go` | 97 | 11 | 79 | 12.2% | 合理（每条用例一行"验证什么"） |
| `internal/api/setup_http.go` | 116 | 21 | 84 | 20.0% | 合理（Host 白名单的安全理由、`portHint` 的用途均有说明） |
| `internal/api/setup_http_test.go` | 132 | 8 | 115 | 6.5% | 合理（表驱动为主；`getSetup` 等辅助函数带用途说明） |

| 检查项 | 结果 |
|---|---|
| R1 文件头 | ✅ 4/4（含 `Package setup` 与文件名） |
| R2 导出符号 | ✅ `Script`/`Render`/`Names`/`ShName`/`PSName` 均有文档；无新增导出结构体字段 |
| R3 导出常量 | ✅ 两个常量带组注释，说明"与基线文件名一致"的原因 |
| R4 测试函数 | ✅ 12 条 `Test*` 均有"验证什么"注释 |
| 守卫执行 | ✅ `go test ./src/internal/docaudit/` 全绿（90 文件 0 违规） |

顺带记录两处**非注释缺陷**（由本轮脚本功能测试逼出来，属实现缺陷而非文档问题）：

| # | 缺陷 | 症状 | 修法 |
|---|---|---|---|
| 1 | 备份清单指针用 `ln -sfn` | Windows/MSYS 把符号链接模拟成"复制目标文件"，指针变成空文件 → 每次 `record_original` 都新建清单、`ACTION=9` 报"没有找到清单" | 指针改为普通文件（写入清单路径 + `chmod 600`），三平台行为一致；`manifest_path` 相应只读文件 |
| 2 | 内联 python 直接调用 `os.fchmod` | Windows CPython 无此函数（Unix-only）→ 模型目录写入失败；且 `finally` 的 `unlink` 在 fd 未关时抛 `WinError 32`，把真正错误盖住 | 抽出 `harden(fd)`：`fchmod` 存在才用（POSIX 侧 `umask 077` 已足）；`finally` 清理吞 `OSError`，不遮蔽原始异常 |

---

## 11. 第十六批增量复核（2026-12-10，`setup.ps1` 测试与两脚本对拍）

本轮新增的是**测试脚本与文档**（PowerShell / Python / Markdown），不适用 Go 的 R1~R4 守卫，但沿用同一套意图：文件头说清"这是什么、为什么这样测"，函数头说清"输入输出与副作用"，关键决策处写清"为什么不用更直觉的写法"。

| 文件 | 行数 | 文件头 | 函数/段落注释 | 关键决策注释 | 结论 |
|---|---|---|---|---|---|
| `tests/setup/run.ps1` | 340 | ✅ 用法 + 与 `run.sh` 的对应关系 | ✅ `Ok/Bad/Expect-*/New-Home/Invoke-Setup/Start-Gateway` 均有职责说明 | ✅ `$home` 是只读自动变量、`Start-Process` 重定向替代 `2>&1`、`$ErrorActionPreference=Stop` 下的坑 | ✅ 通过 |
| `tests/setup/parity.py` | 440 | ✅ 为什么比较语义而非字节 | ✅ `snapshot/posix_to_windows/manifest_rows/parse_env_file/make_shim/run_sh/run_ps1` 均说明用途 | ✅ 排除 `backups/` 的理由、MSYS PATH 必须 POSIX、shim 需 `cygpath` 转换 | ✅ 通过 |
| `docs/assets/baseline/README.md` | 39 | ✅ 目录角色 + 来源 + 不变量 | ✅ 每张表都有导语 | ✅ 为什么脚本不用 Go 重写、为什么两份文件必须同字节 | ✅ 通过 |
| `tests/setup/README.md` | 90 | ✅ 三套测试的分工 | ✅ 每组用例前有"为什么这么测" | ✅ 已知边界逐条说明（权限位/真实 daemon/真实客户端/MSYS PATH） | ✅ 通过 |

**本轮写进注释的三个真实坑**（都是先踩到、再固化成注释，避免下一个人重犯）：

| 现象 | 根因 | 注释位置 |
|---|---|---|
| `Cannot overwrite variable HOME because it is read-only` | PowerShell 的 `$home` 是只读自动变量（用户主目录），不能当局部变量名 | `run.ps1` `New-Home` 上方 |
| 失败分支让整个测试脚本中断 | 在被测脚本走 stderr 时，`2>&1` 会产出 `NativeCommandError`，在 `$ErrorActionPreference="Stop"` 下直接终止 | `run.ps1` `Invoke-Setup` 内 |
| 对拍的"恢复后逐字节一致"永远为假 | 备份目录是排障留档、恢复后本就保留，不排除就会一直有差集 | `parity.py` `snapshot()` |

## 12. 结论与固化动作

| 项 | 状态 |
|---|---|
| 文件头覆盖率 | ✅ 15/15（100%） |
| 导出符号文档覆盖率 | ✅ 100%（守卫强制，违规即测试失败） |
| 导出结构体字段文档覆盖率 | ✅ 100%（`Config` 17 + `Options` 5 + 其余） |
| 关键流程注释 | ✅ 8 条流程人工核对通过（§6）＋ 第十五批 4 文件复核通过（§10）＋ 第十六批 4 个测试/文档文件复核通过（§11） |
| 自动化守卫 | ✅ `src/internal/docaudit/`，2 个用例，纯标准库，五平台交叉编译通过 |
| 接入 CI | ✅ `静态检查` 步骤新增 `go test ./internal/docaudit/ -run TestCommentRules` |
| 接入本地 | ✅ `make lint` 第 3 步执行同一命令 |
| 缺陷修复 | ✅ 36 处注释违规 + 2 处 gofmt 未格式化 |

**后续约束**：新增任何 `.go` 文件，必须同时满足 R1~R4，否则 `make lint` 与 CI 静态检查都会失败——这样注释质量不会再依赖 reviewer 的记性。

## 13. 前端注释规范扩展（2026-12-14）

前端源码（`src/web/console-src/src/`，跳过 `test/`、`locales/`、`dist/` 与 Orval 生成的 `api/generated/`）已接入 `npm run check:comments`（[check-comments.mjs](../../src/web/console-src/scripts/check-comments.mjs)），并在 CI `console` 作业中强制执行：
- 非测试模块文件顶部必须有文件用途 JSDoc/块注释；
- 所有顶层函数（`function` / `export function` / `export async function`）与导出的 `interface` / `type` 声明前必须有职责注释。

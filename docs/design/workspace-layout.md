# 工程目录规划（Workspace Layout）

> 工作区根：`C:\Users\constantine\Documents\code\codefree2api`（macOS 等价路径 `~/code/codefree2api`）
> 版本：v1.1（2026-12-09，源码集中到 `src/`）
> 设计原则见《设计与实现文档》§1.2 双平台原则

---

## 1. 规划原则

| # | 原则 | 落地 |
|---|---|---|
| P1 | **单一代码库、双平台产物** | 一个 Go module，`GOOS/GOARCH` 决定产物；不建 `-mac`/`-win` 分叉 |
| P2 | **源码集中一个目录** | 全部 Go 源码与前端源码在 `src/`；根目录只留文档、构建、部署、脚本、测试、产物 |
| P3 | **平台差异只允许三处** | ① `src/cmd/server/*_windows.go`、`*_darwin.go`（构建标签）；② `src/internal/platform/`；③ `build/`、`deploy/`、Makefile |
| P4 | **核心逻辑零平台依赖** | `src/internal/{api,model,store,upstream,config}` 禁止 import Windows/Cocoa 相关包 |
| P5 | **文档与代码同仓** | `docs/` 按"分析→需求→设计→ADR"分层 |
| P6 | **前端无独立构建链** | `src/web/console/` 纯静态 + `go:embed`，无 npm/打包器 |
| P7 | **测试与源码解耦** | `tests/` 为**独立 module**，用 `replace codefree2api => ../src` 引用主模块（黑盒视角） |
| P8 | **产物不入库** | `dist/`、`data/`、`*.db`、`*.log` 全忽略 |

---

## 2. 完整目录树

```
codefree2api/
├── README.md                          # 仓库首页：文档索引、快速开始、产物矩阵
├── LICENSE                            # 未定（默认保留所有权利，见 §6）
├── .gitignore  .editorconfig
├── go.work                            # go workspace：use ./src + ./tests（IDE 双 module 识别）
├── Makefile                           # 构建总入口（在根目录执行，内部 cd src）
│
├── docs/                              # ── 文档区 ──────────────────────────
│   ├── analysis/
│   │   └── reverse-engineering-report.md
│   ├── requirements/
│   │   └── rtm-ir-sr-ar.md            # IR→SR→AR→UC 矩阵 + 任务状态
│   ├── design/
│   │   ├── design-and-implementation.md
│   │   ├── workspace-layout.md        # 本文件
│   │   └── document-audit.md          # 文档审计记录（可落地性/完整性）
│   ├── adr/
│   │   ├── 0001-go-single-codebase-dual-platform.md
│   │   ├── 0002-cgo-isolation-for-desktop-integration.md
│   │   ├── 0003-sqlite-pure-go.md
│   │   └── 0004-source-in-src-tests-separate-module.md
│   └── assets/                        # 架构图、时序图、控制台截图
│
├── src/                               # ══ 源码区（Go module 根）══════════
│   ├── go.mod  go.sum                 # module codefree2api（Go 1.26+）
│   │
│   ├── cmd/
│   │   └── server/
│   │       ├── main.go                # 装配：config→store→catalog→upstream→api→serve
│   │       ├── run.go                 # 启动 / 优雅关闭（_gatewayshutdown 语义）
│   │       ├── desktop.go             # 平台无关：desktopShell 接口 / 控制台地址 / -print-autostart
│   │       ├── desktop_windows.go     # //go:build desktop && windows：Win32 托盘（syscall，无 CGO）
│   │       ├── desktop_selftest_windows.go  # //go:build desktop && windows：-desktop-selftest（9 项机器判定）
│   │       ├── desktop_selftest_stub.go     # 非 Windows 托盘构建：自检明确回"不支持"（退出码 3，不是静默成功）
│   │       ├── desktop_actions_windows_test.go  # //go:build desktop && windows：命令表时序回归（不依赖窗口站）
│   │       ├── desktop_shell_open_windows_test.go  # 同上：断言"打开控制台/数据目录"交出的目标字符串
│   │       └── desktop_stub.go        # //go:build !(desktop && windows)：空实现（macOS 也走这里）
│   │
│   ├── internal/                      # ── 核心（全部平台无关）──
│   │   ├── api/
│   │   │   ├── app.go                 # App、routes()、中间件
│   │   │   ├── chat.go                # /v1/chat/completions
│   │   │   ├── responses.go           # /v1/responses CRUD
│   │   │   ├── responses_convert.go   # Responses items ↔ Chat messages
│   │   │   ├── responses_stream.go    # Responses SSE 事件机
│   │   │   ├── anthropic.go           # /v1/messages + count_tokens
│   │   │   ├── anthropic_convert.go   # Anthropic ↔ Chat
│   │   │   ├── sse.go                 # 上游 SSE 解析器
│   │   │   ├── console.go             # /console 资源与 API
│   │   │   ├── setup.go               # /setup.sh 动态生成
│   │   │   ├── health.go              # /healthz
│   │   │   └── errors.go              # OpenAI / Anthropic 双格式错误体
│   │   ├── model/catalog.go           # 模型目录、别名、canonical 解析
│   │   ├── store/store.go             # SQLite DAO
│   │   ├── upstream/                  # 上游协议唯一出口（已落地）
│   │   │   ├── sign.go                # ★ codeFreeSignature（HMAC-SHA256，§5.4）+ 端点拼接
│   │   │   ├── client.go              # Client：签名请求、16 个请求头、错误分类（Do/DoJSON）
│   │   │   ├── discover.go            # E-02 容错目录解析 + E-03 连通性探测
│   │   │   └── (待 M1) chat.go stream.go decode.go   # SSE 分帧、N-01~N-07 怪异行为兼容
│   │   ├── config/                    # config.go / file.go / load.go / validate.go
│   │   ├── platform/                  # ── 平台抽象（唯二允许差异处）──
│   │   │   ├── datadir.go  datadir_windows.go  datadir_darwin.go  datadir_unix.go
│   │   │   ├── singleton.go  singleton_windows.go  singleton_darwin.go
│   │   │   ├── (未实现) notify.go     # 通知抽象：Toast 方案已取消（Win10+ 托盘气泡即通知中心）
│   │   │   └── browser.go             # 打开浏览器（start / open）
│   │   └── desktop/
│   │       ├── menu.go                # 菜单项模型（平台无关），供 cmd 层渲染
│   │       ├── icons.go               # //go:embed assets/tray.ico → desktop.TrayICO()
│   │       └── assets/tray.ico        # 由 scripts/gen-icons.py 生成的副本（源头是脚本）
│   │
│   ├── web/                           # ── 前端源码（内嵌）──
│   │   └── console/
│   │       ├── index.html  app.css  app.js  favicon.svg
│   │       └── embed.go               # //go:embed *
│   │
│   └── testdata/                      # 就近夹具（Go test 约定，随包）
│       └── upstream/                  # 该目录下样本由 src 内单测直接读取
│
├── tests/                             # ══ 测试区（独立 module）════════════
│   ├── go.mod                         # module codefree2api/tests + replace => ../src
│   ├── fixtures/                      # 黄金样本
│   │   ├── upstream/                  # chat / responses / anthropic SSE 回放
│   │   ├── catalog/                   # /v1/models 响应样本
│   │   └── auth/                      # OAuth 流程样本（脱敏）
│   ├── e2e/                           # 起真进程的端到端（-tags e2e）
│   │   ├── chat_test.go  responses_test.go
│   │   ├── anthropic_test.go  console_test.go
│   │   └── harness.go                 # 启停网关进程、等待 /healthz 就绪
│   ├── compat/                        # 双平台对拍
│   │   ├── compare.go                 # 归一化 nonce/时间戳后逐字段 diff
│   │   ├── run-windows.ps1
│   │   └── run-macos.sh
│   └── mockupstream/                  # 上游 mock 服务（SSE 回放）
│       └── server.go
│
├── build/                             # ── 构建资源区 ──────────────────────
│   ├── icons/
│   │   └── README.md                  # tray.ico / IconTemplate*.png / Icon.icns / app.ico 均已生成（gen-icons.py）
│   ├── macos/
│   │   └── bundle.sh                  # 组装 .app + ad-hoc codesign + hdiutil DMG（Info.plist 脚本内生成）
│   └── windows/
│       └── package.ps1                # -tags desktop + -H windowsgui + zip + 回读 PE 校验
│
├── deploy/                            # ── 部署区 ──────────────────────────
│   ├── README.md                      # 两种形态怎么选 + 为什么脚本都很薄
│   ├── macos/  install-autostart.sh  uninstall-autostart.sh   # launchd（plist 由二进制生成）
│   ├── windows/  install-autostart.ps1                        # 转调 -apply-autostart
│   │             install.ps1  uninstall.ps1                   # 按用户安装/卸载（PowerShell，无需管理员）
│   └── （linux/ 已删除：Linux 不在交付范围，见 ADR-0005）
│
├── scripts/                           # ── 开发辅助区 ──────────────────────
│   ├── dev.ps1  dev.sh                # 本机热启（go run + 自动开控制台）
│   ├── lint.ps1  lint.sh              # go vet + gofmt + staticcheck
│   └── extract-constants/             # 从原版二进制提取 client_id/secret
│       ├── extract.ps1  extract.sh
│       └── README.md                  # 说明输出到 data/（不入库）
│
├── dist/                              # ── 产物（.gitignore）──
│   ├── windows-amd64/  windows-arm64/
│   ├── darwin-arm64/   darwin-amd64/  darwin-universal/
│   └── release/                        # zip / dmg / checksums.txt
│
└── .github/workflows/
    ├── ci.yml                         # 矩阵：windows/macos × amd64/arm64（Linux 不再参与）
    └── release.yml                    # tag 触发全平台产物 + checksums
```

---

## 3. 为什么 `src/` + 独立 `tests/` module

| 方案 | 优点 | 缺点 | 结论 |
|---|---|---|---|
| 全部平铺在根（Go 惯例 `cmd/`+`internal/`） | 符合 Go 社区习惯 | 根目录混入源码，文档/构建/部署不突出；用户要求源码集中 | ✗ |
| `src/` 作 module 根 + `tests/` 独立 module | 源码集中；测试以**黑盒外部视角**编写，天然避免测试代码反向依赖内部实现；可单独 `go test` | 多一个 `go.mod` | ✓ **采用** |
| `src/` 作 module 根 + 测试内嵌 `src/tests/` | 单 module 简单 | 测试与源码同 module，容易误 import internal 私有实现；根级 `tests/` 空置 | ✗ |

`tests/go.mod` 关键内容：

```go
module codefree2api/tests
go 1.26
require codefree2api v0.0.0
replace codefree2api => ../src
```

---

## 4. 各目录职责与准入规则

| 目录 | 职责 | 准入规则 | 禁止 |
|---|---|---|---|
| `docs/` | 文档单一来源 | Markdown、kebab-case、ADR 只增不改 | 提交 >2MB 二进制图 |
| `src/cmd/` | 仅装配与桌面集成 | 只允许 main/run/desktop_* | 业务逻辑、HTTP handler |
| `src/internal/api/` | HTTP 协议层 | 只依赖 internal 其他包 | 直连上游 |
| `src/internal/upstream/` | 上游协议唯一出口 | 签名/头/端点集中于此 | 其他包直接发上游请求 |
| `src/internal/platform/` | 平台差异唯一实现 | 每函数必有 windows/darwin/unix 三实现 | 业务判断 |
| `src/web/` | 内嵌前端 | 纯静态 + `go:embed` | npm / 打包器 |
| `tests/` | 黑盒测试与夹具 | 只通过 HTTP 与进程交互；样本必须脱敏 | import `src/internal/*`（除 e2e harness 用 cmd 外） |
| `build/` `deploy/` | 打包与安装 | 每平台独立子目录 + `common/` 样例 | 硬编码绝对路径、业务代码 |
| `scripts/` | 开发者工具 | 同时提供 `.ps1` 与 `.sh` | 生产逻辑 |
| `dist/` | 产物 | 由 `make` 重建，不入库 | 手工提交 |

---

## 5. 构建入口（根目录 Makefile）

| 目标 | 产物 | 平台限制 |
|---|---|---|
| `make build` | `dist/<os>-<arch>/codefree2api-server[.exe]` | 任意机 |
| `make build-all` | windows-amd64/arm64 + darwin-arm64/amd64 | 任意机（CGO=0） |
| `make universal` | `dist/darwin-universal/codefree2api-server` | 仅 macOS（lipo） |
| `make app` | `dist/release/codefree2api.app` + `.dmg` | 仅 macOS（CGO=1） |
| `make win-package` | `dist/release/codefree2api-<ver>-win-x64.zip` | Windows |
| `make test` | — | 任意机（`cd src && go test ./... -race`） |
| `make e2e` | — | 任意机（`cd tests && go test ./e2e -tags e2e`） |
| `make compat` | `tests/compat/out/*.diff` | 需双平台各一台 |
| `make lint` | — | 任意机 |

---

## 6. 版本控制约定

| 项 | 规则 |
|---|---|
| 分支 | `main` 保护；`feat/<sr-id>-<slug>`、`fix/<sr-id>-<slug>` |
| 提交 | `feat(SR-003-01): anthropic 流式事件机`（首行含追踪矩阵编号，见下"当前状态"的例外） |
| 版本号 | `vMAJOR.MINOR.PATCH`，与上游 `client_version` 解耦 |
| 产物校验 | release 附 `checksums.txt`（sha256） |
| 机密 | 禁止提交 secret；`scripts/extract-constants/` 输出到本地 `data/`（已忽略） |
| 换行/编码 | `.gitattributes`：文本走 LF；`*.ps1`/`*.cmd`/`*.bat` 用 `-text` 关掉归一化（仓库里本就混有 CRLF 与 LF 的脚本，强转属于静默变更）；`.syso`/`.ico`/`.exe`/压缩包声明为 binary |

**当前状态（2026-12-11）**：仓库已在本机 `git init -b main`，两个提交：
`692192f` 初始提交（全量收录，非 `feat/fix(...)` 格式——首次提交没有可引用的 SR）、
`9bd3351` v1.23 收尾（登录 404 机理证据 + CI 自述校准）。**未配置远端、未推送**。
`main` 的分支保护、PR 评审、提交信息强制校验都依赖远端平台，本地无法验证，属未落地项。

---

## 7. 迁移映射（旧文档 → 新工作区）

| 现有文件（原工作区） | 新位置 |
|---|---|
| `codefree2api-逆向分析报告.md` | `docs/analysis/reverse-engineering-report.md` |
| `codefree2api-macOS版设计与实现文档.md` | `docs/design/design-and-implementation.md`（v2.0 跨平台） |
| `codefree2api-macOS-需求追踪矩阵-IR-SR-AR.md` | `docs/requirements/rtm-ir-sr-ar.md`（v1.3） |

---

## 8. 落地进度（2026-12-09，M0 首批）

> 只列**已存在**的文件；未列出的目录仍为规划态。判定标准：文件已在工作区、且经 `go build` / `go vet` / `go test` 实际验证。

| 路径 | 状态 | 说明 |
|---|---|---|
| `go.work` | ✅ | `go 1.26` + `use (./src ./tests)`，BOM 已清除 |
| `src/go.mod`、`src/go.sum` | ✅ | `module codefree2api`；仅 `gopkg.in/yaml.v3 v3.0.1`（+ 间接 `check.v1`） |
| `src/internal/platform/datadir.go` | ✅ | 三级探测、`EnsureDir` 0700、`ErrNoDataDir`；**不 import 上层包** |
| `src/internal/platform/datadir_{windows,darwin,other}.go` | ✅ | 构建标签互斥；Windows/macOS 真跑，其他平台只验可编译（ADR-0005；`ErrUnsupportedPlatform` 分支无机器执行） |
| `src/internal/platform/datadir_test.go` | ✅ | 4 用例 |
| `src/internal/config/{config,file,env,flags,validate}.go` | ✅ | 四级合并 + 稀疏 YAML + 校验；**不含 token 字段** |
| `src/internal/config/config_test.go` | ✅ | 25 用例（UC-CFG-01~10 逐条对应），覆盖率 84.9% |
| `src/web/console/{index.html,app.css,app.js,favicon.svg}` | ✅ | 四资产 90,575 B，jsdom 冒烟 44/44 |
| `src/web/console/{embed.go,embed_test.go}` | ✅ | `go:embed` + 4 个"缺资产即失败"用例 |
| `src/internal/docaudit/docaudit_test.go` | ✅ | 注释规范 AST 守卫（R1~R4）+ 反证用例；接入 CI 与 `make lint`，见《代码注释审计》 |
| `src/internal/api/{server,health,console}.go` | ✅ | `/healthz` 十项字段（503 未就绪语义）、`/console` 四资产、302/404/405 行为；13 用例，覆盖率 89.8% |
| `src/cmd/server/{main,run,banner}.go` + `addrinuse_*.go` | ✅ | 装配 + 优雅关闭 + 启动横幅 + 端口冲突提示；9 用例，覆盖率 82.8%；真实二进制冒烟见《设计文档》§4.6 |
| `src/internal/logging/logging.go` | ✅ | JSON 行日志 + 大小轮转 + 敏感键脱敏；10 用例 |
| `tests/ui/auth-flow.mjs` | ✅ | 登录/退出/粘贴完成交互：23 项断言；`package.json` 显式声明 jsdom，`README.md` 说明运行方式 |
| `src/internal/auth/{auth,store,refresh,env}.go` | ✅ | 授权三模式、凭据持久化（原子写 + 0600）、单飞刷新、JWT exp 兜底；19 用例，覆盖率 81.4% |
| `src/internal/platform/singleton.go` + `singleton_{windows,darwin,other}.go` | ✅ | 单实例锁：命名互斥体（Windows）/ flock（macOS）/ 明确不支持（其他）；6 用例 |
| `src/internal/model/{catalog,builtin}.go` | ✅ | 模型目录 + 别名 + 内置兜底（4 条 canonical ID）；10 用例，覆盖率 93.6% |
| `src/internal/api/models.go` | ✅ | `GET /v1/models` + 网关鉴权（Bearer / x-api-key）；5 用例 |
| `src/internal/store/models.go` | ✅ | 目录/别名持久化（`__all__` 汇总行）；4 用例 |
| `src/internal/store/{schema,store}.go` | ✅ | SQLite 留档（modernc 纯 Go 驱动）：迁移、链式留档、keyset 分页、级联删除、清理、用量聚合；12 用例，覆盖率 83.4% |
| `src/internal/api/middleware.go` | ✅ | 请求日志、`X-Request-Id`、`statusRecorder` 透传 `Flush`/`Unwrap`；7 用例 |
| `tests/console/{smoke.mjs,package.json,README.md}` | ✅ | jsdom 契约冒烟（须 `process.exit()`） |
| `scripts/check-encoding.{sh,ps1}` | ✅ | 编码/换行守卫，已接入 `make lint` 与 CI |
| `.github/workflows/ci.yml`、`Makefile`、`scripts/dev.{sh,ps1}` | ✅ | 均可执行；缺 `cmd/` 时有显式跳过分支 |
| `src/internal/upstream/{sign,client,discover}.go` | ✅ | 签名器 + 签名请求 + 目录容错解析；45 例，覆盖率 89.7%；真实上游 406 实测见《设计文档》§5.4.1 |
| `src/cmd/server/{authflow,upstream_wire}.go` | ✅ | PKCE 登录编排 + 上游装配/目录同步；含首次同步与每小时刷新 |
| `src/internal/api/{auth,models_refresh}.go` | ✅ | `§6.3` 登录三端点 + 回调页；`POST /console/api/models/refresh`；22 例 |
| `src/internal/{api,model,store,upstream}/`、`protocol/`、`deploy/`、`build/` | ⏳ 部分规划态 | `protocol/`、`deploy/`、`build/` 仍待 M2~M4，见 §2 目录树 |

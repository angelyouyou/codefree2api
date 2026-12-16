# CodeFree2API（Windows + macOS）— 设计与实现文档

> **体系定位**：L2 设计层 · 上位 [RTM](../requirements/rtm-ir-sr-ar.md) · 下位 [工程目录规划](workspace-layout.md)、[代码质量](code-quality.md)、[注释审计](code-comment-audit.md) · 读者：开发、评审 · 索引：[docs/README.md](../README.md)

> 用途：指导开发一个与原版 `codefree2api-server.exe` 行为对等的本地 API 网关（Windows + macOS）。
> 依据：《CodeFree2API 逆向分析报告》（同目录）中还原的架构、协议与流程。
> 目标平台：**Windows 10+（amd64/arm64）与 macOS 13+（Apple Silicon 优先，universal 可选）——单代码库，差异仅在构建制品与桌面集成层**。
> 文档版本：v2.23（2026-12-16，发布构建注入全局签名密钥：源码不落明文，安装包由 CI Secret 通过 `-ldflags -X` 注入）
> 历史版本见[附录 A](#附录-a修订记录)；逐轮项目变更（v1.x）的权威记录在
> [需求追踪矩阵 附录 B](../requirements/rtm-ir-sr-ar.md)。

---

## 1. 目标与范围

### 1.1 产品目标

提供**一份 Go 代码库、双平台制品**的本地 API 网关，把 SRD Cloud CodeFree（`https://www.srdcloud.cn`）的模型能力暴露为标准 API，供 Codex、Claude Code、Cherry Studio 等客户端接入：

1. 对外提供 `/v1/chat/completions`、`/v1/responses`、`/v1/messages`、`/v1/models` 四套 API；
2. OAuth PKCE 网页授权 + 本机 codefree-o 登录态自动导入 + 环境变量凭据三种认证方式；
3. 内嵌 Web 控制台（`/console`）与一键接入脚本（`/setup.sh`）；
4. SQLite 留档（响应、请求历史、模型用量、别名）；
5. 桌面体验：Windows 系统托盘 + 通知（对齐原版）；macOS 菜单栏 + App Bundle（见 §9）。

### 1.2 双平台原则（v2.0 核心）

- **语言中立**：核心代码（api/model/store/upstream/config）100% 平台无关，禁用任何平台 API；
- **差异收敛到三处**：① 桌面集成（`desktop_*.go` / 通知，构建标签隔离）；② 数据目录解析（§4.3 按平台默认值）；③ 构建与打包（§11 制品矩阵）；
- **行为对齐**：两平台的 API 行为、配置语义、控制台、setup.sh 完全一致——同一份 TC 用例双平台执行。

### 1.3 不在本版范围

- **Linux 全形态（含 CLI 与桌面）——已正式废弃（ADR-0005）**：不再有构建目标、打包制品、
  systemd 单元与 CI 作业；`platform.DataDir` 在非 Windows/macOS 上直接返回
  `ErrUnsupportedPlatform`，启动即失败。代码之所以仍能在 Linux 上编译，只为让 `go build ./...`
  与依赖图检查不在非交付平台上报"文件缺失"——**能编译不等于支持**；
- 客户端鉴权（与原版一致：默认仅监听回环；`gateway_auth_required` 为可选槽位）；
- `codeFreeSignature` 签名算法之外的任何上游私有协议扩展。

### 1.4 对齐原则

凡与上游交互的请求头、参数、OAuth 参数必须与原版**逐字节对齐**（§5.2/§5.4 已定稿：16 个头的必发/可选判定、`subService` 取值、请求体字段接受矩阵均有实测证据；M4 只做双平台行为对拍，不再"猜头"），否则上游可能拒绝或风控。

---

## 2. 技术选型

| 项 | 选择 | 理由 |
|---|---|---|
| 语言 | Go 1.26+ | 与原版一致，符号/行为可直接对照 |
| SQLite | `modernc.org/sqlite` v1.39.x | 纯 Go 无 CGO，CLI 版可交叉编译 |
| 托盘（可选） | **不引第三方库**：Windows 用 `syscall.NewLazyDLL` 直调 `user32`/`shell32`；`internal/desktop` 是纯 Go 数据层 | 原版用 `getlantern/systray` v1.2.2（Cocoa/Win32 封装）。托盘只需要"一个图标 + 一个右键菜单 + 一个消息循环"，为这点面积引一个带 C 代码的库，换来的是 CGO 约束、macOS 必须本机编译、以及升级时的黑盒；自写 400 行 Win32 调用可交叉编译，行为也能逐条对照（§9.2） |
| 日志 | 自研 `internal/logging`（约 360 行） | 结构化 JSON 单行、按**大小**轮转（默认 10 MiB × 5）、敏感键脱敏；**不引入 lumberjack**——只需要「单进程单文件按大小切」，自研 360 行比多一个依赖更可控，也不受其「按天切」语义限制 |
| 配置 | 标准库 flag + `yaml.v3` | 四级配置合并 |
| HTTP | `net/http` 标准库 | 无第三方框架，与原版一致 |
| 构建 | Makefile + goreleaser（可选） | darwin/arm64、darwin/amd64、universal |

**CGO 策略（关键决策，双平台同一套规则）：

| 形态 | CGO | 桌面集成 | Windows | macOS | 构建机 |
|---|---|---|---|---|---|
| **A（默认交付）** | 0 | 无 | `codefree2api-server.exe` | `codefree2api-server`（arm64/amd64/universal） | 任意机交叉编译 |
| **B（增强交付）** | 0（Windows）/ 0（macOS，菜单栏已实现） | 托盘 / 菜单栏 | `codefree2api-server.exe`（GUI 子系统，无控制台窗口） | `CodeFree 2API.app` + DMG | Windows 托盘：任意机；macOS `.app`：仅 macOS |

两种形态共享全部核心代码；平台差异仅在 `src/internal/desktopapp/desktop.go`（无标签，接口与装配）、`desktop_windows.go` / `desktop_win_ffi_windows.go` / `desktop_win_menu_windows.go`（`//go:build desktop && windows`）、`desktop_stub.go`（`//go:build !(desktop && windows)`）与 `src/internal/platform/*_windows.go *_darwin.go *_unix.go`。

> 与早期设计的偏差：原计划三份实现（windows / darwin+cgo / stub）。实际先落 Windows + stub 两份，
> **darwin 需要 CGO**——macOS 菜单栏是 AppKit 代码（`desktop_darwin.m`），`CGO_ENABLED=0` 的 darwin 构建会**显式回落**到 `desktop_stub.go`（仍然能编、能跑，只是没有图标）。这条路保留是有意的：交叉编译 CLI 的人不该因为缺 clang 就构建失败。见 §9.3。

---

## 3. 项目结构

**源码集中在 `src/`（Go module 根），根目录只放文档、构建、部署、脚本、测试与制品。** 完整说明见《工程目录规划》（`docs/design/workspace-layout.md`）。

```
codefree2api/
├── README.md  Makefile  go.work  go.work.sum  .gitignore  .gitattributes
├── docs/                                   # 文档：analysis / requirements / design / guides / adr / assets / reports
├── src/                                    # ══ 源码区（module codefree2api）══
│   ├── go.mod
│   ├── cmd/server/                         # 进程入口：main.go（版本注入与退出码）+ rsrc_windows_*.syso
│   ├── cmd/winres/                         # .ico + app.manifest → PE .rsrc（RT_ICON / RT_MANIFEST）生成与 -check 对拍
│   ├── cmd/openapi/                        # OpenAPI 3.0.3 规范导出工具（供前端 Orval 生成客户端）
│   ├── cmd/complexity/                     # 函数规模门禁（圈复杂度 ≤10 / NBNC ≤50）
│   ├── internal/                           # 业务核心 + 组合根/桌面壳
│   │   ├── bootstrap/                      # 启动装配、服务循环、生命周期：run_* / authflow
│   │   ├── desktopapp/                     # 桌面外壳：托盘/菜单栏/自检/自启
│   │   └── ...                             # api / auth / autostart / config / desktop / logging / model /
│   │                                       # platform / settings / setup / store / testutil / upstream
│   ├── web/console-src/                    # 控制台前端源码（React + TS + Vite + Ant Design 6 + Orval + i18n）
│   ├── web/console/                        # Go embed 包装（all:dist）与嵌入/主题单测
│   └── testdata/                           # 包内测试夹具
├── tests/                                  # ══ 黑盒测试（无 go.mod：console / coverage / diff / setup）══
├── packaging/                              # 打包脚本与随包资源：icons / macos / quickstart / windows
├── deploy/                                 # 目标机部署：macos / windows（自启脚本 + config 样例）
├── scripts/                                # 门禁与开发辅助：ci.py / layout.py / gates / build / release / ops / dev
└── dist/                                   # 制品目录（四个）：bin/<goos>-<goarch> / staging / reports / release
```

目录结构的**权威说明只有一份**：[workspace-layout.md](workspace-layout.md)（含四个制品目录的规则、命名规则与
`scripts/gates/check-layout.py` 的判据）。本节只给骨架，不重复细节——上一版各自抄树，三处都过期了。

**为什么 `tests/` 没有 go.mod**：测试全部经 HTTP/进程/文件系统交互，没有任何 Go 代码 import 被测包，
独立 module 的唯一收益已由语言边界保证；ADR-0004 的前提（`tests/` 下有 Go module）已不成立，
由 ADR-0006 废止。

---

## 4. 配置设计

### 4.1 合并顺序（严格照抄原版语义）

```
命令行参数 > 环境变量 > 配置文件 > 默认值
```

`loadFile` 稀疏合并：配置文件中未设置的字段不覆盖环境变量/默认值。

### 4.2 字段清单

| 字段 | flag | 环境变量 | 默认值 |
|---|---|---|---|
| listen_addr | `--listen-addr` | `LISTEN_ADDR` | `127.0.0.1:7864` |
| auth_mode | `--auth-mode` | `CODEFREE_AUTH_MODE` | `auto`（auto/oauth/environment） |
| data_dir | `--data-dir` | `CODEFREE2API_DATA_DIR` | 按 §4.3 三级探测（缺省走平台用户目录） |
| auth_file | `--auth-file` | — | `<data_dir>/codefree-auth.json` |
| import_local_auth | `-import-local-auth` | — | `false`（原版 `-help` 的 bool flag 未标 `(default true)`） |
| local_auth_file | — | — | 自动探测 `~/.codefree-o/.../codefree.json` |
| access_token/user_id/project_id | — | `CODEFREE_ACCESS_TOKEN` 等 | 空（environment 模式必填） |
| base_url | `--base-url` | `SRDCLOUD_BASE_URL` | `https://www.srdcloud.cn` |
| client_version | `--client-version` | — | `1.9.0` |
| sqlite_path | `--sqlite-path` | `SQLITE_PATH` | `<data_dir>/codefree2api.db` |
| response_retention | `--response-retention` | — | `168h` |
| max_concurrent | `--max-concurrent` | `MAX_CONCURRENT` | `8` |
| 网关鉴权 key | `--api-key` | `CODEFREE2API_API_KEY` | 空=不鉴权（`gateway_auth_required:false`） |
| config 文件路径 | `--config` | `CODEFREE_CONFIG_FILE` | `<data_dir>/config.yaml`（回退 exe 同目录） |
| 日志路径 | `--log-file` | `LOG_FILE` | `<data_dir>/gateway.log` |
| 日志级别 | `--log-level` | `LOG_LEVEL` | `info`（debug/warn/error 可选） |

> `client_version` 默认值的唯一源文件是 `src/internal/config/client_version.txt`：Go 侧用 `go:embed` 嵌入，
> Python 工具通过 `scripts/layout.py` 读取，示例配置不再复制版本字面量。

**兼容策略**：两平台均"用户级数据目录优先，exe 同目录 `data/` 作回退"，与原版（exe 相对）保持兼容。

### 4.3 数据目录（`internal/platform/datadir_*.go`）

| 平台 | 默认数据目录 | 回退 |
|---|---|---|
| Windows | `%APPDATA%\codefree2api\`（即 `C:\Users\<u>\AppData\Roaming\codefree2api`） | `<exe 目录>\data\` |
| macOS | `~/Library/Application Support/codefree2api/` | `<exe 目录>/data/` |
| 其他（含 Linux） | **不支持**：`DataDir()` 返回 `ErrUnsupportedPlatform` | — |

目录内容：`config.yaml`、`codefree-auth.json`、`codefree2api.db`（+WAL/shm）、`gateway.log`。

探测顺序（两平台一致）：

1. `--data-dir` / `CODEFREE2API_DATA_DIR` 显式指定；
2. 平台默认用户目录（上表）；
3. exe 同目录 `data/`（只读介质或沙箱环境兜底，此时打印提示）。

**文件权限（v1.29 起两平台都真的收紧，见 §5.5.5）**：凭据文件与数据目录一律"仅当前用户可访问"，
入口是 `platform.HardenFile(path)` / `platform.HardenDir(dir)`（`internal/platform/securefile_*.go`）：

| 平台 | 实际动作 | 断言方式 |
|---|---|---|
| macOS（POSIX） | `chmod 0600`（文件）/ `0700`（目录），`EnsureDir` 也用 0700 创建 | `os.Stat().Mode().Perm()` 直接断言 |
| Windows | `SetNamedSecurityInfoW` 写入**受保护** DACL（`SE_DACL_PROTECTED`：断开父目录继承）+ 三条 `FILE_ALL_ACCESS` ACE：`NT AUTHORITY\SYSTEM`、`BUILTIN\Administrators`、当前用户 SID；目录带 `(OI)(CI)` | 用系统自带 `icacls` 把权限**读回来**：必须恰 3 条、且**没有任何 `(I)` 标记** |

调用点固定三处：`platform.EnsureDir`（数据目录）、`auth.SaveFile`（**先**收紧目录 → `CreateTemp` → **再**收紧临时文件 → 才写内容 → `Rename`）、
启动时对**已存在**的 auth 文件补一次 `HardenFile`（覆盖"老版本写下的文件还带着继承 DACL"这条升级路径）。
收紧失败一律返回错误、不静默降级——"以为收紧了其实没收紧"比"登录失败"更难查。

**与原版的互操作（R-17，v1.21 实测后定稿）**：原版是"绿色版"，数据与配置都在 **exe 同目录**。为了让"把我们的 exe 放进原版文件夹"和"把整个文件夹搬到 U 盘"都能用，第 3 级不是无条件生效，而是**存在才用**：

| 项 | 规则 | 为什么这么定 |
|---|---|---|
| `<exe>\data` | 目录存在才作为数据根；不存在就继续用用户目录 | 无条件用会让"装到 Program Files"变成写入受限目录；完全不认又会让便携用户的配置与历史"凭空消失" |
| `<exe>\config.yaml` | 仅在常规位置都没有配置时探测，命中后启动日志写明「配置文件取自可执行文件同目录：…」 | 用户改了身边的 `config.yaml` 却"不生效"是最难自证的一类故障，必须在日志里留下来源 |
| 两处都拿不到 | 返回 `ErrNoDataDir`，启动失败并给出可读原因 | 静默落到当前目录会写出一个用户永远找不到的库 |

用例：`internal/platform/datadir_test.go`（用户目录可用 / 不可用 / 两处都没有）、`internal/config` 的 exe 同目录探测用例。

### 4.4 校验规则（`Validate`）

- `base_url` 必须 https，除非主机名为 loopback（允许本地联调）；
- `listen_addr` **只允许回环**：`127.0.0.1`、`localhost`、`[::1]`；`0.0.0.0`、`[::]`、空主机名、局域网 IP、普通域名与非法端口全部在 `Validate` 阶段拒绝，进程不会进入监听。

### 4.5 已落地实现与验证记录（M0，2026-12-09）

| 包/文件 | 内容 | 验证方式 | 状态 |
|---|---|---|---|
| `src/internal/platform/datadir.go` | `DataDir()` 三级探测（返回 `(dir, fallback, err)`）、`ExecutableDir()`（EvalSymlinks 解软链）、`EnsureDir()`（`MkdirAll 0700`，空路径返回 `ErrNoDataDir`） | 4 个用例（默认目录绝对性/回退目录名/0700 权限/幂等/空路径错误/可执行目录真实性） | 已实现 |
| `datadir_windows.go` / `_darwin.go` / `_other.go` | Windows `%APPDATA%\codefree2api`；macOS `~/Library/Application Support/codefree2api`；**其他平台（含 Linux）`platformSupported()=false`，`DataDir()` 返回 `ErrUnsupportedPlatform`**（`_linux.go` 已于 ADR-0005 删除） | 两平台真跑；`TestPlatformSupportedOnlyDeliveredOS` 钉住交付范围；其他平台只验可编译——**拒绝启动那条分支没有机器执行**（Linux 已退出 CI），属代码审查保证 | 已实现 |
| `src/internal/config/config.go` | `AuthMode` 三态、11 个默认常量、`Config` 全字段 + `sources`/`notes`/`warnings`、`Load/LoadWith` 七步流水线、`GatewayAuthRequired()` | 25 个用例；语句覆盖率 **84.9%** | 已实现 |
| `src/internal/config/file.go` | 指针字段稀疏视图（**不含任何 token 字段**）、`KnownFields(true)` 拒绝未知键、相对路径按配置文件目录解析 | TC-CFG-04/06/09 + 未知键/相对路径用例 | 已实现 |
| `src/internal/config/env.go` | 11 个环境变量，空串视作未设置，`MAX_CONCURRENT` 强制整数 | TC-CFG-03/05 + 优先级矩阵用例 | 已实现 |
| `src/internal/config/flags.go` | 14 个 flag（含仅作显式声明的 `-desktop`），`isSet` 语义保证"只有显式给出的 flag 才覆盖"，`response-retention` 接受 `168h` 或裸小时数 | TC-CFG-03 + flag 解析/未知 flag 用例 | 已实现 |
| `src/internal/config/validate.go` | 枚举、https（loopback 例外）、`net.SplitHostPort`、回环白名单与 `0~65535` 端口校验；非回环直接拒绝；`Validate` **幂等**（每次由 `notes` 重建 `warnings`） | TC-CFG-01/02/07/08、TC-SEC-04 + 幂等用例 | 已实现 |

**分层修正（重要）**：初版 `config` 直接 `import "codefree2api/internal/platform"`，违反 §14.2 "核心包不得依赖平台实现"（CI 的 `platform-isolation` job 会红）。已改为：
- `Options.DataDirFunc` 注入平台探测（默认回落为包内 `fallbackDataDir()`，用 `os.UserConfigDir()`，**不 import platform**）；
- `Options.EnsureDirFunc` 注入目录创建（默认 `os.MkdirAll(dir, 0700)`）；
- 生产装配由 `cmd/server` 传入 `platform.DataDir` / `platform.EnsureDir`。

**数据目录解析顺序（保留的设计决策）**：先由 flag/env/平台默认定位数据目录 → 再读 `<data_dir>/config.yaml`；配置文件内的 `data_dir` **只影响派生路径**（`auth_file`/`sqlite_path`/`log_file`），不反向改变配置文件查找位置，避免"配置在 A、数据在 B"的循环依赖。

**空值语义**：YAML 中显式空值（`api_key:`）视作"未设置"，与稀疏合并语义一致，不会清空默认值。

### 4.6 服务装配与对外路由（M0 第二批，2026-12-09）

| 包/文件 | 内容 | 验证方式 | 状态 |
|---|---|---|---|
| `src/cmd/server/main.go` | 极薄入口：`version` 变量（供 `-X main.version` 注入）、`os.Exit(bootstrap.Run(...))`；退出码 0/1/2 约定 | `internal/bootstrap` 用例覆盖 `run` 的各分支 | 已实现 |
| `src/internal/bootstrap/run.go` | 装配流水线（由 `main.go` 调用）：preflight → `config.LoadWith`（注入 `platform.DataDir`/`EnsureDir`）→ 横幅 → `api.New` → **先 `net.Listen` 再 `Serve`**（把端口冲突变成可读提示，TC-OPS-04）→ `signal.NotifyContext` → `Shutdown`（10s 上限） | `TestRunLifecycle`：进程内起真实监听 → 请求 → 取消 context → 断言退出码 0 且端口已释放；`TestRunReleasesListenerAfterStop`；`TestRunReportsPortInUse`（Windows 上真实撞 WSAEADDRINUSE） | 已实现 |
| `src/internal/bootstrap/banner.go` | 启动横幅：版本/平台、监听地址、控制台 URL（`0.0.0.0` 自动换 `127.0.0.1`）、**数据目录及其来源**、配置文件是否真读到、授权模式、并发上限、留档保留期、网关鉴权状态；末尾原样输出 `Config.Warnings()` | `TestBannerReportsSourcesAndWarnings` 用真实 `LoadWith` 生成配置后断言每一项 | 已实现 |
| `src/internal/bootstrap/addrinuse_{windows,unix}.go` | 端口占用判定 + **占用者 PID**：Windows 用 `WSAEADDRINUSE(10048)`（`syscall.EADDRINUSE` 在 Windows 上与 WSA 错误码不等价）并以 `iphlpapi.GetExtendedTcpTable(TCP_TABLE_OWNER_PID_LISTENER)` 查 PID；Unix 用 `errors.Is(err, syscall.EADDRINUSE)` 并以 `lsof -nP -iTCP:<port> -sTCP:LISTEN -t` 查 PID | Windows：`TestListenerPID_FindsSelf/WildcardAddr/NoListener/RejectsBadAddr/TestNTOHS` 5 例 + `TestRunReportsPortInUse` 断言 stderr 里 PID 等于真实占用进程；Unix 的 lsof 分支**本机未实测**（仅交叉编译） | 已实现 |
| `src/internal/api/server.go` | `Options`（Config/Console/DatabaseStatus/AuthInfo/ActiveRequests/Now 全部可注入）、`New` 校验、`routes()` 用 Go 1.22 方法路由；`/{$}` 精确匹配根路径 | 13 个用例 | 已实现 |
| `src/internal/api/health.go` | `/healthz` 十项字段（`status/configuration/database/auth_mode/auth_status/auth_user_id/auth_expires_at/auth_refresh_expires_at/response_retention/concurrency`）+ 可选 `gateway_auth_required`；**库未就绪返回 503 `degraded`**；用户 ID 脱敏 `1***9`；不输出任何 token | `TestHealthFieldSetAndNoToken`（断言含 token 的配置下响应体不含 token）、`TestHealthOmitsGatewayAuthWhenDisabled`（字段必须缺席）、`TestHealthReportsGatewayAuthWhenEnabled` | 已实现 |
| `src/internal/model/catalog.go` | 目录 + 别名：`NewCatalog` 从库恢复/回落内置、`Resolve`（别名→canonical，大小写不敏感）、`Sync`（全量替换 + 新增计数）、`ParseCatalog`/`ParseModel`（兼容 snake/camel、`data` 信封与裸数组） | `TestResolveAliasAndCaseInsensitive`、`TestSyncCountsAndReplaces`、`TestParseCatalogShapes`、`TestCatalogPersistsAcrossReopen` | 已实现 |
| `src/internal/model/builtin.go` | 编译期兜底目录（4 条 canonical ID），保证未授权/断网时 `/v1/models` 仍可用 | `TestCatalogFallsBackToBuiltin` | 已实现 |
| `src/internal/api/models.go` | `GET /v1/models`（OpenAI 形状 + 上下文/能力/别名扩展）、网关鉴权 `requireGatewayAuth`（Bearer / x-api-key，constant-time） | `TestModelsList`、`TestModelsGatewayAuth`、`TestModelsWithoutCatalog` | 已实现 |
| `src/internal/store/models.go` | 目录与别名持久化：`SetSupportedModels`（单事务全量替换 + `__all__` 汇总行）、`SupportedModels`、`SetAlias`/`Aliases`/`DeleteAlias`（键 `lower(trim)`） | `TestSetSupportedModelsReplacesAndSummarizes`、`TestSummaryJSONEscapes`、`TestAliasCRUD` | 已实现 |
| `src/internal/store/schema.go` | 迁移序列：`schema_migrations` + 版本号有序执行（整事务）；v1 建 `responses`（含 `previous_response_id` 自引用 + `ON DELETE CASCADE`）、`supported_models`、`model_aliases`、`requests` 四表与索引 | `TestOpenCreatesSchemaAndPragmas`、`TestMigrateRejectsNewerSchema` | 已实现 |
| `src/internal/store/{store.go,store_responses.go,store_metrics.go}` | `store.go` 负责 `Open`（建目录→`sql.Open`→真实查询验库→迁移）、`Ping` 与损坏库识别（`ErrCorrupt` + 改名指引）；`store_responses.go` 负责 `Put/Get/Chain/Delete`、`ListResponses`（keyset 游标）与 `Cleanup`；`store_metrics.go` 负责 `RecordRequest/RequestHistory/ModelUsage` | `TestChainAndCascadeDelete`、`TestListResponsesPagination`、`TestCleanupRemovesOnlyExpired`、`TestConcurrentWrites`、`TestOpenReportsCorruptDatabase` | 已实现 |
| `src/internal/logging/logging.go` | JSON 行日志：`ts/level/msg` 固定在前、`kv` 顺序稳定；**脱敏**（键名含 token/secret/authorization/api_key/cookie/signature/credential 一律写 `***`）、**截断**（单值 >1 KiB 且退到 UTF-8 边界）、`MaxBytes/MaxBackups` 轮转（默认 10 MiB × 5，`MaxBackups<0` 关闭）、`0600` 打开、写盘错误记录到 `Err()` 并在 `Close()` 返回 | `TestRedactionAndTruncation`（凭据原文不得出现）、`TestRotationKeepsBackups`、`TestRotationDisabled`、`TestConcurrentWritesAreWholeLines`（24×40 条并发、逐行可解析）、`TestWriteErrorIsRecordedAndCloseIsSafe` | 已实现 |
| `src/internal/api/middleware.go` | 请求日志中间件：`X-Request-Id`（8 字节随机 hex）、`method/path/status/bytes/duration_ms/remote/auth`；**不记 query 与 body**；`remote` 去端口；`auth` 只记 `none/bearer/api-key`；`/healthz` 固定降到 debug（503 是预期结果，不该每 3 秒刷一条 error）；`statusRecorder` 透传 `Flush`/`Unwrap` 保证 SSE 不被缓冲 | `TestRequestLogLevels`（2xx→info / 4xx→warn / 5xx→error）、`TestRequestLogFieldsAndNoQuery`、`TestHealthzLoggedAtDebug`、`TestStatusRecorderFlushes`、`TestRequestIDFormat` | 已实现 |
| `src/internal/api/console.go` | `/console/`、`/console/{asset}`、`/favicon.ico`；显式 MIME 表（规避 Windows 把 `.js` 注册成 `text/plain` 的历史坑）、`Cache-Control: no-store`、`X-Content-Type-Options: nosniff`、`Cross-Origin-Resource-Policy: same-origin`；白名单 + `path.Clean` 拒绝穿越 | `TestConsoleAssetsServed`（四资产 MIME/头/内容）、`TestConsoleRejectsTraversalAndUnknown`、`TestRedirects` | 已实现 |

**M0 阶段的诚实边界**：`/healthz` 返回 **503 `degraded`**，因为留档库（SQLite）与上游授权尚未接入——这不是缺陷，而是 §6.2「未就绪 503」的既定语义。留档库一接上（`DatabaseStatus` 注入 `"ok"`），同一段代码即转 200，无需改路由。

**真实二进制冒烟（2026-12-09，Windows/amd64，`-X main.version=v0.1.0-m0`）**：

| 请求 | 结果 |
|---|---|
| `GET /healthz` | 503，`{"status":"degraded","database":"uninitialized",...,"concurrency":{"active":0,"limit":8}}` |
| `GET /console/`、`/console/app.css`、`/console/app.js`、`/console/favicon.svg` | 200，22,144 / 17,516 / 50,522 / 393 B（与源文件字节数一致） |
| `GET /`、`GET /console` | 302 → `/console/` |
| `GET /favicon.ico` | 200（返回 SVG，Content-Type 如实） |
| `GET /console/nope.js`、`/console/embed.go` | 404 |
| `POST /healthz` | 405 |
| `GET /console/app.js` 响应头 | `Content-Type: text/javascript; charset=utf-8`、`Cache-Control: no-store`、`nosniff`、`Cross-Origin-Resource-Policy: same-origin` |

**验证环境说明（如实记录）**：本机为 Windows，**未安装 `make`**，因此 `make build` / `make lint` 无法直接执行；已按 Makefile 中同名 recipe 的**逐条命令行**用 Git Bash 实测：`CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(cat VERSION)" -o ../dist/bin/windows-amd64/codefree2api-server.exe ./cmd/server` 成功产出 **6,958,080 B** 的 stripped 二进制并 `-version` 输出正常；`lint` 三步（编码守卫 / `go vet` / 注释守卫）逐条通过。`go test -race` 本机不可用（`-race requires cgo`，本机无 gcc），CI 上由 ubuntu/macos runner 覆盖。

**日志实测（2026-12-09，`-log-level debug` + `-api-key`）**：`gateway.log` 生成 6 行、**逐行合法 JSON**，`sk-gateway-SECRET-test` 未出现；`/healthz` 记 `debug`（503，bytes 219），`/console/` 200、`/` 302 记 `info`，`/nope` 404 记 `warn`；每行都带 16 位 `request_id` 与 `duration_ms`。写入 `%TEMP%` 的日志文件权限在 Windows 上无法体现 0600（继承 `%APPDATA%` 的按用户 ACL），Unix 上由 `os.OpenFile(..., 0600)` 保证，用例按平台断言。

**留档库实测（2026-12-09，真实二进制）**：`/healthz` 返回 `200` + `"database":"ok"`；数据目录生成 `codefree2api.db`（4 KiB）+ `codefree2api.db-wal`（52 KiB）+ `codefree2api.db-shm`；`gateway.log` 出现 `留档库已就绪 schema_version=1`。故意把库文件写成垃圾文本后启动：**退出码 2**，stderr 为「留档库文件损坏或不是 SQLite 数据库：file is not a database (26)；可将其改名为 codefree2api.db.bak 后重启，网关会重建空库（历史留档会丢失）」——满足 TC-OPS-02「给出明确修复指引、不 panic 循环」。四平台交叉编译（`CGO_ENABLED=0`）：windows/amd64 11.03 MB、darwin/arm64 10.35 MB、darwin/amd64 10.94 MB、linux/amd64 10.93 MB。

**与「原版留档库」共存（R-18，v1.21）**：原版的 `codefree2api.db` 是 `responses` / `model_aliases` / `supported_models` / `request_stats` 四表、`user_version=0`；我们的是 `schema_migrations` + `requests`（主键 `id`）。同名同路径的两种库**不能互相迁移**，覆盖安装时把我们的 exe 放进原版文件夹，旧库会被当成"版本超前/结构不符"，最坏情况直接启动失败。做法是**先辨认、再让路**：打开时检查 schema，命中原版结构就

1. **原文件一个字节都不动**（不迁移、不备份改名、不删除——用户的既有数据不该被第三方程序处理掉）；
2. 改用同目录 `<base>-v2.db`（如 `codefree2api-v2.db`），后续写入都在新库里；
3. 启动 Warn：「检测到原版留档库…已保留原文件不动，改用新库 `<path>`」；
4. `LegacyDBPath()` 把原库路径交给控制台显示，用户能自己决定留还是删。

`store_test.go` 用真实原版 schema 建库后断言"原文件哈希不变 + 新库可用"，不是只断言"没报错"。

**同时修掉的帮助漂移**：手写 `-h` 曾漏掉 `-log-file`/`-api-key`，且把环境变量名统一写成 `CODEFREE2API_*`（实际 `LISTEN_ADDR`/`SQLITE_PATH`/`LOG_FILE`/`MAX_CONCURRENT` 沿用原版无前缀、`SRDCLOUD_BASE_URL`/`CODEFREE_AUTH_MODE` 另有前缀）。现改为 `config.WriteUsage()`（复用 `newFlagSet` + `PrintDefaults`）与 `config.EnvSummary()`（由 `envSpecs` 生成），并加 `TestUsageCoversAllFlagsAndEnv` 回归用例。

---

## 5. 上游协议规格（upstream 包）

### 5.1 端点（v1.4 定稿：路径字面量取自原版二进制，存在性经上游探针实测）

| # | 用途 | 方法/路径 | 证据 |
|---|---|---|---|
| E-01 | 对话补全 | `POST {base}/api/acbackend/codechat/v1/completions` | 二进制字面量 + 经网关上流实测 **200** |
| E-02 | 模型供应商目录 | `GET {base}/api/acbackend/modelproviders/v1/providers` | 二进制字面量 + 探针 **406**（鉴权失败；非 501，说明路由存在）；**2026-12-10 带真实签名实测 200，但响应恒为 `{"providers":[],"optResult":0}`（空列表）**，见 R-19 |
| E-03 | 客户端版本/模型管理 | `GET {base}/api/acbackend/modelmgr/v1/clients/codefree-o/versions/{client_version}` | 二进制前缀完整；探针 `/versions` 返回 **501「接口未定义」**，证明末段必填；**2026-12-10 实测末段就是 `1.9.0`，200 且返回 `{"data":[…5 个模型…],"optResult":0}` —— 它才是模型目录的真实来源**，见 R-19 与 §5.1.2 |
| E-04 | OAuth 授权 | `GET {base}/login/oauth/authorize?...`（浏览器跳转；`redirect_uri` 固定为上游地址，本机回调编码进 `state`） | 二进制 + 联调 + 原版 1.12 客户端实测 |
| E-05 | 换/刷 token | `POST {base}/api/usercenterbackend/oauth/access_token` | 二进制字面量 |
| E-06 | 用户信息 | `POST/GET {base}/api/usercenterbackend/user` | 二进制字面量 |
| E-07 | 额度查询 | `GET {base}/api/aebackend/quota/v1/me` | **2026-12-13 实测 200**：必须同时带 `X-Cf-Token`、`Authorization: Bearer <access_token>`、签名四件套与 `userId/projectId/Clienttype/Clientversion`，缺一即 **406**；返回 5H/7D 双窗口、工作时段与升级信息，计费口径见 [upstream-quota-billing.md](../analysis/upstream-quota-billing.md) |

> **E-07 的三个要点**（2026-12-13 实测，细节见 [upstream-quota-billing.md](../analysis/upstream-quota-billing.md)）：
> 1. 单位是 **token**，不是次数；5H（自首条消息起算 5 小时）与 7D（滚动 7 天）两个窗口同时卡。
> 2. **只在工作日 08:30–17:30（Asia/Shanghai）生效**，其余时段 `quotaStatus=BYPASSED` + `statusReason=OUTSIDE_WORK_TIME`，既不拦也不计。
> 3. 与 chat 端点不同，它**必须**带 `Authorization: Bearer`（只带 `X-Cf-Token` 会 406）；chat 端点则刻意不发该头，见 §5.2。

> **实现决策（v1.21 按实测改正）**：模型目录以 **E-03**（`…/versions/<client_version>`）为主端点——实测它是唯一真给模型清单的端点；**E-02 `providers` 作为兜底**，实测它返回空数组，解析出 0 条时不得覆盖内置目录（否则一同步就"目录变空"）。两者都失败时回退 `model/catalog.go` 内置兜底表，`/v1/models` 永不因上游改形状而不可用。v1.4 的"以 E-02 为主"判断是**基于路径存在性猜的**，本轮实测推翻，见 R-19。

### 5.1.2 E-03 响应结构实测（2026-12-10，真实云端 + 真实签名，R-19）

`GET /api/acbackend/modelmgr/v1/clients/codefree-o/versions/1.9.0` → **200**，实测 5 个模型：

```json
{"data":[{"modelName":"GLM-5.3-TokenPlan","displayName":"GLM-5.3","protocols":["chat","responses"],
  "modelTags":[],"thinking":{"switchable":false,"efforts":[{"value":"low","label":"轻度"},…],"defaultEffort":"low"},
  "manufacturer":"deepseek","modelProvider":"glm","configFrom":"internal","maxTokens":184000,
  "modelType":"chat","maxOutputTokens":16000,"maxTotalTokens":200000,"accessMode":"UNIFIED"}, …],"optResult":0}
```

字段映射（`ParseClientModels`）：

| 上游字段 | 映射到 | 说明 |
|---|---|---|
| `modelName` | `DiscoveredModel.ID`（→ `/v1/models.id`） | 请求体 `model` 用它 |
| `displayName` | `Name`（→ `display_name`） | 缺失时退化为 ID |
| `modelProvider` → `manufacturer` | `Provider`（→ `owned_by`） | 实测 `TeleXing4.0-29B-A4B`/`Xing4.1-Preview` 的 `modelProvider` 是空串，退化到 `manufacturer`（`deepseek`）；两者都缺时留空，由调用方退到 `codefree` 兜底 |
| `maxTotalTokens` | `ContextWindow`（**总**窗口） | 实测 200000 = 184000 + 16000；缺失时用 `maxTokens + maxOutputTokens` 拼 |
| `maxTokens` | `MaxInputTokens`（输入上限） | 实测 184000；缺失时用 `maxTotalTokens - maxOutputTokens` 倒推 |
| `maxOutputTokens` | `MaxOutputTokens` | 最大输出（16000 / 24000 / 131072） |
| `thinking`（非 `null`） | `Reasoning = switchable \|\| len(efforts) > 0` | `null` 表示该模型不支持思维链 |
| `protocols` 含 `chat`（或 `tools`/`function_call`） | `Tools` | 上游从不写 `tools` 协议，但 5 个模型实测都接受 `tools` 参数（见下），原版也全报 `tools=true` |
| `modelType` == `multimodal` | `Image`（→ `capabilities.image`） | 多模态模型（`DeepSeek-V4.1-Flash-1017`、`Qwen3.8-27B`）标 `true`，`chat` 为纯文本；这张表早先把整列当"不落库"漏掉，导致客户端与控制台一律把多模态模型当纯文本 |
| `protocols` / `accessMode` | 不落库 | 只用于展示侧，网关不透传 |

实测 5 个模型与内置兜底表（4 个）的差异：多出 **`Xing4.1-Preview`**（总窗口 1048576 / 输入 917504 / 输出 131072），且 `TeleXing4.0-29B-A4B` 的真实总窗口是 256000（输入 232000 / 输出 24000，内置表写的是保守值）。这就是"必须真同步一次"的价值——内置表是**兜底**，不是**事实**。

> **2026-12-10 晚修正（v1.21 内）**：上一版把 `maxTokens` 直接当 `ContextWindow` 输出，于是 `/v1/models`
> 报 `context_window:184000`（比原版的 200000 小一个输出窗口），`max_input_tokens` 则一直缺失；
> `Tools` 又因为"上游 protocols 没写 tools"被全判成 `false`。两处都与原版对不上，也与本文件
> `model.Model` 的字段注释（`ContextWindow` 是**总**窗口、另有 `MaxInputTokens`）自相矛盾。
> 依据是同一份 E-03 真实响应 + 原版 `/v1/models` 的对拍：5 个模型逐项相等（见下表）。

**模型矩阵实测（2026-12-12，真实账号，`/v1/models` 报 5 个模型全部逐条打一遍）**

| 模型 | chat | 特征 | Responses | messages / count_tokens |
|---|---|---|---|---|
| `DeepSeek-V4.1-Flash-1017-TokenPlan` | **200** `stop`，思维链 44 字 + 正文"好"，`usage{35,28,63}` | 有 `prompt_tokens_details.audio_tokens/cached_tokens` | **200** `completed` | **200**（`thinking`+`text`、`signature` 44 字符） |
| `GLM-5.3-TokenPlan` | **200** `stop`，无思维链，`usage{18,3,21}` | 有 `prompt_tokens_details` | **200**（`max_output_tokens=128` 时 `incomplete`：推理段吃满预算） | — |
| `Qwen3.8-27B-TokenPlan` | **200** `stop`，`usage{17,2,19}` | **无** `prompt_tokens_details`（上游就没给） | — | **200**，`blocks=[text]`、`usage{15,28}` |
| `TeleXing4.0-29B-A4B` | **200** `stop`，`usage{9,2,11}` | **无** `prompt_tokens_details` | — | — |
| `Xing4.1-Preview` | **200** `length`（`max_tokens=64` 时推理 239 字先吃满预算） | 推理很重，预算给小必截断 | — | count_tokens **200** `{"input_tokens":10}` |
| `not-a-real-model` | **400** `{"error":{"message":"模型不存在：not-a-real-model","type":"invalid_request_error","code":"model_not_found","param":"model"}}` | 失败口径明确，不落成 500 | — | — |

**诚实边界**：这一轮只验"同一提示能否正常答复 + 三条兼容面的路由是否正确"；5 个模型的
`tools`/视觉/长上下文**没有**逐个跑（`tools` 接受的结论来自更早一轮的目录探测）；各家 `usage`
字段形状不同（`prompt_tokens_details` 只在部分模型出现），网关**原样透传、不补齐**——补出来的字段
会让客户端以为"缓存命中统计"是真的。

### 5.1.1 请求体与响应字段实测对照（2026-12-09，经运行中的原版网关 14 组探针）

**请求体 = OpenAI Chat Completions 兼容格式，宽松解析**。以下字段逐个实测均返回 **200**（模型 `DeepSeek-V4.1-Flash-1017-TokenPlan`，`max_tokens=8`）：

| 字段 | 实测 | 语义 | 网关策略 |
|---|---|---|---|
| `model` / `messages` | 200 | 必填 | 必填校验，缺失 → 400 `invalid_request` |
| `stream` | 200 | 流式开关 | 透传，决定 SSE 与否 |
| `temperature` / `top_p` | 200 | 采样 | 透传 |
| `max_tokens` | 200 | 输出上限 | 透传（Anthropic 的 `max_tokens` 必填，映射到此） |
| `stop`（数组） | 200 | 停止词 | 透传 |
| `seed` | 200 | 确定性 | 透传 |
| `presence_penalty` / `frequency_penalty` | 200 | 重复惩罚 | 透传 |
| `response_format: {type:"json_object"}` | 200 | 结构化输出 | 透传（Responses 的 `text.format` 映射到此） |
| `tools` / `tool_choice` | 200 | 工具调用 | 透传；三协议间做形状转换（§6.3/§6.4） |
| `reasoning_effort` | 200 | 推理强度 | 透传（Anthropic `thinking` 映射到此） |
| `n` / `logprobs` / `top_logprobs` | 200 | 多候选/概率 | 透传，**不做实现承诺**（见下） |
| `stream_options: {include_usage:true}` | 200 | 流式用量 | 透传 |
| **未知字段**（`codefree_probe_field`） | **200** | — | **不裁剪、不透传报错**：实现采用"白名单校验 + 全量透传"，未知字段原样转发 |

**关键结论：上游对请求体宽松解析，不会因多余字段报错。因此实现策略是"透传优先"，不做字段白名单裁剪** —— 这消除了"字段级规格不全导致 4xx"的风险（原 G1）。

**非流式响应结构（实测完整样例）**：

```json
{
  "id": "chatcmpl-8089fcc0a6dd88fc",
  "object": "chat.completion",
  "created": 1796821109,
  "model": "DeepSeek-V4.1-Flash-1017-TokenPlan",
  "choices": [{
    "index": 0,
    "finish_reason": "length",
    "logprobs": null,
    "message": {
      "role": "assistant",
      "content": null,
      "reasoning_content": "嗯，用户问了一个非常简单直接的问题……"
    }
  }],
  "usage": {
    "prompt_tokens": 34, "completion_tokens": 48, "total_tokens": 82,
    "prompt_tokens_details": { "audio_tokens": 0, "cached_tokens": 0 }
  }
}
```

**非标准点（转换层必须处理）**：

| # | 非标准行为 | 处理要求 |
|---|---|---|
| N-01 | `message.reasoning_content`（非标准）承载思维链，**此时 `content` 可能为 `null`** | OpenAI 族：`content` 为 null 时补 `""`；Anthropic 族：映射为 `thinking` 块；Responses 族：映射为 `reasoning` item |
| N-02 | 流式 `delta` 同时出现 **三个别名** `reasoning_content` / `reasoning` / `reason_content`（值相同） | **只取 `reasoning_content`**，其余忽略；否则思维链会重复三倍 |
| N-03 | 流式每片 `delta` 都重复带 `"role":"assistant"` | 只在首片向外发一次 role |
| N-04 | 中间片 `finish_reason` 为 **空字符串 `""`**（不是 `null`） | 判定"结束"必须用 `!= "" && != null`，否则首片即误判结束 |
| N-05 | 终帧为 **`choices: []` + `usage`** 的独立分片，之后才是 `data: [DONE]` | usage 只能从该分片取；必须容忍 `len(choices)==0` |
| N-06 | 无 `system_fingerprint`；`usage.prompt_tokens_details.audio_tokens` 恒 0 | 对外 API 不输出这两个字段，避免假值 |
| N-07 | `id` 形如 `chatcmpl-<16hex>`；`object` 为 `chat.completion` / `chat.completion.chunk` | 三协议对外 id 自行生成前缀（`resp_` / `msg_`），见 §6.3/§6.4 |

**由此产生的验收用例**：N-01/N-02 → **TC-CHAT-10**（思维链透传与三别名去重）、N-04 → **TC-CHAT-11**（空 `finish_reason` 结束判定）、N-05 → **TC-CHAT-12**（独立 usage 分片与 `[DONE]`），定义见 §15.4。

### 5.2 请求头（`Client.setHeaders`，v1.3 定稿——两端二进制交叉验证）

| # | 头 | 必发 | 取值 | 证据 |
|---|---|---|---|---|
| H-01 | `Authorization` | **否（v1.24 改判）** | —— | **2026-12-12 真实账号 + MITM 抓包：原版 chat 请求里没有任何 `Authorization`**，只有 `X-Cf-Token`。我们曾发 `Bearer <access_token>`，上游容忍但没必要：JWT 24h 就失效而 cf 令牌可续 7 天，多余的 Authorization 会在 JWT 链断掉时把本来可用的 chat 请求拖下水，故**已删除** |
| H-02 | `X-Cf-Token` | 是 | **`x_cf_token`**（独立令牌，非 `access_token`、非 `id_token`） | 二进制字面量 `X-Cf-Token`；取值来源见 §5.5.2（`GET /api/usercenterbackend/user` 下发） |
| H-03 | `X-Cf-AppId` | 是 | `codeFreeClientID`（`.rdata` 常量，与 auth 文件 `client_id` 一致） | 二进制 |
| H-04 | `X-Cf-Timestamp` | 是 | Unix 秒 | 二进制 |
| H-05 | `X-Cf-Nonce` | 是 | `randomURLToken()` | 二进制 |
| H-06 | `X-Cf-Signature` | 是 | 见 §5.4 | 二进制 + CLI `c6` |
| H-07 | `X-Codefree-Quota-Schema` | 是（仅 chat） | `1` | 二进制 + CLI `_L` |
| H-08 | `codefreeClient` | 是（仅 chat） | `codefreeo` | 二进制字面量 + CLI `_L` |
| H-09 | `subService` | 是（仅 chat） | **`codefree_o_chat`**（**v1.4 定稿**） | ① 原版 Go 二进制中 `codefree_o_chat` 为**唯一**字面量（其余三个候选 `codefree_o_sandbox_chat`/`cfs_desktop_chat`/`codefree_o_desktop_chat` 均 **0 次**）；② CLI 默认作用域 `{app:"codefree-o",service:"codefree-o",subService:"codefree_o_chat"}` 一致 |
| H-10 | `Clienttype` | 是（v1.21 实测改判） | `codefree-o` | **2026-12-10 抓包：原版 Go 网关每个请求都发**（此前依据 CLI 不发判为可省）。单独摘掉它上游仍 200，故它是"跟随原版"而非"必需"，实现恒发 |
| H-11 | `modelName` | 是（仅 chat） | 模型名（canonical） | 二进制 + CLI `_L` |
| H-12 | `sessionId` | 否 | 取自入站 `x-session-affinity` | CLI `_L`：`if(F) H.set("sessionId",F)`；网关同样透传 |
| H-13 | `userId` / `projectId` | **是（v1.21 实测改判）** | `user_id` / 项目号；`projectId` 无值时固定 `0` | **R-19 实测：缺 `Userid` 或 `Projectid` 时上游一律 406 `{"Status":406,"Detail":"认证失败,可能原因:鉴权字段未传或鉴权路由不匹配"}`**，即使签名逐字节正确也一样。原版对每个请求都发 `projectId: 0` |
| H-14 | `X-Trace-Id` | 否 | 每请求 `requestID` | 二进制；便于上游排障 |
| H-15 | `Content-Type` | 是 | `application/json` | 实测 |
| H-16 | `User-Agent` | 否 | `codefree-o/<client_version>` | 二进制版本探测路径含 `codefree-o`；上游未因 UA 拒绝（实测） |
| H-17 | `Clientversion` | **是（v1.21 新增，R-19 实测）** | `<client_version>`（如 `1.9.0`） | **实测：缺这个头时 chat 端点返回 HTTP 200 + `{"retCode":9}`**——状态码看起来成功、体内没有 `choices`，非流式表现为"空回答"，极难排查；补上立刻恢复。`Clienttype` 可省、`Clientversion` 不可省，两者都恒发 |

**与原 v1.3 的差异（本版已闭合的候选项）**：

- `subService` 由"候选，M4 对拍复核"→ **定稿 `codefree_o_chat`**（R-02 关闭）；
- `clientType` 由"必发 `codefree-o`"→ v1.3 改为可选省略 → **v1.21 又改回恒发 `codefree-o`**：抓包证明原版确实发，摘掉虽不报错但没有理由偏离；
- **v1.21 新增两个"必需/恒发"结论，都是被真实云端"用 200 装成功"教出来的**：`projectId`（缺了 406，明着报错，好查）与 `Clientversion`（缺了 200 + `retCode:9`，暗着失败，难查）。教训写进 R-19：**上游的"业务错误码"必须当成错误处理**，只看 HTTP 状态码会把失败当成功。

每个请求生成独立 `requestID`（`upstream.requestID`），写入 `X-Trace-Id` 便于追踪。

### 5.3 OAuth 2.0 + PKCE 流程

> **v1.23 更正（2026-12-11，控制台"登录 CodeFree"404 的根因）**：v1.22 及以前把
> `redirect_uri` 写成**本机地址**、授权端点写成 `/oauth/authorize`，这在真实上游是错的：
> 浏览器点登录后停在 `https://www.srdcloud.cn/404?client_id=…`。
> 用本机装的原版 1.12 客户端（`codefree-o` 在空 `OPENCODE_TEST_HOME` 下的登录提示）
> 实测拿到权威形状：**授权端点是 `/login/oauth/authorize`，`redirect_uri` 是上游已注册的
> `https://www.srdcloud.cn/login/oauth-srdcloud-redirect`，本机回调地址编码在 `state` 里**。
> 下面是更正后的流程（与 1.12 客户端逐参数一致）。
>
> **为什么旧 URL 一定 404（可复算）**：上游是 Vue SPA，服务端对任何路径都回同一份外壳（HTTP 200 +
> `<title>研发云，一站式云上开发</title>`），是否 404 由**前端路由表**决定。把当前线上
> `https://www.srdcloud.cn/js/app.2e947c4e.js`（2,327,901 B）抓下来正则提取
> `{'path':'…'}` 共 **29 条**路由，其中含 oauth 的 10 条是
> `/login/oauth/authorize`、`/login/oauth-srdcloud-redirect`、`/login/oauth-aiide-redirect`、
> `/login/oauth-srdcloud-common-login`、`/login/oauth-srdcloud-mobile`、`/login/oauth-srdcloud-opr-get-code`、
> `/login/oauth-srdcloud-opr-gz`、`/login/oauth-yun`、`/login/oauth-zhuyun`、`/login/ct189/oauth`——
> **没有 `/oauth/authorize`**。所以旧的 `/oauth/authorize` 命中不了任何路由，落到 SPA 的 404 分支，
> 用户看到的就是截图里那个页面。同一份 bundle 里还能看到上游自己的拼法
> `(codeUrl||'/')+'login/oauth/authorize?response_type=code&client_id=…&state=…'`，与我们发出的 URL 同构。

```
1) StartAuthorization:
   code_verifier  = 随机高熵串（64 字节 → base64url）
   code_challenge = SHA256(code_verifier) base64url，method=S256
   callback       = http://127.0.0.1:<port>/oauth2callback?from=codefree-o&randomCode=<hex>
   state          = base64url( callback )        ← 本机回调地址编码进 state
   打开 → https://www.srdcloud.cn/login/oauth/authorize
          ?client_id=<codeFreeClientID>
          &redirect_uri=https://www.srdcloud.cn/login/oauth-srdcloud-redirect
          &response_type=code
          &state=<上面那串>&code_challenge=...&code_challenge_method=S256

2) 上游页面按 redirect_uri 回到自己的 /login/oauth-srdcloud-redirect，
   再由它把浏览器送到 state 里编码的本机地址：GET /oauth2callback?…&code=…

3) handleCodeFreeCallback（网关本地回调）:
   ★ 实测：回调**不带 state**，只有 from/randomCode/code
   → 用 randomCode 反查会话（CompleteByRandomCode），再换取令牌；
     粘贴路径（POST /auth/codefree/complete）仍然校验 state，
     防"诱导完成他人授权"（ErrStateMismatch）

4) exchangeCode:
   POST /api/usercenterbackend/oauth/access_token
   grant_type=authorization_code, code=..., code_verifier=..., client_id=...,
   redirect_uri=<与第 1 步完全一致的那个上游地址>
   ← **不带 client_secret**（2026-12-12 实测：带了不报错，不带也能换到；公开客户端语义）

5) 响应字段（decodeOAuthTokenResponse，2026-12-12 真实响应）:
   access_token（JWT，24h）/ refresh_token / refresh_token_expires_in=864000
   uid / ori_session_id / ori_token / id_token（空串）/ scope（空串）
   ★ 这一步**没有** cf 令牌 —— 早期文档说"登录响应带 cf_token"是错的

6) fetchCfToken（本版新增，chat 的关键一步）:
   GET /api/usercenterbackend/user      Authorization: Bearer <access_token>
   → 响应尾部带 cf_token / x_cf_token / x_cf_refresh_token 三组字段（见 §5.5.2）
   该接口只认**刚签发**的 JWT：几分钟后再调固定 401 Bad credentials，
   所以必须在换取成功后立刻调一次，之后改用 grant=refresh_x_cf_token 续期
```

**回调不带 `state`（2026-12-12 实测，与早期假设不同）**：上游把浏览器送回本机时只拼
`?from=codefree-o&randomCode=<hex>&code=<授权码>`，**不回传 `state`**。因此本地回调
不能靠 `state` 找会话，必须用 `randomCode` 反查（`CompleteByRandomCode`）；
`state` 仍是一次性键，每次登录尝试只能完成一次。

**为什么不能把本机地址直接当 `redirect_uri`**：下游注册表在上游手里，`127.0.0.1:<随机端口>`
永远注册不进去；上游只认它自己那个地址。把本机地址放进 `state` 既不需要上游改配置，
也保留了一次性校验（state 仍是服务端会话表的键）。

**兜底路径（paste）**：授权页有时只在页面上显示回调 URL（没自动跳转、或用户换了浏览器）。
原版 1.12 客户端的提示是「完成授权后请输入授权码；如果页面只显示回调 URL，也可以直接粘贴
完整 URL 地址」。控制台因此提供 `POST /auth/codefree/complete`：粘贴整串 URL 或裸授权码
都能完成登录（解析规则见 `auth.ParseCallbackInput`）。

### 5.3.1 已落地实现（PKCE 登录链路，2026-12-11 校正为 v1.23）

文件：`pkce.go`（S256 参数 + authorize URL + 本机回调地址校验）、`login.go`（会话表 + 换 token + 粘贴解析）、
`api/auth.go`（5 个 HTTP 端点 + 回调页）、`internal/bootstrap/authflow.go`（适配 `api.AuthControl`）。

| 端点（§6.2 契约） | 行为 |
|---|---|
| `POST /auth/codefree/start` | 生成 PKCE + 把本机回调编码进 state，返回 `{authorization_url, state, callback_url}` |
| `GET /auth/codefree/status?state=` | `{completed}`；缺 `state` → 400 |
| `POST /auth/codefree/complete` | `{state, input}`：`input` 是回调 URL 或裸授权码，成功 `{completed:true}`；缺字段/解析失败/state 不匹配 → 400 |
| `POST /auth/codefree/logout` | 删除本地凭据，`{status:"ok"}` |
| `GET /oauth2callback` | 浏览器回调页（HTML）：成功/失败/用户拒绝三种文案 |
| `GET /login/oauth-srdcloud-redirect` | 旧回调地址，保留兼容（同样落到回调页） |

| 关键决定 | 理由 |
|---|---|
| 只实现 S256，不做 `plain` 降级 | 降级等于"看着支持 PKCE，实际可绕过" |
| `redirect_uri` 固定为上游已注册地址；本机地址进 `state` | 本机端口无法在上游注册；这是原版行为，也是唯一能走通的做法 |
| 本机回调基础地址白名单：`127.0.0.1` / `localhost` / `::1` **且必须带端口、不带路径** | 授权码只应回传本机；配错成公网地址时 PKCE 也救不了 |
| `state` 一次性，`Complete` 前先删除会话 | 换 token 失败也不允许复用同一 state |
| 会话表在内存 + TTL 10min + 上限 8 | 登录是短时操作；落盘只会多出要清理的过期凭证 |
| 三类 state 失败合并成同一错误 | 区分"过期/不存在/已用过"只对攻击者有价值 |
| 粘贴内容里的 state 与调用方不一致 → `ErrStateMismatch` | 否则他人可诱导用户完成一次"别人的授权" |
| 回调页返回 **HTML** 而非 JSON | 用户是在浏览器里看它的 |
| 回调页不回显 `code`/`state`/token，错误文本 HTML 转义 | URL 会进浏览器历史与代理日志；上游错误是不可信输入 |
| `401/403` → "上游要求 client_secret" | 这是最常见的真实原因，比"授权失败"可操作 |
| `error_description` 优先于 `error` 码 | `upstream busy` 比 `server_error` 有用 |
| 已完成 state 由适配层额外记录（上限 64，FIFO） | `LoginFlow` 成功后丢弃会话，只问 `Pending` 无法区分"刚成功"与"根本不存在"，前端会永远等到 `false` |

**真实上游证据**（2026-12-11，`codefree-o` 1.12.0 在 `OPENCODE_TEST_HOME` 空目录下登录提示原文）：

```
https://www.srdcloud.cn/login/oauth/authorize?client_id=2542334461226y3rzqmr
  &redirect_uri=https%3A%2F%2Fwww.srdcloud.cn%2Flogin%2Foauth-srdcloud-redirect
  &response_type=code
  &state=aHR0cDovLzEyNy4wLjAuMTo1NzgwNy9vYXV0aDJjYWxsYmFjaz9mcm9tPWNvZGVmcmVlLW8mcmFuZG9tQ29kZT00NDU5
  &code_challenge=kOqnF1zC1ED_q6UNMHE9WSFCXTHsx-xlIy7lvgZ4LPg&code_challenge_method=S256
```

`state` 解码即 `http://127.0.0.1:57807/oauth2callback?from=codefree-o&randomCode=4459`。
本项目 `randomCode` 用 4 字节（8 个十六进制字符）而不是原版的 2 字节，其余形状逐参数一致。

**真实二进制实测**（2026-12-11，`-listen-addr 127.0.0.1:17865 -data-dir <临时目录>`）：

| 步骤 | 结果 |
|---|---|
| `POST /auth/codefree/start` | 200；`authorization_url` = `https://www.srdcloud.cn/login/oauth/authorize?client_id=2542334461226y3rzqmr&code_challenge=…&code_challenge_method=S256&redirect_uri=https%3A%2F%2Fwww.srdcloud.cn%2Flogin%2Foauth-srdcloud-redirect&response_type=code&state=…`；`callback_url=http://127.0.0.1:17865/oauth2callback?from=codefree-o&randomCode=c222b84a`；state 解码即该地址；**不含 `client_secret`** |
| `GET /oauth2callback?…&state=<同上>&code=fake-code` | 400 + HTML 失败页（state 一次性，用掉即失效） |
| `POST /auth/codefree/complete`（夹带空白的裸码） | 400「没有找到授权码：请粘贴授权页给出的回调地址，或直接粘贴授权码」 |
| `POST /auth/codefree/complete`（state 已消费/不一致） | 400「OAuth state 校验失败（可能已过期或被重放），请重新登录」 |
| `POST /auth/codefree/complete`（新 state + 伪造授权码） | **真的打到上游**：400「上游授权刷新失败：上游返回 HTTP 400（The code is incorrect or expired.）」——说明换 token 请求里的 `client_id`/`redirect_uri`/`code_verifier` 形状被上游接受，只是码是假的 |
| `GET /console/` | 200，含 `#authPasteInput` 与「用粘贴的内容完成登录」 |
| 日志检查 | 无授权码、无长 state 原文（grep 断言） |

**前端接线已验证**：现行实现由 `src/web/console-src/src/test/` 的 Vitest 用例覆盖——未授权首屏、
点登录调 `start`、弹窗被导航、轮询带 state、`completed` 后停止、健康状态刷新、按钮翻转、脱敏、退出，
以及「粘贴回调地址完成登录」（`complete` 端点 + 成功后刷新）。v2.2 的 `tests/console/auth-flow.mjs`
（jsdom + fetch 桩驱动原生 `app.js`）已随 React/Vite 重构废弃，不再作为当前证据。

---

### 5.4 `codeFreeSignature` 签名（v1.3 已闭合——CLI Bun 载体明文 + 服务端 .rdata 交叉验证）

**算法定论**（codefree-o CLI 签名函数 `c6`，与网关同方案）：

```go
// message 为 4 行文本（\n 连接）
message := strings.Join([]string{
    strings.ToUpper(method),   // HTTP 方法
    appId,                     // = codeFreeClientID
    strconv.FormatInt(time.Now().Unix(), 10), // Unix 秒
    nonce,                     // randomURLToken()
}, "\n")

key, _ := base64.StdEncoding.DecodeString(signingSecret) // secret 为 base64
signature := base64.StdEncoding.EncodeToString(
    hmac.New(sha256.New, key).sum(message))
// 头：X-Cf-AppId / X-Cf-Timestamp / X-Cf-Nonce / X-Cf-Signature
```

**常量**（原版 .rdata 三常量并排，v1.3 定位）：`2542334461226y3rzqmr`（= codeFreeClientID，与 auth 文件 client_id 一致）+ 相邻 `2538b593b435…`、`2538b1906b368…`（当时被当成 client_secret / signingSecret 候选）。

**v1.21 更正（R-19）：签名密钥不在那三组里，且候选假设让 760 万次暴力枚举全部落空。** 真实密钥是 `.rdata` `0x7a75e2` 处一段 **44 字节的 base64 文本**（密钥值已从文档移除，解码 32 字节），由签名函数直接 `LEA` 后交给 `hmac.New`；三组 `40 字节 clientID+secret` 是 **OAuth 刷新用的应用凭据**（client_secret 值已从文档移除），与 `X-Cf-Signature` 无关。定位方法（可复现）：在 pclntab 找回 `hmac.New` 调用点（`0x3b69f5`），回溯第二个参数来源到 `0x3b69e9` 的 `LEA rdx,[rip+…]`，按 `len=0x2c` 精确读取——**此前按"猜测长度"读会多读一个字节，得到 45 字符的错密钥**。当前源码不保存明文密钥：本地通过 `.env` 或 `CODEFREE_SIGNING_SECRET` 提供，发布构建通过 `-ldflags -X codefree2api/internal/upstream.CompiledSigningSecret=...` 注入（见 §18.13）。

**验证证据（2026-12-10，11 组真实向量）**：用该密钥对代理抓到的 11 次真实请求（3×GET providers、1×GET versions、+ 复抓的 6 组、2×POST completions）逐条重算 `X-Cf-Signature`，**11/11 完全一致**；随后本实现（内置默认密钥、不设任何环境变量、直连 `https://www.srdcloud.cn`）拿到 `/v1/models` 5 个模型、非流式 200 `content:"收到"` + usage、流式 200 15 分片并以 `data: [DONE]` 结束。回归测试 `TestRealCaptureSignaturesMatchEnvSecret` 固化 6 组向量（设置 `CODEFREE_SIGNING_SECRET` 时运行），密钥一旦被改错立刻红。

> 安全提示：该密钥来自**本机自有授权版本**的二进制，属"互操作所需常量"。**后续已移除代码内置值**：
> 现在只从 `.env` 或 `CODEFREE_SIGNING_SECRET` 加载；文档只记录来源与验证方法，不承诺它是长期有效的
> 服务端常量——若上游轮换，症状是**全量 406**，按上面同一路径重新提取后写入 `.env` 即可
> （`ErrSignatureMissing`/`406 upstream_auth_failed` 会把现象指到"密钥"而不是"token"）。

**验收标准**（v1.21 已达成）：本实现（Windows/macOS 同一套代码）按上式产出签名 → 上游返回 200 且**业务体正常**即视为正确。"返回 200"单独不够——R-19 期间遇到过 `200 + {"retCode":9}`（缺 `Clientversion`）与 `200 + {"providers":[]}`（端点选错）两种"状态码成功、事实失败"。

### 5.4.1 已落地实现（`internal/upstream`，2026-12-09）

文件：`sign.go`（签名器 + 端点拼接）、`client.go`（签名请求、头装配、错误分类）、
`discover.go`（E-02 容错解析 + E-03 探测）。

| 关键决定 | 理由 |
|---|---|
| 签名器无状态，`nonce` 每请求现取 | 重放同一个 nonce 会被判重放攻击；无状态才能并发复用 |
| 方法统一 `ToUpper` 后参与签名 | 上游按字节比较，`get` 与 `GET` 是两个不同签名 |
| 密钥必须 base64 解码后当 HMAC key | 直接把 base64 文本当 key 会得到"看起来正常但永远 406"的签名 |
| 空密钥**允许构造**，请求时才报 `ErrSignatureMissing` | 用户可以先起网关看控制台与健康状态；否则"密钥没配"表现为启动即崩，很难诊断 |
| 不跟随重定向 | 跟随会把 `Authorization` 泄露给第三方域 |
| `406` 也算鉴权失败 | 与 §5.1 E-02 探针一致：未签名时上游就是 406（见 §5.6 实测） |
| 目录解析接受 5 种包装 + 纯字符串条目 | E-02 响应结构未实测；猜错时不能崩，也不能静默返回空 |
| **主端点改为 E-03，E-02 降为兜底**（v1.21） | 实测 E-02 恒返回空数组，E-03 才给 5 个模型；"主/次"必须由实测决定，不能由"路径存在"决定 |
| 上游错误提取顺序：`Status`/`Detail` → `error` → `message` → 原文 | 上游真实形状是 PascalCase（§5.6） |

**真实请求实测（2026-12-09，假密钥 + 无 token，打真实上游）**：

```json
{"Status":406,"Detail":"认证失败,可能原因:鉴权字段未传或鉴权路由不匹配"}
```

| 观察 | 含义 |
|---|---|
| 字段 PascalCase `Status`/`Detail`，无 `error` 包装 | 与 OpenAI 风格完全不同；按 OpenAI 形状解析只会给用户一坨原始 JSON |
| 406 而非 401 | 必须把 406 纳入鉴权失败判定，否则最常见的失败原因被当成"未知错误" |
| `Detail` 是可读中文 | 可直接展示，比"授权失败"有信息量 |

**v1.21 已消除的"未验证"（R-19）**：带真实 token + 真实签名密钥的成功同步与成功对话本轮**都已实测通过**，E-02/E-03 的成功响应结构不再靠猜（§5.1.2 是实测样例）。同期落地的回归防线：

| 测试 | 守的是什么 |
|---|---|
| `TestRealCaptureSignaturesMatchEnvSecret` | 设置真实密钥时，6 组抓包向量逐条重算必须一致（改错一个字符立刻红） |
| `TestSignerUsesDecodedSecretNotRawText` | 签名必须用 base64 解码后的密钥，**不能**把 base64 文本当 key |
| `TestDoDefaultsProjectID` / `TestDoKeepsExplicitProjectID` | `projectId` 恒发，显式值优先（缺了就是 406） |
| `TestDoAlwaysSendsClientVersion` | `Clientversion` 恒发（缺了是 200 + `retCode:9`） |
| `TestSyncCatalogWithoutSecret` / `TestSyncCatalogEmptyUpstream` | 目录同步失败必须点名原因，且不能用空目录覆盖内置目录 |
| `TestParseClientModels*`（真实体样例） | E-03 字段映射（`maxTokens`→窗口、`thinking:null`→不支持思维链） |

**仍未验证（诚实边界）**：`retCode` 各取值的语义（只实测到 `9` 表示"缺客户端版本头"这一类拒绝，其余值未逐个撞）；`providers` 在什么条件下才非空（实测本账号恒空，未做账号矩阵）。

### 5.4.2 已落地实现（chat 端点 + SSE 归一化，2026-12-09）

`POST /v1/chat/completions` 已贯通到真实 HTTP 栈（`internal/upstream/chat.go` + `internal/api/chat.go` + `internal/api/sse.go`）。

| 决定 | 理由 |
|---|---|
| **请求体透传**，只在发上游前替换 `model` 为 canonical ID | §5.1.1 实测上游接受未知字段；白名单只会丢掉我们还没逐个验证的参数（`temperature`/`top_p`/`tools`/`response_format`…） |
| 归一化只发生在 `sse.go` 的 `chunkReader`/`decodeChunk` | N-01~N-07 集中一处，三个适配器（chat/responses/anthropic）共用；散落在 handler 里必然漏掉某个入口 |
| 上游 `choices: []` 的 usage 分片照样往客户端发 | 客户端靠它拿 token 用量；`len(choices)==0` 不能 panic、也不能当成"空片跳过" |
| 上游没发 `data: [DONE]` 时**不伪造** `[DONE]`，改发 `error` 事件 | 静默补 `[DONE]` 会让**截断的回答看起来是完整的**；宁可让客户端看到 `upstream_stream_error` |
| 对外 `id` 自行生成 `chatcmpl-<16hex>` | N-07：上游 id 形如 `chatcmpl-<16hex>`，但三协议需要各自前缀，冒充上游 id 会在跨协议排障时误导 |
| 406/401/403 → `502 upstream_auth_failed` + "请在控制台重新登录" | 用户对 406 唯一可执行的动作就是重新登录；直接透传 406 会被 OpenAI SDK 当成"请求格式错误" |
| 429 → `429 upstream_rate_limited` | 保留 429 语义，客户端才知道该退避 |
| 其余上游状态码按原码透传并附 `Detail` | 丢掉真实原因等于把排障成本转嫁给用户 |
| `Accept: text/event-stream` 由 `Request.Stream` 决定 | 上游据此选择 SSE 还是整体 JSON；不声明会被当成非流式请求 |
| 单行 SSE 上限 1 MiB、入站请求体上限 8 MiB | 工具调用参数可能很长；不设限等于把内存交给对端决定 |

**端到端验证（真实二进制 + 本地 mock 上游，2026-12-09）**：

流式输出（`curl -N`，逐条到达）：

```
data: {"choices":[{"delta":{"reasoning_content":"先想","role":"assistant"},"finish_reason":null,...}],"object":"chat.completion.chunk"}
data: {"choices":[{"delta":{"content":"你好"},...}]}
data: {"choices":[{"delta":{"content":"，世界"},"finish_reason":"stop",...}]}
data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7,"prompt_tokens_details":{...}},...}
data: [DONE]
```

非流式（mock 返回 `content:null` + 思维链 + `tool_calls`）：`content` 归一化为 `""`、`reasoning_content` 与 `tool_calls` 原样保留、`finish_reason: "tool_calls"`、`usage` 完整、无 `system_fingerprint`。
上游严格 406 的实测表现：`502 upstream_auth_failed`，文案含上游原文，日志无密钥/token。

**真实账号成功对话（2026-12-12，v1.24）**：修复 cf 令牌链（§5.5.2）后，用真实账号 373814 经本网关
`POST /v1/chat/completions` 实测**两次 200**：非流式（`max_tokens=16` → `finish_reason=length`，
`usage.total_tokens=49`，`model=DeepSeek-V4.1-Flash-1017-TokenPlan`）与流式（`stream:true`，2801 B 分片）。
这条同时把 **TC-CHAT-06**（`max_tokens` 截断由上游决定）从"未验证"变成"已实测"——
截断不是网关造的，是上游按 `max_tokens` 返回 `finish_reason=length`。

> TC-CHAT-05/08/09 已于 2026-12-09 落地并实测，见 §5.6.1。


### 5.5 凭据生命周期

> **v1.24 重写（2026-12-12，真实账号 + MITM 抓包 + 成功对话）**：上游其实是**两条独立的令牌链**，
> v1.23 及以前把它们当成一条（把 `id_token` 当 cf 令牌、把标准 refresh 当万能刷新），
> 这正是"登录成功但 chat 一直 `xCfToken is invalid`"的根因。

```
OAuthCredential {
  // 链一：标准 OAuth（身份接口用，24h）
  AccessToken  string    // 授权码换取/标准刷新的 access_token（JWT，iss=userId）
  AccessTokenExpiresAt  time.Time
  RefreshToken string    // 标准 refresh_token（10 天，每次刷新轮换）
  RefreshTokenExpiresAt time.Time

  // 链二：CodeFree 会话（chat 的 X-Cf-Token 只认它，30min / 7d）
  CfToken string         // x_cf_token（uuid）
  CfTokenExpiresAt time.Time
  CfRefreshToken string  // x_cf_refresh_token（13 位串，每次续期轮换）
  CfRefreshExpiresAt time.Time

  UserID, ProjectID, ClientID string
}
```

| 链 | 取得方式 | 有效期 | 续期方式 | 失效后 |
|---|---|---|---|---|
| 标准 OAuth | 授权码换取 `grant_type=authorization_code` | `access_token` 24h，`refresh_token` 10 天 | `grant_type=refresh_token`（**轮换** refresh_token） | 重新登录 |
| CodeFree 会话 | 换取成功后 `GET /api/usercenterbackend/user`（Bearer JWT） | `x_cf_token` **1800s**，`x_cf_refresh_token` **604800s** | `grant_type=refresh_x_cf_token` + `x_cf_refresh_token`（**轮换**，且**必须带 client_secret**） | 重新登录 |

- **持久化**：`data/codefree-auth.json`，临时文件写入 + `os.Rename` 原子替换 + 0600 权限；
  **文件格式与原版逐字段同形（R-16，v1.21）**：`access_token_expires_at`/`refresh_token_expires_at` 写 **Unix 毫秒整数**（原版实测值如 `1796893570952`）。我们最初写 RFC3339 字符串，两边共用数据目录时**互相把对方的文件读成"已过期"**（表现为"刚登录完就过期"）。读取端做兼容：毫秒整数、秒整数、RFC3339 字符串都接受（历史文件不废），写出端只写毫秒。`store_interop_test.go` 用原版真实值 `1796893570952` ↔ `2026-12-10T09:06:10.952Z` 双向断言；本版新增 `cf_token` / `cf_refresh_token` / `cf_token_expires_at` / `cf_refresh_expires_at` 四个字段（同样是毫秒）；
- **刷新（两条链各自判断，互不阻塞）**：`Snapshot()`/`Refresh()` 先看哪条链快到期（提前 60s 余量）→ `refreshMu` 串行化 → 分别发请求。cf 链失败**不会**把已经成功的标准链丢弃（标准链那半照样落盘），只有两条都失败才置 `expired`；
- **导入**（auto 模式）：定位本机 codefree-o 的 `codefree.json` → AES-256-GCM 解密 refresh token（密钥派生自机器/安装特征，需抓包/逆向确认 `decryptLocalRefreshToken` 细节；macOS 下 codefree-o 同样存在 `~/.codefree-o`，逻辑可复用）→ `exchangeLegacyAccessToken` 换取网关凭据；
- **登出**：`Logout` → 撤销（**尽力而为**：上游没有撤销接口，见 §5.5.3）+ 安全擦除本地文件（零覆盖后删除），状态变未授权。

### 5.5.2 cf 令牌链（2026-12-12 实测，chat 能通的关键）

**证据来源**：真实账号 373814 在 Edge 里完成授权 → 本地 MITM 代理（:8899）完整记录
原版客户端与 `www.srdcloud.cn` 的 6 个请求 → 用同一份凭据由本网关复现 200。
另用字节扫描复核原版网关二进制（`codefree2api-server.exe`，14,334,464 B）：
`/api/usercenterbackend/user`、`usercenterbackend/oauth/access_token`、`refresh_x_cf_token`、
`x_cf_token`（4 次）、`x_cf_refresh_token`（3 次）、`X-Cf-Token`、`codechat/v1/completions`
各至少一次命中——原版同样走"换码 → 用户信息取 cf 令牌 → `refresh_x_cf_token` 续期"，与本实现同构。

| # | 请求 | 关键结论 |
|---|---|---|
| 1 | `POST /api/usercenterbackend/oauth/access_token`（form：`client_id`, `grant_type=authorization_code`, `code`, `redirect_uri`, `code_verifier`） | 200，**无需 client_secret**；响应 `access_token` 是 JWT，`expires_in` 与 `refresh_token_expires_in` 都是**字符串** |
| 2 | `GET /api/usercenterbackend/user`（`Authorization: Bearer <JWT>`，`Accept: application/json`） | 200，响应尾部带 `cf_token` / `cf_token_expires_in=604800` / `x_cf_token`（uuid）/ `x_cf_token_expires_in=1800` / `x_cf_refresh_token`（13 位）/ `x_cf_refresh_token_expires_in=604800` |
| 3 | `POST /api/usercenterbackend/oauth/access_token`（form：`client_id`, **`client_secret`**, `grant_type=refresh_x_cf_token`, `x_cf_refresh_token`） | 200，`access_token` 镜像成 cf 令牌（uuid），同时给新的 `x_cf_token` / `x_cf_refresh_token`；缺 `client_secret` → 400 `incorrect_client_credentials`，token 不对 → `invalid_client` |
| 4 | `POST /api/acbackend/codechat/v1/completions`（`X-Cf-Token: <x_cf_token>` + 签名四头 + `userId`/`projectId`/`subService`/`modelName`/`Clienttype`/`Clientversion`/`codefreeClient`/`X-Codefree-Quota-Schema`，**无 Authorization**） | **200 SSE**，`data: {"id":"chatcmpl-…","model":"DeepSeek-V4.1-Flash-1017-TokenPlan",…}` |

**三条容易踩的坑（都实测过）**：

1. `X-Cf-Token` 只接受 `x_cf_token`（uuid）。塞 JWT 或 `ori_token` → `{"optResult":101,"msg":"xCfToken is invalid for cfToken hmac validation"}`，日志里是 `ValidateCfTokenWithHmac failed`。**chat 失败的报错长得像签名问题，其实是令牌用错了链**；
2. `/user` 对"旧" JWT 一律 401 `{"message":"Bad credentials","documentation_url":""}`（同一账号、同一 JWT，几分钟前刚换到的就会失效）。所以 cf 令牌**只能在登录流程里就地取**，落盘后改走 7 天的 `x_cf_refresh_token`；
3. 两条链的令牌**长得都像"token"**，且 `refresh_x_cf_token` 的响应把 cf 令牌镜像进 `access_token` 字段——按字段名塞进 `Authorization` 会得到"看起来能用"的假象。

**落地位置**：`internal/auth/cf.go`（`fetchCfToken` / `refreshCfToken` / `DefaultUserInfoURL`）、`auth.go`（`cfNeedsRefreshLocked` + `renewCfToken`）、`login.go`（换取成功后立即取 cf 令牌）、`upstream/client.go`（只发 `X-Cf-Token`）。client_secret 以 `DefaultClientSecret` 内置（与内置签名密钥同源、同样可被 `CODEFREE_CLIENT_SECRET` 覆盖），因为它是**机密客户端**授权，不带给不出 cf 令牌。

**降级策略（刻意选择）**：登录时 cf 令牌取不到**不让整次登录失败**——授权码已被消费，让用户重跑一遍浏览器比"登录成功但暂时没会话令牌"代价大得多；此时 `CfToken` 为空，chat 会返回一条点明上游原文的错误，用户重登即可。反过来，`/user` 的兜底**绝不放进刷新路径**：拿落盘的老 JWT 去调必然 401，只会把一次正常刷新变成噪音。

**回归防线（`internal/auth/cf_test.go`，7 个用例）**：

| 用例 | 守的是什么 |
|---|---|
| `TestLoginFetchesCfToken` | 登录第二步真的发出请求，且 1800s/604800s 换算成绝对时间 |
| `TestLoginSurvivesCfTokenFailure` | `/user` 401 不影响登录，标准令牌仍落盘 |
| `TestLoginSkipsCfTokenWhenNotConfigured` | 未配置端点时不多发请求（单测不联网） |
| `TestManagerRefreshesCfToken` | 续期表单含 `grant_type=refresh_x_cf_token`/`client_secret`/`x_cf_refresh_token`，两个 token 都轮换且落盘 |
| `TestManagerCfTokenWithoutRefreshToken` | 缺 cf 刷新令牌时错误可读，且标准链那半仍然刷新成功 |
| `TestRefreshCfTokenRejected` | 400 时错误里带上游原话（`Client authentication failed.`） |
| `TestUserInfoResponseAliases` | `cf_token`/`x_cf_token` 别名与数字形式过期时间都能吃 |

**端到端实测（2026-12-12，本网关 + 真实账号）**：

| 步骤 | 结果 |
|---|---|
| 真实浏览器登录（Edge + CDP 驱动，扫码/短信由用户完成） | `auth_status=authorized`，`user_id=373814`，auth 文件含 6 个 cf 字段 |
| 非流式 `/v1/chat/completions` | **HTTP 200**，`content`/`reasoning_content` 正常，`model=DeepSeek-V4.1-Flash-1017-TokenPlan` |
| 流式 `stream:true` | **HTTP 200**，逐条 `data:` 分片（2801 B），无 `[DONE]` 伪造 |
| 把 `cf_token_expires_at` 改成过期后重启 | 启动后首个请求自动续期，**cf 与 cf_refresh 两个令牌都轮换**，chat 仍 200 |

**续期的边界（2026-12-12 补测，详见 §5.5.4）**：上面那条"自动续期成功"只说明**当次**能续；
实测同一天里 cf 刷新令牌会在成功续期后约 1 小时内被上游**提前作废**（再续期固定
`400 invalid_client`），而标准刷新**不会**顺带发新 cf 令牌，`/user` 也只认刚签发的 JWT
——因此 cf 链一旦作废，**唯一恢复路径是用户重新登录**。这条边界必须写在用户文档里，
不能承诺"续期能一直续下去"。


### 5.5.1 已落地实现（`internal/auth`，2026-12-09）

文件 `auth.go`（状态机 + 单飞）、`store.go`（文件读写）、`refresh.go`（令牌交换）、`env.go`（environment 模式）。
**19 用例、覆盖率 81.4%**；`/healthz` 已接真实状态。

| 主题 | 决定 | 理由 |
|---|---|---|
| 状态字 | `unauthenticated` / `authorized` / `expired` / `environment` | 与 §6.2 契约一致；`expired` 专门表达"曾经有 token 但刷新失败"，用户据此知道要点"重新登录"而不是"稍后重试" |
| 刷新时机 | `Snapshot()` 发现"距过期 < 60s"就刷新 | 健康检查与控制台都是周期性调用，不需要额外后台协程；用户看到的 `expired` 一定是真的不可用 |
| 单飞 | 两把锁：`mu` 护状态、`refreshMu` 串行化刷新 | 只用一把锁会把网络请求放进临界区，一次慢刷新会卡住所有健康检查与请求 |
| 过期时间未知 | 不主动刷新 | 盲目刷新会浪费上游配额，且可能把有效 token 换成失败 |
| 刷新令牌已过期 | **不发请求**，直接返回 `ErrRefreshTokenExpired` | 省一次必然失败的往返，并把文案定成"请重新登录" |
| HTTP 400 / `invalid_grant` | 映射为 `ErrRefreshTokenExpired` | 与"网络抖动"区分开；后者才值得自动重试 |
| 响应缺 cf 令牌 | **登录仍成功**，cf 令牌留空 | 授权码已消费，让用户重跑浏览器的代价远大于"暂无会话令牌"；chat 会用上游原文提示重登（v1.24 改判，见 §5.5.2） |
| 落盘 | 临时文件 + `platform.HardenFile`（POSIX `chmod 0600` / Windows DACL）+ `Sync` + `Rename`；失败只告警 | 强杀不留半截 JSON；落盘失败不阻断本次请求（内存里已是新 token） |
| 落盘失败语义 | `Warn` 后继续 | 用户当前请求优先；代价只是重启后要多刷一次 |
| environment 模式 | 不刷新、不落盘 | 凭据由外部注入管理，刷了也无处写回 |
| 损坏文件 | 启动失败（退出码 2）+ 建议「可删除该文件后重新登录」 | 静默降级成"未授权"会让用户以为登录没生效，无从排查 |
| 未来版本 | `version > 1` 直接拒绝 | 避免新版格式被老版误解后写出错乱内容 |
| 日志脱敏 | 只记 `user_id_present`、`expires_at`，从不记 token | 日志会进工单/截图，token 在里面等于泄露 |

**`/healthz` 实测（真实二进制）**：

| 场景 | `auth_status` | 其它字段 |
|---|---|---|
| 无 auth 文件 | `unauthenticated` | `auth_mode=auto`，`database=ok` |
| 文件含 2h 后过期 token | `authorized` | `auth_user_id=u***6`（脱敏）、`auth_expires_at=2026-12-09T17:01:25Z`；响应与日志**均无 token 原文**（脚本 grep 断言） |
| 文件损坏 | 启动即失败 | 退出码 2，stderr 给出文件路径与「可删除该文件后重新登录」 |

**未落地（M1 剩余）**：控制台「登录」按钮 + 2s 轮询 ≤180 次的前端接线（后端端点已全部可用，见 §5.3.1）；codefree-o 本地导入（`🔶 延后`，见 §17 #2）。**Windows 上 `0600` 只是接口约定的问题已在 v1.29 闭合**：私有权现在落到 DACL 上，实测与断言见 §5.5.5。

### 5.5.3 登出与上游撤销（2026-12-12：上游**没有**撤销接口，改用"本地硬保证"）

**要回答的问题**：用户点「退出登录」时，我们能不能让上游立刻作废令牌？

**结论：不能。上游没有 token 撤销接口。** 三条独立证据：

| 证据 | 做法 | 结果 |
|---|---|---|
| 候选端点探测 | 对 `srdcloud.cn` 打 14 条最可能的撤销/登出路径（`/oauth/revoke`、`/oauth/revoke_token`、`/oauth/logout`、`/logout`、`/oauth/token/revoke`、`/user/logout`、`/session/logout`、`/sso/logout`、`/user/session`、`/oauth2/revoke`、`/token/revoke`、`/account/logout`、`/unifyAccountLogout.do`、`/oauth/access_token/revoke`） | **全部 501**：`{"Status":501,"Detail":"接口调用失败,可能原因:接口未定义或接口版本不正确"}`——API 网关明确说"没有这个接口"，不是权限问题 |
| 换 token 端点是否兼做撤销 | 用 `grant_type=revoke / revoke_token / logout / invalidate_token` 打 `/oauth/access_token` | 一律 **400** `{"error":"Not Found","error_description":"Not Found."}`——该端点只认 `authorization_code`/`refresh_token`/`refresh_x_cf_token` |
| 原版二进制 | 扫 `codefree2api-server.exe` 全量字符串 | 上游端点只有 **2 个**：`/api/usercenterbackend/oauth/access_token` 与 `/api/usercenterbackend/user`；有 `handleCodeFreeLogout` 与 `upstream.(*OAuthAuthenticator).Logout`，但**没有任何 revoke URL** ⇒ 原版登出同样只动本地 |
| 前端 bundle | 抓 `js/app.2e947c4e.js`（2,327,901 B）找 `/api/...` 路径 | 混淆后只暴露 `/api/usercenterbackend` 基址；`logout` 的唯一命中是第三方 IdP（`open.e.189.cn`）的统一点，与本服务无关 |

**因此本项目的登出语义（已落地 `internal/auth/logout.go`）**：

1. **硬保证是本地**：先把内存状态清空（`epoch++` 作废进行中的刷新），再**零覆盖** auth 文件、然后删除（`secureRemove`）——直接 unlink 只去掉目录项，令牌仍可能留在磁盘块里；
2. **撤销是尽力而为、默认关闭**：只有配置了 `CODEFREE_REVOKE_URL` 才按 RFC 7009 形状（`token` + `token_type_hint=refresh_token` + `client_id` + `client_secret`）发一次，5s 超时；失败**不阻断**登出，只记 `warn`。这个开关是给"上游将来补接口"或"接自建代理"留的口子，不配就一个请求都不发；
3. **environment 模式不删不撤销**：凭据由环境变量管理，删了重启又回来，反而让人以为登出没生效——只清内存状态并在日志里说明；
4. **与刷新的竞态**：刷新在网络上跑着时用户点登出，刷新回来若照旧落盘就等于把凭据写回去。`Manager.epoch` 专门处理它：刷新捕获出发时的代数，落盘前发现代数变了就返回 `ErrLoggedOut`，**不写盘、不改状态**。

**真实二进制验证（2026-12-12，用真实凭据的副本做，避免销毁唯一凭据）**：

| 步骤 | 结果 |
|---|---|
| 登出前 `/healthz` | `auth_status=authorized` |
| `POST /auth/codefree/logout` | **200** `{"status":"ok"}` |
| 登出后 `/healthz` | `auth_status=missing`（外部契约值），auth 文件**已不存在** |
| 登出后再发 chat | **502** `upstream_auth_required`「尚未登录 CodeFree：请打开控制台完成授权后再试」（与原版对拍口径一致，见 §18.5；不是 crash） |
| 配一个不可达的 `CODEFREE_REVOKE_URL` 再登出 | 仍 **200**、文件已删；日志两条：`已退出登录并安全擦除本地凭据` + `上游撤销未成功（本地凭据已清除）`（带 `dial tcp ... connection refused` 原文） |
| 登出是否影响上游会话 | **不影响**（上游没有撤销接口），所以"登出后旧令牌在别处仍可用"是上游的固有性质，必须写进文档而不是假装做到了 |

**回归（6 例，`internal/auth/logout_test.go`）**：配端点时撤销形状（token/token_type_hint/client_id/client_secret）；未配端点时**零请求**；撤销 500 时登出仍成功且文件已删；**登出与刷新撞车**（刷新在飞、登出先到 → `ErrLoggedOut`、文件不复活、内存无令牌）；`secureRemove` 覆盖后删除 + 对不存在文件视作成功；`TestSetCredentialAndLogout` 原有的状态机断言。

### 5.5.4 cf 链失效的可恢复性（2026-12-12 负结果：只能重新登录）

**现象**：真实账号在 04:49:56 成功续期过一次（`cf_token_expires_at` = +30 min，落盘含新的 `x_cf_refresh_token`），到 05:19 cf 令牌过期后，下一次续期直接拿到
`HTTP 400 {"error":"invalid_client","error_description":"Client authentication failed."}`，即**落盘的 cf 刷新令牌已被上游作废**。

**能不能用标准链救回来？不能**（同轮实测，见下表）：

| 尝试 | 做法 | 结果 |
|---|---|---|
| 用 cf 刷新令牌续期 | `grant_type=refresh_x_cf_token` + `x_cf_refresh_token` + `client_secret` | **400 invalid_client**（令牌已作废；注意错误文案说的是"client authentication"，很容易被误判成 client_secret 写错） |
| 用标准刷新"顺带"拿回 cf 令牌 | `grant_type=refresh_token` + 真实 `refresh_token` | **200**，但响应顶层**只有** `access_token/expires_in/refresh_token/refresh_token_expires_in/token_type/scope/id_token/info/ori_session_id/ori_token/uid/state`，**一个 cf 字段都没有** |
| 重新走 `/user` 取 cf | 该接口只认"刚签发几秒的 JWT" | 老 JWT → 401 `Bad credentials`（§5.5.2 已证） |

**结论与实现**：cf 链一旦 `invalid_client`，**唯一恢复路径是用户在控制台重新登录**（重新走 PKCE，登录流程里会立刻 `GET /user` 取新 cf 令牌）。代码侧已经按这个事实处理：
- `renewCfToken` 失败返回 `ErrCfTokenUnavailable`，`/healthz` 的状态降级为 `expired`，控制台提示"重新登录"，**不会**反复无意义重试；
- 标准刷新成功但 cf 链坏着时，`next.CfToken` 沿用旧值（**不推进过期时间**），避免把"已失效"伪装成"还有效 30 分钟"；
- 标准刷新响应里若真带 cf 字段（自建代理/上游将来补回），以"是否换了新 cf 令牌"为准采纳后发的那组（`TestStandardRefreshCfTokensWinOverCfBranch`），不再因为"本轮 cf 分支已续过"而丢弃。

**运维含义（写进安装指南的边界）**：`x_cf_refresh_token` 虽然名义 7 天有效，但**上游会提前作废**（本例在成功续期后约 1 小时内作废）。所以"长期不重启、只靠自动续期"并不可靠，用户遇到 `expired` 时应当重新登录；这也是原版客户端"隔一段时间要点一次登录"的同一个原因。

**恢复路径已验证（同日第三轮）**：按上面的结论让用户在 Edge 里重新扫码授权，`/healthz` 立刻从 `expired` 回到
`authorized`（`user_id` 不变），随后 chat / Responses / Anthropic 的七项请求**全部 200**（明细见 §6.3、§6.4 的
"重新登录后复验"）。也就是说"cf 链作废 ⇒ 重登 ⇒ 立即可用"这条唯一恢复路径是**实测走通**的，
不是推测。

### 5.5.5 凭据文件权限：POSIX `chmod` + Windows DACL（v1.29 闭合 R-18 / TC-OPS-06）

**要回答的问题**：`codefree-auth.json` 里是 access/refresh/cf 三套令牌，同机的**其他账号**能不能读？

**POSIX 侧没有悬念**（`0600` + 目录 `0700`，内核按 mode 位判权），有问题的是 Windows：
`os.Chmod(0o600)` 在 Windows 上**只翻转只读位**，读写仍由继承来的 DACL 决定。也就是说 v1.28 之前
"凭据文件 0600"这句话在 Windows 上是**没兑现的**——文件从 `%APPDATA%` 继承了 `Users` 一类 ACE，
只是恰好 `%APPDATA%` 本身按用户隔离，才没在单机单账号场景里暴露出来。

**实现**（`internal/platform/securefile_windows.go`，纯 `syscall`，不引第三方依赖）：

| 步骤 | 做法 | 为什么 |
|---|---|---|
| 取身份 | `OpenCurrentProcessToken` → `GetTokenUser().User.Sid` | ACL 认的是 SID；用户名可能被改、可能带域前缀 |
| 拼 ACL | SDDL `D:P(A;{OI}{CI};FA;;;SY)(…;BA)(…;<当前用户 SID>)` | `D:P` = 受保护 DACL（不继承父目录）；`FA` = 完全控制 |
| 解析 | `advapi32!ConvertStringSecurityDescriptorToSecurityDescriptorW` | 手拼 `SECURITY_DESCRIPTOR`/ACE 的偏移与对齐极易错，且错法的表现是"设置成功但没生效" |
| 应用 | `advapi32!SetNamedSecurityInfoW(path, SE_FILE_OBJECT, DACL\|PROTECTED_DACL, …)` | 只动 DACL，不动 owner/group/SACL，避免把文件改成"别人的" |
| 释放 | `kernel32!LocalFree` | 系统分配的描述符，不释放就是每次调用泄漏 |

保留 `SYSTEM` 与 `Administrators` 的理由是"别把运维路堵死"：断掉它们会让系统备份/服务读取失败，
真出问题时只能 `takeown` 硬抢；而这两个身份本来就高于当前用户，收紧它们没有安全收益。

**调用点**（缺一处就等于没做，所以逐条列出来）：

1. `platform.EnsureDir`：数据目录 `MkdirAll(0700)` 后立刻 `HardenDir`；
2. `auth.SaveFile`：**先** 收紧目录 → `os.CreateTemp` → **再** 收紧临时文件 → 写内容 → `Sync` → `Rename`。
   顺序不能反：Windows 上新文件继承**目录**的 ACE，而目录里也放 `codefree2api.db`、`gateway.log`，
   "先建文件再改目录"会留下一个别人可读的时间窗；
3. `internal/bootstrap/run.go` 启动时对**已存在**的 auth 文件补一次 `HardenFile`：老版本写下的文件带着继承 DACL，
   不补的话升级用户要等到下一次令牌轮换才收紧（cf 令牌 30 分钟、JWT 24 小时，可能很久）。

**为什么第 2 条是"注入"而不是直接 import**（v1.29 首次上 Actions 后修正）：`internal/auth` 是核心包，§14.2 的分层约束要求
它不依赖 `internal/platform`，且这条约束有门禁（`scripts/gates/check-package-boundary.py`，本地 CI 与 GitHub 的
`platform-isolation` job 跑的是同一份实现）。所以 auth 侧只声明一个两函数的钩子
（`auth.Hardener{File, Dir}`，`internal/auth/perms.go`），由 `cmd/server` 在启动早期用
`auth.SetHardener(platform.HardenFile, platform.HardenDir)` 接线；默认实现是 POSIX `chmod`，
在 Windows 上**不足以**收紧 DACL，因此 `run` 生命周期用例会断言 `auth.HardenerInjected()`——"忘了注入"
不会变成静默的安全降级。v1.29 首版曾让 auth 直接 import platform，首次上 GitHub Actions 就被这道门禁拦下。

**机器证据（2026-12-12，本机真实数据目录，不是临时目录）**：

| 时点 | `icacls %APPDATA%\codefree2api\codefree-auth.json` | 说明 |
|---|---|---|
| 升级前（旧构建） | `NT AUTHORITY\SYSTEM:(I)(F)` / `BUILTIN\Administrators:(I)(F)` / `CONSTANTINE\constantine:(I)(F)` | 三条都是 `(I)`＝继承，权限来自身份目录 |
| 新构建启动后 | `NT AUTHORITY\SYSTEM:(F)` / `BUILTIN\Administrators:(F)` / `CONSTANTINE\constantine:(F)` | `(I)` 消失 ⇒ DACL 已受保护；`gateway.log` 同步记 `授权文件权限已收紧` |

**单元证据（5 例 + 2 个负向对照，`internal/platform`）**：`HardenFile` 后 ACE 恰 3 条且非继承；
重复收紧幂等（仍是 3 条，不叠加）；目录 ACE 带 `(OI)(CI)` 且**新建子文件自动继承同一套私有 ACE**；
负向对照① 手动 `icacls /grant *S-1-1-0:(R)` 把文件放开给 `Everyone` → 判据必须报红；
负向对照② 带继承 ACE 的文件 → 判据必须报"存在继承来的 ACE"。没有这两个对照，
"判据永远返回 OK"也能让正向用例通过。端到端还有 `internal/auth` 的 `TestSaveFileHardensACL`：
走一遍真实 `SaveFile`，再用 `icacls` 读回文件与目录。

> 负向对照② 的构造方式在 v1.29 首次上 Actions 后改过：原先直接对一个 `t.TempDir()` 新建文件断言"未收紧 ⇒ 必有继承 ACE"，
> 这个前提只在"父目录的可继承 ACE 足够宽"时成立。GitHub 的 Windows runner 上 `D:\a\_temp` 是受保护 DACL，
> 新文件拿不到任何继承 ACE，于是判据返回空、用例假红。现在改成先用 `HardenDir` 造一个可继承的私有父目录，
> 再让子文件继承——继承由我们自己保证，与环境默认 ACL 无关，并加了"确实有继承 ACE"的前置自检。

**诚实边界**：

- **只测了单机单账号**。"另一个 OS 账号读不到"需要第二账号真机验证，本轮没做（没有第二个可登录账号）；
- **FAT32/exFAT 不支持 ACL**：数据目录若在这类卷上，`SetNamedSecurityInfoW` 会失败，
  `SaveFile`/`EnsureDir` 会**明确报错**而不是假装成功——这是有意的取舍，写进安装指南；
- **POSIX 侧仍是 POSIX**：`chmod` 只对属主/组/其他人效；root 永远能读；Windows 侧 `Administrators` 同理。
  安全目标写的是"同机普通账号之间隔离"，不是"防管理员"。

---

### 5.5.6 本机 codefree-o 登录态导入（v1.30 闭合 R-04 / IR-005）

`auth_mode=auto` 的语义一直是"先复用本机已经登录过的 codefree-o，没有再走 oauth"。
v1.29 之前只有配置位（`import_local_auth` / `local_auth_file`）没有实现，v1.29.7 把
"卡在哪"写成可复核的否定证据，本轮把密钥读出来、把代码实现出来。

**落盘格式（真实样本，`~/.codefree-o/.local/share/codefree.json`）**：

```json
{"version":2,
 "encryptedRefreshCfToken":"v1:<base64 iv 12B>:<base64 ct 13B>:<base64 tag 16B>",
 "refreshCfTokenExpiresAt":1797426890151,
 "userId":"373814","baseUrlSnapshot":"https://www.srdcloud.cn"}
```

**密钥不是猜出来的，是从厂商客户端里读出来的**（`@srdcloud/codefree-o` 的 Bun 单文件包，
103.7 MB，混淆后的模块里）：

```js
function Fr(){ return createHash("sha256").update(j0.refreshTokenCipherKey).digest() }
var j0 = { clientSecret:{dev:Y0(478), test:Y0(479), prod:Y0(483)},
           refreshTokenCipherKey: Y0(473) }
// 解密：v1:<iv>:<ct>:<tag> → AES-256-GCM(key=Fr(), iv, 无 AAD)
```

`Y0(473)` 解出来是 `codefree-o-refresh-token-local-encryption-key-v1`。**怎么从混淆里把它取出来**
（这套方法可复用于任何 obfuscator.io 风格的单文件包，写在这里比记结论有用）：

1. 找到字符串数组函数 `$0()` 与解码器 `O(r,n){r = r - 473; …}`（`473` 是索引基址）；
2. 把这两个函数的源码**原文抠出来**（按花括号配平找结尾），丢进 Node 里直接 `O(473)` ——
   不要重写 base64/RC4，混淆器可能内联了自定义字母表，重写等于重新猜一遍；
3. 此时索引通常是**错的**：解码器依赖"数组轮转"（`while(parseInt(t(...)) !== 校验和) i.push(i.shift())`），
   而轮转语句在别处，抠出来的代码没跑过它。解法是**拿一个已知答案反解轮转量**——
   `clientSecret.prod` 我们早在抓包/OAuth 流程里就有了，于是
   `for k in 0..len(arr): if O(483) == 已知secret: break; arr.push(arr.shift())`，
   命中 `k=12` 后同一偏移下 `O(473)` 就是密钥。**已知明文是这类反解的关键**，
   没有它就只能盲猜偏移（19 个元素里猜 1 个，还得验证）。

**实现（`internal/auth/codefreeo` + `internal/auth/import.go`）**：

- `codefreeo` 包只做"定位 → 解析 → 解密"，纯函数、不联网：
  `Locate()`（`CODEFREE_O_STORE` 覆盖，默认 `~/.codefree-o/.local/share/codefree.json`）、
  `Load()`（认 `version` 1/2，别的版本明确报"格式不支持"）、
  `Store.RefreshToken(now)`（明文优先，其次 `Decrypt`）、`Decrypt()`（AES-256-GCM，逐段校验 base64 与 IV 长度）；
- `Manager.ImportLocalAuthorization(ctx, storePath)` 串起"解密 → `refresh_x_cf_token` 换令牌 →
  `SetCredential` 落盘"，并**拒绝账号串台**：登录态里的 `userId` 与当前授权的 `user_id` 不一致就停下，
  否则用户会在毫无提示的情况下被换掉账号；
- 口径三分：`IsImportUnavailable(err)` 为真（没装/没登录/解不开/过期）走"静默降级 oauth"，
  其余（上游拒绝、落盘失败）走"告警但继续启动"。

**两处必须一起改的状态机（不然导入成功也跑不起来）**：

1. `SetCredential` 原来强制 `access_token != ""`。codefree-o 的登录态**只存 cf 链**，
   没有标准 OAuth 的 `refresh_token`，所以导入出来的凭据天生没有 JWT——现在允许
   "`access_token` 为空但 `cf_token` 非空"；
2. `accessNeedsRefreshLocked` 原来见到 `access_token == ""` 就判"该刷新 JWT 了"。
   对只有 cf 链的凭据，这等于每次健康检查都去打一次上游、拿回一条"没有刷新令牌"，
   把一次正常导入变成日志刷屏。现在"`access_token` 与 `refresh_token` 都空"直接判"不需要刷新"；
   等用户真走一次 oauth 登录，JWT 链自然补齐。

**副作用（必须在三处提前说明）**：上游每次续期都**轮换**刷新令牌，所以导入成功后
codefree-o 手里那份就作废了，它下次续期会失败并要求重新登录。因此：
`import_local_auth` 默认 `false`（与原版一致）、`Warnings()` 里明说这条副作用、
`AuthModeNote()` 在启动横幅与结构化日志里同时说明；另外"已有可用授权时**跳过**导入"——
本来就能跑的时候去动它，收益为零、副作用实实在在。

**验证**：`internal/auth/codefreeo` 12 例（真实格式往返、改一位密文/标签必失败、口令不符必失败、
段数/版本/IV 长度/base64 各类畸形、明文形态、过期、缺文件、`Locate` 的环境变量与默认路径、
`Import` 端到端）+ `internal/auth` 4 例（导入成功且 `access_token` 为空、上游 400 不留半套凭据、
缺登录态归为"不可用"、账号不一致不动原凭据），另有负向对照守着"改一位就解不开"。

**诚实边界**：

- 密钥来自**厂商客户端二进制**（与 `client_id` / `client_secret` 同源），不是用户密码；
  拿到那份二进制的人都能还原它，所以它是"互操作常量"而不是"安全边界"。上游一旦换口令，
  导入会**明确报"无法解密"**并降级 oauth，不会静默跳过；
- 只验证过 `version` 1/2、`v1` 密文；`v2:` 前缀或新字段会走"格式不支持"分支；
- **真实账号上验证过"能解出令牌"**（解出的 13 字符令牌向上游 `refresh_x_cf_token` 换回了
  200 + 新的 cf 令牌），但没有在"一台干净机器上装好 codefree-o 再导入"的完整链路里跑过——
  这条仍属人验范畴（A-45 一类的干净机器清单）；
- 导入**不**复制 JWT：导入后的网关只有 cf 链，`/healthz` 的 `auth_expires_at` 会是零值，
  控制台"上游账号"一栏能显示 `user_id`，但"令牌有效期"要等一次 oauth 登录才有意义。

---

### 5.6 Client 并发闸

```go
func (c *Client) Acquire(ctx) (release func(), err error) {
    // 信号量容量 = cfg.MaxConcurrent；Acquire 前先 Authenticator.Apply(ctx)
    // 上游 429/rate_limit_exceeded → 返回标准限流错误给下游（errors.go 映射）
}
```

### 5.6.1 已落地实现（并发闸门 + 追踪 ID + 429 退避，2026-12-09）

文件 `internal/api/limiter.go`（闸门 + `acquireFor`）、`internal/api/middleware.go`（`withTraceID`）、
`internal/upstream/client.go`（`RateLimitError`）、`internal/bootstrap/upstream_wire.go`（错误翻译）。

| 主题 | 决定 | 理由 |
|---|---|---|
| 排队 vs 直接拒绝 | 超上限时**排队等待**，受 `ctx` 约束 | 直接 429 会被客户端读成“配额耗尽”而整段退避；排队只增加延迟 |
| 闸门覆盖范围 | “发起上游请求 → 读完响应体” | 流式只算到响应头时，上限形同虚设：SSE 长尾才是主要占用 |
| 安装位置 | `api.Limiter`（注入 `Options.Limiter`），三条兼容面共用 | 放在 `upstream.Client` 里会让“并发报错”和“上游报错”混在一起，且无法区分哪个接口在占用 |
| 排队失败码 | `503 server_busy` + `Retry-After: 1` | 只在客户端超时/断开时出现；503 比 429 更准确地表示“本网关正忙” |
| 重复释放 | `atomic.Bool` 幂等 | handler 里 `defer` 与错误路径都会释放，重复释放会把计数器打成负数 |
| `/healthz` 展示 | `concurrency.active` 与闸门**共用** `limiter.Active` | 两套计数器必然对不上，排障时只会增加困惑 |
| 追踪 ID 位置 | 上游 `X-Trace-Id`、响应头 `X-Trace-Id`、日志 `trace_id` 三处同值 | 客户端报错→网关日志→上游请求能串成一条线 |
| 客户端传入的 trace | 只接受 8~32 位十六进制，不合法静默重生成 | 任意文本直接进上游头既是注入面，也会混乱上游日志 |
| `X-Request-Id` 与 `X-Trace-Id` 分开 | 保留原有 `X-Request-Id`（网关自己的请求编号） | `X-Request-Id` 已有消费者（控制台、日志），改名会破坏已有对接 |
| 429 的 `Retry-After` | 优先用上游值，缺失时默认 `1` | 客户端需要具体秒数才能正确退避；不给头时 SDK 完全不知道该等多久 |
| 429 错误类型 | `upstream.RateLimitError`（`Unwrap → ErrRateLimited`） | 保留 `Retry-After` 的同时不破坏 `errors.Is(err, ErrRateLimited)` 的旧判断 |

**实测（真实二进制 + 本地 mock 上游，2026-12-09）**：

| 场景 | 实测结果 |
|---|---|
| `-max-concurrent 1` + 3 个 3s 慢请求并发 | 3 个均 200，总耗时 **9.12s**（严格串行）；期间 `healthz` 采样 88 次，`active` 峰值 **1** = `limit` |
| `X-Trace-Id: abcdef0123456789` 入参 | 响应头回显同值；mock 回显的 `content` 为 `trace=abcdef0123456789`（证明真的传到了上游）；日志同行带 `trace_id` |
| 上游 429 带 `Retry-After: 7` | 网关返 `429` + `Retry-After: 7`，错误码 `upstream_rate_limited` |
| 客户端流中断开 | handler 返回、名额归还、上游响应体 `Close()` 均被单元测试断言 |
| Responses 流式工具调用 | `output_item.added`(seq1) → `function_call_arguments.delta`×2 → `output_item.done`(seq4) → `completed`（`output[0]` 为 `function_call`，arguments 拼成 `{"city":"北京"}`） |

**未验证**：真实上游在 `max_concurrent` 下的 429（只验证了模拟 429）；队列等待超时路径（需外部客户端超时，单元测试用 `ctx` 取代）；macOS/Linux 下的实际并发表现。

### 5.6.2 已落地实现（panic 恢复中间件，2026-12-10）

`internal/api/middleware.go: withRecover`，装在 `withRequestLog` 内侧：

```
withTraceID → withRequestLog → withRecover → mux
```

| 决策 | 实现 | 理由 |
|---|---|---|
| 兜住单个请求的 panic | `defer recover()`，写 `500 internal_error` | 一个 nil 解引用不该让整个网关退出——桌面形态没有 supervisor 帮它重启 |
| 不泄漏内部细节 | 响应体固定文案；panic 值 + `debug.Stack()` 只进日志 | 栈里有文件路径与内部变量名，属于服务端信息 |
| 已发头则不改状态码 | `statusRecorder.Written()` 为真时只记日志并返回 | 流式响应可能已发半截，伪造 500 会让客户端看到"200 + 错误体"的畸形组合 |
| 外层无日志器时自补追踪 | 若 `w` 未实现 `Written()`，先包一层 `statusRecorder` | `withRequestLog` 在 `Logger == nil` 时直接放行，此时无法判断"头是否已发出" |
| `http.ErrAbortHandler` 继续上抛 | `errors.Is` 命中则 `panic(rec)` | 这是标准库约定的"主动断开"，按原语义处理才对（否则日志会被噪声灌满） |

单测：`recover_test.go` 两组——未发头 → 500 + 统一错误形状 + 不泄漏 `postgres://`；已发头 → 保持 200 与原响应体、不追加错误体。

**未验证**：真实上游连接在 panic 时的 TCP 状态（未做抓包）；托盘/菜单栏形态下的 panic 计数与上报。

---

## 6. 对外 API 与协议转换（api 包）

### 6.1 规范内格式

内部唯一规范格式 = **OpenAI Chat**：

```go
type chatRequest struct {
    Model    string          // canonical 模型 ID
    Messages []chatMessage   // role: system/user/assistant/tool
    Tools    []chatTool
    ToolChoice any
    Stream   bool
    MaxTokens int
    // …temperature 等透传字段
}
```

三套 API 均编译为该格式，调用 `Client.Chat`，再把上游 Chat SSE 翻译回各自协议。

### 6.2 路由表（`App.routes`）

```
GET  /                       → 控制台入口页（redirect #overview）
GET  /healthz                → handleHealth：{status, configuration, database,
                               auth_mode, auth_status, auth_expires_at,
                               auth_refresh_expires_at, auth_user_id(脱敏"3***4"),
                               concurrency{active,limit}, response_retention,
                               gateway_auth_required(可选，无鉴权时不输出)}（无 token；未就绪 503）
GET  /v1/models              → handleModels
POST /v1/chat/completions    → handleChat（stream 可选）
POST /v1/responses           → handleResponsesCreate
GET  /v1/responses/{id}      → handleResponseGet
DEL  /v1/responses/{id}      → handleResponseDelete（级联删除后代响应）
POST /v1/messages            → handleAnthropicMessages（Anthropic 流/非流）
POST /v1/messages/count_tokens → handleAnthropicCountTokens（近似估算，不调上游）
GET  /console*               → 内嵌控制台（src/web/console/dist/，React + Ant Design 6，go:embed all:dist）
GET  /console/api/openapi.json → 控制台与认证端点 OpenAPI 3.0.3 规范
POST /console/api/models/refresh → 从上游同步目录（返回 last_synced_at）
GET/PUT /console/api/aliases → 别名读写
GET  /console/api/quota                 → 上游额度（5H/7D 双窗口，20s 缓存，?force=1 穿透）
GET  /console/api/model-usage           → 按模型聚合响应数
GET  /console/api/request-history       → 近 1 小时请求直方图（5min 桶 {bucket,count}）
GET  /console/api/responses?limit=&cursor=&q= → 响应历史（Responses API 完整留档；cursor 分页，q 按 ID/模型子串搜索）
GET  /console/api/requests?limit=           → 最近请求摘要（全部协议，不含对话正文）
POST /auth/codefree/start    → 生成 PKCE + 回调 state，返回 {authorization_url, state, callback_url}
GET  /auth/codefree/status?state= → {completed}（一次性 state 消费后置 true）
POST /auth/codefree/complete → {state, input}：粘贴回调 URL 或授权码完成登录
POST /auth/codefree/logout   → 删除本地授权文件
GET  /oauth2callback         → OAuth 回调页（state 里编码的本机地址）
GET  /login/oauth-srdcloud-redirect, /oauth-done.js → 旧回调地址/授权页脚本，保留兼容
GET  /setup.sh /setup.ps1    → 动态生成接入脚本（见 §8）
```

### 6.3 Anthropic ↔ Chat 转换规格

| Anthropic 入 | Chat 出 | 说明 |
|---|---|---|
| `system` 顶层字段 | `role:"system"` 消息 | `coalesceSystemMessages` 合并多条 system |
| `messages[].content` 文本块 | content 字符串 | 多块 `collapseChatContent` |
| `content` image 块（base64/url） | image_url 消息 | `normalizeImageDetail` 处理 detail |
| `content` tool_use 块 | `role:"assistant"` + `tool_calls` | id/name/input(JSON) |
| `content` tool_result 块 | `role:"tool"` 消息 | `anthropicToolResultContent` 提取文本/图 |
| `tools[].input_schema` | function.parameters | `anthropicToolsToChat` |
| `tool_choice`（auto/any/tool） | Chat tool_choice | `anthropicToolChoiceToChat` |
| `max_tokens`（必填） | max_tokens | 缺失报 Anthropic invalid_request_error |

**响应侧（流式）`anthropicMessageStream` 状态机**：

```
start:  message_start{usage input} → content_block_start(text)
delta:  上游 choices[].delta.content → content_block_delta(text_delta)
        上游 reasoning 内容         → content_block_delta(thinking_delta / reasoning_text)
        上游 tool_calls 增量        → 新 content_block_start(tool_use) + input_json_delta
finish: content_block_stop → message_delta{stop_reason, usage} → message_stop
error:  anthropicErrorType 映射（429→rate_limit_error，5xx→api_error，上游断流→api_error"stream payload error"）
```

`stop_reason` 映射：上游 `finish_reason` `stop`→`end_turn`，`tool_calls`→`tool_use`，`length`→`max_tokens`（`anthropicStopReason`）。

**count_tokens**：无本地 tokenizer 依赖，`approximateAnthropicTokens` 按 ~4 字符/token 估算（对齐原版行为）。

### 6.3.1 已落地实现（`internal/api/anthropic*.go`，2026-12-09；已拆分为 `anthropic.go` / `anthropic_convert.go` / `anthropic_stream.go`）

`POST /v1/messages` 与 `POST /v1/messages/count_tokens` 已贯通，**14 个用例**，mock 上游端到端实测通过。

| 决定 | 理由 |
|---|---|
| 走"**Anthropic 入参 → Chat 规范 → 上游**"两跳，而不是直连 | 上游只认 chat；两跳让 Messages/Responses 两条入口共用同一套上游调用、错误翻译与 SSE 归一化 |
| 多个 system 块**合并成单条** system 消息 | 上游对多条 system 的行为未验证；合并是唯一不依赖未验证行为的选择 |
| `tool_result` 拆成独立的 `role:"tool"` 消息，排在 user 消息之前 | 这是 OpenAI 侧唯一被上游接受的形状；塞进 user 内容里会让模型把工具结果当用户发言 |
| 历史 `thinking` 块**不回传**上游 | 上游的 reasoning 是输出而非输入，回传等于让模型把自己的思考当用户输入 |
| `tool_choice`: `any`→`required`、`tool`→`{type:function,name}` | Anthropic 与 OpenAI 语义差一层；不映射会让"必须调工具"退化成"随便" |
| 有 `tool_use` 时 `stop_reason` 强制 `tool_use` | SDK 只看 `stop_reason` 决定是否执行工具；给 `end_turn` 会导致工具永远不执行 |
| 未知 `finish_reason` → `end_turn` | Anthropic 只接受有限枚举，给未知值 SDK 直接抛错 |
| `message_start` 的 `usage.input_tokens` 先给 0，终态在 `message_delta` 补 | 输入用量要等上游终片才有；提前猜一个数会污染客户端的成本统计 |
| `count_tokens` 中文按 1 字 1 token、ASCII 按 4 字符 1 token 估算 | 统一按 4 字符/token 会把中文低估到不可用；这是**估算**，文档与代码都标明 |

**真实二进制实测（mock 上游）事件序列**（10 个事件，块 start/stop 严格成对、index 0→1）：

```
message_start → content_block_start(thinking) → content_block_delta(thinking_delta)
→ content_block_stop → content_block_start(text) → content_block_delta ×2
→ content_block_stop → message_delta{stop_reason:end_turn, usage:{3,4}} → message_stop
```

`count_tokens` 对"你是助手"+"hello world" 返回 `{"input_tokens":7}`，且**不触发任何上游调用**；缺 `max_tokens` 返回 Anthropic 形状 `{"type":"error","error":{"type":"invalid_request_error",...}}`。

**真实账号实测（2026-12-12，v1.24）**：`/v1/messages` 非流式 **200**（`content=[thinking,text]`、
`stop_reason=end_turn`、`usage{35,3}`）；流式 **200**（事件序列 `message_start → content_block_start →
content_block_delta → content_block_stop → message_delta → message_stop`）；`count_tokens` **200**
（`{"input_tokens":9}`）；**工具往返 200**（`stop_reason=tool_use`，`tool_use` 块 `name=get_weather`、
`input={"city":"杭州"}`），流式工具往返同样 200 且逐片发 `input_json_delta`（`{"city": "杭州"` + `"}` 两片）。

**重新登录后复验 signature（2026-12-12 同日第二轮，真实账号）**：cf 链作废（§5.5.4）后用浏览器重登，
再跑一遍四组：非流式 `content=[thinking(28 字), text("收到")]`、`thinking.signature` **44 字符**
（正是 `base64(sha256(thinking))` 的长度）、`stop_reason=end_turn`、`usage{35,18}`；流式 **13 个事件**，
`content_block_delta ×5` 里最后一条是 `signature_delta`（位置 6），紧接 `content_block_stop`（位置 7）
——**签名在块关闭之前**，与 SDK 期望一致；工具往返 `stop_reason=tool_use`、`tool_use.name=get_weather`、
`input={"city":"杭州"}`；`count_tokens` → `{"input_tokens":1}`。

**同轮修掉一个 schema 缺口**：Claude 把 thinking 块的 `signature` 当**必填字段**（SDK 会原样回传给上游），
而我们的"思维链"是上游 `reasoning_content`，没有 Anthropic 的签名。此前**不产出** signature，
真接 Claude SDK 时会因缺字段报错。现在给一个**确定性占位**（`sha256(thinking)` 的 base64，见
`thinkingSignature`）：同一段思考永远得到同一签名，既满足 schema，又不会让客户端因为"签名变了"判缓存失效；
流式则在 `content_block_stop` 之前补一条 `signature_delta`。回归：`TestAnthropicStream` 断言事件序列含
`signature_delta` 且签名可复现，`TestAnthropicToolUse` 断言 thinking 块带非空 `signature`。

**仍未验证**：真实 Anthropic SDK 客户端（claude-code 等）直连（本机没有安装）；`thinking` 的 `signature`
是我们造的占位串，**上游不会认**——如果将来客户端把它回传给 Anthropic 官方端点校验，必须换成真实签名，
本项目只服务于"客户端 → 本网关 → 上游"这一条路。

### 6.4 Responses API 转换要点

- 入参 `input` 可为字符串或 items 数列（message/reasoning/function_call/function_call_output）→ `itemsToChatMessages` / `normalizeResponseInput` 逐项转换；`instructions` 顶层字段并入 system；
- `previous_response_id` → `Store.Chain` 取回历史 items 拼接上下文（存 SQLite，支持跨请求）；
- `store:true` 时 `saveResponse` 留档，`GET/DELETE /v1/responses/{id}` 可回查；
- `reasoning:{"effort":"low|medium|high"}` 映射为上游 chat 的 `reasoning_effort`（顶层字符串），
  不把 Responses 的 `reasoning` 对象原样透传；`tools` / `tool_choice` 转换为 chat 的 function 定义；
- 流式 `responseStream` 事件：`response.created` → `response.output_item.added` → `response.output_text.delta`（reasoning 走 `response.reasoning_text.delta`）→ `response.output_item.done` → `response.completed`（含 usage、`id`、`previous_response_id` 链）；
- 帧格式按 OpenAI 规范写成 `event: <type>` + `data: <json>`（`data.type` 同时保留、与事件名一致）：只发 `data:` 时，按事件名分派的客户端（官方 SDK、控制台）会把所有事件当成 `message`，控制台表现为点“发送”后正文不更新、看起来像卡住；chat 面不适用——它本来就没有事件名，不能共用这条写出路径。
- 内置工具（web_search 等）：`convertResponseTools`/`hostedResponseTool` 把 Responses 内置工具映射为上游可理解的定义，不支持的返回 invalid_request。

**v1.3 实测定稿字段集**（2026-12-09 `POST /v1/responses`（store=true）→ `GET /v1/responses/{id}` 全链路验证）：

```
{ "id":"resp_<hex>", "object":"response", "created_at":<epoch 秒>, "status":"completed",
  "error":null, "incomplete_details":null, "model":"<canonical>",
  "output":[{ "id":"msg_<hex>", "role":"assistant", "status":"completed", "type":"message",
              "content":[{"type":"output_text","text":"...","annotations":[]}] }],
  "output_text":"<拼接文本——网关便捷字段，非 OpenAI 标准，任务调用视图依赖它>",
  "parallel_tool_calls":true, "previous_response_id":null, "store":true,
  "usage":{ "input_tokens":17, "input_tokens_details":{"cached_tokens":0},
            "output_tokens":3, "output_tokens_details":{"reasoning_tokens":0},
            "total_tokens":20 } }
```

### 6.4.1 已落地实现（`internal/api/responses*.go`，2026-12-09；已拆分为 `responses.go` / `responses_convert.go` / `responses_stream.go`）

`POST /v1/responses`、`GET /v1/responses/{id}`、`DELETE /v1/responses/{id}` 已贯通，**15 个用例**，真实二进制端到端实测通过（覆盖率 87.6%）。

| 决定 | 理由 |
|---|---|
| 链式上下文只取**父条**的请求体 + 父答复，**不拼祖先** | 父请求体本身已含全量历史；再拼祖先会让同一段对话重复 N 次，直接烧 token |
| 留档存的是**上游请求体**（转换后）而非客户端原始请求 | 下次追问直接复用 messages，不必重跑 Responses→Chat 转换，也避免转换规则变更后旧链错乱 |
| `store` 默认 **false**，只有显式 `true` 才落库 | 隐式落库会把用户提示词写盘，属于隐私默认值错误；缺省不写更安全 |
| `previous_response_id` 缺失条目 → **400** 而非静默丢上下文 | 静默丢上下文会让模型"失忆"但不报错，是比失败更糟的故障模式 |
| 输入 `reasoning` 条目**丢弃** | 同 Anthropic 面：上游 reasoning 是输出，回传等于污染输入 |
| `input_image` 只转换不下载 | 网关不代理图片字节；转成 `data:` URL 或直传外链都能被上游接受 |
| 内置工具（`web_search`/`file_search`/`computer_use`）→ **400** | 上游无对应能力；静默丢弃会让模型"看起来支持但永不调用" |
| `finish_reason=length` → `status:"incomplete"` + `incomplete_details.reason` | Responses 的截断语义在 `status` 上，不是 `finish_reason`；SDK 只看 status |
| `sequence_number` 单调递增，从 0 开始 | 官方 SDK 用它去重/排序；跳号或重号会触发客户端断言 |
| `response.output_item.added` 必须在首个 `output_text.delta` 之前 | 缺它时 SDK 无法建立条目，文本增量会被丢弃 |
| 流式事件先 `response.created`、末尾 `response.completed` + `data: [DONE]` | `[DONE]` 是本网关对客户端的收尾约定（与 chat 面一致） |
| 留档失败只记 `Warn`，不改响应 | 留档是附加值；磁盘满不该让用户拿不到回答 |

**真实二进制实测（mock 上游，留档库为真实 SQLite）**

| 步骤 | 结果 |
|---|---|
| 非流式 + `store:true` | `id=resp_1339cea6d2488bfd`、`status=completed`、`output_text=第一轮答复`、`usage={in:8,out:4,total:12}`、`output[0].content[0].annotations=[]` |
| 链式追问 | `previous_response_id` 回填父 id；上游收到的 messages `2 → 4 → 6` 条，角色序列 `system,user` → `+assistant,user` → `+assistant,user`（**无祖先重复**） |
| `GET /v1/responses/{id}` | 200，原样回吐留档响应体 |
| 流式事件序 | `response.created → response.reasoning_text.delta → response.output_item.added → response.output_text.delta ×2 → response.output_item.done → response.completed → [DONE]` |
| `DELETE` | `{"id":…,"object":"response.deleted","deleted":true}`；删除后 GET → 404 |

**真实账号实测（2026-12-12，v1.24）**：`/v1/responses` 非流式 **200**（`output_text` 有值、`usage{35,64,99}`、
`status=incomplete` + `incomplete_details.reason=max_output_tokens` 是 `max_output_tokens=64` 的正确结果）；
流式 **200**（3537 B，15 个事件：`response.created` → `response.reasoning_text.delta`* → `response.output_text.delta`
→ `response.completed`（带 `sequence_number=15`）→ `data: [DONE]`）；`store=true` create **200** → `GET
/v1/responses/{id}` **200**（id 一致、`status=incomplete`）→ `DELETE` **200** → 再 `GET` **404**
（`response_not_found`）。

**重新登录后复验（2026-12-12 同日第二轮，真实账号，`max_output_tokens=512`）**：

| 项 | 结果 |
|---|---|
| 非流式 | `200`、`status=completed`、`output=[message(output_text)]`、`usage{42,104,146}`（`output_text` 含"收到"） |
| 流式 | `200`、**42 个事件**：`response.created` → `response.reasoning_text.delta`×36 → `response.output_item.added` → `response.output_text.delta`×2 → `response.output_item.done` → `response.completed`（usage `{42,155,197}`） |
| `store:true` | `200`、`id=resp_44ccf00668a48787`、`store=true`；`GET /v1/responses/{id}` **200**（`output_text` 一致） |
| `previous_response_id` 续问 | **200**，响应回填 `previous_response_id`，文本 `收到`——**说明上下文真的带过去了**（问的是"我刚才让你说的是哪两个字"） |
| `previous_response_id` 指向 `store:false` 的响应 | **400** `invalid_request_error`：`previous_response_id "resp_…" 不存在`（不静默丢上下文，符合 §6.4 的设计决定） |
| `max_output_tokens=16` 时 | `finish=length` / `status=incomplete` + `incomplete_details.reason=max_output_tokens`——上游推理段先吃满预算，属正确透传（首轮 v1.24 的 `usage{35,64,99}` 就是这种情形） |

**诚实边界**：`output_tokens_details.reasoning_tokens` 恒为 **0**——上游 `usage` 里没有 reasoning 计数，
我们不臆造；`reasoning_text` 增量本身是真实发出的（36 片），只是"计费口径"无法对上。

**仍未验证**：真实 OpenAI SDK 客户端（`openai` npm/pip 的 `responses.create`）直连；`previous_response_id` 跨进程重启（当前由 SQLite 保证，但未做重启后实测）。

> 流式 `function_call` 增量已于 2026-12-09 补齐并实测（TC-RSP-12，事件序见 §5.6.1 末表）。

### 6.5 错误体双格式

`errors.go` 按 `wantsJSON` + 路由族输出：
- OpenAI 族：`{"error":{"message","type","code"}}`
- Anthropic 族：`{"type":"error","error":{"type","message"}}`
上游错误经 `decodeUpstreamError` 解析后原样映射（保留 upstream request id 便于排障）。

---

## 7. 模型目录（model 包）

```go
type Model struct {
    ID string  // canonical，如 "GLM-5.3"
    DisplayName string
    ContextWindow, MaxInputTokens, MaxOutputTokens int
    OwnedBy string
    Aliases []string // 用户自定义别名
}
```

- **发现**：`Catalog.Refresh` 并发拉取 5.1 两个目录端点 → `extractRawModels` + `extractDiscoveredModels` → merge（`merge model catalog responses`）→ `SetSupportedModels` 全量落库（含 `__all__` 汇总行：`INSERT INTO supported_models(model_id, model_json) VALUES ('__all__', ?)`）；
- **解析**：请求中的 model 先查别名表（`normalizeKey` 大小写不敏感），再 `canonicalFor` 映射为上游 ID；未知模型 → `unknown model` 错误；
- **兜底**：目录拉取失败时使用编译期内置列表（GLM-5.2/GLM-5.3/gpt-5.6-terra/sol/luna…），`/v1/models` 始终可用；
- 控制台"同步模型"按钮 → `POST /console/api/models/refresh` → 响应含新增数量。

### 7.1 已落地实现（2026-12-09）

文件 `src/internal/model/{catalog.go,builtin.go}` + `src/internal/store/models.go`，**model 10 用例 / 覆盖率 93.6%**，`GET /v1/models` 已在真实二进制上实测。

| 主题 | 决定 | 理由 |
|---|---|---|
| 目录来源 | 启动时从 `supported_models` 恢复；库空则用编译期兜底 4 条 | 客户端启动第一件事就是探测模型，此时可能未授权/断网；空列表会被判定"网关不可用" |
| 兜底内容 | `GLM-5.3-TokenPlan`、`DeepSeek-V4.1-Flash-1017-TokenPlan`、`Qwen3.8-27B-TokenPlan`、`TeleXing4.0-29B-A4B`（逆向实测的 canonical ID 原样） | 与 Windows 版目录一致（TC-MDL-01） |
| 窗口/上限数值 | 上游未同步时**省略**（`omitempty`），不写 0 也不猜 | 错误的 `context_window` 会让客户端提前截断上下文，比缺失更糟 |
| 存储形态 | `supported_models.model_json` 存**上游原始条目 JSON**，只把 `model_id` 当键 | 上游字段随版本增删（`api_capabilities`/`modalities`…），拆列意味着每次变更都要迁移 |
| 全量替换 | `Sync` 单事务删旧写新，并写 `__all__` 汇总行（值为 ID 数组） | 残留已下架模型会让客户端拿到上游 404，比缺模型更难排查 |
| 空目录 | 拒绝同步并保留现有目录 | 上游抖动返回空 `data` 时不能把客户端打成"无模型" |
| 别名 | 键统一 `lower(trim)`；目标必须在目录内；先落库后改内存 | 死链别名（指向已下架模型）会让错误延后到上游，难以定位 |
| 解析顺序 | 别名 → canonical；都不中返回 `unknown model` | 与上游错误文本兼容（TC-MDL-04）；未知模型不"原样透传" |
| 坏数据 | 单条坏 JSON 跳过并 `Warn`；全部坏才报错 | 一条脏数据不该让整个目录不可用 |

**`GET /v1/models` 响应形状**（对齐 OpenAI + 本项目扩展）：

```json
{"object":"list","data":[{"id":"GLM-5.3-TokenPlan","object":"model","created":1765000000,
  "owned_by":"codefree","display_name":"GLM-5.3-TokenPlan",
  "context_window":200000,"max_input_tokens":180000,"max_output_tokens":8192,
  "capabilities":{"image":false,"reasoning":true,"tools":true},"aliases":["glm"]}]}
```

**网关鉴权**（§6.1 的落地点）在 `internal/api/models.go`：配置 `api_key` 后 `/v1/*` 要求 `Authorization: Bearer` 或 `x-api-key`，用 `subtle.ConstantTimeCompare` 比较；失败返回 401 与 `{"error":{"message":…,"code":"invalid_api_key"}}`。未配置时放行（本机单用户模式，启动横幅已警告）。

**鉴权覆盖面（有意为之，勿"顺手补上"）**：`requireGatewayAuth` 只挂在 7 个 `/v1/*` 路由处理器上（models、chat/completions、messages、messages/count_tokens、responses 的 POST/GET/DELETE）；`/healthz`、`/console/` 静态资源、`/console/api/*`（含别名写入）、`/auth/codefree/*` **不校验密钥**；`/setup.sh`、`/setup.ps1` 另按 Host 只放行本机来源（监听已强制回环，Host 校验仍作为第二道防线，见 `setup_http.go`）。原因：控制台是内嵌的本机调试界面、页面请求不带 `Authorization`，给它加校验等于把入口锁死；上游登录端点则必须能在"还没有密钥"时先联通。代价是：**开了 `api_key` 也不等于可以安全暴露 `/console`**——远程使用请走 SSH 隧道或自建反向代理认证。这条现状由 `TestConsoleStaysOpenWithGatewayAuth` 固定（TC-AUT-04）。

**未落地**：`/v1/models` 的每小时自动刷新与手动刷新端点（要等 auth + upstream，M1/M3）；`api_capabilities.anthropic_messages` 目前原样留在 `Raw` 里未解析（§6.3 转换层需要时再取）。

**v1.3 实测目录结构**（2026-12-09 live `/v1/models`）：canonical ID 带后缀，实现时以**上游 ID 原样透传**为准，示例：

```
GLM-5.3-TokenPlan / DeepSeek-V4.1-Flash-1017-TokenPlan /
Qwen3.8-27B-TokenPlan / TeleXing4.0-29B-A4B
每个条目含：capabilities{image,reasoning,tools}、context_window、
max_input_tokens、max_output_tokens、input/output_modalities、owned_by:"codefree"、
api_capabilities.anthropic_messages{ system_prompt_update:"in-history",
tool_update:"addition-only" }   ← Anthropic 能力元数据，§6.3 转换层需读取
```

---

## 8. 控制台与 setup.sh（console/setup 包）

### 8.1 内嵌控制台

`src/web/console-src/`（React 19 + TypeScript + Vite + Ant Design 6 + `i18next`）构建产物落盘到 `src/web/console/dist/`，由 `go:embed all:dist` 嵌入二进制，`serveConsoleAsset` 内存输出并设置 `Cache-Control`、`Cross-Origin-Resource-Policy`。页面视图：

- **概览/健康**：auth_mode、auth_status、Access token 过期时间（`authExpiry`）、"授权 60 秒后自动导入"等待态；
- **模型**：表格（context/max input/max output tokens，humanize 格式化）、手动"同步模型"（`modelSyncChip` 显示时间）；
- **试聊**：模型下拉 + max_tokens 输入，直接调本机 `/v1/chat/completions` 与 `/v1/responses` 渲染流式回复（含 `response.reasoning_text.delta` 展示）；
- **用量/历史**：model-usage 聚合表、request-history、responses 列表（可删除）；
- **别名**：`/console/api/aliases` GET/PUT；
- **接入管理**：按当前平台检测展示一键命令——macOS/Linux `curl -fsSL http://127.0.0.1:7864/setup.sh   bash`；Windows `irm http://127.0.0.1:7864/setup.ps1   iex`（或 `powershell -ExecutionPolicy Bypass -c "irm ...   iex"`）。

### 8.2 /setup.sh + /setup.ps1 规格（依据在线抓取的完整脚本，§17 证据链）

**双平台脚本一对一映射**：`/setup.sh`（POSIX shell + python3）与 `/setup.ps1`（PowerShell 5.1+）提供**完全相同的动作集与状态机**，仅宿主语法不同。原版二进制内已同时内嵌两者（`.rdata` 中可见 `setup.ps1` 字样），本实现照此提供。

| 能力 | `/setup.sh` | `/setup.ps1` |
|---|---|---|
| 终端交互菜单 / 非交互动作 | `CODEFREE2API_ACTION={1..5,9,0}` | `-Action {1..5,9,0}` |
| 健康探测 + 读 `gateway_auth_required` | `curl` + `python3` 解析 JSON | `Invoke-RestMethod`（无需 python） |
| 目标客户端配置文件 | Codex `~/.codex/config.toml` + 模型目录 JSON；Claude Code `~/.codefree2api/claude-code.env` + `~/.local/bin/claude-codefree`；OmO `~/.omo/agent/models.json` + shell rc 占位 key | 同名文件，路径改用 `%USERPROFILE%\.codex\config.toml`、`%USERPROFILE%\.codefree2api\claude-code.env`、`%USERPROFILE%\.omo\agent\models.json` |
| 备份清单与恢复 | 清单 `.tsv` + 指针文件 `active-manifest`（存清单路径）+ `os.replace` 原子替换 | 清单 `.tsv` + 指针文件 + `Move-Item -Force`（先写临时文件再替换） |
| 守护进程重启 | `launchctl`（macOS） | `schtasks` / 直接重启托盘进程 |
| 恢复安装前状态 | `ACTION=9` | `-Action 9` |

`/setup.sh` 是一个 **400+ 行的交互式安装器**（非简单配置打印），要求 `curl` + `python3 ≥ 3.11`，`umask 077`，全部写操作走临时文件 + `os.replace` 原子替换。本实现（两平台）必须等价实现：

**运行模式**：终端交互菜单（默认动作 `4=同时配置三者`），非交互场景用 `CODEFREE2API_ACTION={1..5,9,0}` 指定；`9=恢复安装前配置`。

**环境变量**：`CODEFREE2API_URL`（默认 `http://127.0.0.1:7864`）、`CODEFREE2API_API_KEY` / `GATEWAY_API_KEY`（网关鉴权 key）、`CODEFREE2API_STATE_DIR`（默认 `~/.codefree2api`）、`CODEFREE2API_MODEL`（预设模型，跳过选择）。

**流程**：

```
1) load_gateway：
   curl $ORIGIN/healthz（接受 200 503）→ 读 gateway_auth_required；
   为 true 且无 API_KEY → 交互式安全读入（无回显）
   API_KEY 空则置 "not-required"（网关默认无鉴权）
   curl -H "Authorization: Bearer $API_KEY" $ORIGIN/v1/models
   → 401/403：网关 API key 无效；非 200：中文排障提示
   → 提取 model-ids.txt（data[].id），空则失败

2) choose_model：交互编号选择 / CODEFREE2API_MODEL 校验后直用 /
   非交互取第一个

3) 备份清单机制（关键设计）：
   $STATE_DIR/backups/install-<ts>-<pid>.tsv
   + 指针文件 $STATE_DIR/active-manifest（内容是清单路径，0600）
   record_original：写过的每个目标文件（existed/absent + 备份路径，
     同一目标只记一次，awk 去重）
   restore（动作 9）：按清单恢复 existed（cp -p 备份回去）或删除 absent，
     然后删除指针文件；清单本身保留便于追查
   （早期版本用 `ln -sfn` 建符号链接，实测在 Windows/MSYS 上会被模拟成
    "复制目标文件"，指针变成空文件从而丢失清单——改为普通文件后三平台一致）

4) configure_codex：
   a) 生成 ~/.codex/codefree2api-models.json：
      完整 Codex 模型目录条目（slug/display_name/context_window/
      input_modalities/supported_reasoning_levels[low,medium,high]/
      truncation_policy/truncation limit=min(max_output,10000)/
      supports_parallel_tool_calls/multi_agent_version="v2"/
      minimal_client_version="0.144.0"/comp_hash="3000" 等 30+ 字段）
   b) config.toml 合并（python3 + tomllib 校验）：
      剥离受管根键（model/model_provider/model_catalog_json）与
      [model_providers.codefree2api*] 旧节 → 追加新 provider 节
      （name="CodeFree2API"、base_url=$ORIGIN/v1、wire_api="responses"、
       experimental_bearer_token=$API_KEY）
   c) restart_codex_daemon：kill app-server daemon（SIGTERM → 0.5s →
      SIGKILL，含 pkill -f "codex app-server" 兜底）——旧进程内存里
      持有过期目录，必须重启
   d) verify_codex_catalog：codex debug models 输出比对 model-ids.txt，
      缺模型 → 中文 warn（提示退出会话重启）

5) configure_claude：
   写 ~/.codefree2api/claude-code.env（0600）：
     unset ANTHROPIC_API_KEY
     export ANTHROPIC_BASE_URL/AUTH_TOKEN/MODEL/DEFAULT_{OPUS,SONNET,HAIKU}_MODEL
     export ANTHROPIC_SMALL_FAST_MODEL、CLAUDE_CODE_SUBAGENT_MODEL
     export CLAUDE_CODE_MAX_CONTEXT_TOKENS=$context_window
     export CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT=1
     export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
     export DISABLE_TELEMETRY=1、DISABLE_ERROR_REPORTING=1
   写启动器 ~/.local/bin/claude-codefree（755）：bash 包装，
   set -a + . env 文件 + exec ${CLAUDE_BIN:-claude} "$@"
   （CLAUDE_BIN 覆盖点：菜单"手动配置"里 Codex/Claude Code/OmO/
    OpenAI SDK/cURL 五个 Tab 的展示由 app.js renderIntegration 生成）

6) configure_omo：
   ~/.omo/agent/models.json：providers.openai{baseUrl=$ORIGIN/v1,
   api="openai-completions", whitelist, models[]}
   + .bashrc/.zshrc 追加占位 export OPENAI_API_KEY=<placeholder>
     （带 marker 注释防重复）
   + verify：omo auth check --provider openai、
     timeout 60 omo --print --provider openai --model $m --no-tools
     "reply pong"
```

**网关侧鉴权注意**（§6.1 `gateway_auth_required`）：客户端脚本始终带 `Authorization: Bearer`；网关默认不校验（值为 not-required 也放行）。本实现（两平台）：`/healthz` 必须输出 `gateway_auth_required`，开启鉴权时对 `/v1/*` 校验 Bearer（console 页面例外或同校验，抓包定稿），关闭时透传不校验。

### 8.3 /setup.sh 与 /setup.ps1 服务端接入：实现清单与联调证据（2026-12-10，T-M3-03 + T-M3-05）

脚本逻辑本身由宿主 shell 执行（`launchctl`/`schtasks`/daemon 重启都必须在目标机上跑），所以 Go 侧不重写脚本，只负责**原样内嵌 + 按实际监听端口改写默认 origin + 只对本机暴露**。这样"下载即用"的命令（`curl -fsSL http://127.0.0.1:7864/setup.sh | bash`、`irm http://127.0.0.1:7864/setup.ps1 | iex`）在非默认端口下也不会指错地址。

两个脚本的平台分工：`setup.sh` 面向 POSIX（macOS/Linux），`setup.ps1` 面向 Windows；它们的**文件布局故意不同**（`.ps1` 启动器、`.cmd` 包装器、`$env:NAME` 环境文件），但动作集、备份/恢复语义、生成配置的字段必须一致——由 `tests/setup/parity.py` 对拍断言。

**实现清单**

| 组件 | 位置 | 职责 | 状态 |
|---|---|---|---|
| setup 包 | `src/internal/setup/setup.go` | `go:embed` 两份脚本；`Script(name)` 原样返回；`Render(name, origin)` 只替换 `DEFAULT_ORIGIN` 一行；`Names()` 供测试遍历 | ✅ 已实现 |
| 内嵌资产 | `src/internal/setup/assets/setup.sh`（26,372 B）、`setup.ps1`（30,901 B，UTF-8 **含 BOM**） | 与 `docs/assets/baseline/` 逐字节相同，由测试守护（基线是唯一真相，避免两份脚本漂移）；来源与修补记录见 `docs/assets/baseline/README.md` | ✅ 已实现 |
| HTTP 端点 | `src/internal/api/setup_http.go` | `GET /setup.sh`、`GET /setup.ps1`；Host 白名单；`Content-Disposition: attachment`、`Cache-Control: no-store`、`X-Content-Type-Options: nosniff` | ✅ 已实现 |
| 路由注册 | `src/internal/api/server.go` | 两条路由挂到主 mux（与 console、/v1/* 同端口） | ✅ 已实现 |
| 崩溃兜底 | `src/internal/api/middleware.go`（`withRecover`，见 §5.6.2） | 端点 panic 不影响进程；已写响应头则不再追加 500 体 | ✅ 已实现 |
| Go 单元/端点测试 | `setup_test.go`、`setup_http_test.go`（12 条） | 资产完整性、基线一致性、origin 改写、Host 拒绝、方法限制 | ✅ 通过 |
| 脚本功能测试（sh） | `tests/setup/run.sh` + `tests/setup/mock_gateway.py` | 隔离 HOME 内跑真实 `setup.sh`，覆盖备份/恢复/幂等/错误分支/鉴权/客户端缺席 | ✅ 75 条（71 通过、4 跳过） |
| 脚本功能测试（ps1） | `tests/setup/run.ps1` | 隔离 `USERPROFILE`/`HOME`/`CODEFREE2API_PROFILE`，用 `powershell.exe -File` 跑真实 `setup.ps1`，另含 BOM 与可解析性自检 | ✅ 80/80 通过 |
| 两脚本对拍 | `tests/setup/parity.py` | 双胞胎 HOME 各跑一个脚本，归一化后比较 TOML/JSON/env/清单语义与恢复结果 | ✅ 31/31 通过 |

**端点行为**

| 场景 | 期望 | 证据 | 状态 |
|---|---|---|---|
| `Host: 127.0.0.1:<port>` | 200，`text/x-shellscript; charset=utf-8`，附件下载，脚本内 `DEFAULT_ORIGIN` 改为该端口 | 单元 + 真实二进制 curl（27,677 B） | ✅ 已验证 |
| `Host: localhost` / `[::1]` | 放行 | 单元测试 | ✅ 已验证 |
| 配置了非通配监听地址（如 `192.168.1.5:7864`） | 该 Host 放行 | 单元测试 | ✅ 已验证 |
| 通配监听（`0.0.0.0`/`::`）+ 外来 Host | 403 `setup_host_rejected`，不返回脚本正文，提示端口 | 单元测试 + 真实二进制 curl（403） | ✅ 已验证 |
| 非 GET 方法 | 405 | 单元测试 | ✅ 已验证 |

只放行回环/自身监听地址的理由：脚本里带网关地址与鉴权模式提示，把它暴露给任意 Host 头等于把内网信息泄露给 DNS rebinding 页面；真需要跨机取脚本时用户可显式配置监听地址。

**脚本功能测试（`tests/setup/run.sh`，隔离 HOME，不触碰开发机配置）**

| 组 | 覆盖内容 | 结果 |
|---|---|---|
| A 全新安装（动作 4） | config.toml 根键/provider 节/`wire_api="responses"`/模型目录引用、模型目录 30+ 字段（所选模型置顶、`truncation_policy.limit===max_output`）、claude env 全部导出、启动器经 `CLAUDE_BIN` 覆盖后注入模型、OmO `baseUrl`/白名单/能力、rc 占位 key 一次、清单 5 条全 `absent` | ✅ 通过 |
| B 幂等（同 HOME 再跑） | rc marker 仍 1 处、provider 节不重复、清单不新增、指针未换目标 | ✅ 通过 |
| C 备份→恢复（动作 1 → 动作 9） | 用户原有 `config.toml`/其它 provider 节/根键保留、备份副本逐字节一致、恢复后逐字节回滚、安装时新建的模型目录被删除、未涉及文件不被改动、指针清除而清单保留、无清单时恢复报错 | ✅ 通过 |
| D 错误分支 | 未知模型、网关不可达（均中文提示且不落半成品）、动作 0、无效动作 | ✅ 通过 |
| E 信息展示（动作 5） | 网关/模型列表/目录校验结果 | ✅ 通过 |
| F 网关鉴权 | 需鉴权未给 key → 失败并提示；正确 key → provider 与 env 均写入；错误 key → 拒绝并提示 | ✅ 通过 |
| G 客户端缺席 | `PATH` 里没有 `codex`/`claude`/`omo` 时仍以 0 退出，Codex/Claude/OmO 三类配置全部写入（回归"裸 `return` 被 `set -e` 当成失败"的缺陷） | ✅ 通过 |

合计 75 条断言：**71 通过、0 失败、4 跳过**。跳过的是 `0600`/`0755` 权限断言——Windows 不实现 POSIX 权限位（MSYS 一律回报 644），脚本里的 `umask 077` + `chmod` 需在 macOS/Linux 上复核，属未验证项。

**`setup.ps1` 功能测试（`tests/setup/run.ps1`，隔离 HOME，不触碰开发机配置）**

| 组 | 覆盖内容 | 结果 |
|---|---|---|
| A 全新安装（`-Action 4`） | `config.toml`（`model`/`model_provider`/`base_url`/`wire_api`/占位 token）、provider 段只写一次、模型目录（2 条、所选置顶 `priority=1`、`context_window`、按能力给 `input_modalities` 的 `image`）、`claude-code.env.ps1`（base/token/model/上下线上限/遥测开关）、`.ps1` 启动器（`CLAUDE_BIN` 覆盖点）与 `.cmd` 包装器、OmO `models.json`（`baseUrl`/`api`/白名单）、`profile.ps1` 占位 key、清单 6 条全 `absent`、中文提示 | ✅ 通过（35） |
| B 幂等（同 HOME 再跑） | profile marker 1 处、provider 段不重复、清单不新增、指针不换目标、目录不累积 | ✅ 通过（6） |
| C 备份→恢复（1 → 9） | 用户 `[profiles.work]` 与根键保留、旧 `model` 被替换、备份逐字节一致、恢复后逐字节回滚（含 `profile.ps1` 占位 key 撤除）、安装新增文件被删、指针清除而清单保留 | ✅ 通过（14） |
| D 错误分支 | 未知模型 / 网关不可达 / 无效动作均非 0 且有中文提示；`-Action 0` 不写文件 | ✅ 通过（9） |
| E 信息展示（`-Action 5`） | 网关、鉴权状态、模型列表；只读动作不写配置 | ✅ 通过（5） |
| F 网关鉴权 | 未给 key 失败并提示、正确 key 写入 `experimental_bearer_token` 与 `ANTHROPIC_AUTH_TOKEN`、错误 key 被拒 | ✅ 通过（7） |
| G 自检 | 不残留临时目录、脚本带 UTF-8 BOM、支持 `-Action`、可被 PowerShell 5.1 解析 | ✅ 通过（4） |

合计 **80 条断言全部通过**（无跳过）。

**两脚本等价性对拍（`tests/setup/parity.py`）**

| 维度 | 断言内容 | 结果 |
|---|---|---|
| A 安装 | 两个 HOME 均退出码 0（且 PATH 里没有客户端） | ✅ |
| B Codex 配置语义 | TOML 解析后根键/provider 表一致、`wire_api="responses"`、`base_url=<origin>/v1`、用户自定义表与根键保留 | ✅ |
| C 模型目录 | JSON 逐字段相等、条目数、所选置顶与 `priority=1` | ✅ |
| D OmO 配置 | `models.json` 完全相等、`baseUrl`、白名单 | ✅ |
| E Claude 环境 | `export K=V` 与 `$env:K = 'V'` 归一后键集合与值一致、上下文上限透传 | ✅ |
| F 备份清单 | 三列 TSV、共同目标（codex/omo）`existed/absent` 一致、`existed` 的备份逐字节等于安装前 | ✅ |
| G 恢复 | 两边 `-Action 9` 后除 `backups/` 外逐字节回到安装前状态 | ✅ |
| H 失败分支 | 未知模型两边都非 0、都提示"模型不在网关目录中"、都不覆盖用户配置 | ✅ |

合计 **31 条断言全部通过**。对拍比较的是**语义**而非字节：`setup.ps1` 的目标文件名不同（`claude-code.env.ps1`、`claude-codefree.ps1` + `.cmd`、`active-manifest.txt`），这是平台要求，不是缺陷。

**本轮修掉的安装器缺陷**

两个基线脚本是"能跑就行"的手写脚本，接入测试后暴露的问题（都已修在 baseline 与内嵌副本两份同字节文件上，修补记录见 `docs/assets/baseline/README.md`）：

| # | 脚本 | 缺陷 | 后果 | 守它的用例 |
|---|---|---|---|---|
| 1 | sh | `verify_codex_catalog` 用裸 `return` | 返回值是 `command -v codex` 的 1，`set -e` 下静默中断：Codex 配好了，Claude/OmO 整段跳过 | `run.sh` G、`parity` A |
| 2 | sh | 恢复只回滚清单文件 | rc 里残留占位 `OPENAI_API_KEY`，会盖掉用户真实 key | `run.sh` C |
| 3 | ps1 | `$entries.Add([ordered]@{ … }` 少一个 `)` | 整个脚本 parse 失败，`/setup.ps1` 一次都跑不起来 | `run.ps1` G4 |
| 4 | ps1 | 存成 UTF-8 **无 BOM** | PowerShell 5.1 按 ANSI/GBK 解码：中文乱码并连带引号错配产生语法错误 | `run.ps1` G2 |
| 5 | ps1 | `Set-StrictMode -Version Latest` 下直接读可选字段 | 网关少返回 `capabilities.image` 即抛 `PropertyNotFoundStrict`，装不完 | `run.ps1` A14–A16 |
| 6 | ps1 | 文档写 `-Action`，脚本只读环境变量 | 按文档执行等于空跑 | `run.ps1` G3 |
| 7 | ps1 | 用 `[Environment]::UserInteractive` 判断交互 | 重定向 stdin 时仍为 `true`，自动化场景会去读标准输入 | `run.ps1` 全组 |
| 8 | ps1 | `Get-Content` 读无 BOM 的 UTF-8 `config.toml` | 中文注释乱码且吞掉换行 → "删旧 `model`" 失效，合并出重复 `model` | `parity` B、`run.ps1` C4 |
| 9 | ps1 | `Add-Content -Encoding UTF8` | PowerShell 5.1 会写 BOM，追加到 rc 等于在文件中间插入 BOM | `run.ps1` A29/B2、`parity` E |

**真实二进制串通（serve → fetch → run）**：以 `-listen-addr 127.0.0.1:17972` 启动本实现，`curl /setup.sh` 得到 26,175 B 脚本（当时版本；当前 27,677 B）且 `DEFAULT_ORIGIN='http://127.0.0.1:17972'`；执行该脚本 `ACTION=5` 列出网关实际 4 个内置模型，`ACTION=1` 写出 `base_url="http://127.0.0.1:17972/v1"`、`wire_api="responses"`、`experimental_bearer_token="not-required"` 的 config.toml，模型目录含 4 条且所选模型置顶 —— 证明"网关端口 → 脚本 origin → 生成配置"整链闭合。

**平台注意**

| 项 | 说明 | 状态 |
|---|---|---|
| `setup.sh` 目标平台 | 仅 POSIX（macOS/Linux）；Windows 走 `/setup.ps1`，不为 sh 做 Windows 兼容承诺 | 设计如此 |
| Python 片段可移植性 | 脚本内联 python 不再直接调用 Unix-only 的 `os.fchmod`，改为 `harden()` 包装（无 `fchmod` 则跳过，POSIX 侧 `umask 077` 已足）；`finally` 清理吞掉 `OSError`，避免清理失败盖住真实错误 | ✅ 已修正 |
| 清单指针 | 指针由符号链接改为普通文件（见 §8.2 第 3 步说明）；`ln -s` 在 Windows 上被模拟成复制会丢指针 | ✅ 已修正 |
| 权限位验证 | `0600`/`0755` 只在 POSIX 有效，Windows 断言跳过 | ⏸ 待 macOS/Linux 验证 |
| `setup.ps1` 全动作集 | 动作 1/2/3/4/5/9/0 全部实测（`run.ps1` 80 条），并与 sh 侧对拍 31 条；两脚本文件布局差异属平台要求 | ✅ 已验证 |
| `setup.ps1` 真机客户端 | 在真机 Windows 上用真实 Codex/Claude Code/OmO 跑一遍（替身只覆盖调用契约） | ⚠ 未验证 |
| 真实客户端联动 | 用 `codex`/`claude`/`omo` 替身覆盖调用契约；真实 daemon 重启、`omo auth check` 未在真机验证 | ⚠ 未验证 |

---

## 9. 桌面集成（形态 B：Windows 托盘 + macOS 菜单栏）

形态 A（纯服务）与形态 B（桌面端）共用同一份业务代码；差别只有"有没有 GUI 事件循环"。
因此这一层的设计目标不是功能多，而是**业务代码对 GUI 零感知、GUI 失败不影响服务**。

### 9.1 分层与构建标签（已落地）

| 层 | 文件 | 构建约束 | 职责 |
| --- | --- | --- | --- |
| 菜单模型 | `src/internal/desktop/menu.go` | 无（任何平台可编译） | 菜单项顺序/禁用/勾选、launchd plist、`schtasks` 参数、XML 与引号转义 |
| 接口与装配 | `src/internal/desktopapp/desktop.go` | 无 | `desktopShell` 接口、`desktopConfig`、控制台地址推导、`-print-autostart` / `-apply-autostart` |
| Windows 实现 | `src/internal/desktopapp/desktop_windows.go`、`desktop_win_ffi_windows.go`、`desktop_win_menu_windows.go` | `desktop && windows` | Win32 隐藏窗口、消息循环、`Shell_NotifyIconW` 托盘、`PerMonitorV2` DPI 适配、`uxtheme` 深色弹出菜单、16×16 菜单图标绘制与事件分发 |
| 降级实现 | `src/internal/desktopapp/desktop_stub.go` | `!(desktop && windows)` | 空实现：`Enabled()==false`，`Run` 立即返回 |

```go
// desktop.go —— 两平台共享的契约（实际代码，非示意）
type desktopShell interface {
    Enabled() bool                       // 本构建是否真的带 GUI
    Run(ctx context.Context, quit func()) // 阻塞到 ctx 结束或用户点"退出"
    SetAuthStatus(status string)
    SetAutostart(on bool)
}
```

三条设计取舍（都有对应测试或实测）：

1. **菜单是数据，不是控件**。`desktop.BuildMenu` 返回 `[]Item`，Win32 只是把它翻译成 `AppendMenu`。
   于是"顺序、置灰、勾选、状态文案"可以在任何平台单测（`menu_test.go` 5 例），
   不需要 Windows 桌面或 macOS 主机。
2. **构建标签是唯一开关**。用户/CI 不加 `-tags desktop` 就得到形态 A，代码路径里没有第二套判断；
   `desktop_stub.go` 的约束是 `!(desktop && windows)`——macOS 即使加了标签也落回 stub。
   这样"哪些平台真的有 GUI"在编译期就确定，不会出现运行到一半才发现没实现。
3. **GUI 起不来不能拖垮服务**。窗口注册、图标添加失败只打一行警告并返回，进程继续以形态 A 服务；
   退出走独立 channel（`quit`），与信号处理分开，日志能区分"用户点退出"与"收到 SIGTERM"。

### 9.2 Windows 托盘（`desktop_windows.go` / `desktop_win_ffi_windows.go` / `desktop_win_menu_windows.go`）

不引第三方托盘库，直接用 `syscall.NewLazyDLL` 调 `user32`/`shell32`：

```
RegisterClassExW + CreateWindowExW（0 尺寸、从不显示的宿主窗口）
  → Shell_NotifyIconW(NIM_ADD, NIF_MESSAGE|NIF_ICON|NIF_TIP)
  → GetMessageW/TranslateMessage/DispatchMessageW 循环
  → 托盘回调（WM_APP+1）：
       右键 → CreatePopupMenu + AppendMenu(BuildMenu...) + TrackPopupMenu(TPM_RETURNCMD)
       双击 → ShellExecuteW("open", 控制台地址)
  → WM_COMMAND → 打开控制台 / 打开数据目录 / 打开日志 / 切换自启 / 退出
```

必须守住的 Win32 细节（写错就表现为"菜单不消失""点托盘没反应""进程闪退"）：

| 细节 | 原因 |
| --- | --- |
| `runtime.LockOSThread` 后再建窗口 | 窗口过程必须在创建窗口的线程上被调用；Go 调度器会把 goroutine 搬走 |
| 结构体字段顺序/对齐严格照抄 | `NOTIFYICONDATAW` 976 字节（x64），`cbSize` 用 `unsafe.Sizeof` 填，否则 `Shell_NotifyIcon` 返回失败 |
| 弹菜单前 `SetForegroundWindow` | 不置前时点击菜单外部菜单不会消失（Win32 经典坑） |
| `TrackPopupMenu` 用 `TPM_RETURNCMD` | 让 `WM_COMMAND` 走返回值而不是消息队列，分发逻辑更直白 |
| `WM_CLOSE` → `DestroyWindow` → `WM_DESTROY` → `PostQuitMessage` | 跨线程不能直接 `DestroyWindow`，所以 ctx 结束时是 `PostMessage(WM_CLOSE)` |
| 收到 `TaskbarCreated` 广播要重新 `NIM_ADD` | 图标是 Shell 侧的登记项，`explorer.exe` 重启或任务栏重建后登记全丢（v1.26 补，见下） |

**v1.26 补「任务栏重建后图标自己回来」**：`explorer.exe` 重启（任务管理器结束进程再启动、系统更新、会话解锁）之后，通知区域里所有第三方图标都会消失，因为它们只是 Shell 侧的登记项，不在进程里。Win32 对此的正解是监听系统注册消息 `RegisterWindowMessageW("TaskbarCreated")`——Explorer 重建任务栏时会向所有顶层窗口广播，收到后重新 `Shell_NotifyIconW(NIM_ADD)` 即可。修复前本实现没有订阅这条消息（`grep TaskbarCreated` 为空），所以图标一旦消失只能重启程序。

实现要点三条：① 注册消息编号是**运行期分配**的（`0xC000–0xFFFF` 区段），必须 `RegisterWindowMessageW` 现取，不能写死常量，因此它只能放在 `switch` 之前用 `if` 比对（`case` 只吃编译期常量）；② 重加之前先 `NIM_DELETE`，因为同一个 `hWnd+uID` 重复 `NIM_ADD` 会失败，而删一条不存在的登记只是返回失败、无害；③ 失败一律静默——图标不显示是体验问题，不值得在窗口过程里弹错或让托盘线程崩掉。两条新单测（`-tags desktop`）：`TestResolveTaskbarCreatedMessage_TC_WIN_01` 断言编号非零、落在注册消息区段、重复调用不漂移（拿到 0 就等于这条修复是死代码），`TestReAddIcon_NoWindowIsNoop_TC_WIN_01` 断言窗口未建时是空操作。**边界**：本用例证明不了"Explorer 真的重启后图标回来了"，那要真去结束 `explorer.exe`——留给 §9.6 的人工清单。

**哪个制品带托盘，必须分清（v1.26 踩过的坑）**：`dist/bin/windows-amd64/codefree2api-server.exe` 是四平台矩阵构建的**形态 A** 制品，**不带** `-tags desktop`，`newDesktop` 落到 `desktop_stub.go`，只起 HTTP 服务、永远没有图标；带托盘的是 `make win-package` 产出的 `dist/staging/win-package-amd64/codefree2api-server.exe`（`-tags desktop` + `-H windowsgui`，PE `Subsystem==2`）。2026-12-12 在真机上就因为这个跑了半天"没有托盘图标"——程序没错，是拿错了二进制。要机器判定托盘在不在，看三处任一即可：日志里有 `{"msg":"桌面端已启动"}`、进程有窗口类 `CodeFree2APITray`（`EnumWindows` + `GetWindowThreadProcessId` 按 PID 过滤）、注册表 `HKCU\Control Panel\NotifyIconSettings` 下有 `ExecutablePath` 指向该 exe 且 `IsPromoted=1`。

菜单内容（`internal/desktop.BuildMenu`，固定顺序）：
`打开页面` / `打开数据目录` / `打开日志` / `系统设置…` / `—` / `授权状态：<status>`（置灰） / `版本：<ver>`（置灰） / `开机自动启动`（勾选） / `—` / `退出`。

> **v1.34 补：菜单图标与文案**。用户反馈菜单里「打开控制台 (http://127.0.0.1:7864/console/)」把地址
> 拼在标题上、且各项都没有图标。改法：① 菜单文案只留动作名——地址在控制台页与
> `-print-console-url` 输出里都能查到，菜单是给人点的地方，不是排障输出；② 每个菜单项带
> `Item.Symbol`（平台无关标识），macOS 侧用 SF Symbol（`globe`/`folder`/`doc.text`/
> `person.crop.circle`/`power`/`xmark.circle`）经 `imageWithSystemSymbolName:` 设成模板图，
> 跟随深浅色与强调色；系统符号不可用（macOS 10.15 及更早）时**静默不画图标**，不影响启动。
> `Item.Symbol` 为空串即无图标，`menu_test.go` 锁住"文案不含 `://`、每项都有 symbol"。
> 自检的逐项比对新增「图标有无」读回（`cf_macos_menu_has_image`），8 项条数不变。
> **诚实边界**：Windows 托盘用 Win32 原生菜单，没有图标位（要位图资源），本轮只改 macOS；
> 图标观感仍需人眼验收。

**v1.21 补「打开日志」与原版托盘对齐**：原版菜单是 `状态行 / 打开控制台 / 打开日志 / 退出`，我们此前只有"打开数据目录"（还要用户自己在资源管理器里找日志文件）。现在这一项**直接打开日志文件本身**（`ShellExecuteW("open", cfg.LogFile)`），因为用户点它的目的是"看日志内容"，不是"找文件在哪"；未配置日志文件（只输出到终端）时该项**置灰**而非隐藏——点了弹"文件不存在"的系统错误框比看得见点不动更糟。菜单从 7 项变 8 项，`menu_test.go` 锁顺序与置灰、`desktop_selftest` 的 HMENU 读回自动跟着变（它按模型逐项比对，不写死项数）、`TestDispatchOpenActions_SendExactTargets` 逐字断言送出的三个目标。

**图标不是外部文件**：`scripts/build/gen-icons.py` 画出 `tray.ico`（16/24/32/48），
托盘版沿用主图标的品牌渐变（`#72B2FF → #2868F6`），只在相同双箭头几何上加粗杆和箭尖，
16px 下仍保留完整轮廓，也不会被认成另一个程序；
`src/internal/desktop/icons.go` 用 `//go:embed` 把字节打进二进制，
`desktop_windows.go` 的 `iconHandle()` 落到 `<数据目录>/tray.ico` 后用
`LoadImageW(..., IMAGE_ICON, SM_CXSMICON, SM_CYSMICON, LR_LOADFROMFILE)` 换成 `HICON`，
失败才退回 `IDI_APPLICATION`。选 `LR_LOADFROMFILE` 而不是"从内存造 HICON"，是因为后者要
`CreateIconFromResourceEx` 再自己解析位图与掩码；写一个文件简单且可验证（`-desktop-selftest`
能看出拿到的是自带图标还是系统默认图标）。发布包仍是单 exe，图标不会丢。
macOS 菜单栏用 `arrow.left.arrow.right.square.fill` 实心方框模板图，并通过
`NSImageSymbolConfiguration` 定到 18pt；16pt 的默认符号在 24pt 高的菜单栏里会明显小于相邻
系统图标（实测白块仅 23px，邻居 32px）。

**`-desktop-selftest`**（`desktop_selftest_windows.go`）：不弹界面、不起服务，跑完即退。
它把过去"只能人盯屏幕"的部分变成 9 条可判定检查（详见 §9.5），退出码
`0=全通过 / 1=有失败 / 3=环境不具备（无窗口站或无通知区域）`——3 与 1 分开，是为了让无头 CI
报"跳过"而不是红，否则这条检查一进 CI 就会被人关掉。

`-H windowsgui` 由 `packaging/windows/package.ps1` 注入到 `-ldflags` 里（`go build` 本身没有 `-H` 参数，
这点写错会得到 `flag provided but not defined: -H`），打包后脚本回读 PE 头校验 `Subsystem==2`。

### 9.3 macOS（`.app` 与菜单栏均已实现，证据在 macOS CI 上）

| 项 | 状态 | 说明 |
| --- | --- | --- |
| `.app` 结构 + Info.plist | ✅ 脚本 + 7 项断言 | `packaging/macos/bundle.sh`；`LSUIElement=true`、`CFBundleExecutable=launcher.sh`、`CFBundleIconFile=AppIcon` |
| 应用图标 | ✅ 已接线（结构可验，观感需真机） | 真源 `packaging/icons/Icon.icns`（`scripts/build/gen-icons.py` 制品）→ `Contents/Resources/AppIcon.icns`；找不到就**报错**而不是静默跳过（v1.28 修） |
| 双击可用性 | ✅ 设计为"启动服务→读服务打印的 `console_url=` 行→`open` 控制台→等退出"（端口可由设置页改成自动，读不到才退回 `127.0.0.1:7864`） | `launcher.sh` 由脚本生成；`stop` 脚本负责优雅停止 |
| DMG | ✅ 脚本已就绪（`diskutil image create`，旧系统回退 `hdiutil`） | 仅 macOS 可执行；`--no-dmg` 可跳过；卷图标 = 卷根 `.VolumeIcon.icns`（与 `.app` 同一张 `Icon.icns`）+ `SetFile -a C`，Finder 卸载时会覆盖 C 位，所以在转 UDZO 前重新读写挂载再设一次并回读；`check-dmg-layout.py` 断言图标与 C 位 |
| 离线组装 + 结构校验 | ✅ 任意平台可跑 | `bash packaging/macos/bundle.sh --no-sign` 产出真实目录结构；`scripts/gates/check-macos-bundle.py` 7 项断言 + 4 个负向对照 |
| 菜单栏图标（AppKit/NSStatusItem） | ✅ 已实现，macOS CI 编译 + 8 项自检 | `desktop_darwin.go/.m/.h`；`CGO_ENABLED=1`；模板图 + `setActivationPolicy:Accessory`；自检退出码 3 = 本 runner 无图形会话 |

**本轮为什么可以动手了**：此前的结论是「在 Windows 上写不出可验证的 AppKit 代码」——这条前提
本身是对的，但它推出的动作错了。GitHub 的 `macos-latest` runner 有 SDK 与窗口会话，能
`CGO_ENABLED=1 go build -tags desktop` 并真跑 `-desktop-selftest`；于是「没编译过的 CGO 代码」
这个风险可以被消掉，而不是只能靠"等某人有台 Mac"。反过来说，
**Windows 上的 `go vet -tags desktop` 仍然证明不了 darwin 的任何一行**（它验的是 Win32 实现），
所以本节的所有机器证据只认 `desktop-macos-latest` 那个 job。

**分工（刻意做成薄壳）**

| 文件 | 职责 |
| --- | --- |
| `src/internal/desktopapp/desktop_darwin.go`（`//go:build desktop && darwin`） | 实现 `desktopShell`；`Run` 里 `runtime.LockOSThread()` → `NSApplicationLoad` → 建 `NSStatusItem` → `[NSApp run]`；菜单点击按「模型下标」翻译成动作 ID，业务动作另起 goroutine |
| `src/internal/desktopapp/desktop_darwin.m` / `.h` | ObjC 薄壳，只做 AppKit 调用；`retain/release` 显式配对（不用 ARC），所有权在 cgo 边界上看得见 |
| `src/internal/desktopapp/desktop_selftest_darwin.go` | `-desktop-selftest` 的 8 项，JSON 键名与 Windows 那份一致 |
| `src/internal/desktopapp/desktop_stub.go`、`desktop_selftest_stub.go` | 构建约束收紧为 `!((desktop && windows) \|\| (desktop && darwin && cgo))`：**没开 CGO 的 darwin 构建继续回落到 stub**，而不是变成一个编不过的目标 |

菜单内容不另写一份：`Run` 里直接调 `menuFor(...)`（= `internal/desktop.BuildMenu`），
与 Windows 的文案、顺序、置灰/勾选规则、动作 ID 完全同源。

**自检 8 项（`-desktop-selftest`，机器判定）**

1. `NSStatusItem` 已创建且 `button` 非 nil；
2. 图标是模板图（`setTemplate:YES`）——这是深浅色自动反相的唯一实现方式；
3. 图标已进入系统状态栏（**`button` 所属窗口可见**，`state==3`）；
4. 激活策略是 `NSApplicationActivationPolicyAccessory`（不抢焦点）；
5. `NSMenu` 项数与菜单模型一致；
6. 每项的文案 / 置灰 / 勾选 / 分隔符与模型逐项一致；
7. 每个菜单动作都有实现（期望集合从模型推导，加菜单项漏实现会立刻报红）；
8. 负向对照：`removeStatusItem` 之后查不到该项（否则第 3 项可能只是接口恒真）——
   移完先 `cf_macos_pump(0.5)` 转半秒运行循环，再按同一套 `state` 判据读回。

> 第 3/8 项的判据**不是** `[NSStatusItem isVisible]`。那是可写属性（对应 `setVisible:`），
> 不是"当前是否在栏里"的实时读回：CI 第一次跑真 AppKit 时，`removeStatusItem:` 之后它照样
> 返回 `YES`，于是第 8 项必然报红（第 6 轮 macOS 红）。改成读 `button` 的**所属窗口**后，
> 「在栏里」与「被移除」是两个系统侧事实，负向对照才真的有判别力。细节见 §9.3 坑 11。

**仍然只能人眼看**（与 §9.5/§9.6 合并验）：状态栏图标的观感、点「打开控制台」后浏览器是否前置、
切深/浅色时图标是否真的反相、注销重登是否触发自启。

**构建**：CLI 版本仍是 `CGO_ENABLED=0`，制品字节不变；只有 desktop 形态需要 C 编译器。

```bash
CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -tags desktop -o dist/bin/darwin-arm64/codefree2api-server ./cmd/server
CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -tags desktop -o dist/bin/darwin-amd64/codefree2api-server ./cmd/server
bash packaging/macos/bundle.sh --version 1.29.7 --out dist/release   # .app + DMG
```

> `bundle.sh` 已从 `CGO_ENABLED=0` 改成 `CGO_ENABLED=1`：用 0 打出来的 `.app` 会静默回落到
> stub——用户双击后既没有菜单栏图标、也没人告诉他为什么。代价是打 `.app` 需要
> Command Line Tools；拿不到编译器的机器用 `--binary` 复用别人编好的二进制。

CGO 的取值由**宿主平台**决定，不由模式决定：macOS 上一律 `1`（`--no-sign` 只跳过签名与 DMG，
不会顺手把菜单栏去掉）；非 macOS 上一律 `0`，制品是**结构样本**（链不到 AppKit）。
`scripts/gates/check-macos-bundle.py` 的 MAC-APP-04 因此按宿主断言期望值——写死成 0 会让真机包红，
写死成 1 会让离线样本红。这条规则是被 CI 逼出来的：最初写成「离线组装 → 0」，
第一次真跑第 16 步就撞上 `cgo: C compiler "clang" not found`（本机没有 clang），
说明「模式」不是决定因素，「这台机器有没有目标平台工具链」才是。

**实际踩到 / 已规避的坑**

1. AppKit 绑主线程：`runtime.LockOSThread()` 之后才能建图标，否则"图标不显示 / 点了没反应"。
2. `NSStatusItem` 必须被强引用持有，否则回收后图标消失——这里由 Go 侧存指针 + 显式 retain 保证。
3. `LSUIElement=true` 只去掉 Dock 图标，仍可能抢焦点，必须补 `setActivationPolicy:Accessory`。
4. 模板图不要再自绘颜色，否则深色模式黑底黑图。
5. 菜单回调不能占着 AppKit 线程跑 `open`/`launchctl`：点击只取模型下标，动作另起 goroutine。
6. 退出事件循环不能只调 `[NSApp stop:nil]`，还要 `postEvent:` 一个自定义事件把它踹醒。
7. `CGO_ENABLED=0` + `-tags desktop` 的 darwin 构建必须仍能编过（回落 stub），否则交叉编译的人会撞上未定义符号。
8. **`.m` 文件必须自带 `//go:build desktop && cgo`**（Go 1.17 起 .c/.m 里的 `//go:build` 同样生效）。
   漏了它，`GOOS=darwin` 且 `CGO_ENABLED=0` 的构建会直接报
   `Objective-C source files not allowed when not using cgo or SWIG`——这不是编译错误，是包不合法；
   连 `go test -race`（cgo 必开、但没带 desktop 标签）也会被它挡住。
   而且**在 Windows 上写代码时看不出来**（非 darwin 宿主不把 .m 算进包），只有 macOS runner 会红。
   防回归：`scripts/gates/check-darwin-cgo-gating.py` 用 `go list` 断言 4 种构建各自拿到 `.m`/stub 的正确组合，
   三个平台的 CI 都跑（它不需要 C 编译器）。
9. **测试文件的构建约束必须和它测的实现完全一致**。`desktop_selftest_stub_test.go` 原来只写了
   `!(desktop && windows)`，于是 macOS 上「开着 cgo + desktop」的构建会用它去断言"stub 契约"，
   而那时 `maybeRunDesktopSelfTest` 已经是真 AppKit 实现——测试在非主线程调 AppKit，macOS runner 上
   表现为 `signal arrived during cgo execution` 直接崩掉（`go test` 报 FAIL，不是断言失败）。
   现在约束与 `desktop_stub.go` 逐字一致；`desktop_test.go` 里那条 stub 用例也改成**先判 `Enabled()`
   再调 setter**，不在真外壳上从测试 goroutine 碰窗口系统。
10. **AppKit 必须在进程主线程上，`runtime.LockOSThread` 不等于主线程**。`run()` 原来是
    `go desk.Run(...)`，`Run` 里 `LockOSThread` 只是"钉住当前这个 goroutine 所在的线程"，
    而那是运行时随便给的 M，不是进程主线程。macOS runner 上的真实表现是 `NSException` → `SIGABRT`，
    栈顶是 `cf_macos_status_item_create`（`libc++abi: terminating due to uncaught exception`）。
    现在 `run()` 看 `desktopNeedsMainThread`（darwin=true，windows/stub=false）：macOS 上主 goroutine
    进 AppKit 事件循环，服务与优雅关闭搬到另一个 goroutine，两边共用同一个 `ctx`/`quit`。
    另外 `.m` 的每个入口都加了 `@catch`：无图形会话时降级成"打印 + 继续以无界面方式运行"，
    而不是 abort（`-desktop-selftest` 因此能按约定回退出码 3，而不是把没测记成通过）。
11. **`[NSStatusItem isVisible]` 不是"在不在状态栏里"的读回，它是可写属性的当前值**。
    AppKit 真的跑起来之后（主线程修好后的那一轮），自检 7 项全绿，唯独第 8 项负向对照报红：
    `removeStatusItem:` 之后 `isVisible` 照样返回 `YES`，于是"移除后必须查不到"永远不成立。
    这不是移除没生效，是**判据选错了**——它把第 3 项的"可见"变成恒真，负向对照失去意义。
    现在判据换成 `button` 的**所属窗口**（`cf_macos_status_item_state`：0 无 button / 1 无窗口 /
    2 窗口不可见 / 3 窗口可见），第 3 项要求 `state==3`、第 8 项要求移除后 `state!=3`；
    移除后先 `cf_macos_pump(0.5)` 转半秒运行循环，等主线程收尾事务做完再读，避免把时序问题
    记成功能问题。失败时 `cf_macos_status_item_probe` 会把 `state/button/window/windowVisible/
    windowClass` 原样打出来——上一次只报 "FAIL"，看不出到底哪一步不对，白跑一轮 CI。
    修完之后的 runner 实测把这件事钉死了：在栏里时
    `state=3 windowVisible=1 windowClass=NSStatusBarWindow isVisibleProperty=1`，
    `removeStatusItem:` 之后 `state=2 windowVisible=0 … isVisibleProperty=1`——**窗口真的不可见了，
    而 `isVisible` 这个属性照样是 1**。这就是"判据必须落在系统侧事实上"的直接证据。
12. **`CGO_ENABLED=0 go build …` 只作用于那一条命令；同一段脚本里下一行的 `go test` 会退回宿主默认值**。
    macOS runner 的 `CGO_ENABLED` 默认是 **1**，于是"desktop 构建与单测"那一步里的
    `go test -tags desktop ./cmd/server` 编出的是**真 AppKit**，而 `lifecycle_test` 是从普通
    goroutine 调 `run()` 的——AppKit 在非主线程上直接 abort，CI 表现为
    `signal arrived during cgo execution` + 整段寄存器转储（`pc == lr == fault`），
    像段错误，实际是线程用错了（同一份代码在 Windows 上永远复现不了）。
    两处修：① CI 那一步改成 `env: CGO_ENABLED: '0'`，让单测跑 stub（确定性），真外壳由
    「macOS 菜单栏构建」与「`-desktop-selftest`」两步在真主线程上单独验；② `macMenuBar.Run`
    开头查 `cf_macos_is_main_thread()`，不是主线程就打印一句并返回（`cf_macos_run` 里再兜一次），
    把"用错线程"从 abort 降级成"没有菜单栏、服务继续跑"。
13. **本机联调时别把网关当"工具会话的子进程"起**。把 `codefree2api-server.exe` 挂在
    PowerShell/终端会话下（`Start-Process`、`& exe`、后台作业都算）时，Windows 的作业对象
    会在宿主退出时**级联终止**整棵进程树。实测：宿主（DeepSeek Harness）重启后，7897 那台实例
    直接消失，而 `gateway.log` 里**没有**"服务已停止"——因为没有优雅关闭，是硬杀；紧接着
    上游客户端就报 `Connection error`（连 TCP 都建不起来）。判据很好用：**日志里没有停止行
    就是被杀了，不是自己退的**。脱离办法：用 WMI 创建进程
    （`Invoke-CimMethod -ClassName Win32_Process -MethodName Create`），父进程变成 `WmiPrvSE.exe`，
    与宿主进程树无关；`schtasks` 更稳但在受管机器上常 `Access is denied`（本机实测就是）。
14. **同一个端点，换个 `User-Agent` 就从 200 变 404**。本机复现上游令牌链时踩到：用
    `User-Agent: codefree2api/1.0` POST `/api/usercenterbackend/oauth/access_token`，上游固定回
    `404 {"error":"Not Found"}`；换成 `Go-http-client/1.1`（Go 默认值，也正是网关自己发的值）
    同一个请求就变成了**真实业务错误** `400 {"error":"invalid_client"}`。教训：**404 不等于"路径
    写错了"**，边缘/WAF 会按 UA 把请求挡掉，而挡掉的响应长得像"接口不存在"。定位手段是"三变量
    对照"——固定路径换 UA、固定 UA 换路径、再拿一个已知可用的端点和已知正确的参数各打一发，
    看错误码从 404 变 400/401 的那一步是谁。顺带纠正一处误判：`invalid_client` 在 cf 链上**不是**
    "客户端凭据不对"，用真实可用的刷新令牌打同一个表单会直接 200；拿它当"凭据配错"的判断依据会
    一路走偏。
15. **"导入别的客户端的登录态"必然消耗它那份刷新令牌**。上游 `refresh_x_cf_token` 每次成功都
    轮换令牌，所以任何"读出来用一次"的导入都会让原客户端下次续期失败（表现为它要求重新登录）。
    这不是缺陷而是授权模型：一份令牌只有一个持有者。因此实现里三件事必须同时做到：默认**关**
    （`import_local_auth=false`，与原版一致）、**已有可用授权时跳过导入**（本来就能跑时动它只有
    副作用）、把副作用写进 `Warnings()` 与启动横幅。调试期尤其要小心：为验证解密对不对，我直接
    用真实令牌打了一次上游，结果把用户 codefree-o 的会话顶掉了——**要花别人的令牌做验证时，
    先确认代价**。

**CI 增量（已落地）**：`desktop` job 内新增两步，均 `if: runner.os == 'macOS'`：
「macOS 菜单栏构建（CGO + AppKit）」（`CGO_ENABLED=1 go build` + `CGO_ENABLED=1 go vet`）与
「macOS 菜单栏自检（`-desktop-selftest`）」（退出码 3 → `::notice::` 跳过，其余原样透传）。
Windows 上的 `desktop` job 仍然只做无标签回退 + `-tags desktop` 构建与 vet。

### 9.4 开机自启（双平台，逻辑只有一份）

自启配置由**程序自己生成**，打包/部署脚本只调用它，避免两处 XML/参数漂移：

```
codefree2api-server -print-autostart plist|schtasks|run|status   # 打印配置 / 查询状态
codefree2api-server -apply-autostart on|off                  # 直接开关
```

| 平台 | 机制 | 位置 | 备注 |
| --- | --- | --- | --- |
| macOS | launchd LaunchAgent（`Label=com.codefree2api.agent`、`RunAtLoad=true`、`KeepAlive={SuccessfulExit:false}`） | `~/Library/LaunchAgents/com.codefree2api.agent.plist` | 日志落在 `<数据目录>/launchd.{out,err}.log`；**已在程序内落地**（`internal/autostart`，见下） |
| Windows | 注册表 Run 值（`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`，值名 `CodeFree2API`，数据 `"<exe>" -desktop`） | 注册表 → 登录项 | **首选**：普通用户可写，安装器/卸载删值即清理 |
| Windows（二级兜底） | 计划任务 `schtasks /Create /TN codefree2api /SC ONLOGON /RL LIMITED /F` | 任务计划程序 | 受管机器可能禁写 Run 键，此时 schtasks 仍常可用；也可能反向，故两条都留 |
| Windows（三级兜底） | 当前用户"启动"文件夹脚本 | `%APPDATA%\Microsoft\Windows\Start Menu\Programs\Startup\codefree2api.cmd` | **不需要任何权限**；前两层都被拒时使用 |

> **macOS 侧同一轮也补成真的了**（v1.21）：此前 darwin 落回 `desktop_stub.go`，
> `-apply-autostart on` 会报「当前构建不含桌面端」——那是 Windows 视角的判断，
> macOS 自启既不需要 AppKit 也不需要 CGO，没理由不做。现在：
>
> - 逻辑在 `src/internal/autostart/launchd.go`（**无构建标签**）：生成 plist → `mkdir -p ~/Library/LaunchAgents`
>   → 写文件（0644）→ `launchctl unload`（忽略失败，首装必然失败）→ `launchctl load -w`（失败必须报错并带上 plist 路径）；
>   关闭时 `unload` → 删文件 → 兜底 `launchctl remove`；状态判定要求「文件在 **且** `launchctl list <label>` 成功」。
> - 接线在 `src/internal/desktopapp/autostart_darwin.go`（`//go:build darwin`）：`os.Executable()` + `EvalSymlinks` 写进 plist，
>   错误信息带上 launchctl 自己的输出（plist 语法错/标签冲突的唯一线索）。
> - 无自启能力的构建（Windows 命令行版、以及所有非交付平台）移到 `src/internal/desktopapp/autostart_unavailable.go`，行为不变：显式报不支持。
> - `deploy/macos/install-autostart.sh` 改成**薄包装**（`exec "$EXE" -apply-autostart on`），不再自己拼 XML。
>
> 因此这部分能在开发机（Windows）上单测：`go test ./internal/autostart` 8 例全过（含幂等、加载失败保留 plist、
> 状态双重判定）。真机只剩「launchctl 认不认这份 plist」这一件事。

Windows 的三层不是一次设计出来的：最早只有计划任务，本机（普通用户、非管理员）
执行 `schtasks /Create /SC ONLOGON` 返回 `ERROR: Access is denied`，于是加了"启动"文件夹兜底；
后来确认 `HKCU` 的 Run 键才是 Windows 登录自启的标准位——普通用户可写、卸载删值即可清理，
且与 Inno Setup 的"安装写、卸载删"天然对齐，所以把它提为首选，计划任务退为二级。
三层依次降级，每次被拒都在 stderr 说明；`-print-autostart status` 对三层一起判断，
`-print-autostart run|schtasks` 分别打印注册表命令与计划任务命令。
安装包（`packaging/windows/installer.iss`）的 `[Registry]` 段写同一个 Run 值并带
`uninsdeletevalue`，同时仍调 `-apply-autostart on/off`，两条路同值、幂等，不会写出两份配置。

### 9.5 本轮实测记录（Windows 主机上的真实输出）

| 验证项 | 命令 | 结果 |
| --- | --- | --- |
| 托盘构建可编译 | `go build -tags desktop ./cmd/server` | 成功；`go vet -tags desktop ./...` 无告警 |
| 形态 A 仍可编译 | `go build ./cmd/server`（无标签） | 成功，落到 `desktop_stub.go` |
| 运行时共存 | 桌面版二进制 + `-listen-addr 127.0.0.1:7391` | 进程存活，`/healthz` → 200，日志出现 `桌面端已启动`，stderr 无警告 |
| PE 子系统 | `packaging/windows/package.ps1` | PE `Subsystem=2`（GUI），zip 6 个条目、带 `.sha256` |
| 安装包（Inno Setup 7.1） | `packaging/windows/build-installer.ps1` + `scripts/gates/check-inno-installer.py` | 本机 macOS 无 `ISCC.exe`：静态语义 17 条 + 4 个负向对照通过；2026-12-13 已在 Windows 11 + Inno Setup 7.1.1 实机真编译 + 静默装/卸 PASS（四文件、开始菜单、卸载项、数据保留），CI 跑同一流程；`-Arch amd64/arm64` 各出一份，arm64 包按 `ArchitecturesAllowed=arm64` 只许原生 ARM64 安装，端到端装/卸仍只验 amd64 |
| 自启（真实创建） | `-apply-autostart on` → `off` | 计划任务被拒（Access denied）→ 写 `启动\codefree2api.cmd`；`off` 后文件消失；`status` 报"未开启" |
| 菜单模型/plist/参数 | `go test ./internal/desktop ./internal/autostart ./internal/bootstrap` | `TestLaunchdPlist_TC_MAC_05`、`TestScheduledTaskArgs_TC_WIN_03` 等通过 |
| macOS 打包脚本 | `bash packaging/macos/bundle.sh --dry-run` | 输出应用包结构与 Info.plist；非 macOS 真跑时明确报错退出（退出码 2） |
| macOS 自启逻辑 | `go test ./internal/autostart`（Windows 上跑） | 8 例全过：写 plist/命令顺序 `unload→load -w`/加载失败保留文件并带路径/幂等关闭/状态需文件+launchctl 双确认 |
| **托盘自检（机器可判定）** | 打包版 `codefree2api-server.exe -desktop-selftest` | **9/9 通过**：`Shell_NotifyIconGetRect` 返回 S_OK 且给出屏幕坐标（某一轮实测 `(3142,1736)-(3222,1832)`，句柄与坐标每轮都不同，故只作样例）；`hIcon`（实测 `0x1b9065d`）与系统默认图标 `0x1002b` 不同（证明用的是自带 `.ico`）；提示文字 31/128 个 UTF-16 单元；`GetMenuItemCount=8` 与模型一致（v1.21 新增「打开日志」）；`GetMenuStringW`+`GetMenuState` 逐项比对文案/置灰/勾选/分隔符全一致；全部 6 个动作 ID（含置灰的只读状态行）在派发表里齐全——期望集合**从菜单模型推导**而非手抄（手抄会在加项时漏掉，v1.21 加「打开日志」时就差点让这条变成假通过）；命令表在弹菜单前已就绪且与弹菜单那份完全一致（`DeepEqual`）；`NIM_DELETE` 后同一接口查不到（**负向对照**，证明第 1 条不是恒真） |
| **"打开控制台/打开数据目录/打开日志"送出的目标** | `go test -tags desktop ./cmd/server -run 'TestDispatch'` | 把 Shell 出口 `openTarget` 换成记账函数后跑 `dispatch`：送出的正是 `/healthz` 同源的 `…/console/`、数据目录本身、以及日志文件本身（三者含空格与中文也逐字一致）；负向对照："授权状态"与不存在的命令 ID **一次 Shell 都不调** |
| **菜单命令真派发（外部投递）** | 冒烟脚本：`FindWindowW("CodeFree2APITray")` → `PostMessageW(WM_COMMAND, id)` | 命令 ID 取自自检 JSON（不在脚本里硬编码）。`toggle_autostart`：另一个进程 `-print-autostart status` 从「未开启」变「已开启」，再投一次回到「未开启」（不留副作用）；`quit`：进程**自己**退出、`exit=0`、端口释放、日志出现「从桌面菜单退出」 |
| **这条检查的负向对照** | 摘掉 `Run` 里的 `initActions()` 重新构建后跑同一检查 | **4 项失败**：自启状态不变（`未开启 → 未开启`）、`exit=None`、端口仍占用、日志无退出行——证明它测的是真行为，不是"投了就算过" |
| **打包制品冒烟** | `python scripts/gates/check-package-smoke.py` | **48/48 通过**（上一轮 44 项，本轮 +4：包内文本文件逐条断言无 BOM）：解压 zip → 包内 exe 起服务 `/healthz=200`、`/console/` 回 HTML → 自启开/关真落盘真删除 → 原样执行"启动"脚本 → `-desktop-selftest` → **投递 `WM_COMMAND`（自启翻转+复原、quit 退出、端口释放、日志行）** → plist 被 `plistlib` 解析 → `Info.plist` 合法 → `launcher.sh` 过 `bash -n` |
| **DMG 窗口布局（机器可判定）** | `python scripts/gates/check-dmg-layout.py dist/release` | 旧交付包（17:02 生成的 `codefree2api-dev-macos-arm64.dmg`）挂载后**没有 `.DS_Store`**，Finder 退回默认视图——与用户看到的"布局不对"一致；先挂一个同名卷再打包可复现：新盘挂成 "CodeFree 2API 1"，osascript 把布局写进旧卷仍返回 0，脚本 `|| true` 吞掉错误。修复后重建的包解析出 app (150,200)/Applications (450,200)、`WindowBounds {600,422}`、`backgroundType=2`、96px、背景 alias 指向 `.background/dmg-bg.png`、背景图 600×400；负向对照（坐标跑偏/窗口变宽/背景退回纯色）三类坏样本都会被报红 |
| darwin 交叉编译（带标签） | `GOOS=darwin GOARCH=arm64 go build -tags desktop` | 成功，制品是 Mach-O；二进制内**不含** `Shell_NotifyIconW`/`TrackPopupMenu`/`NOTIFYICONDATA` 字符串，证实 darwin 确实落到 stub 而非带托盘代码 |
| 自启载荷真跑 | 冒烟脚本：执行"启动"文件夹里的 `codefree2api.cmd` | 本机默认端口 7864 被常驻实例占用，改用隔离端口跑同一 exe + 同一参数：服务起来、`/healthz` 200；默认端口那条按"跳过并注明"记录，不写成通过 |
| `-desktop` 参数可解析 | 打包版 `-desktop -listen-addr 127.0.0.1:7865` | 修前：`启动失败：flag provided but not defined: -desktop`（**开机自启命令里写的就是 `-desktop`，等于自启写了永远起不来**）；修后正常起服务。`TestDesktopFlagAccepted` 守住回归，拼错仍报错 |
| 自启失败提示可读性 | 打包版 `-apply-autostart on`（普通用户） | stderr 现为「提示：计划任务创建被拒绝（schtasks /Create 失败：exit status 1（输出：**错误: 拒绝访问。**）），改用"启动"文件夹脚本。」——修前是 `����: �ܾ����ʡ�`（GBK 字节当 UTF-8 直接拼进去） |

**未验证**（按"只声称跑过的"原则列出）：

- **图标长什么样**：自检能证明"Shell 注册了这个图标、句柄是自带的那个"，证明不了"用户认得出来、在高 DPI 下不糊"；同样，菜单**内容**已逐项读回比对，但 `TrackPopupMenu` 弹出来**看起来**如何（位置、圆角、深浅色）不在自检范围；
- **鼠标到命令 ID 这一段**：现在证明了"命令 ID 一旦进入消息队列，动作真的会执行"（自启翻转 + 退出进程，含负向对照），但 `TrackPopupMenu` 把**鼠标点击**变成那个返回值这一段仍靠人点——投递命令绕过的正是它；
- **`ShellExecuteW` 真的把浏览器/资源管理器唤到前台**：交给 Shell 的**目标字符串**已由 `TestDispatch*` 逐字断言，但"窗口弹出来了、并且在最前面"仍会打断操作者，需人来点（§9.6 第 4~5 条）；
- **注销重登是否真的触发自启**：冒烟脚本执行的是"启动"文件夹里那个 `.cmd`（登录时 Windows 执行的就是它），但没有真的注销再登录——本机跑不了这个动作；
- exe 的**文件图标**未设置（需要 `.syso` 资源，本机无 `windres`）；那只影响资源管理器里的外观，与托盘无关；
- macOS 侧的一切运行时行为：`.app` 双击、`launchctl load`、DMG 挂载、codesign、菜单栏；
- Windows ARM64 与 macOS 二进制运行、`-race` 下的托盘代码。

### 9.6 桌面端人工验收清单（Windows 待勾选；macOS 菜单栏图标 2026-12-13 已确认）

在 Windows 桌面上按顺序做一遍。**"机器已验"不等于"人已验"**：右列标 ✅ 的项由
`-desktop-selftest` 或冒烟脚本证明过机制，但"看起来对不对/点了有没有反应"仍需人做一遍；
全部做完才能把 `TC-WIN-01` 从 `partial` 改成 `auto`。

| # | 步骤 | 机器已验部分 | 仍需人工 |
| --- | --- | --- | --- |
| 1 | 解压发布包，双击 `codefree2api-server.exe`：**不弹控制台窗口**，通知区域出现图标 | ✅ PE `Subsystem==2`；✅ `Shell_NotifyIconGetRect` 证明图标已注册 | 图标是否"看得见"、是否被折叠进溢出区 |
| 2 | 悬停图标：提示文字含版本与授权状态 | ✅ 文案内容与长度（31/128） | 悬停浮窗是否真的出现 |
| 3 | 右键：菜单八项、顺序与置灰与 §9.2 一致；"授权状态"不可点 | ✅ 读回真 HMENU 逐项比对（8 项、文案、`MF_GRAYED`、`MF_CHECKED`、分隔符） | 弹出的观感与点击命中 |
| 4 | 点"打开控制台"：默认浏览器打开 `http://127.0.0.1:7864/console/` | ✅ 动作已映射到命令 ID、"命令进来就会走到 dispatch"已由投递实验证明（§9.5）；✅ `TestDispatchOpenActions_SendExactTargets` 证明交给 Shell 的就是 `…/console/` 这个串；控制台 URL 由 `/healthz` 同端口的 `/console/` 实测 200 | `ShellExecuteW` 是否把浏览器唤到前台 |
| 5 | 点"打开数据目录"：资源管理器打开数据目录 | ✅ 同上；✅ 同一个用例同时断言数据目录（含空格/中文）被原样交给 Shell | 资源管理器是否真的打开该目录 |
| 6 | 点"打开日志"：系统默认程序打开日志文件（与原版托盘同名项对齐） | ✅ 动作在派发表里；✅ 同一个用例断言送出的是**日志文件路径本身**（不是目录）；✅ 未配置日志文件时该项置灰（`TestBuildMenuLogItemDisabledWithoutPath_TC_WIN_01`） | 默认程序是否真的打开、内容是否最新 |
| 7 | 点"开机自动启动"：勾选变化，重开菜单仍保持；注销重登后服务自动起来 | ✅ 勾选位读回一致；✅ 冒烟**投递 toggle 命令**后另一个进程读到状态真的翻转并复原；✅ 冒烟执行"启动"文件夹里的 `.cmd` 后服务真起来 | 注销→重登这个动作本身；菜单弹出时手点的观感 |
| 8 | 点"退出"：进程结束，日志末行是"从桌面菜单退出"，端口释放 | ✅ 冒烟**投递 quit 命令**后进程自己退出、`exit=0`、端口释放、日志含该行 | 用鼠标从菜单里点这一下 |
| 9 | 资源管理器里看 `codefree2api-server.exe` 的**文件图标**：应是品牌蓝底 + 白箭头，切到"大图标/超大图标"仍清晰；Alt+Tab 与任务栏也用同一张 | ✅ PE `.rsrc` 段里 `RT_GROUP_ICON` 1 组 / `RT_ICON` 7 张（16~256），每张字节与 `packaging/icons/app.ico` 逐字节一致（`scripts/gates/check-exe-icon.py`，58 项断言） | 图标的实际观感与缩放效果（Explorer 的取图策略、深色主题下的表现） |

macOS 侧的清单与 Windows 同形，且**菜单栏本身也已进入机器判定**（§9.3 的 8 项自检）：
`bash packaging/macos/bundle.sh --no-sign --out dist/staging/macos` + `python scripts/gates/check-macos-bundle.py --app …` 一次给出
7 项机器判定（见 §9.3 表）。DMG 的**窗口布局**也已进机器判定：`python scripts/gates/check-dmg-layout.py <dmg>`
挂载后直接解析 `.DS_Store`，断言窗口 600×422、app/Applications 坐标 (150,200)/(450,200)、96px 图标、
图片背景与 600×400 背景图、`/Applications` 链接。真机上仍需人做的只剩视觉两类：Finder 里的图标观感、
双击启动后的控制台是否自己打开（DMG 背景图与文字的观感同样只能人眼，但"背景挂没挂上、图标在不在
指定位置"已经是数值断言）。

**2026-12-13 用户确认**：菜单栏图标在真机上显示正常（此前只有"图标按 `attributedTitle` 挂上"的
机制证据，见 §9.3）。这勾掉的是"图标看不看得见"，深浅色反相、点击后浏览器是否前置、注销重登自启
仍属人工项。

---

### 9.7 单实例锁的跨平台实现（2026-12-09 已落地）

接口：`platform.NewSingleton(name, dir) (Singleton, error)`，`Singleton{Acquire() error; Release() error}`；重复启动返回包装了 `platform.ErrAlreadyRunning` 的错误，调用方据此**以退出码 0 退出**并打印中文原因。

> 相对 §14.3 早期签名 `NewSingleton(name)` 增加了 `dir` 参数：锁必须跟着**数据目录**走。若固定在用户级目录，用 `-data-dir` 指定不同目录的两个实例（迁移验证时很常见）会被误判为重复启动，且该限制无法用文档说清。

| 平台 | 机制 | 崩溃/强杀后是否残留 | 为什么不用另一种 |
|---|---|---|---|
| Windows | `CreateMutexW` 命名互斥体，名 `Local\codefree2api-<数据目录 sha256 前 8 字节>` | 否，内核在最后句柄关闭时释放 | 锁文件在 Windows 上可能残留 → 用户遇到"上次崩了现在打不开" |
| macOS | 数据目录内 `codefree2api.lock` + `flock(LOCK_EX\|LOCK_NB)` | 否，fd 关闭即释放 | pid 文件会被 pid 复用误判，且 `kill -9` 后需手删 |
| 其他 GOOS | 明确返回"不支持" | — | 静默放行会导致多实例互踩数据目录 |

关键细节（都有用例或实测覆盖）：

1. **Windows 错误顺序**：`CreateMutex` 在互斥体已存在时**同时**返回有效句柄和 `ERROR_ALREADY_EXISTS`，必须先判该错误码再判普通错误，否则"已在运行"被误报成"创建互斥体失败"（本轮被 `TestSingletonRejectsSecondAcquire` 抓到并修正）。
2. **`Release` 幂等**：`cmd/server` 在正常退出、监听失败、配置错误多条路径上 defer 调用它；重复调用必须返回 nil。
3. **锁文件名由实例名派生**（`<name>.lock`，路径分隔符替换为 `_`），不同逻辑实例可共存，且 `../../evil/name` 这类名字无法把锁写到数据目录外（`TestLockFileNameSanitized`）。
4. **不删锁文件**：删除与"另一进程刚打开同一 inode"存在竞态，保留空文件是 flock 的标准做法（锁的是 inode，不是路径）。
5. **锁位置早于开库与监听**：否则先失败的实例会留下 WAL/SHM 文件或抢到端口，掩盖真正原因。

> **v1.28 修复：Windows 互斥体名此前不含数据目录。** 上面第 1640 行写着"锁必须跟着数据目录走"，
> 但 Windows 实现把 `dir` 参数直接丢了（`_ = dir`），名固定为 `Local\codefree2api`——于是
> ① 用 `-data-dir` 起第二个实例被误判成重复启动，而错误提示还让用户"换个数据目录"，换了没用；
> ② 更要命的是**自动化全被这条锁挡住**：本机正跑着网关（桌面版的常态）时，冒烟脚本与
> 生命周期用例里的 `run()` 都会立刻"已有实例"以 0 退出，报错长得像"服务起不来"。
> 现在的做法：名 = `Local\<name>-<sha256(小写化 + Clean 后的目录)[:8]>`（摘要而非原路径，因为
> 路径里的 `\` 会被当成对象命名空间分隔符）；用例 `TestSingletonDistinctDirsCoexist`
> 先复现了旧行为（报 `已有实例在运行：Local\codefree2api-test`），修复后两目录共存。
> 同时给 `cmd/server` 加了 `newSingleton` 测试接缝：生命周期用例换成进程内假锁，不再需要
> "跑测试前先把网关停掉"这种口头约定。

实测记录（Windows，真实二进制）：

```
第一个实例  http://127.0.0.1:17881/healthz → HTTP 200
第二个实例  -listen-addr 127.0.0.1:17882 -data-dir <同一目录>
  输出：已有实例在运行，本次启动退出。
        原因：已有实例在运行：Local\codefree2api-3f9a1c72d4b8e605（如需同时运行多个实例，请为其中一个指定不同的数据目录与端口）
  exit=0；17882 未监听；第一个实例仍 200
  日志：{"level":"info","msg":"检测到已有实例，退出本次启动","data_dir":"…\cf2api-lock"}
```

**未验证**：macOS 的 flock 分支只做了 `GOOS=darwin` 交叉编译（`exit 0`），未在真机运行；arm64 上锁语义与 Linux 一致，风险低，但按"只声称跑过的"原则记在此处。

## 10. 存储设计（store 包）

SQLite（WAL 模式，`SQLITE_PATH` 可配），核心表：

```sql
CREATE TABLE responses(
  id TEXT PRIMARY KEY,            -- randomID()，即 /v1/responses 的 id
  created_at INTEGER NOT NULL,
  model TEXT, request_json TEXT, response_json TEXT,
  previous_response_id TEXT       -- Chain 支持
);
CREATE INDEX idx_responses_created ON responses(created_at);

CREATE TABLE supported_models(
  model_id TEXT PRIMARY KEY,      -- '__all__' 为目录汇总行
  model_json TEXT NOT NULL, updated_at INTEGER
);

CREATE TABLE model_aliases(
  alias TEXT PRIMARY KEY, target TEXT NOT NULL   -- alias target must not be empty
);

CREATE TABLE requests(            -- recordRequest
  id TEXT PRIMARY KEY, ts INTEGER, api TEXT,     -- chat responses anthropic
  model TEXT, status INTEGER, latency_ms INTEGER,
  prompt_tokens INTEGER, completion_tokens INTEGER, error TEXT
);
```

- `Cleanup(ctx, retention)` 定时删除过期 responses（默认 168h）；
- `ModelUsage` 按 model 聚合 tokens/次数（`failed to aggregate model usage` 为聚合错误文案）；
- 打开时 `Ping` 验库；WAL/shm 文件与库同目录；
- 纯 Go 驱动（`modernc.org/sqlite`）→ 两平台均可 `CGO_ENABLED=0` 构建，制品无 C 运行时依赖。

### 10.1 已落地实现（2026-12-09）

驱动 `modernc.org/sqlite v1.64.0`（含 `modernc.org/libc`/`mathutil`/`memory`、`github.com/ncruces/go-strftime` 等传递依赖），文件 `src/internal/store/{schema.go,store.go,store_responses.go,store_metrics.go,models.go}`，**12 用例、覆盖率 83.4%**（后续拆分后包整体覆盖率 87.6%）。

| 主题 | 实现决定 | 理由 / 用例 |
|---|---|---|
| DSN | `file:///<abs>?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)`，路径先 `filepath.ToSlash` 再补前导 `/` | Windows 盘符直接进 `url.URL` 会生成 `file://C:/…`，驱动报 `invalid uri authority: C:`——这是双平台最容易踩的坑，`TestDSNIsUsableOnThisPlatform` 用含空格路径兜住 |
| 外键 | 显式 `foreign_keys(1)`（SQLite 默认关闭） | 否则 `ON DELETE CASCADE` 形同虚设，删父留孤儿子（TC-STO-02） |
| 时间戳 | `INTEGER` 存 Unix **毫秒** | 同秒内多条留档的排序仍稳定（分页正确性依赖它） |
| 分页 | keyset：`(created_at, id)` 严格小于游标，游标为 `base64url("<ms>|<id>")` | OFFSET 在"边翻页边写入"时会重复/漏项；`TestListResponsesPagination` 用 120 条 + 4 条同毫秒数据验证 50/50/20 无重复无漏项 |
| 迁移 | `schema_migrations` + 版本号顺序执行，整体一个事务；库版本高于程序时拒绝启动 | 单机单进程无需迁移框架；`TestMigrateRejectsNewerSchema` 防止新版库被旧程序写坏 |
| 损坏检测 | 打开后立刻 `SELECT count(*) FROM sqlite_master`（`Ping` 不足以发现"文件不是数据库"） | `TestOpenReportsCorruptDatabase`：`errors.Is(err, ErrCorrupt)`，错误文本含"改名为 codefree2api.db.bak 后重启" |
| 链 | `Chain(id)` 从 id 回溯到链首再反转为"由老到新"，深度上限 1024 并检测环 | 防人为改写造成的 A→B→A 死循环；父记录被清理时返回已取到的部分（链式上下文不强求完整） |
| 清理 | `Cleanup(ctx, retention)` 删除 `created_at < now-retention`；`cmd/server` 起 1h ticker，失败只 `Warn` | 长期运行不能只在重启时回收；清理失败不该拖垮网关 |
| 连接池 | `MaxOpenConns(4)`、`ConnMaxLifetime(1h)` | 本机 ≤8 并发足够；过多连接只增加锁竞争 |

**依赖获取注意**：本机 `proxy.golang.org` 不可达，`go get` 需 `GOPROXY=https://goproxy.cn,direct`（已验证可达）；CI 用默认代理不受影响。`go.sum` 已固化校验和。

**未落地（后续里程碑）**：`supported_models` / `model_aliases` 两表已建但尚无读方法（M1 的 `model` 包接入）；控制台消费端点（`/console/api/responses`、`/console/api/usage`）在 M3。

---

## 11. 构建、测试与验收

### 11.1 构建入口

根目录 `Makefile`（Windows 无 make 时用 `scripts/dev/dev.ps1`、`scripts/build/build-matrix.py` 或直接 `go build`）：

```make
build:          # 本平台 CLI → dist/bin/<os>-<arch>/codefree2api-server[.exe]
build-all:      # 四平台 CLI（任意机交叉编译，CGO=0）
                # windows/amd64、windows/arm64、darwin/arm64、darwin/amd64
matrix:         # 四平台构建 + 制品元数据校验 + 本机冒烟 + 写 docs/reports/build-matrix.md
universal:      # macOS 通用二进制（仅 macOS，lipo 合并，依赖 build-all）
app:            # macOS .app + DMG（真打包仅 macOS；DRY=1 走 --dry-run）
win-package:    # Windows zip（-tags desktop + -H windowsgui + 打包后回读校验）
desktop-check:  # 桌面端编译检查（CGO=0 交叉，CI 用）
test:           # cd src && go test ./... -race
diff-test:      # 与原版逐字段对拍（REF 指向原版可执行文件，§18.7）
setup-test / setup-test-ps1 / setup-parity   # 安装器功能测试与两脚本等价性对拍（§8.3）
lint:           # 编码守卫 + 追踪矩阵守卫 + 布局守卫 + vet + 注释守卫 + staticcheck + gofmt
trace-check:    # scripts/gates/check-traceability.py：TC 双向闭合 / 编号零填充 / §15.N 连续
tidy / clean / help
```

**制品矩阵**：

| 目标 | 制品 | 构建机要求 | 当前状态 |
|---|---|---|---|
| `make build` | `dist/bin/<os>-<arch>/codefree2api-server[.exe]` | 任意（Go 1.26+） | ✅ 实测（`-version` + `/healthz` + `/v1/models`） |
| `make build-all` | windows-{amd64,arm64}、darwin-{arm64,amd64} | 任意（CGO=0） | ✅ 四制品实测（元数据/格式/摘要，`docs/reports/build-matrix.md`） |
| `make sync-product` | Go/TS/Inno/WiX 产品常量 + Windows 资源段 | 任意（Go + Python 3） | ✅ 2026-12-16 实测（`sync-product --check`） |
| `make matrix` | 同上 + `dist/reports/build-matrix.json` + `docs/reports/build-matrix.md` | 任意 + Python 3 | ✅ 2026-12-10 实测 |
| `make universal` | `dist/bin/darwin-universal/codefree2api-server` | 仅 macOS（`lipo`） | 待 macOS 机器 |
| `make app` | `dist/staging/macos/CodeFree 2API.app` + `dist/release/*.dmg` | 真打包仅 macOS（`codesign`/`diskutil`） | ✅ 脚本 + CI 真打包（`desktop` job 在 macOS 上出 `.app`/DMG；`CGO_ENABLED=1`） |
| `make win-package` | `dist/release/codefree2api_<ver>_windows_<arch>_desktop.zip`（`-Arch amd64\|arm64`，默认 amd64） | Windows + PowerShell（无需 make） | ✅ 实测（`Subsystem=2`、6 条目、约 5.6 MB、同名 `.sha256`）；`_desktop` 形态后缀是为了不与 `make release` 的 CLI 归档撞名 |
| `make desktop-check` | `dist/bin/windows-amd64/codefree2api-desktop.exe`、darwin 制品 | 任意（CGO=0 交叉） | ✅ 编译实测；托盘运行时见 §9.5 |

交叉编译约束：**CGO=0 可全平台交叉；CGO=1（macOS 菜单栏/AppKit、bundle 签名）必须在目标平台本机构建** —— 这是双平台唯一的构建机差异。

> 与早期设计的一处偏差：Windows 托盘**不需要 CGO**。它只用 `syscall.NewLazyDLL` 调 `user32`/`shell32`，
> 所以 `GOOS=windows go build -tags desktop` 可以在 macOS 上交叉编译并进 CI。
> 这减少了"托盘只能在 Windows runner 上构建"的约束，也让 `desktop-check` 能在任意机器跑。

**一键入口（`scripts/ci.py`，仅 Windows / macOS）**：上面这些目标是"零件"，
按什么顺序敲、哪些能在这台机器上验，一直是手工决定——顺序错（先打包后改代码）、漏一步
（忘了 `trace-check`）、把交叉编译当"macOS 也测过了"，都不会当场报错。`scripts/ci.py` 把这些
固化成一条命令，**失败即停**、结束后按平台写明"哪些没验、为什么"：

```bash
python3 scripts/ci.py                  # 静态检查 → 单测 → 四平台构建 → 本机打包 → 冒烟
python3 scripts/ci.py --quick          # 只跑静态检查与单测（改文档/小改动，约 30 秒）
python3 scripts/ci.py --with-coverage  # 追加 128 条 TC 逐条执行（约 20 分钟）
python3 scripts/ci.py --with-release   # 追加四平台发布归档 + checksums + 篡改自检
python3 scripts/ci.py --race           # 单测加 -race（需 cgo 与 C 编译器）
```

| 步骤 | Windows | macOS | 说明 |
|---|---|---|---|
| 编码守卫 / 追踪闭合 / 注释守卫 / vet / gofmt | ✅ | ✅ | 与平台无关 |
| `go test ./...` | ✅ | ✅ | 默认不开 `-race`（Windows 无 gcc） |
| 四平台构建矩阵 + 元数据校验 | ✅ | ✅ | `CGO=0` 全平台交叉 |
| 本机平台制品冒烟 | ✅ windows | ✅ darwin | 只跑能在这台机器上执行的制品 |
| Windows 桌面包 + 兜底冒烟（逐项实跑，本轮 53 项）+ 托盘自检 9 项 + 安装/卸载往返 | ✅ | ⛔ 跳过 | 需要 PowerShell 与 Win32 |
| macOS `.app` / DMG | ⛔ 跳过 | ✅ | 需要 `diskutil`（旧系统 `hdiutil`）/`codesign` |

> Linux 上没有这一行：脚本在 Linux 上直接以退出码 2 拒绝运行（ADR-0005），不再"跑一半、
> 跳一半，最后打印一屏绿"——那是最容易让人误以为受支持的输出。

"跳过"不算失败，但会在汇总里单列——**双平台制品只验了构建与元数据，运行时行为必须在目标
平台跑同一条命令**。每次运行写 `dist/reports/ci-report.json`，加 `--markdown docs/reports/ci-report.md`
可留成文档可引用的表（本仓库的最近一次：[`docs/reports/ci-report.md`](../reports/ci-report.md)）。

实测（2026-12-15，macOS arm64 本机，Go 1.27.5）：`--quick` **23 步**、静态检查与单测全过约 30 s；
默认全量 **43 步**（本机 35 通过 / 0 失败 / 8 跳过，约 76 s；跳过项按平台与宿主能力判定，见下），
加 `--with-coverage` 变 **44 步**、约 1200 s（TC 覆盖那一步独占 980 s 左右）。
> **v1.31.4 变化（2026-12-13）**：默认步数 **36 → 39**（新增 4 步、删掉旧的「安装/卸载脚本」1 步），
> 新增「安装包脚本语义自检」「安装包脚本语义」（任意平台）与「Windows 安装包（Inno Setup 7.1）」
> 「安装包端到端（静默装/卸 + 卸载项 + 数据保留）」（Windows）。直接原因是用户要求 Windows 交付
> Inno Setup 7.1 安装包：zip 是绿色版，装完在「设置 → 应用」里找不到；PowerShell 安装脚本能补，
> 但要先解压再开窗口。新增 `packaging/windows/installer.iss`（按用户装、与旧安装同目录、
> 卸载前关自启、自启默认不勾）、`packaging/windows/build-installer.ps1`（定位 ISCC；7.1+ 由 `#if Ver` 在编译期断言 → 编译 →
> 回读 PE 头 + `.sha256`）、`scripts/gates/check-inno-installer.py`（静态 17 条 + 4 个负向对照；
> Windows 上静默装到临时目录、查文件/开始菜单/卸载项，再静默卸载并确认
> `%APPDATA%\codefree2api` 没被动过）。升级通道由固定 `AppId` 保证（换掉会出现两份卸载项）。
> **同轮废弃 PowerShell 安装**：`deploy/windows/{install,uninstall}.ps1` 与
> `scripts/gates/check-installer.py` 删除，zip 由 8 条降到 6 条；老用户用手里旧 zip 的脚本卸掉旧安装后
> 再装 setup.exe（安装包会检测旧卸载项并提示）。**诚实边界**：安装向导正文英文（官方发行版不含
> 简体中文 `.isl`，本轮不引第三方语言包）；未代码签名（SmartScreen 提示）；本机 macOS 没有
> `ISCC.exe`，真编译与真装/卸只在 Windows CI 上跑，本机只做静态语义与负向对照。
> **v1.31.3 变化（2026-12-13）**：默认步数 **34 → 36**，新增「DMG 布局校验自检（坏样本必须被
> 报出来）」（任意平台可跑）与「DMG 布局回读（.DS_Store 坐标 / 背景 / 窗口）」（macOS 打包后）。
> 直接原因是用户打开交付的 DMG 发现布局不对：图标堆在左上角、没有背景与箭头。查下来**设计本身
> 没问题**——`bundle.sh` 的 AppleScript 设了 600×422 窗口、app/Applications 各在 (150,200)/(450,200)、
> 96px 图标、图片背景，问题在**写入静默失败**：Finder 的 `disk "<卷名>"` 按名字匹配，本机已有同名
> 卷时新盘会挂成 "CodeFree 2API 1"，布局被写进旧卷，而 osascript 仍返回 0，脚本又用 `|| true`
> 吞掉错误，最终 UDZO 里没有 `.DS_Store`，Finder 退回默认视图。修法四条：① 建盘前卸载同名残留卷；
> ② 卷名从实际挂载点取、由 argv 传给 AppleScript，不再写死；③ 布局没落进 `.DS_Store`（或卷卸不掉、
> 转换后 `.DS_Store` 丢失）就**失败退出**，不再交付布局缺失的 DMG；④ 新增 `scripts/gates/check-dmg-layout.py`：
> 直接解析 `.DS_Store` 的 Bud1 容器与 B 树，断言 Iloc 坐标、窗口尺寸、背景类型/alias、图标大小与
> 排列方式，再把背景图尺寸与 `/Applications` 链接一起验——负向对照覆盖"坐标跑偏 / 窗口变宽 /
> 背景退回纯色"三类坏样本。**诚实边界**：本机按"挂同名卷"复现了坏包并验证修复，但 GitHub
> macOS runner 上 Finder 能否写布局要等本轮 CI 真跑；背景图与文字的**视觉**效果仍属人眼项（§9.6）。
> **本次布局调整后的变化（2026-12-13）**：新增「布局守卫负向对照」与「仓库布局（dist 四桶 /
> 目录归属 / 旧路径不得复活）」两步，紧跟追踪闭合之后——目录规则从文档约定变成机器门禁。
> 同一轮还修掉三处"换台机器就红"的门禁自身缺陷：`build-matrix.py` / `check-migration.py` 把
> 「/healthz 有应答」当就绪（快机器会抢在数据库打开与首个健康快照之间读到 503，随后断言
> `/v1/models` 未返回模型）、`check-console-browser.py` 在 503 分支里忙等且把被信号杀死的浏览器
> 判成产品失败、`bundle.sh` 把"宿主不允许建盘映像"判成打包失败。现在三处都按真实原因分类：
> 就绪等 200、浏览器信号死亡与建盘被拒记环境跳过（退出码 3）。
> **v1.29.8 变化**：默认步数 **20 → 21**，新增第 3 步「脚本语法（`scripts/` 与 `build/` 的 python
> 全部可编译）」。加这一步的直接原因很丢人：改 `check-package-smoke.py` 时往双引号字符串里塞了
> 一句带 ASCII 双引号的 `print`，本机改完没再跑就提交——Go 编译全绿、门禁全绿，Windows runner
> 上 `SyntaxError: invalid syntax. Perhaps you forgot a comma?` 才炸。`python -m compileall`
> 只编译不执行、秒级、任何平台可跑，这类错误不该留给 3 分钟的冒烟或远端去发现。
> **v1.29 变化**：默认步数 **16 → 17**，新增第 2 步「包边界（internal 核心包不依赖 platform 层）」——
> 判据来自 `go list -deps` 的真实依赖图（间接依赖也算），实现为 `scripts/gates/check-package-boundary.py`，
> 与 GitHub Actions 的 `platform-isolation` job **同源**（一份实现两处调用，避免本地绿、CI 红的漂移）。
> 加这一步的直接原因：v1.29 首版让 `internal/auth` 直接 import `internal/platform`，本地门禁没有这条，
> 一推到 GitHub 就被拦下。
> **v1.28 变化**：默认步数 **14 → 16**（`--list` 可打印真实 sid 列表）。新增「macOS .app 离线组装（`--no-sign`）」与
> 「`.app` 结构校验（7 项 + 4 个负向对照）」，Windows 上**不再跳过** `.app` 组装——只剩「签名 / DMG」必须 macOS。
> 另有 `--only <sid,...>`：只重跑刚改的几步，未选中的步骤显式记为「按 --only 过滤」的跳过，汇总数字不会假装全跑过。
> **v1.28 的另外三个「跑不起来」是被这一轮顺手修掉的**（都不是新功能，而是让门禁能在
> 「本机正跑着自己的产品」这种常态下说真话）：
> 1. **打包步骤不再要求先退出网关**：Windows 锁住正在执行的 exe，固定暂存目录
>    `dist/staging/win-package-<arch>` 删不掉——现在改成带时间戳的备选暂存目录继续打包（制品内容一致），
>    只打一条 `Write-Warning`；以前的失败长得像 `Remove-Item … Access denied` 堆栈。
> 2. **`go test ./...` 不再被单实例锁误伤**：Windows 互斥体名此前与数据目录无关，于是任何
>    `run()` 都会「已有实例」以 0 退出（报错像"服务起不来"）。修了命名（见 §9.4），并给
>    `cmd/server` 加了 `newSingleton` 测试接缝。
> 3. **冒烟不再打错进程**：`FindWindowW(class, None)` 取的是**第一个**同类窗口，本机跑着用户的
>    网关时，投出去的 `WM_COMMAND` 会打在别的进程上——它就真退出了、还把开机自启打开
>    （v1.28 实测踩到：`%APPDATA%\…\Startup\codefree2api.cmd` 多出来一条）。现在按
>    「窗口类名 + 子进程 PID」枚举匹配（`EnumWindows` + `GetWindowThreadProcessId`）。
> 结论：这条 17 步流水线现在**可以在网关运行中整跑**（本轮实测 16 通过 / 1 跳过 / 0 失败，126.1 s）。
Windows 上 `go test ./...` 会在收尾报 `go: unlinkat … Access is denied` 并以 1 退出，脚本按
"无 FAIL 行且只有这一条 go: 报错"识别为**已知噪音**并记进备注——否则一键脚本在 Windows 上永远红。

**为什么单有 `build-all` 不够**：它只证明"命令没报错"。制品是不是真对应 `GOOS/GOARCH`、是不是真
`CGO_ENABLED=0`、是不是真能起来，需要另算——四个制品其实是同一个架构、某个目标悄悄用了 cgo，
这两类事故都只在目标平台才炸。`scripts/build/build-matrix.py` 因此做三件事：读 `go version -m` 断言
内嵌 `GOOS/GOARCH/CGO_ENABLED=0`、按文件头魔数确认格式（Windows `MZ`、macOS Mach-O）、对本机可
运行的目标做真冒烟（`-version` → 起服务 → `/healthz` 200 → `/v1/models` 非空 → 退出）。

实测（2026-12-11，本机 windows/amd64，Go 1.26.12）：

| 目标 | 字节 | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|
| `windows/amd64` | 12,349,440 | windows/amd64 | 0 | ok | **通过**：`/healthz` 200、`/v1/models` 4 条 |
| `windows/arm64` | 11,436,544 | windows/arm64 | 0 | ok | 未执行（本机无法运行） |
| `darwin/amd64` | 12,349,136 | darwin/amd64 | 0 | ok | 未执行（本机无法运行） |
| `darwin/arm64` | 11,668,578 | darwin/arm64 | 0 | ok | 未执行（本机无法运行） |

> 上表随源码变化，**权威值是脚本产出的 `docs/reports/build-matrix.md`**（含 sha256 前 16 位）；本节数字为
> v1.23 时的快照，核对以制品为准。

完整摘要与时间戳见 `docs/reports/build-matrix.md`（脚本制品，勿手改）。守卫本身也做了反向自检
（把 windows 制品按 darwin 判必须 `False`、反之亦然），避免"检查器永远通过"——与 §11.2-7 的注释守卫
负向用例同一思路。

**已知边界**：本机无 `make`，`make matrix` 的 recipe 以等价命令直接执行；`docs/reports/build-matrix.md`
每次运行覆盖，不带时间戳字段，历史结果只能从 `dist/reports/build-matrix.json` 的变更里追溯。**边界要说清**：这三行
"未执行"是"这台机器跑不了"，不是"通过"；darwin 制品的运行时行为、`-race`（需 C 编译器，本机无
gcc/clang）都仍属未验证项（TC-OPS-03、TC-BLD-02 的跨平台运行时部分）。

### 11.1.1 编码与换行约定（可执行守卫）

构建脚本对本仓库是"跨平台可执行文件"，编码问题会以极难排查的方式失败，因此设为硬约束：

| 约定 | 原因 | 守卫 |
|---|---|---|
| 除 `*.ps1` 外的文本文件**不得带 UTF-8 BOM** | `go.work`/Makefile 带 BOM 会让 `go` 报 `unexpected input character '\ufeff'`、`make` 报 missing separator；JSON 直接解析失败 | `scripts/gates/check-encoding.sh` / `.ps1` |
| `*.ps1` **允许且建议带 BOM** | Windows PowerShell 5.1 会把无 BOM 脚本按 ANSI 解码，中文注释与提示变乱码 | 同上（显式豁免） |
| `*.sh`、`*.go` 必须 **LF** | CRLF 会让 shebang 变成 `bash\r`，脚本无法执行；`gofmt` 也会改写整文件 | 同上（按字节数比对 `tr -d '\r'`） |

- 入口：`make lint` 首步执行守卫；CI `build` job 第一步执行 `bash scripts/gates/check-encoding.sh`（三个 runner 都跑）。
- 本轮守卫首次运行即抓出**真实缺陷 7 处**：4 篇 ADR + `workspace-layout.md` + `README.md` 带 BOM，`scripts/dev/dev.sh` 为 CRLF（在 macOS/Linux 上根本起不来）。已全部修复。

### 11.1.2 发布打包与摘要校验（TC-BLD-05）

`make release VERSION=1.9.0`（或 `python3 scripts/release/make-release.py --version 1.9.0`）把四平台二进制打成
用户能直接下载的归档，并生成可校验的摘要：

| 归档 | 格式 | 内容 |
|---|---|---|
| `codefree2api_<ver>_windows_amd64.zip` | zip | `codefree2api-server.exe` + `README.md` + `快速开始.txt`（包内建子目录，避免解压散落） |
| `codefree2api_<ver>_windows_arm64.zip` | zip | 同上 |
| `codefree2api_<ver>_macos_amd64.tar.gz` | tar.gz | `codefree2api-server`（0755）+ `README.md` + `快速开始.txt` + `install-autostart.sh` / `uninstall-autostart.sh`（0755） |
| `codefree2api_<ver>_macos_arm64.tar.gz` | tar.gz | 同上 |

> **2026-12-11 补：CLI 归档之前只塞了仓库 README**——它的"文档索引"指向 `docs/…`，而归档里没有
> `docs/`，等于给最终用户一堆死链；macOS 那边尤其糟：只有一个 `tar.gz`，没有任何"怎么装、怎么首次
> 放行、数据在哪"的说明。现在每个归档都有**平台专属的 `快速开始.txt`**（Windows / macOS 两份，
> 源文件在 `packaging/quickstart/`），离线可读、不含死链；仓库侧另有面向用户的
> [`docs/guides/install-and-deploy.md`](../guides/install-and-deploy.md)。

外加 `checksums.txt`（`<sha256>  <文件名>`，`sha256sum -c` / `shasum -a 256 -c` 通用）与 `manifest.json`
（版本、Go 版本、每个归档与其中二进制的摘要、字节数、目标三元组）。

CI 标签发布还会把 Windows 桌面 `desktop.zip` / `desktop_setup.exe` 与 macOS DMG 先并入
`dist/release/`，再由同一个 `make-release.py` 写入 `checksums.txt` 和 `manifest.json` 的 `extras`；
同一次运行的 CLI 与桌面制品统一使用 `scripts/ci/release-version.sh` 生成的版本号（标签名或
`ci-<commit 前 7 位>`）；标签名必须与根目录 `VERSION` 一致，`build-and-probe` 也复用同一脚本，
不会再出现 CLI 用标签名、安装包却用 `ci-<run_number>` 的混用。

**验证是双向的**：打包后脚本会把每个归档**重新打开、解出二进制、重算 sha256** 与构建制品比对；再独立
解析 `checksums.txt` 逐条复核；还会做一次**篡改自检**——拷一份归档追加一个字节，校验必须报错。
只有这三步都过，脚本才以 0 退出。

实测（2026-12-11 重打包，Go 1.26.12，windows/amd64 构建机）：

| 归档 | 大小 | 二进制 sha256（前 12） |
|---|---|---|
| `codefree2api-1.9.0-windows-amd64.zip` | 5,226,990 B | `f0c132e0f0f4` |
| `codefree2api-1.9.0-windows-arm64-desktop.zip` | 4,787,636 B | `20afa297b0b8` |
| `codefree2api-1.9.0-windows-arm64.zip` | 4,721,731 B | `ae318a6fb827` |
| `codefree2api-1.9.0-darwin-amd64.tar.gz` | 5,192,313 B | `56282ac03d07` |
| `codefree2api-1.9.0-darwin-arm64.tar.gz` | 4,849,502 B | `83cfd7e445e7` |

`checksums.txt` 四条：`f0c132e0f0f4…`（windows-amd64）、`ae318a6fb827…`（windows-arm64）、`56282ac03d07…`（darwin-amd64）、`83cfd7e445e7…`（darwin-arm64）；桌面包两个架构：`…-windows-amd64-desktop.zip` 5,297,652 B / `f8e7143f84d8…`、`…-windows-arm64-desktop.zip` 4,787,636 B / `20afa297b0b8…`（后者本机跑不了，靠 PE 头 `Machine=0xAA64`+`Subsystem=2` 断言）。

> **2026-12-11 修正：打包改成可复现的**。此前 zip 条目时间取文件 mtime、tar 条目取 mtime、gzip 头写当前时间，
> 于是**同一份源码打两次得到两个 sha256**——`checksums.txt` 只能证明"这一次的字节"，没法让用户重算复核。
> 现在所有归档的时间戳钉死（zip 用 1980-01-01、tar 与 gzip 头用 0），实测连续打两次，5 个归档与
> `checksums.txt` **逐字节相同**。顺带修掉一个更值钱的 bug：`make-release.py` 里 `writestr` 用的 `ZipInfo`
> 默认是 `ZIP_STORED`，windows 归档其实**没压缩**（12.3 MB ≈ 二进制大小），改成 `ZIP_DEFLATED` 后降到 5.2 MB。

**离线可复现（本轮踩到的坑）**：darwin 目标会经由 `modernc.org/libc` 引入 `github.com/google/uuid`，本机模块缓存若缺这一项，
`GOOS=darwin` 构建就会去 `proxy.golang.org` 拉包（本机不可达）而失败，**windows 目标却照样成功**——于是很容易误以为"打包没事"。
本轮的可用写法是 `GOMODCACHE=%TEMP%\go-mod`（含 uuid 的完整缓存）+ `GOPROXY=off` + `GOWORK=off`（`go.work` 不存在但 `-mod=mod` 在 workspace 模式下会被拒）。
这属于环境事实，写进文档是为了下次失败时先查缓存，而不是去怀疑代码。

另用**独立实现**复核了一遍摘要（PowerShell `Get-FileHash` 对 `checksums.txt` 四行全 `OK`），并把
`windows-amd64` 归档解压到全新目录直接运行：`-version` 输出 `1.9.0 (windows/amd64, go1.26.12)`、
`/healthz` 200、`/v1/models` 4 条——说明制品静态链接、不依赖 VC 运行库或 Go 环境（`TC-BLD-03` 的
"解压即用"部分：无控制台窗口已验（PE 子系统），托盘图标已内嵌（自检证明非默认句柄），**exe 文件图标本轮也进了 PE `.rsrc` 段**（`RT_GROUP_ICON` 1 组 + `RT_ICON` 7 张，`scripts/gates/check-exe-icon.py` 逐字节比对源图，见 §11.1.4），但"长什么样/点了有没有反应"仍属人工，见 R-12）。

**边界**：归档**未签名、未公证**（Windows 无 Authenticode，macOS 无 codesign/notarization），
Windows 上仍是控制台子系统可执行文件（`-H windowsgui` 属形态 B，T-M5-02）；`checksums.txt` 用来让用户
校验下载完整性，不等于发布者身份认证（R-06/R-07）。

### 11.1.3 桌面端打包（T-M5-02 / T-M5-03）

五个脚本，各自都有"制品是不是真的对"的回读校验，而不是"命令没报错"：

| 脚本 | 做什么 | 内建校验 |
| --- | --- | --- |
| `packaging/windows/package.ps1` | `-tags desktop -H windowsgui` 构建；exe 图标来自包目录里已提交的 `rsrc_windows_{amd64,arm64}.syso`（`cmd/winres` 生成，`check-winres.py` 保证与 `packaging/icons/app.ico` 字节一致），`go build` 自动链进 PE `.rsrc`；打包后额外断言 `.rsrc` 节存在（防 syso 被误删后交付空白图标）→ 组装 zip（exe / 快速开始.txt / config.yaml.example / install-autostart.cmd / uninstall-autostart.cmd / VERSION.txt，共 6 条，exe 在根层与原版一致；v1.31.5 起 zip 是纯绿色版，不再带 PowerShell 安装脚本） | PE 头 `MZ` + `PE\0\0` + `Subsystem==2`；重开 zip 确认 exe 在包内**并核对条目数**；输出 `.sha256` |
| `packaging/windows/installer.iss` | Inno Setup 7.1 脚本：按用户装到 `%LOCALAPPDATA%\Programs\codefree2api`、开始菜单、自启任务（默认不勾）、卸载前先结束运行中的实例（`taskkill` 不带 `/F`，发 WM_CLOSE 让程序自己收尾）再关自启；`CloseApplications=force`；产品名/二进制/安装目录/开始菜单来自 `packaging/product.json` 生成的 `product.iss`，版本/架构/源目录/输出目录由 `/D` 传入 | `check-inno-installer.py --script` 钉住 17 条语义（按用户装 / 目录与旧安装一致 / 卸载前关实例 / 卸载关自启 / 自启默认不勾 / 7.1+ 编译期断言），4 个负向对照证明断言真会报错 |
| `packaging/windows/build-installer.ps1` | 定位 ISCC（7.1+ 由 `installer.iss` 的 `#if Ver` 在编译期断言；ISCC.exe 的 FileVersion 官方没填）→ 校验源目录四件 → 编译 → 回读 setup.exe（MZ / ProductName）+ 写 `.sha256`；没装 Inno 时退出码 3（"跳过"而不是"失败"） | Windows CI 上真编译；`scripts/gates/check-inno-installer.py` 再静默装/卸一遍（非 Windows 只跑 `--script`） |
| `packaging/macos/bundle.sh` | 组装 `.app`（Info.plist / launcher.sh / stop / LaunchAgent 模板 / `AppIcon.icns`）→ ad-hoc 签名 → DMG；`--no-sign` 只组装 + 跳过签名/DMG（任意平台可跑，非 macOS 时用临时本机二进制生成 LaunchAgent 模板） | `codesign --verify --strict`；非 macOS 且未给 `--no-sign` 时拒绝执行（退出码 2）；图标文件缺失时**报错退出**而不是静默跳过 |
| `scripts/gates/check-dmg-layout.py` | 挂载 DMG 并解析 `.DS_Store`（Bud1 容器 + B 树），断言窗口 600×422、app/Applications 坐标 (150,200)/(450,200)、96px 图标、图片背景 alias、排列方式 none；同时验 600×400 背景图与 `Applications→/Applications` | 布局字段任何一项不符退 1；解析不了 `.DS_Store` 退 1；非 macOS/挂载失败退 3；`--self-test` 用合成坏样本（坐标跑偏/窗口变宽/背景退回纯色）证明断言会报错 |
| `scripts/gates/check-macos-bundle.py` | 校验 `.app` 结构 7 项：骨架 / Info.plist 关键键（含 `CFBundleIconFile`）/ ICNS 魔数+长度自洽+与源文件逐字节一致 / Mach-O 且 `GOOS=darwin`+`CGO_ENABLED=0` / LaunchAgent 模板字段 / `launcher.sh` 等就绪（`/healthz` 或 `console_url=` 行）+ `stop` 发 SIGTERM / `快速开始.txt` 不吹没有的菜单栏 | 内置 **4 个负向对照**（砍 `CFBundleIconFile`、图标裁成 1 张、二进制换成文本），每个都必须报红，否则判校验器失效；只验结构，Finder 观感仍属人工 |
| `deploy/{windows,macos}` | 自启安装/卸载 | 自启配置由二进制 `-print-autostart` 生成，脚本不重复实现；Linux 的 systemd 单元已删除（ADR-0005） |
| `scripts/gates/check-package-smoke.py` | **开跑前先清 `%TEMP%\\pkg-smoke-*` 里上一轮残留的实例**（脚本被杀时子进程会变孤儿：既占端口，又会把**托盘图标**留在通知区域，让人分不清看到的是哪个程序；清理判据只看 exe 路径前缀，绝不按进程名乱杀）→ 解压发布 zip → 跑包内 exe → 查 `/healthz` 与 `/console/` → 自启开/关 → 原样执行"启动"脚本 → `-desktop-selftest` → **按「窗口类名 + 子进程 PID」投递 `WM_COMMAND`，验证菜单动作真执行** → 验 plist/Info.plist 可解析、`launcher.sh` 过 `bash -n` | 逐条 OK/FAIL，任一失败退出 1；自检退出码 3 记"跳过"而非失败；`--skip-menu-actions` 可跳过投递实验（找不到窗口站时用），**只支持 Windows 执行**（非 Windows 打印跳过原因并退出 0，便于 CI 无条件调用） |
| `scripts/build/gen-icons.py` | 用 Pillow 确定性画出 `tray.ico` / `IconTemplate*.png` / `Icon.icns` / 预览图，并把 `.ico` 复制进 `src/internal/desktop/assets/` 供 `go:embed` | 输出后可直接肉眼看 `preview-128.png`；同一份几何定义保证四份制品不漂移 |

`package.ps1` 只能证明"包的结构对"，证明不了"包里的 exe 起得来"——这两件事经常一起被当成"打包通过"。
`check-package-smoke.py` 就是补这一段的：它跑的是**解压后的制品**，不是 `dist/` 里的中间文件。
CI 的 Windows 作业在打包之后立刻调用它（真实跑，断言数随用例增删，本轮 53 项，见 §9.5）。

四条容易踩的坑，都已在脚本里修掉并写在注释里：

1. `-H windowsgui` **必须写在 `-ldflags` 里面**。写成 `go build -H windowsgui` 会得到
   `flag provided but not defined: -H`——第一次跑打包就撞上了；
2. Windows PowerShell 5.1 读**无 BOM** 的 UTF-8 脚本会按 ANSI 解码，中文注释被打乱后还会连带
   把 here-string 解析坏掉（报的是"Unexpected token"这种完全不相干的错）。所以 `*.ps1` 一律带 BOM
   （与 §11.1.1 的编码策略一致，守卫脚本按扩展名放行）；
3. 桌面包名必须带 `_desktop` 形态后缀。`scripts/release/make-release.py` 的 CLI 归档已经占了
   `codefree2api_<ver>_windows_amd64.zip`，两个脚本都往 `dist/release` 写，同名时**双方都成功**、
   后跑的静默覆盖前一个——这种错在 CI 里完全看不出来；
4. **GUI 参数必须真的被 `flag` 解析器接受**。开机自启命令写的是 `exe -desktop`，而 `-desktop`
   这个名字一度**没有注册**——`flag` 包遇到未定义参数直接报错退出，于是"自启已开启"但登录后
   什么都没起来，界面上还看不出问题。打包制品冒烟把它撞了出来（`启动失败：flag provided but not defined: -desktop`）。
   现在 `-desktop` 是合法参数（GUI 仍由构建标签决定，它只作显式声明），并有 `TestDesktopFlagAccepted` 守住；
   在**没有桌面端的构建**里带 `-desktop` 启动，会向 stderr 明说"本构建不含桌面端"。
5. **命令表必须在弹菜单之前就绪**。`initActions()` 之前只在 `showMenu()` 里填「命令 ID → 动作」，
   于是收到外部投递的 `WM_COMMAND` 时查不到动作、**静默丢弃**——界面上没有任何异常，日志也没有。
   真实鼠标点击一定先弹菜单，所以这个缺陷只在自动化/辅助工具投递命令时暴露。冒烟的
   "外部投递"一节就是为此写的，并做过负向对照（摘掉该调用后它报 4 项失败）。
6. **桌面动作的"出口"要能被测试替换**。"打开控制台/数据目录"原来直接 `ShellExecuteW`，于是这类动作
   的验证只能靠人点（真调用会弹窗、会打断操作者、也不能进 CI）。把出口提成 `var openTarget`，
   单测换成记账函数即可断言"送出去的是哪个字符串"；负向对照同时覆盖"不该开的别开"。
7. `schtasks.exe` 的输出是**代码页编码**（中文 Windows = CP936），直接当 UTF-8 拼进提示就是
   `错误: 拒绝访问` 变 `����: �ܾ����ʡ�`。`desktop_windows.go` 里用 `MultiByteToWideChar(CP_OEMCP)`
   转一道再拼（不引新依赖，已有 `kernel32` LazyDLL）。这条提示恰是用户被组策略拒绝时唯一能看到的信息。
8. **包内文本文件一律用 `Write-TextFile` 写无 BOM 的 UTF-8**。`Set-Content -Encoding UTF8` 在
   PowerShell 5.1 会加 BOM，而 `config.yaml.example` 是要被用户复制成 `config.yaml` 再交给 Go 解析的——
   BOM 会让 `KnownFields(true)` 报一个看不懂的 YAML 错误；「快速开始.txt」带 BOM 在部分编辑器里首行还有幽灵字符。
   打包脚本因此自带 `Write-TextFile`（`UTF8Encoding($false)`）并在冒烟里逐条断言 `BOM=False`。
9. **`config.yaml.example` 必须覆盖全部真字段**（`fileConfig` 的 14 个 yaml 键，含 `local_auth_file`），
   且默认值注释成"不填就是这值"。它同时是用户文档与配置契约，字段增删不跟着改，用户照着填就会踩
   `unknown field`。
   上一版这条是**已知缺口**：示例内嵌在 `package.ps1` 的 here-string 里，Go 测试读不到，只能人工核对。
   本轮把示例挪成独立文件 `deploy/windows/config.yaml.example`（打包脚本 `Get-Content -Raw` 读它），
   缺口由 `src/internal/config/example_test.go` 三个用例闭合：
   - `TestConfigExampleDocumentsEveryKey`：反射取 `fileConfig` 的 yaml 标签，逐个要求在示例里出现
     （生效行或注释行都算，因为"能不能配"和"要不要改默认"是两件事）；
   - `TestConfigExampleParsesStrictly`：用与 `loadFile` 相同的 `KnownFields(true)` 解一遍，
     保证"照着示例改"不会因为示例自己有拼写错误而启动失败；
   - `TestConfigExampleImportLocalAuthOff`：示例里 `import_local_auth` 必须显式 `false`，
     与默认值、与原版 `-help` 的 flag 默认值三者一致（示例写成 `true` 会让"复制示例"和"不写"
     产生不同行为，这种不一致最难查）。
10. **端口不能写死，清理要能自证**。v1.29 首次上 CI 后本机复跑撞到"假红"：上一轮失败留在
    7865/7393 上的实例（`terminate` 之后实测仍在监听）让下一轮在"起得来"上失败，看起来像产品坏了。
    现在三处端口都走 `pick_free_port()`（被占用就往上找，并打印换端口的原因），子进程收尾走
    `stop_process()`：`terminate → kill → taskkill /F /T` 逐级加码，最后**用端口是否释放**判"真收干净"，
    并把它做成断言（`主实例已清理（端口释放）` / `自启载荷实例已清理`）。残留从此是显式红项，
    而不是"看起来是别的东西坏了"。
11. **就绪预算别写死 15 s**。`scripts/build/build-matrix.py` 与 `scripts/gates/check-migration.py` 原来都只等 15 s，
    本机够、runner 上不够（刚链接出来的二进制 + 冷缓存 + macOS 首次运行检查）。表现是一条
    `ready:false`，读起来像"制品起不来"。现在默认 60 s，可用 `CODEFREE_WAIT_READY` 再放宽，并且失败时
    打印子进程的退出码与输出尾部——"崩了"和"只是慢"必须能分开。
12. **自启有两条落地路径，冒烟必须两条都认**。有权限时注册计划任务（`schtasks /Create … /SC ONLOGON`），
    被组策略/权限拒绝时退回"启动"文件夹脚本。冒烟原来只找 `Startup\codefree2api.cmd`，于是在 GitHub 的
    Windows runner 上（schtasks 成功、脚本不存在）假红成"没有制品"。现在脚本存在性与 `schtasks /Query`
    两条一起判，落在计划任务时**显式跳过**"原样执行登录脚本"（不 `/Run`，避免与冒烟自己抢端口）。
13. **macOS 自带 bash 3.2 会把紧跟其后的中文当成变量名的一部分**。`bundle.sh` 的 heredoc 里写着
    `版本 $VERSION）`，在 macOS 上就变成 `VERSION）: unbound variable`（`set -u` 当场退出）；同一行在
    Windows 的 Git Bash 上没问题，所以本机一直是绿的。凡是"变量后面紧跟中文标点"的地方一律写成
    `${VERSION}`——这是"本机能跑 ≠ 目标平台能跑"最便宜的一个例子。
14. **日志里不要写绝对路径，而且检查要能识破 8.3 短名**。"留档库已就绪"原来把库文件的
    绝对路径写进 `gateway.log`，而日志本身就在数据目录里——目录一搬，旧机器的路径就跟着过去了；
    `scripts/gates/check-migration.py` 按"数据目录里不该出现旧绝对路径"扫字节，于是 Linux/macOS 上红、
    Windows 上绿：Windows 上进程把临时目录解析成 `CONSTA~1` 短名，长路径的字节扫描扫不到。
    两处都改：① 产品侧只记文件名（`file` 字段），绝对路径会顺带泄露用户名，本来就不该进日志；
    ② 检查侧把路径的长名/短名/两种分隔符都当针，扫不到短名就说明检查自己是瞎的。
    负向对照做了：造一个"用短名写出来的泄漏文件"，新扫描能命中，干净文件不误报。
    修的时候别只修看得见的那一处——`cmd/server` 里同类字段一共 5 个（`data_dir`、
    `sqlite_path`、`auth_file` 两处、`local_auth_file`），第一次只改了 `store` 那条，
    CI 下一轮照样红在"授权文件权限已收紧"上；现在全部过 `filepath.Base`，
    `TestRunLifecycle` 也加了一条"日志不得含数据目录绝对路径"的断言。

调用方式（Windows 本机无 `make`，直接调脚本；`make` 目标只是同一行的封装）：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File packaging\windows\package.ps1 -Version 0.1.0
python scripts\check-package-smoke.py            # 再验一次制品：解压后真跑
```

```bash
DRY=1 make app          # 任意平台：只打印 .app 结构与 Info.plist
bash packaging/macos/bundle.sh --version 0.1.0   # 仅 macOS：真打包
```

### 11.1.4 Windows exe 文件图标（`.syso`，纯 Go 生成）

`-H windowsgui` 只决定子系统，不决定图标。exe 的文件图标只能来自 PE 的 `.rsrc` 段，而 Go 只认
"与包放在一起的 `.syso`（COFF 目标文件）"，不认 `.rc`。本机没有 `windres` / `rc.exe`（也没有
mingw 与 Windows SDK），所以**按 COFF/PE 规范自己拼字节**，不引入外部工具链：

| 环节 | 位置 | 说明 |
|---|---|---|
| 生成器 | `src/cmd/winres/main.go` + `src/cmd/winres/app.manifest` | `.ico` → `RT_ICON` + `RT_GROUP_ICON`，同时嵌入 `app.manifest` → `RT_MANIFEST`（PerMonitorV2 DPI + Common-Controls v6）→ `.rsrc` 段 → COFF 目标文件 |
| 制品 | `src/cmd/server/rsrc_windows_amd64.syso`、`…_arm64.syso` | 按架构分开：COFF 机器类型（`0x8664` / `0xAA64`）与重定位类型（`ADDR32NB` 3 / 2）都不同 |
| 源图 | `packaging/icons/app.ico`（16/24/32/48/64/128/256） | 由 `scripts/build/gen-icons.py` 画；托盘那份 `tray.ico` 不含 256，两者分开 |
| 单测 | `src/cmd/winres/main_test.go` | 6 例：ICO 解析（含坏输入）、资源树布局、重定位位置与对齐、COFF 头/符号表字段、`-check` 能抓"改了图没重新生成" |
| 核对 | `scripts/gates/check-exe-icon.py` | **另写一份 PE 解析器**读链接后的 exe，逐张比对 `RT_ICON` 字节与源 `.ico` |
| CI | `scripts/gates/check-winres.py`（`ci.py` 的 winres 步） | 一步两件事：`go run ./cmd/winres -check`（生成物同步）+ exe 内 `.rsrc` 核对 |

两个关键点，写在这里是因为它们**错了也不会导致构建失败**：

1. **`OffsetToData` 必须重定位**。资源目录里存的是最终映像的 RVA，而 `.rsrc` 落在哪个 RVA 要等
   链接才知道；所以数据项那一格先写段内偏移，再挂一条 `ADDR32NB` 重定位指向段符号，由链接器
   加成段基址。少了它，`go build` 照样成功，图标却会空白或在大图标视图里画成乱码。
2. **`RT_GROUP_ICON` 才是"说明书"**。只有一堆无主的 `RT_ICON` 时资源管理器不知道拿哪张、多大，
   显示为空白；组图标目录把"哪几张图 / 各自尺寸 / 字节数 / 对应 ID"列清楚。

可复现：`TimeDateStamp` 恒为 0、不含时间与路径，同样输入必然同样字节；因此 `.syso` 可以提交进
仓库，同时用 `-check` 守住"图标改了但 `.syso` 没重新生成"。

实测（2026-12-11，Windows amd64 构建机，两个架构都过）：

```text
[amd64] cli-amd64.exe（资源段 22096 B）
    16×16 … 256×256  bytes=9991  ✓ 与源图一致
✓ Windows 资源核对通过（58 项断言）
```

**已证明**：资源树结构合法、七张图字节与源 `.ico` 一致、两个架构都能链接、exe 仍能启动。
**未证明**：Explorer/Alt+Tab 里的实际观感与缩放效果——这一项只能人眼验收，写进 §9.6 清单。

### 11.2 测试计划

1. **单元**（`cd src && go test ./...`）：转换层纯函数表驱动（anthropicMessagesToChat / itemsToChatMessages / stop_reason 映射 / 别名解析 / sseReader 含 `[DONE]`、半包、CRLF）；
2. **与原版对拍（`tests/diff/`，`make diff-test`）**：同一份请求矩阵分别打原版与重写版，逐项比较
   状态码、媒体类型、响应体类别、JSON 键路径、点名字段（详见 §18）；不比较文案与数组元素个数；
3. **双平台一致（`TC-DIFF-06`）**：同一 TC 在 Windows 与 macOS 各执行一次，按 §11.2-3 归一化后
   结果应一致；平台专属差异（数据目录、权限位、单实例机制）显式列入白名单；
4. **OAuth**：真实账号走完 网页授权 / codefree-o 导入（两平台各装一次并登录）/ 环境变量 三模式，验证刷新与登出；**网页授权已于 2026-12-12 用真实账号在 Edge 里点完一整遍（§5.5.2 末段），导入与登出仍未在真实账号上验收**；
5. **平台特有**：
   - Windows：托盘菜单、`-H windowsgui` 无控制台窗口、开机自启（注册表 Run 值；被策略拒时退计划任务或"启动"文件夹脚本）、`%APPDATA%` 数据目录、单实例互斥体；
   - macOS：菜单栏、launchd 自启、深浅模式图标、`open` 路径、`~/Library/Application Support` 权限、bundle 签名与 Gatekeeper 首次放行。
6. **脚本层守卫**：`scripts/gates/check-encoding.sh`（编码/换行）、`scripts/gates/check-traceability.py`（TC 双向
   闭合与编号规范）、`scripts/gates/check-shell-portability.py`（shell 脚本的 BSD/macOS 可移植性，见 §18.9）、
   `scripts/build/build-matrix.py`（四平台制品元数据与本机冒烟）、
   `scripts/gates/check-package-smoke.py`（发布 zip 解压后真跑），前三个接入 `make lint`/`scripts/ci.py`/
   CI 的 `guard` 作业，最后一个接入 CI 的 Windows 桌面作业；
7. **注释规范守卫**（`cd src && go test ./internal/docaudit/ -run TestCommentRules`）：R1 文件头、R2 导出符号与结构体字段、R3 常量组、R4 测试函数四条硬规则；守卫自带负向用例（合成源码必须报出 4 处违规），避免"检查器永远通过"。详见《代码注释审计》。
8. **TC 覆盖报告**（`python scripts/ops/coverage.py --run`，`make coverage`）：把 §15 的 128 条用例逐条标注"自动可跑 / 部分自动化 / 需真凭据 / 需真机 / 需界面 / 依赖未实现功能"，并**真的把可执行的那些跑一遍**，详见 §11.2.1。

### 11.2.1 TC 覆盖报告（T-M4-05）

`go test ./...` 全绿只说明"测试都过了"，不说明 **128 条 TC 里有多少条真被这些测试证明过**。这一层过去是空的：
用例写在 §15，测试写的是别的断言，两者靠人脑维系。`scripts/ops/coverage.py` 把它变成可审的机器数据：

| 组成 | 文件 | 作用 |
|---|---|---|
| 登记表 | `tests/coverage/registry.json` | 128 条逐条声明归属类别 + 指向的测试函数/脚本 |
| 校验器 | `scripts/ops/coverage.py` | 闭合校验 + 引用校验 + 真跑（`--run`）+ 生成 Markdown |
| 报告 | `docs/reports/coverage.md` | 总览、按模块分布、128 条明细、未自动化原因汇总 |

三重校验，缺一条这层就会退化成"文档里写着有测试"：

1. **闭合**：§15 定义的用例集合与登记表必须相等——少一条（漏登记）、多一条（ID 拼错或已删除）都报错；
2. **引用**：`go test` 的 `-run` 正则在目标包内**必须匹配到至少一个真实测试函数**，脚本路径必须存在——
   测试改名后映射立刻变红，而不是静默失效；
3. **真跑**：`--run` 把 108 条可执行检查逐条执行，同一包的用例合并成一批（失败再逐条定位到具体 TC）。

实测（2026-12-15，macOS arm64，`--run` 全量；证据见 [`docs/reports/coverage.md`](../reports/coverage.md)）：

| 归属 | 条数 | 本次执行 |
|---|---|---|
| 自动可跑 `auto` | 86 | 84 条通过；1 条环境跳过；1 条按报告约定不重复执行（`TC-MIG-02`，同一链路由 `ci.py` 的 migexport/migimport 覆盖） |
| 部分自动化 `partial` | 29 | 20 条可执行且通过；2 条环境跳过；其余 7 条依赖真机/真实凭据，仅登记 |
| 需要真实凭据 `creds` | 4 | 未执行（`TC-DIFF-01~03` + 真实成功面） |
| 需要目标平台真机 `os` | 7 | 未执行（macOS 界面/launchd/flock、`-race`） |
| 需要真实界面 `gui` | 2 | 未执行（浏览器流式渲染、Safari/Edge 回归） |
| 依赖未实现功能 `blocked` | 0 | —— 桌面端落地后本类清零（R-12 剩余项转 `partial`） |
| **合计** | **128** | 可执行 107 条：**104 通过 / 0 失败 / 3 环境跳过**；其余 21 条按归属不执行 |

> **v2.22 后的登记表变化**：`TC-SEC-04` 从 `partial` 改为 `auto`（拒绝非回环的表驱动测试），当前分布为
> `auto 87 / partial 28 / creds 4 / os 7 / gui 2`，可执行检查 **108** 条。上表仍是 2026-12-15 的完整运行快照，
> 本轮只重跑了相关 `go test`，**没有**重跑 980 s 的全量 `coverage --run`；下一次 `make ci` 会刷新生成报告。

两个反直觉的读数，比"全绿"有用：

- `partial` 有 29 条，说明**主干断言≠用例全兑现**。例如 `TC-CHAT-06`（`max_tokens` 截断）只测了本地截断分支，
  上游真截断需要凭据；`TC-MDL-03`（别名→canonical）只证明"我们发的是 canonical"，"上游确实收到"要抓包。
- `os` 7 条里 4 条是 `TC-MAC-*` 的界面/权限项。菜单栏已实现，但**"图标真的出现、点击真的生效"
  单测证明不了**，只能靠 §9.6 的人工清单；把它们标成 `auto` 才是真正的自欺。
- `blocked` 已清零；`partial` 的通过只覆盖 note 写明的主干，未执行项仍按 `creds` / `os` / `gui` 分类，不折算成通过。

**边界**：`auto` 通过 = 该测试通过，**不等于**真实上游成功面成立（`creds` 那 4 条正是成功面对拍）；
`partial` 的"通过"只覆盖 note 里写明的主干。报告不会把未执行项写成"通过"。

### 11.3 验收清单（双平台各执行一遍）

- [ ] `curl 127.0.0.1:7864/v1/models` 列出与原版一致的模型（含 `api_capabilities` 字段）；
- [ ] `/v1/chat/completions`、`/v1/responses`（含 `previous_response_id` 链）、`/v1/messages` 非流式 + 流式均通过；
- [ ] Claude Code 以 `ANTHROPIC_BASE_URL` 指向网关可正常对话（流式含 tool_use）；
- [ ] Codex 经 `setup.sh` 接入可正常使用 Responses API；
- [ ] OAuth 三模式可用，token 自动刷新，auth 文件 0600（Windows 用 ACL 限制为当前用户）；
- [ ] SQLite 留档/历史/用量页正常，168h 清理生效；
- [ ] 形态 A：干净 macOS（无 Xcode）/ 干净 Windows（无 VC 运行时）可直接运行；
- [ ] 形态 B：DMG 安装后菜单栏可用；zip 解压后托盘可用且无控制台窗口；
- [ ] 双平台 `/healthz` 字段集一致（`gateway_auth_required` 在两平台都不出现，除非开启鉴权）；
- [ ] 日志无 token/提示词内容（对齐原版安全声明）。

---

## 12. 开发里程碑

> 任务编号与《需求追踪矩阵》§4 主矩阵一一对应；每个任务的验收用例见矩阵对应行。
> 状态取值与 RTM 一致：`待开始 → 待开发 → 开发中 → 联调 → 验收 → 关闭`，延后标 `🔶`。
>
> 本节状态与《需求追踪矩阵》v1.19 同步；`联调` 的含义是"代码已落地并能跑，缺的是真机/真界面
> /真凭据那一层验证"，不是"差不多了"。

| 阶段 | 任务编号 | 内容 | 产出 | 状态 |
|---|---|---|---|---|
| M0（2–3d） | T-M0-01 | 模型目录：内置兜底表 + 发现 + 别名 | `/v1/models` 可用 | ✅ 关闭（内置 4 模型 + E-02 发现 + 别名落库；§15.3 用例全绿） |
|  | T-M0-02 | 配置：四级合并 + 校验 | `config.Load` 通过 TC-CFG-* | ✅ 关闭（27 用例） |
|  | T-M0-03 | 日志（自研 JSON 行 + 大小轮转 + 脱敏）+ `/healthz` | TC-SEC-01 / TC-OPS-02 | ✅ 关闭（日志 10 + api 20 用例，二进制实测） |
|  | T-M0-04 | 优雅退出 + 端口冲突报错 | TC-OPS-01 / TC-OPS-04 | ✅ 关闭（9 用例，含真实端口冲突） |
|  | T-M0-05 | 平台层：数据目录探测 + 单实例锁 | TC-OPS-05 / TC-OPS-07 | ✅ 关闭（三级探测 + 双平台单实例锁；6 用例 + 真实双实例实测） |
| M1（3–4d） | T-M1-01 | OAuth PKCE 弹窗 + 轮询 | TC-AUTH-01~04 | ✅ 关闭（后端 + 回调页 + 控制台按钮/2s×180 轮询；jsdom 16/16） |
|  | T-M1-02 | codefree-o 本地导入（AES 未定则降级，🔶 延后） | TC-AUTH-05/06/13 | 待开发 |
|  | T-M1-03 | environment 模式 | TC-AUTH-10/11 | ✅ 关闭（2026-12-09：`internal/auth` + 3 用例） |
|  | T-M1-04 | token 单飞刷新 + 私有权限原子写 | TC-AUTH-07~09 / TC-OPS-06 | ✅ 关闭（单飞 + 原子写 + 0600 + JWT exp 兜底；11 用例） |
|  | T-M1-05 | 上游签名客户端 + 目录同步（§5.4.1） | TC-MDL-01/02, TC-DIFF-01 | ✅ 关闭（`sign/client/discover` + 每小时刷新 + `POST /console/api/models/refresh`；45+15 例；真实上游 406 实测） |
| M2（4–6d） | T-M2-01 | Chat 适配器（流/非流） | TC-CHAT-01~09 | ✅ 关闭（流/非流 + 三别名 reasoning + usage 终片；真实二进制对 mock 上游实测） |
|  | T-M2-02 | Responses 适配器 + 链式存储 | TC-RSP-01~11 | ✅ 关闭（含流式 function_call 事件序实测；§6.4.1） |
|  | T-M2-03 | Anthropic 适配器 + count_tokens | TC-ANT-01~11 | ✅ 关闭（10 事件序 + tool_use 往返 + 估算器） |
|  | T-M2-04 | 存储：留档 / 分页 / 清理 / 级联 | TC-STO-01/02 | ✅ 关闭（留档/游标/清理/级联 + 摘要记录 + 三个查询方法；§16.10） |
|  | T-M2-05 | 并发闸、追踪 ID 与 429 退避 | TC-CHAT-05/08/09 | ✅ 关闭（§5.6.1） |
| M3（3–4d） | T-M3-01 | 别名与目录管理 API | TC-MDL-* / TC-UI-07 | ✅ 关闭（5 个控制台端点 + 摘要落库；§16.10，真实二进制实测） |
|  | T-M3-02 | 控制台前端（embed，§16 全规格） | TC-UI-01~03/08 | 联调（前端 48/48 + 异常 18/18 jsdom 通过、后端端点已补齐；真实浏览器未测） |
|  | T-M3-03 | `/setup.sh` 接入器 | TC-SET-01~05 / TC-UI-03~06 / TC-SEC-03 | ✅ 关闭（embed + `Render` 改写 origin + 回环 Host 白名单；Go 测试 12 条 + 脚本功能测试 75 断言 + 真实二进制 serve→run 串通；§8.3） |
|  | T-M3-04 | 网关可选鉴权 | TC-AUT-01~04 | ✅ 关闭（`requireGatewayAuth` 覆盖 7 个 `/v1` 处理器；TC-AUT-01~04 用例全绿，控制台免鉴权的取舍见 §6.1） |
|  | T-M3-05 | `/setup.ps1`（与 sh 动作集等价） | TC-SET-06 / TC-SET-01 / TC-SET-03 / TC-SET-04 / SR-008-05 | ✅ 关闭（ps1 修 9 处缺陷后全动作集实测 80 断言；与 sh 对拍 31 断言；`parity.py` 归一化比较 TOML/JSON/env/清单/恢复；§8.3） |
| M4（3–4d） | T-M4-01 | 与原版逐字段对拍 | TC-DIFF-01~04 | 待开发 |
|  | T-M4-02 | `make build/build-all` + `make matrix`（四平台制品元数据与本机冒烟） | TC-BLD-01, TC-BLD-02 | 联调（四制品构建/元数据/格式已实测，宿主冒烟通过；跨平台运行时与 `-race` 待目标平台） |
|  | T-M4-03 | 双平台数据迁移 + 覆盖升级（`scripts/gates/check-migration.py`） | TC-MIG-01~03 | 联调（11 项同机异路径+换二进制检查全通过，§19；真实 macOS 双向与 ACL 待目标平台） |
|  | T-M4-04 | 制品矩阵 + checksums + CI 矩阵（`make release`、`.github/workflows/ci.yml` 七作业） | TC-BLD-02/04/05 | ✅ 关闭（§11.1/§11.1.2：四归档 + `checksums.txt` 三重校验 + 解压即用；CI 七作业；v1.19 起 `desktop_stub` 已落地，本行原先的保留条件消失） |
|  | T-M4-05 | TC 覆盖报告：128 条逐条归属 + 可执行检查真跑 + 双平台归一化对拍 | TC-DIFF-06 | ✅ 关闭（run `49071100389`：双平台逐条对拍一致 **104** / 不一致 **0**，黑盒 **64** 项一致；本机只出「未对拍」分支，闭环保留 CI 证据。`TC-DIFF-01~03` 仍需真实凭据与 mitmproxy，不影响本任务） |
| M5（4–5d） | T-M5-01 | macOS 菜单栏 + bundle + DMG | TC-MAC-01~07 | 验收（§9.3/§11.1.3：`.app`/DMG/`stop`/LaunchAgent 模板与 macOS CI 出包均已跑；**菜单栏（AppKit）已实现**并在 macOS CI 上 `CGO_ENABLED=1` 构建 + `-desktop-selftest` 8 项；剩余为真机人眼四项） |
|  | T-M5-02 | Windows 托盘 + `-H windowsgui`（Toast 取消） | TC-WIN-01/02 | 验收（§9.1/§9.2/§9.5：托盘 + 菜单 + 消息循环实测；`-desktop-selftest` 9/9 机器判定「图标已注册（真实屏幕坐标）／菜单读回与模型一致／自带图标句柄／命令表早于弹菜单就绪／负向对照」；冒烟 48/48（含**投递 `WM_COMMAND`：自启状态真翻转、`quit` 后进程自己退出**）。**剩 §9.6 的人眼/人手**：图标外观、菜单观感、鼠标命中的那一下、浏览器/资源管理器是否到前台、注销重登） |
|  | T-M5-03 | 双平台自启（launchd / 计划任务）与部署脚本 | TC-WIN-03 / TC-MAC-03 / TC-OPS-08 | 验收（§9.4/§11.1.3：`-print-autostart`/`-apply-autostart` 单份逻辑；Windows 实测「计划任务被拒→启动文件夹脚本」、开/关/查全通过；**冒烟脚本原样执行「启动」文件夹里的 `.cmd` 后服务真起来**；`-desktop` 参数缺失（R-14）已修并有用例；macOS 侧脚本就绪未运行、注销重登未做） |

**开工前**：T-PE-01~03（黑盒闭合，已全部关闭，见《逆向分析报告》§17.3）。

---

## 13. 风险与开放问题

| # | 风险 | 影响 | 缓解措施 | 状态 |
|---|---|---|---|---|
| R-01 | 上游协议/签名变更 | 全部 API 失败 | 签名与头已定稿（§5.2/§5.4）；`--client-version` 可配；模型目录运行时拉取，不硬编码 | 已定稿 |
| R-02 | ~~`subService` 等候选头取值不确定~~ | — | **已关闭**：`subService=codefree_o_chat`（原版 Go 二进制唯一字面量 + CLI 默认作用域双重印证，见 §5.2 H-09）；`clientType` 改为可选默认省略 | **已定稿（v1.4）** |
| R-02b | ~~模型目录端点 E-03 末段字面量被字符串表截断~~ | — | **已关闭（v1.21）**：末段就是 `1.9.0`，实测 200 并返回 5 个模型（§5.1.2）；**主端点已改为 E-03**，E-02 `providers` 降为兜底（实测它恒返回空数组） | **已关闭（v1.21）** |
| R-03 | 上游 SSE 分片形态与 OpenAI 存在差异（如 reasoning 字段） | 流式解析错位 | `sseReader` 容忍未知字段；仅消费 `choices[].delta.content/tool_calls` 与 `usage`；未知字段原样透传控制台 | 已缓解 |
| R-04 | codefree-o 登录态解密密钥跨平台差异 | auto 模式在 macOS 不可用 | 抓包比对两平台 codefree.json；无法解密则降级 oauth；environment 模式两平台均可用 | **关闭（v1.30）**：密钥不是 KDF 猜出来的，而是从厂商客户端（`@srdcloud/codefree-o` 的 Bun 单文件包）里解出来的——`key = SHA-256("codefree-o-refresh-token-local-encryption-key-v1")`、AES-256-GCM、IV 12B、无 AAD、形态 `v1:<iv>:<ct>:<tag>`；真实样本解密 + 上游换令牌 200 已验，实现见 §5.5.6。**跨平台差异这个风险本身消失了**：密钥是代码里的常量，不是平台派生量（`os.homedir()` 只影响文件路径）。仍保留的边界：干净机器「装 codefree-o → 登录 → 导入」完整链路未跑；`v2:` 前缀走「格式不支持」分支 |
| R-05 | 形态 B 需 CGO + 目标平台本机构建 | 无法交叉编译 | 形态 A 用 CGO=0 全平台交叉；形态 B 由 windows/macos runner 产出（`.github/workflows/ci.yml` desktop 作业） | 已缓解 |
| R-06 | macOS Gatekeeper / 未公证 | 用户首次打开被拦截 | ad-hoc 签名 + DMG；文档写明"右键→打开"；如需分发再走 notarization（`xcrun notarytool`） | 开放（发布期） |
| R-07 | Windows 未签名 exe 被 Defender/杀软误报 | 用户无法运行 | 提供 `checksums.txt` + 源码可自建；可选代码签名（`signtool`）；README 说明 | 开放（发布期） |
| R-08 | systray 在 macOS 偶发菜单栏内存问题 | 形态 B 不稳定 | 锁定 systray v1.2.2；形态 A 不依赖托盘；菜单栏启动失败自动降级为 CLI 前台 | 已缓解 |
| R-09 | 两平台路径/编码差异（大小写敏感、GBK 控制台、长路径） | 文件/日志异常 | 路径一律走 `filepath` 且支持 `\\?\` 长路径；日志固定 UTF-8；控制台输出避免依赖代码页 | 已缓解 |
| R-10 | Windows 命名互斥体跨会话（`Global\` 需权限） | 单实例失效 | 默认用 `Local\` 作用域；仅当配置为跨用户单实例时用 `Global\` 并处理权限失败 | 已缓解 |
| R-11 | 法律/授权 | — | 仅分析自有授权账号，遵循上游服务条款；网关不提供破解或绕过付费能力 | — |
| R-12 | **形态 B 剩余项（v1.20 再缩小：Windows 侧只剩"人眼/人手"部分）**：已落地 `internal/desktop`（菜单模型 + 图标字节）、`internal/autostart`（launchd/schtasks 参数与安装）、`internal/desktopapp/desktop{,_stub,_windows}.go`（Win32 托盘）、`desktop_selftest_windows.go`（9 项机器可判定自检）、`desktop_actions_windows_test.go`（命令表时序回归）、`scripts/build/gen-icons.py`（`.ico`/模板图/`.icns` 四份制品）、`packaging/windows/package.ps1`、`packaging/macos/bundle.sh`、`deploy/{windows,macos,linux}`；**已补**（v1.22）exe 文件图标（纯 Go 手拼 `.rsrc`，`check-exe-icon.py` 58 项断言）、（v1.28）macOS `.app` 图标接线 + 离线组装 + 结构校验；**仍缺** ① macOS 菜单栏（AppKit/CGO，只能在 macOS 编）② "图标好不好看、双击能不能起、点击有没有反应、注销重登会不会自启"的人工验收 | 「托盘图标在不在」已不再靠人看：`-desktop-selftest` 用 `Shell_NotifyIconGetRect` 拿到真实屏幕坐标、用 `GetMenuItemCount/GetMenuStringW/GetMenuState` 把菜单读回来逐项比对，并用 `NIM_DELETE` 后的查询失败做负向对照；冒烟脚本 48/48 覆盖到"解压后真跑 + 自启载荷真执行 + 投递菜单命令"（这一节做过负向对照：摘掉 `initActions()` 后报 4 项失败）。`TC-WIN-01` 仍是 `partial`，纯粹因为剩下的是人眼与人手 | 剩余项按 T-M5-01（macOS 菜单栏 + `.app` 图标接线）与 §9.6 人工清单推进；CI 保证"能编译 + 打包自校验 + 制品真跑 + 托盘自检"，不再把"能编译"当成"能验收"（v1.17 的乐观判断已在 v1.19 改正，本版继续往下压） | **开放（仅剩「人眼/人手」与「凭证」）**：菜单栏已落地（v1.29.7，`desktop_darwin.go/.m/.h` + 8 项自检在 macOS CI 跑）。现在剩下的都是**机器无法判定**的：图标观感、双击 `.app` 能否起、点击后浏览器是否前置、深浅色反相、注销重登自启、DMG 外观、Finder 图标、签名/公证。触发条件：有 macOS 真机或 Apple 开发者资质时 |
| R-13 | ~~库结构没有按 `user_version` 递增的迁移函数~~ | — | **已撤销（v1.19）：这条判断本身是错的**。`internal/store/schema.go` 一直有 `schema_migrations` 表 + `migrations []string` 顺序迁移 + 事务化 `migrate()` + "版本超前则拒绝启动"；本轮补了 `TestMigrateForwardAppliesNewVersion`（注入 v2 迁移：加列、保数据、二次启动不重跑）与 `TestMigrateFailureRollsBack`（坏 SQL 整体回滚、版本不前进、不留半截列），并把 `currentSchemaVersion` 从 `const` 改成 `var` **仅供测试注入**（生产代码只读，注释里写明）。教训：写风险清单前要先读代码，否则会把"我没看到"写成"不存在"，让真正该做的事被一条假风险挡住。 | **已关闭（v1.19，原判断有误）** |
| R-14 | **`-desktop` 是个未注册的参数，等于"开机自启写了但永远起不来"**：自启命令（Windows"启动"文件夹的 `.cmd`、macOS LaunchAgent 的 `ProgramArguments`、`package.ps1` 生成的安装脚本）里都写着 `exe -desktop`，但 `internal/config` 的 flag 集合里没有这个名字，`flag` 包遇到未定义参数会直接 `启动失败：flag provided but not defined: -desktop` 并退出。用户侧表现是"自启已开启、登录后什么都没有、也没有报错弹窗"——因为它写进日志就退出了 | 打包制品冒烟（`scripts/gates/check-package-smoke.py` 的"自启载荷真跑"）撞出：`-desktop-selftest` 之外的那条隔离端口变体直接拿到 `flag provided but not defined` | **已修复（v1.20）**：`-desktop` 注册为合法参数（GUI 仍由构建标签决定，它只作显式声明），`TestDesktopFlagAccepted` 守住回归（拼错 `-desktopk` 仍必须报错）；无桌面端的构建带 `-desktop` 启动会向 stderr 明说"本构建不含桌面端，已按无界面方式运行" | **已关闭（v1.20）** |
| R-15 | **菜单的命令表只在"弹菜单"时填充，外部送来的 `WM_COMMAND` 被静默丢弃**：`dispatch(id)` 依赖 `t.actions`，而 `t.actions` 原本只在 `showMenu()` 里赋值。于是任何**没先弹过菜单**就收到命令的进程（自动化验收、辅助工具、测试脚本）都会走 `dispatch` 的空查表分支——什么都不做，也不报错、不打日志。真实鼠标点击必然先弹菜单，所以人工点不出这个问题；危害在于"自动化验证这件事本身"会假通过：投了消息、看起来没崩，就当成验证过了 | 写"投递 `WM_COMMAND`"这条冒烟检查时，先拿摘掉初始化的构建跑了一遍负向对照，4 项全红（自启状态不变、`exit=None`、端口不释放、日志无退出行）——说明若不修，这条检查一旦被写成"投了就算过"就会给出假证据 | **已修复（v1.20）**：新增 `initActions()`，在 `Run()` 进入消息循环**之前**就用 `buildHMENU` 的同一份编号把命令表备好（复用同一函数，不复制编号规则）；自检加一项「命令表在菜单弹出前就已就绪，且与弹菜单那份完全一致（`DeepEqual`）」；单测 `TestInitActions_TC_WIN_01` 守住契约 | **已关闭（v1.20）** |
| R-16 | **授权文件里的过期时间单位与原版不同**：原版 `codefree-auth.json` 的 `access_token_expires_at` / `refresh_token_expires_at` 是 **Unix 毫秒整数**（如 `1796893570952`），我们最初按 Go 的 `time.Time`（RFC3339 字符串）读写。两边共用同一个 `data` 目录时，原版读到我们的字符串会解析失败并判"未授权"，我们读到原版的整数会当成零值 `1970-01-01` 瞬间过期——**表现为"刚登录完就过期"，且两边互相覆盖** | 与原版交替启动时反复掉登录态；用户被迫每次重新登录 | 改 `internal/auth/store.go`：**写出用 Unix 毫秒**（与原版逐字节同形），读取**同时接受**毫秒整数、秒整数、RFC3339 字符串（历史文件不废）；`MarshalJSON` 输出裸整数。`store_interop_test.go` 用原版真实值 `1796893570952` ↔ `2026-12-10T09:06:10.952Z` 双向断言 | **已关闭（v1.21）** |
| R-17 | **数据目录与配置文件的定位假设与原版不同**：我们按"用户数据目录"（`%LOCALAPPDATA%`）读写，原版是**可执行文件同目录**（绿色解压即用）。用户把我们的 exe 放进原版的文件夹、或把文件夹整体搬到 U 盘/另一台机器时，程序会去用户目录找配置与库，**看不到就在身边的 `config.json`/`data`**，表现为"配置改了不生效""日志和历史记录全空" | 便携使用（U 盘、覆盖升级、多份并存）直接失效；用户以为是"配置丢了" | 改为**三级**定位：① 显式 `-data-dir` ② 用户数据目录 ③ **exe 同目录 `<exe>\\data`**（存在才用）；配置缺失时同样探测 `<exe>\\config.yaml` 并在启动日志写明「配置文件取自可执行文件同目录：…」。`internal/platform/datadir_test.go` 用可替换的 `userDataDir`/`exeDirOf`/`isDir` 三道缝覆盖"用户目录可用/不可用/两处都没有（`ErrNoDataDir`）" | **已关闭（v1.21）** |
| R-18 | **原版留档库的结构与我们不兼容**：原版 `codefree2api.db` 是 `responses` / `model_aliases` / `supported_models` / `request_stats` 四表且 `user_version=0`；我们是 `schema_migrations` + `requests` 且主键 `id`。把我们的 exe 放进原版文件夹后，同一路径的库会被当成"已存在但版本超前/结构不符"，迁移直接报错，用户看到的是**启动失败**（最坏情况）或历史记录被写进不认识的表 | 覆盖升级即启动失败；用户不敢换回来 | `internal/store` 加**留档库识别**：打开时先判 schema（`isLegacySchema()`），命中则**原文件一个字节都不动**，改用同目录 `<base>-v2.db`，并 Warn「检测到原版留档库…已保留原文件不动，改用新库」；`LegacyDBPath()` 供控制台显示路径。`store_test.go` 用真实原版 schema 建库后断言"原文件哈希不变 + 新库可用" | **已关闭（v1.21）** |
| R-19 | **自建实现对真实云端的整条链路此前从未通过：三个独立缺陷叠在一起**。① **签名密钥找错了**——v1.3 把 `.rdata` 里三组 `40 字节 clientID+secret`（OAuth 应用凭据）当成 `signingSecret` 候选，据此做的 761 万次暴力枚举自然全落空；真实密钥是另一处 `.rdata` 的 44 字节 base64（`hmac.New` 的第二个实参）② **必需头缺失**——`projectId` 缺失时上游 406（明着报错），`Clientversion` 缺失时上游 **HTTP 200 + `{"retCode":9}`**（暗着失败，表现为"回答是空的"）③ **模型目录端点选错**——`providers` 恒返回空数组，真实目录在 E-03，于是首次同步永远"未返回可识别的模型列表" | "对真实云端调用成功"这件事此前**只有靠原版当代替才能成立**（v1.20 的 200 走的是 7898→shim→原版 7864→云端）；用户拿到的包一旦没有原版在旁边，签名 406、目录空、回答空三连 | 反编译侧：从 `hmac.New` 调用点（`0x3b69f5`）回溯实参来源到 `0x3b69e9` 的 `LEA`，按 `len=0x2c` **精确**读取 `.rdata 0x7a75e2` 的 44 字节 base64（密钥值已从文档移除，解码 32 字节）；当时内置为 `upstream.DefaultSigningSecret`，**后续已移除内置值，改由 `.env` / `CODEFREE_SIGNING_SECRET` 提供**；协议侧：`projectId` 恒发（无值发 `0`）、`Clienttype`/`Clientversion` 恒发、目录主端点改 E-03；验证侧：11 组真实抓包向量逐条重算签名全中，随后**不设任何环境变量、不经任何代理**直连真实云端取得 `/v1/models` 5 个模型、非流式 200 `content:"收到"` + usage、流式 200 15 分片以 `[DONE]` 结束；回归侧：`TestRealCaptureSignaturesMatchEnvSecret`（6 组向量，需设置密钥）、`TestDoDefaultsProjectID`、`TestDoAlwaysSendsClientVersion`、`TestParseClientModelsRealPayload`（真实响应体） | **已关闭（v1.21；内置密钥后续已移除）** |
| R-20 | **控制台"登录 CodeFree"此前必然落在上游 404 页：`redirect_uri` 与授权端点两处都抄错了**。v1.22 及以前把 `redirect_uri` 设成 `http://127.0.0.1:<port>/login/oauth-srdcloud-redirect`（本机地址），授权端点用 `/oauth/authorize`。真实上游两者都不认：本机随机端口不可能注册，`/oauth/authorize` 在上游 SPA 的 **29 条前端路由里不存在**（实测 `app.2e947c4e.js`，含 oauth 的 10 条路由里没有它），服务端对任何路径都回 200 外壳、由前端路由决定渲染，于是点登录后弹窗停在 `https://www.srdcloud.cn/404?client_id=…&code_ch…`，控制台永远等不到回调 | 用户看到"登录坏了"，且**前端契约测试仍然全绿**（桩不校验 URL 形状）——"桩与真实上游脱节"的典型事故 | 用本机原版 `codefree-o` 1.12.0 在空 `OPENCODE_TEST_HOME` 下触发登录提示，**逐字符**取得权威形状：端点是 `/login/oauth/authorize`，`redirect_uri` 是上游已注册的 `https://www.srdcloud.cn/login/oauth-srdcloud-redirect`，本机回调地址 `http://127.0.0.1:<port>/oauth2callback?from=codefree-o&randomCode=<hex>` 被 **base64url 编进 `state`**；原版提示还明说"若页面只显示回调 URL，可直接粘贴完整 URL"。据此重写 `pkce.go`/`login.go`（`DefaultAuthorizeURL`/`DefaultRedirectURI`/`LocalCallbackPath`/`state` 编码/`validateLocalBase`）、新增 `GET /oauth2callback` 与 `POST /auth/codefree/complete`（粘贴 URL 或裸码；`ParseCallbackInput` 解析，state 不符判 `ErrStateMismatch`）、控制台加粘贴面板；回归：`TestStartSessionMatchesVendorShape`（断言路径、`redirect_uri`、state 解码内容、换 token 重发同一 `redirect_uri`）、`TestParseCallbackInput`（7 例）、`TestLoginFlowCompleteInput`、`TestAuthCompleteHandler*`、UI `auth-flow.mjs` 23/23（含粘贴成功/失败/空输入） | **已关闭（v1.23）** |
---

## 14. 架构与分层设计（细化）

### 14.1 总体架构图

```
┌──────────────────────────────────────────────────────────────────────────┐
│                          接入层（Entry Layer）                              │
│  ┌─────────────────────┐  ┌──────────────────┐  ┌─────────────────────┐  │
│  │ cmd/server          │  │ 形态A: CLI 前台   │  │ 形态B: 菜单栏托盘     │  │
│  │ main.go             │  │ (signal 处理)     │  │ desktop_*.go         │  │
│  └──────────┬──────────┘  └────────┬─────────┘  └──────────┬──────────┘  │
└─────────────┼──────────────────────┼───────────────────────┼─────────────┘
              └──────────────┬───────┴───────────────────────┘
                             ▼
┌──────────────────────────────────────────────────────────────────────────┐
│                       配置层（config 包）                                    │
│  Load(): flags → env → yaml → defaults → Validate()                       │
│  产出: config.Config（全局只读单例，注入所有层）                              │
└──────────────────────────────┬───────────────────────────────────────────┘
                               ▼
┌──────────────────────────────────────────────────────────────────────────┐
│                     服务层（api 包）—— HTTP 网关                            │
│  ┌────────────────────────────────────────────────────────────────────┐  │
│  │ 中间件链（由外到内，App.routes 组装）:                                 │  │
│  │   recoverer → logging(含 requestID 生成) → recordRequest → handler │  │
│  │   statusWriter 包装 ResponseWriter 供中间件读取状态码                  │  │
│  └────────────────────────────────────────────────────────────────────┘  │
│  ┌───────────────┐ ┌───────────────┐ ┌───────────────┐ ┌─────────────┐  │
│  │ Chat 适配器    │ │Responses 适配器│ │Anthropic 适配器│ │ Console/    │  │
│  │ chat.go       │ │ responses*.go │ │ anthropic*.go │ │ setup 路由   │  │
│  └───────┬───────┘ └───────┬───────┘ └───────┬───────┘ └──────┬──────┘  │
│          └───── 协议转换（统一编译为 OpenAI Chat 规范格式）─────┘          │
│  ┌────────────────────────────────────────────────────────────────────┐  │
│  │ sse.go: sseReader（上游 SSE 解析） / writeChatEvent（下游 SSE 输出）  │  │
│  └────────────────────────────────────────────────────────────────────┘  │
│  ┌──────────────┐  ┌──────────────┐                                       │
│  │ model.Catalog│  │ store.Store  │  ← 服务层直接依赖的支撑模块             │
│  └──────────────┘  └──────────────┘                                       │
└──────────────────────────────┬───────────────────────────────────────────┘
                               ▼
┌──────────────────────────────────────────────────────────────────────────┐
│                   上游层（upstream 包）—— 唯一的出站边界                     │
│  Client.Acquire（并发闸+认证）→ setHeaders（签名）→ Chat/DiscoverModels    │
│  Authenticator 接口: OAuthAuthenticator   environmentAuthenticator        │
│  refreshFlight: token 刷新 singleflight                                   │
└──────────────────────────────┬───────────────────────────────────────────┘
                               ▼
                    https://www.srdcloud.cn（SRD Cloud）
```

### 14.2 分层职责与依赖规则

| 层 | 包 | 职责 | 允许依赖 | 禁止 |
|---|---|---|---|---|
| 接入层 | `cmd/server` + `internal/bootstrap` | 进程入口、装配、生命周期、信号、注入依赖 | 全部 internal 包（仅组合根） | 业务规则 |
| 配置层 | `internal/config` | 四级合并、校验、默认值 | 标准库 | 任何 internal 包 |
| 服务层 | `internal/api` | 路由、协议转换、流式编排、错误格式化 | contract, model, upstream | 直接访问网络（绕过 upstream）、直接 import store/desktop |
| 支撑层 | `internal/model` | 模型目录、别名、canonical 解析 | contract（缓存自身可全内存） | upstream, api, store |
| 支撑层 | `internal/store` | SQLite DAO、留档、清理、聚合 | contract、标准库+驱动 | 全部上层 |
| 契约层 | `internal/contract` | 跨层持久化记录与分页错误哨兵 | 标准库 | 任何 internal 包 |
| 上游层 | `internal/upstream` | 出站 HTTP、认证、签名、刷新、限流 | config（只读）、platform（仅取数据目录） | api, store（凭据文件读写除外） |
| 平台层 | `internal/platform` | 数据目录探测、私有权限、单实例锁、通知、开浏览器 | 标准库 + 各平台 syscall | 任何业务判断 |
| 自启层 | `internal/autostart` | Windows Run 值/计划任务参数、macOS LaunchAgent plist 与安装 | 标准库 | GUI API |
| 桌面层 | `internal/desktop` | 菜单项模型与图标资产（平台无关） | 标准库 | 直接调用平台 GUI API |

**平台无关硬约束**：`internal/{api,model,store,contract,upstream,config}` **不得** import `internal/platform`；需要平台能力时由 `internal/bootstrap` 构造实现并注入接口。CI 的 `platform-isolation` 作业用 `go list -deps` 强制该约束，并额外禁止 `api/model` 直接 import `store`、`api` 直接 import `desktop`。

**依赖注入方向**：`internal/bootstrap` 构造 `Store → Catalog → Authenticator → upstream.Client → api.Server`，自上而下单向注入，无循环依赖；所有结构体持接口（`Authenticator`、`Catalog` 的获取函数），单测时以 fake 替换。平台能力（`DataDir`、`Singleton`、`Autostart`、`Notifier`）同样以接口形式注入，`desktopapp` 按构建标签选择实现。

### 14.3 核心接口定义（Go 签名）

```go
// upstream/auth.go
type Authenticator interface {
    Apply(ctx context.Context, h http.Header) error  // 注入 Authorization 等
    Status() AuthStatus                              // mode/healthy/expires_at
    Credential() (OAuthCredential, bool)             // 快照（脱敏字段不外泄）
}
func AuthenticatorForConfig(cfg *config.Config, log *slog.Logger) (Authenticator, error)

// upstream/client.go
type Client struct{ /* http.Client, cfg, auth, sem chan struct{}, flight singleflight.Group */ }
func New(cfg *config.Config, auth Authenticator, log *slog.Logger) (*Client, error)
func (c *Client) Acquire(ctx context.Context) (func(), error)   // 并发闸 + 认证
func (c *Client) Chat(ctx context.Context, req *ChatRequest) (ChatStream, error)
func (c *Client) DiscoverModels(ctx context.Context) ([]RawModel, error)

// model/catalog.go
type Catalog struct{ /* mu, models, aliases */ }
func NewCatalog(log *slog.Logger, store *store.Store) *Catalog
func (c *Catalog) Resolve(name string) (Model, bool)   // 别名→canonical
func (c *Catalog) List() []Model
func (c *Catalog) Refresh(ctx, client *upstream.Client) (int, error) // 返回新增数

// store/store.go
func Open(path string, log *slog.Logger) (*Store, error)
func (s *Store) Put(resp StoredResponse) error
func (s *Store) Get(id string) (StoredResponse, bool)
func (s *Store) Chain(id string) []StoredResponse          // previous 链回溯
func (s *Store) Delete(id string) error
func (s *Store) RecordRequest(rec RequestRecord) error
func (s *Store) ModelUsage() ([]ModelUsage, error)
func (s *Store) RequestHistory(limit int) ([]RequestRecord, error)
func (s *Store) Cleanup(ctx context.Context, retention time.Duration) error
func (s *Store) Close() error

// api/app.go
func New(cfg *config.Config, log *slog.Logger, store *store.Store,
         cat *model.Catalog, up *upstream.Client) *App
func (a *App) routes() http.Handler     // http.ServeMux（pattern 含 {id}）
func (a *App) ServeHTTP(w, r)           // 直接挂到 http.Server

// ── internal/platform（三份实现：*_windows.go / *_darwin.go / *_unix.go）──
// 数据目录：显式 → 平台用户目录 → exe 同目录 data/ 回退
func DataDir(explicit string, log *slog.Logger) (dir string, fallback bool, err error)

// 私有权限：POSIX chmod 0600/0700；Windows 写受保护 DACL（当前用户 + SYSTEM + 管理员）
// 实际签名见 internal/platform/securefile_windows.go 与 securefile_unix.go（§5.5.5）
func HardenFile(path string) error
func HardenDir(dir string) error

// 单实例锁：已存在实例时返回 ErrAlreadyRunning（含 "端口/实例已在运行" 中文原因）
type Singleton interface{ Acquire() error; Release() error }
func NewSingleton(name string) (Singleton, error)

// 开机自启：Windows 计划任务 / macOS launchd；失败返回可读中文原因
func SetAutostart(enabled bool, exePath string) error

// 通知与浏览器
type Notifier interface{ Notify(title, body string) error }
func OpenBrowser(url string) error

// internal/desktopapp/desktop.go（平台无关接口，实现见 desktop_windows.go / desktop_stub.go）
type desktopShell interface {
    Enabled() bool                        // 本构建是否真的带 GUI
    Run(ctx context.Context, quit func()) // 阻塞至 ctx 结束或用户点"退出"
    SetAuthStatus(status string)
    SetAutostart(on bool)
}
```

### 14.4 请求时序图（流式 Chat，含全部中间件）

```
Client        api/App         upstream.Client      srdcloud
  │ POST /v1/chat/completions   │                     │
  ├────────────────────────────►│                     │
  │            [recoverer]      │                     │
  │            [logging: requestID 生成, 记 t0]         │
  │            [statusWriter 包装 w]                    │
  │            handleChat       │                     │
  │            ├ decodeObjectBody（400→invalid_request）│
  │            ├ catalog.Resolve(model)（未知→unknown model）
  │            ├ Acquire ───────► sem 入闸              │
  │            │                 ├ auth.Apply（token 有效/刷新）
  │            │                 ├ setHeaders（Bearer+X-Cf-AppId+X-Cf-Nonce+签名）
  │            │                 ├ POST /codechat/v1/completions stream=true
  │            │                 ├────────────────────►│
  │            │                 │◄─── SSE: data: {...} │
  │            │   sseReader.Next 逐事件                 │
  │  ◄─ SSE: data: {"choices":[...]}（逐 chunk 透传）     │
  │  ◄─ data: [DONE]                                   │
  │            ├ flight 结束, sem 出闸(release)          │
  │            ├ recordRequest(store: 状态/延迟/tokens)  │
  │            └ logging: 记录访问日志（无内容）           │
```

### 14.5 并发模型

| 资源 | 机制 | 参数 |
|---|---|---|
| 上游并发 | `Client` 内信号量 `chan struct{}` | `MaxConcurrent`（默认 8），超限排队不拒绝 |
| token 刷新 | `singleflight.Group` | 并发 401 时合并为一次 refresh；刷新成功后重试原请求一次 |
| Catalog 读写 | `sync.RWMutex` | Refresh 持写锁换整个 map（copy-on-write，`cloneModels`） |
| Store | modernc/sqlite 单写多读 + WAL | 写操作串行化于驱动内部；Cleanup 在独立 goroutine 定时（每小时） |
| 流式写 | 每 request 一个 goroutine，`http.Flusher` 逐事件 flush | 客户端断开 → ctx.Done → 关上游 body（防止泄漏） |
| 优雅退出 | `server.Shutdown(ctx)` + 信号 SIGTERM/SIGINT + 托盘退出 | 等 in-flight ≤10s，之后强制；最后 `Store.Close()` 刷 WAL |

### 14.6 错误处理设计

```
错误来源        → 归一化 internal 错误类型              → 对外输出
上游 HTTP 4xx   → upstream.Error{Status, Code, Msg}     → OpenAI/Anthropic 双格式（§6.5）
上游 401/403    → upstream_auth_required/auth_expired   → 401 + "登录已过期" 提示（控制台同步状态）
上游 429        → rate_limit_exceeded                   → 429（透传 Retry-After 如有）
上游断流/超时    → stream_payload_error/streamReadError → 5xx + stream 中途发 error 事件后终止
认证器刷新失败   → authRefreshError                     → 503 + "CodeFree authorization refresh failed; ..."
请求体非法      → invalidRequest                       → 400
未知模型        → unknownModel                         → 404/400（协议族决定）
```

统一原则：错误里携带 `upstream_request_id`（日志与响应用），但**永不**携带 token、提示词、响应内容。

### 14.7 部署视图（双平台）

**Windows（形态 B）**

```
%APPDATA%\codefree2api\
├── config.yaml
├── codefree-auth.json          # ACL：移除继承，仅当前用户完全控制
├── codefree2api.db(+wal/shm)   # SQLite
└── gateway.log                 # 结构化 JSON 行；超 10 MiB 轮转为 gateway.log.1 … .5

%LOCALAPPDATA%\Programs\codefree2api\codefree2api-server.exe   # 安装位置
任务计划程序：codefree2api                                        # 可选自启（登录触发）
```

**macOS（形态 B）**

```
~/Library/Application Support/codefree2api/
├── config.yaml
├── codefree-auth.json          # 0600
├── codefree2api.db(+wal/shm)
└── gateway.log

/Applications/codefree2api.app                                  # bundle
~/Library/LaunchAgents/com.codefree2api.agent.plist              # 可选自启（Label 同名）
```

**查找顺序（两平台一致）**：

- 配置：`--config` → `$CODEFREE_CONFIG_FILE` → `<data_dir>/config.yaml` → exe 同目录 `config.yaml`；
- 数据目录：`--data-dir` → `$CODEFREE2API_DATA_DIR` → 平台用户目录 → exe 同目录 `data/`（回退时打印提示）。

> 目录内**不再有** `data/`、`logs/` 子层（与原版 exe 同目录布局区分）：用户目录即数据根，文件平铺，便于备份与迁移（TC-MIG-01/03）。

---

## 15. 测试用例

下表的 `TC-<模块>-<序号>` 就是**测试用例**（TC = Test Case），每条是一次可执行的验收检查；
编号规则与状态机见[需求追踪矩阵 §0](../requirements/rtm-ir-sr-ar.md)，本节是定义的权威出处。

编号规则：`TC-<模块>-<序号>`；优先级 P0=阻塞发布，P1=重要，P2=一般。
通用前置：macOS 13+/arm64；已登录 codefree 或有环境凭据；网关监听 127.0.0.1:7864。

### 15.1 配置层（config）

> **已实现为可执行测试**（2026-12-09）：TC-CFG-01~10 逐条对应 `src/internal/config/config_test.go` 中的 `Test<行为>_TC_CFG_<NN>`，用 `go test ./src/internal/config/ -v` 可直接看到用例名。另有 15 个补充用例（优先级矩阵、枚举/端口/并发/retention 非法值、未知 YAML 键、相对路径、`--data-dir` 派生路径、`Validate` 幂等、未知 flag、数据目录回退告警、目录创建失败中止、探测错误上抛），合计 **25 个用例、语句覆盖率 84.9%**。

| 用例 | 优先级 | 步骤 | 预期 |
|---|---|---|---|
| TC-CFG-01 | P0 | 无任何配置启动 | listen=127.0.0.1:7864，data 目录自动创建 |
| TC-CFG-02 | P0 | `--listen-addr 0.0.0.0:8080` | 启动失败：`listen_addr 仅允许回环地址…当前 … 会暴露到网络` |
| TC-CFG-03 | P0 | flag 与 env 同名冲突 | flag 胜出（优先级验证） |
| TC-CFG-04 | P1 | config.yaml 设 listen_addr，无 env/flag | yaml 生效 |
| TC-CFG-05 | P1 | config.yaml 设 listen_addr 且 env 同名 | env 胜出 |
| TC-CFG-06 | P1 | yaml 稀疏合并：仅写 auth_mode | listen_addr 等仍为默认 |
| TC-CFG-07 | P0 | base_url=http://非回环 | 启动失败："must use https://" |
| TC-CFG-08 | P2 | base_url=http://127.0.0.1:9999 | 允许（回环例外） |
| TC-CFG-09 | P1 | 无效 yaml（缩进错） | 启动失败并指明文件与行号 |
| TC-CFG-10 | P2 | `--config` 指向不存在文件 | 明确报错（若 CODEFREE_CONFIG_FILE 同样处理） |

### 15.2 认证（upstream/auth）

| 用例 | 优先级 | 步骤 | 预期 |
|---|---|---|---|
| TC-AUTH-01 | P0 | oauth 模式：控制台点"登录 CodeFree" | 浏览器打开 srdcloud 授权页，URL 含 S256 challenge |
| TC-AUTH-02 | P0 | 授权后回调（**实测：上游回调不带 state**，只带 `from`/`randomCode`/`code`） | `randomCode` 反查到会话 → 换取令牌 → oauth-done 页 → 控制台显示"已授权"+过期时间（粘贴路径仍校验 `state`） |
| TC-AUTH-03 | P0 | 回调带篡改 state | 拒绝："CodeFree OAuth state mismatch" |
| TC-AUTH-04 | P0 | 授权成功后检查 auth 文件 | JSON 完整（`access_token`/`refresh_token`/**`cf_token`/`cf_refresh_token`** + 四个 `*_expires_at` 毫秒时间），权限 0600 |
| TC-AUTH-05 | P0 | auto 模式：本机 codefree-o 已登录 | ~60s 内自动导入，状态"已授权" |
| TC-AUTH-06 | P1 | auto 模式：本机无 codefree-o | 自动降级为 oauth 流（等待用户登录） |
| TC-AUTH-07 | P0 | 手动将 `cf_token_expires_at` 改成已过期（实测：改文件后重启） | 下一次请求前用 `refresh_x_cf_token` 自动续期，**cf 与 cf_refresh 两个令牌都轮换并落盘**，请求成功、无 401 |
| TC-AUTH-08 | P0 | 并发 10 请求且 token 同时过期 | 仅 1 次 refresh 请求（singleflight），10 请求全部成功 |
| TC-AUTH-09 | P1 | 刷新失败（refresh token 作废） | 请求返回 auth_expired 401；控制台提示重新登录；不 panic |
| TC-AUTH-10 | P1 | environment 模式：填对凭据 | 请求成功；Status 显示 environment |
| TC-AUTH-11 | P1 | environment 模式：缺 user_id | 启动或首次请求报配置错误 |
| TC-AUTH-12 | P2 | 控制台"退出登录" | **上游没有撤销接口**（§5.5.3：14 条候选路径全 501）→ 撤销只在上报了 `CODEFREE_REVOKE_URL` 时尽力而为；硬保证是**零覆盖后删除**本地文件 + 状态变"未授权"；刷新在飞时结果作废（`ErrLoggedOut`） |
| TC-AUTH-13 | P2 | auth 文件被外部篡改为非法 JSON | 网关不 crash：置为未授权，等待重新授权 |

### 15.3 模型目录（model）

| 用例 | 优先级 | 步骤 | 预期 |
|---|---|---|---|
| TC-MDL-01 | P0 | GET /v1/models | 返回 data[]，每项含 id/上下文/输入/输出 tokens；与 Windows 版目录一致 |
| TC-MDL-02 | P0 | 控制台"同步模型" | 成功提示，modelSyncChip 显示同步时间 |
| TC-MDL-03 | P0 | 别名 "glm" → GLM-5.3，请求 model=glm | 上游收到 canonical ID（抓包验证），响应 model 字段为 canonical |
| TC-MDL-04 | P1 | 未知 model=foo | unknown model 错误（404/400 按协议族） |
| TC-MDL-05 | P1 | 上游目录接口 500 | 兜底内置列表可用，日志记 catalog_error |
| TC-MDL-06 | P2 | 别名大小写混合（GLM/glm） | normalizeKey 命中同一模型 |
| TC-MDL-07 | P2 | 并发同步 + 请求 Resolve | 无数据竞争（-race 通过） |
| TC-MDL-08 | P1 | `PUT /console/api/aliases` 整体替换（先删后建） | 返回 `data` 为新全量；被移除的别名立即失效；键归一化为小写 |
| TC-MDL-09 | P1 | 非法别名：目标未知 / 别名与 canonical 同名 / 非 ASCII / 空目标 / 超过 200 条 | 全部 400，错误文案指明原因；目录不被改动 |

### 15.4 Chat API（/v1/chat/completions）

| 用例 | 优先级 | 步骤 | 预期 |
|---|---|---|---|
| TC-CHAT-01 | P0 | 非流式单轮对话 | 200，choices[0].message.content 非空，usage 正确 |
| TC-CHAT-02 | P0 | stream=true | 逐 chunk SSE，结尾 data: [DONE]；无半行/粘包 |
| TC-CHAT-03 | P0 | 多轮 messages（system+user+assistant） | 上下文完整传上游（抓包 body 对拍） |
| TC-CHAT-04 | P1 | tools 定义 + tool_choice=auto | 上游返回 tool_calls 时正确透传给客户端 |
| TC-CHAT-05 | P0 | 客户端中途断开 | 网关关闭上游连接、handler 返回、并发名额归还（单元测试断言 `Close()` 与 `active==0`；`-race` 未跑） |
| TC-CHAT-06 | P1 | max_tokens=10 | 响应被截断，finish_reason=length |
| TC-CHAT-07 | P1 | 空 messages | 400 invalid_request |
| TC-CHAT-08 | P2 | 上游 429 | 429 rate_limit_exceeded + Retry-After |
| TC-CHAT-09 | P2 | 超出 max_concurrent 的并发（实测用 1 限制 + 3 请求） | 全部成功、严格串行（9.12s ≈ 3×3s），`healthz.concurrency.active` 峰值 = limit；排队者受 `ctx` 约束，超时才 503 |
| TC-CHAT-10 | P0 | 上游返回 `reasoning_content`；流式 `delta` 同时含 `reasoning_content`/`reasoning`/`reason_content` 三别名 | OpenAI 族：`content` 为 `null` 时补 `""`，思维链只出现**一次**；Anthropic 族：转 `thinking` 块；Responses 族：转 `reasoning` item；三者均不得重复三倍（§5.1.1 N-01/N-02） |
| TC-CHAT-11 | P0 | 上游中间分片 `finish_reason` 为空串 `""` | 不得判定为结束；仅当其为非空串（`stop`/`length`/`tool_calls`）才结束；误判会导致"只收到首片"回归（§5.1.1 N-04） |
| TC-CHAT-12 | P0 | 上游终帧为 `choices: []` + `usage` 的独立分片 | usage 正确取得（含 `prompt_tokens_details.cached_tokens`）；`len(choices)==0` 不 panic；随后输出 `data: [DONE]`（§5.1.1 N-05） |

**验证状态**：TC-CHAT-01/02/03/04/07/10/11/12 已在单元测试与 mock 上游跃过；
TC-CHAT-05/08/09 于 2026-12-09 落地并实测（证据见 §5.6.1）；**TC-CHAT-06 于 2026-12-12
用真实账号实测**（`max_tokens=16` → 上游 `finish_reason=length`，网关原样透传；证据见 §5.4.2 末段）。

### 15.5 Responses API（/v1/responses）

| 用例 | 优先级 | 步骤 | 预期 |
|---|---|---|---|
| TC-RSP-01 | P0 | 非流式 create（input=字符串） | 200，含 id/status=completed（截断时 `incomplete`+`max_output_tokens`）/output[]/usage；**2026-12-12 真实账号已实测** |
| TC-RSP-02 | P0 | 流式 create | 每帧 `event: <type>` 与 `data.type` 一致（双写兼容）：`response.created` → `response.reasoning_text.delta`* → `response.output_item.added` → `response.output_text.delta`* → `response.output_item.done` → `response.completed`（带 `sequence_number`）→ `[DONE]`；**真实账号实测 42 个事件**（2026-12-12 第二轮；v1.24 首轮是 15 个事件，因为当时推理段吃满预算、没有正文增量，`output_item.added/done` 只在真有正文块时才发） |
| TC-RSP-03 | P0 | store=true 记录 id → GET /v1/responses/{id} | 取回与 create 响应一致；**真实账号实测**（200 → DELETE 200 → 再 GET 404 `response_not_found`） |
| TC-RSP-04 | P0 | DELETE /v1/responses/{id} → 再 GET | 删除成功（204/200），再取 404 |
| TC-RSP-05 | P0 | create 带 previous_response_id | Chain 拼接历史，上游 body 含上下文（对拍）；**真实账号实测**：`store:true` 建立父响应后追问"我刚才让你说的是哪两个字"，回答 `收到`（响应回填父 id）；父响应是 `store:false` 时返回 400 `previous_response_id "…" 不存在` |
| TC-RSP-06 | P0 | previous_response_id 指向已删除/不存在 | 明确 invalid_input 错误，不静默丢上下文 |
| TC-RSP-07 | P1 | input=items 数列（message/reasoning/function_call/function_call_output 混合） | 全部正确转为 Chat messages（单元对拍固定样本） |
| TC-RSP-08 | P1 | instructions 顶层字段 | 并入 system 消息且顺序正确 |
| TC-RSP-09 | P1 | reasoning 输出 | 出现 response.reasoning_text.delta 事件 |
| TC-RSP-10 | P2 | store=false + GET | 404（不落库） |
| TC-RSP-11 | P2 | response_retention 到期 | 后台 Cleanup 删除，GET 404 |
| TC-RSP-12 | P1 | 流式且上游返回 tool_calls 增量 | `function_call` 先 `output_item.added`，再 `function_call_arguments.delta`（可多片），最后 `output_item.done` 带**拼接完整**的 arguments；`completed.output[0]` 为同一 item（id 一致） |

### 15.6 Anthropic API（/v1/messages）

| 用例 | 优先级 | 步骤 | 预期 |
|---|---|---|---|
| TC-ANT-01 | P0 | 非流式单轮 | message{role:assistant,content:[text],usage{input/output_tokens}} |
| TC-ANT-02 | P0 | stream=true | message_start → content_block_start → content_block_delta* → content_block_stop → message_delta(stop_reason,usage) → message_stop，事件序完整无乱序 |
| TC-ANT-03 | P0 | 缺 max_tokens | 400 invalid_request_error（Anthropic 规范要求必填） |
| TC-ANT-04 | P0 | system 顶层字段 | 转为 system 消息（coalesce 多条） |
| TC-ANT-05 | P0 | tools + tool_use 往返 | assistant 返回 tool_use 块（id/name/input JSON 正确）；下一轮 tool_result 块正确转 role:tool |
| TC-ANT-06 | P1 | image 块（base64 与 url 两种 source） | 正确转 image_url；detail 缺省取 auto |
| TC-ANT-07 | P1 | 上游 finish_reason=stop/tool_calls/length | stop_reason 分别映射 end_turn/tool_use/max_tokens |
| TC-ANT-08 | P1 | POST /v1/messages/count_tokens | 返回 input_tokens（近似估算），不调上游 |
| TC-ANT-09 | P1 | 上游返回 tool_calls 时非流式 | content 为 [text?, tool_use] 多块，顺序稳定 |
| TC-ANT-10 | P2 | 流式中途上游 5xx | 已发 message_start 后发 error 事件并终止，连接正常关闭 |
| TC-ANT-11 | P2 | 429 | Anthropic 格式 rate_limit_error 错误体 |

### 15.7 对拍（与 Windows 版）

> 实测证据见 §18：未登录路径 32 用例已对拍（28 一致 / 4 已登记差异 / 0 意外），
> harness 为 `tests/diff/`（`make diff-test`）。`TC-DIFF-01/02/03` 需真实凭据 + mitmproxy，
> 属人工黑盒（§18.6），未关闭前不声称"逐字节等价"。

| 用例 | 优先级 | 步骤 | 预期 | 状态 |
|---|---|---|---|---|
| TC-DIFF-01 | P0 | 同提示词双版本非流式 Chat | 响应 JSON 结构逐字段一致（内容允许模型随机差异） | ⏸ 等待黑盒（需真实上游凭据） |
| TC-DIFF-02 | P0 | 同请求双版本流式 | 事件类型序列完全一致 | ⏸ 等待黑盒（需真实上游凭据） |
| TC-DIFF-03 | P0 | mitmproxy 抓双版本上游请求 | 头/体除 nonce、时间戳、签名外一致 | ⏸ 等待黑盒（需 mitmproxy + 凭据） |
| TC-DIFF-04 | P1 | 双版本 /v1/models | 模型集合一致 | 🔶 已对拍形状：原版目录不可用时 503，我们用内置兜底回 200（有意差异 §18.4-2）；集合本身因目录不同不逐项相同 |
| TC-DIFF-05 | P1 | 双版本控制台 API（aliases/responses/history） | 字段结构一致 | ✅ 关闭（`GET aliases` 为 `{aliases,supported}`、`GET responses` 为 `{object,data,next_cursor}`、`PUT aliases` 错误码 `invalid_target`/`param=aliases` 均与原版一致；`next_cursor` 取值为不透明串，§18.4-8） |
| TC-DIFF-06 | P0 | 双平台全 TC 回归 + 归一化对拍（§11.2-3、§18.9） | 除 `TC-WIN-*`/`TC-MAC-*` 外全部通过且结果一致 | ✅ 关闭（run `49071100389`：128 条全登记，双平台逐条对拍一致 **104** / 不一致 **0** / 未对拍 5 / 仅单平台 6，黑盒 32 例比较 **64** 项一致；本机只出「未对拍」分支，见 §18.9） |

### 15.8 控制台与 setup

| 用例 | 优先级 | 步骤 | 预期 |
|---|---|---|---|
| TC-UI-01 | P0 | 打开 /console | 完整渲染（css/js/favicon 均可加载，无 404） |
| TC-UI-02 | P0 | 控制台试聊（流式） | 增量渲染，reasoning 灰字展示 |
| TC-UI-03 | P0 | curl setup.sh 管道执行 | 脚本按当前 Host 生成；健康检查失败时给出中文排障提示 |
| TC-UI-04 | P0 | setup.sh 中 Claude Code 段执行 | 环境变量导出正确；接入后 Claude Code 可对话 |
| TC-UI-05 | P1 | setup.sh 中 Codex 段执行 | ~/.codex/config.toml 与 models.json 生成正确 |
| TC-UI-06 | P1 | 伪 Host 头（validSetupHost） | 拒绝/忽略非法 Host，脚本不注入 |
| TC-UI-07 | P2 | 别名页面增删改 | 立即生效于 /v1 请求 |

### 15.9 macOS 桌面（形态 B）

| 用例 | 优先级 | 步骤 | 预期 |
|---|---|---|---|
| TC-MAC-01 | P0 | 启动 app | 菜单栏出现图标，无 Dock 图标（LSUIElement） |
| TC-MAC-02 | P0 | 菜单"打开控制台" | 默认浏览器打开 /console |
| TC-MAC-03 | P1 | 深/浅色模式切换 + LaunchAgent 配置生成 | 模板图标自动适配；`-print-autostart plist` 输出可被 `launchctl` 直接加载 |
| TC-MAC-04 | P1 | 菜单"退出" | 优雅关闭（in-flight 完成、SQLite 落盘），进程退出 |
| TC-MAC-05 | P1 | 勾选"开机自启" | plist 生成且 launchctl 加载；重启后自动常驻 |
| TC-MAC-06 | P2 | DMG 安装后首次运行 Gatekeeper | ad-hoc 签名 + 右键打开流程可用；文档写明 |
| TC-MAC-07 | P2 | 断网启动 | 网关仍监听（本地可用），授权状态显示上游不可达 |

### 15.10 安全与运维

| 用例 | 优先级 | 步骤 | 预期 |
|---|---|---|---|
| TC-SEC-01 | P0 | 全量检查 gateway.log 与 /health | 不含任何 token、提示词、响应内容 |
| TC-SEC-02 | P0 | auth 文件权限 | 0600；目录 0700 |
| TC-SEC-03 | P0 | 非 loopback Host 头访问 /setup.sh | 拒绝生成（validSetupHost） |
| TC-SEC-04 | P1 | 尝试用 `0.0.0.0`、`[::]`、空主机名、局域网 IP、普通域名启动 | `Validate` 返回错误，进程不以非回环地址监听；远程访问只能走反代/SSH 隧道 |
| TC-OPS-01 | P0 | kill -TERM | 优雅退出：10s 内停监听、关库、日志 flush |
| TC-OPS-02 | P1 | SQLite 删除（模拟损坏） | 启动失败给出明确修复指引，不 panic 循环 |
| TC-OPS-03 | P2 | go test -race ./... | 无竞争 |

### 15.11 自动化测试组织

```
internal/
├── config/   config_test.go        TC-CFG-*（纯函数）
├── upstream/ auth_test.go          TC-AUTH-07/08（httptest 假 srdcloud + singleflight 计数）
├── api/      convert_test.go       固定样本对拍（Anthropic/Responses 边界样本表）
│             sse_test.go           半包/CRLF/[DONE]/粘包解析
│             stream_test.go        httptest 模拟上游 SSE 回放 → 断言事件序列
├── model/    catalog_test.go       别名/normalize/兜底
└── store/    store_test.go         tempdir SQLite：Put/Get/Chain/Delete/Cleanup
e2e/          e2e_test.go           build tag e2e：起真进程 + 真凭据（本地手动跑，TC-DIFF-*/TC-AUTH 真流）
tests/setup/  run.sh                setup.sh 功能测试：隔离 HOME + 假 codex/claude/omo + mock 网关
              run.ps1               setup.ps1 功能测试：隔离 USERPROFILE/HOME/PROFILE，同一批分组 A~G
              parity.py             sh/ps1 等价性对拍：双胞胎 HOME + 归一化比较，TC-SET-06
              mock_gateway.py       /healthz + /v1/models，可切换"要求鉴权"，TC-SET-01~05 / TC-SEC-03
```

单测覆盖目标：转换层 ≥90%（对拍表）；命令 `make test`（-race）+ `make lint`（vet+staticcheck）为 CI 门禁。
### 15.12 平台集成与跨平台构建用例（TC-WIN / TC-OPS / TC-BLD / TC-MIG / TC-SET / TC-AUT / TC-STO / TC-UI）

> §15.1~15.11 为协议与功能基线（94 条，v1.14 实测复核：10+13+9+12+12+11+6+7+7+7）；本节为平台集成、构建打包、迁移、鉴权与统计补充用例（34 条）。全库 TC 合计 **128 条**，机器校验见 `scripts/gates/check-traceability.py`。
> 除标注 **[Win]** / **[mac]** 外，**每条须在两平台各执行一次**（SR-019-01）；归一化对拍规则见 §11.2-3。

**安装器等价性**

| 编号 | 优先级 | 用例 | 预期 |
|---|---|---|---|
| TC-SET-06 | P0 | `setup.ps1` 与 `setup.sh` 同动作集对拍：`-Action 1..5` 逐项、`-Action 9` 恢复 | 两脚本产出的配置文件归一化后相同；备份清单格式一致（已实现 `tests/setup/parity.py`，31 条断言，§8.3） |
| TC-SET-01 | P0 | setup.sh 备份 → 配置 → 动作 9 恢复 | 恢复后逐字节一致；安装前不存在的文件被删除 |
| TC-SET-02 | P0 | Codex daemon 运行中执行配置 | daemon 重启后 `codex debug models` 与 `/v1/models` 一致 |
| TC-SET-03 | P0 | claude-codefree 启动器生成与执行 | 权限 0755；`CLAUDE_BIN` 覆盖生效；env 导出完整 |
| TC-SET-04 | P0 | OmO 占位 key 写入 shell rc | marker 防重复；重复运行只追加一次 |
| TC-SET-05 | P1 | `omo auth check` + `omo --print "reply pong"` | 双验证通过；失败给中文提示 |

**网关鉴权**

| 编号 | 优先级 | 用例 | 预期 |
|---|---|---|---|
| TC-AUT-01 | P0 | 未配置 api-key，任意 Bearer | 全部放行；`/healthz` 不输出 `gateway_auth_required` |
| TC-AUT-02 | P0 | 配置 api-key，错误 key | 401/403，错误体符合对应 API 格式 |
| TC-AUT-03 | P0 | 配置 api-key，正确 key | 放行；`/healthz` 输出 `gateway_auth_required:true` |
| TC-AUT-04 | P1 | 开鉴权后访问 `/console` | 按"可选鉴权"设计（#4 定论：原版服务端未实现） |

**存储与分页**

| 编号 | 优先级 | 用例 | 预期 |
|---|---|---|---|
| TC-STO-01 | P1 | 120 条 responses 的 cursor 翻页 | 3 页（50/50/20）；`next_cursor` 链正确，无重复/漏项 |
| TC-STO-02 | P0 | 父 + 子 + 孙三级，DELETE 父 | 级联全消失 |
| TC-STO-03 | P1 | 任意协议成功请求一次 | 落一条摘要：`id=trace_id`、api、model、status、耗时、token |
| TC-STO-04 | P1 | 上游失败（401/429/网络）一次 | 摘要带真实状态码与截断后的错误文案；客户端响应不变 |
| TC-STO-05 | P2 | 摘要写库失败（磁盘满） | 客户端仍收 200，日志一条 Warn（统计是旁路） |
| TC-STO-06 | P1 | `GET /console/api/request-history` | 固定 12 个 5 分钟桶、升序、空桶补 0、窗口外不计 |
| TC-STO-07 | P1 | 留档库未启用时访问三个查询端点 | 统一 503 `storage_unavailable`，不返回空数组冒充“无数据” |

**构建与制品**

| 编号 | 优先级 | 用例 | 预期 |
|---|---|---|---|
| TC-BLD-01 | P0 | `make build` 本平台制品冒烟 | `--help` 正常、启动成功、`/healthz` 200 |
| TC-BLD-02 | P0 | `make build-all` 四平台制品冒烟 | 4 个制品（win/darwin × amd64/arm64）均启动成功、`/healthz` 200、`/v1/models` 非空 |
| TC-BLD-03 | P0 | `make win-package` 制品解压到新目录直接运行 | 无 VC 运行库 / 无 Go 环境可运行；图标正确；形态 B 无控制台窗口 |
| TC-BLD-04 | P0 | `CGO_ENABLED=0` 在无 GUI / 无 Xcode 环境构建两平台 | 构建成功，链接到 `desktop_stub`，功能等同形态 A |
| TC-BLD-05 | P1 | release 的 `checksums.txt` 校验 | sha256 与制品一致；四平台条目齐全 |

**Windows 专属 [Win]**

| 编号 | 优先级 | 用例 | 预期 |
|---|---|---|---|
| TC-WIN-01 | P0 | 托盘菜单交互（打开控制台/打开数据目录/打开日志/授权状态/开机自启/退出） | 六项均可用；授权状态实时刷新；未配日志时"打开日志"置灰 |
| TC-WIN-02 | P0 | `-H windowsgui` 无控制台窗口 + 单实例互斥体 | 双击无黑框；二次启动激活已有实例并以 0 退出 |
| TC-WIN-03 | P0 | 开机自启开关 + 卸载 | 开启后重新登录自启；关闭后无残留（计划任务与"启动"脚本都不留）；卸载不删 `data` |

**平台运行时（两平台）**

| 编号 | 优先级 | 用例 | 预期 |
|---|---|---|---|
| TC-OPS-04 | P1 | 同端口启动第二实例 | 启动失败，报错含端口与占用 PID 指引 |
| TC-OPS-05 | P0 | 数据目录三级探测（显式 → 平台目录 → exe 同目录） | 三级均正确落位；回退时打印提示；路径符合平台规范 |
| TC-OPS-06 | P1 | 凭据文件私有权限 | macOS `0600`；Windows `icacls` 校验仅当前用户可读写 |
| TC-OPS-07 | P1 | 单实例锁（macOS flock） | 二次启动提示并退出 0，不产生第二份日志写入 |
| TC-OPS-08 | P1 | `SetAutostart` 失败路径（无权限/被策略禁止） | 返回可读中文原因；不得静默失败（能自动降级到无权限路径更好） |

**迁移与浏览器兼容**

| 编号 | 优先级 | 用例 | 预期 |
|---|---|---|---|
| TC-MIG-01 | P0 | Windows `data` 拷入 macOS 后启动 | 授权保留、历史可见、请求正常 | 联调（§19：数据内无绝对路径绑定、异路径搬移后授权/别名/历史均可用；**未在 macOS 实机验证**） |
| TC-MIG-02 | P1 | 覆盖升级：替换二进制 | `data` 保留，无迁移报错，配置兼容 | ✅ 关闭（§19.3 第 4~11 项：二进制换目录后别名/历史/模型目录全部保持，日志无迁移告警） |
| TC-MIG-03 | P1 | macOS `data` 拷入 Windows 后启动 | 同 TC-MIG-01 反向成立；ACL 自动修正 | 联调（§19：数据可读、服务可起、无路径绑定；**ACL 自动修正未逐项断言**，见 §19.5） |
| TC-UI-08 | P1 | Safari 16（macOS）/ Edge（Windows）控制台全功能回归 | 主题、SSE 渲染、Markdown、别名编辑与 Chrome 一致 |

**用例总数**：§15.1~15.11 共 90 条 + 本节 29 条 = **119 条**；其中平台专属 10 条（TC-WIN-01~03、TC-MAC-01~07），其余 109 条双平台执行。

---

## 16. 前端设计（基于现行控制台实测）

> 本章依据 Windows 版在线控制台（`http://127.0.0.1:7864/console`）实际抓取的
> `index.html` / `app.js` 整理，本实现前端按此规格复刻。

### 16.1 技术形态与前端分层架构（已迁移至 React + Orval + Dependency-Cruiser）

| 项 | 规格 |
|---|---|
| 技术栈 | **React 19 + TypeScript + Ant Design 6 + Vite + i18n（zh-CN / en-US）**；源码位于 `src/web/console-src/`，构建输出到 `src/web/console/dist/` 由 Go `go:embed all:dist` 内嵌 |
| 契约生成 | 由后端 `src/cmd/openapi` 导出 `openapi.json`（OpenAPI 3.0.3），前端通过 **Orval**（`orval.config.ts`）生成 `src/api/generated/` 类型化客户端与模型定义，CI 校验前后端契约防漂移 |
| 目录分层 | `src/web/console-src/src/` 按职责划分为：`pages/`（业务页面，如 `OverviewPage`、`HistoryPage`、`PlaygroundPage`、`AuthPage`、`ModelsPage`、`ToolsPage`、`SettingsPage`）、`components/`（可复用展示组件，如概览卡片拆分 `RecentRequestsCard.tsx`、`ModelUsageCard.tsx`、`QuotaCard.tsx`、`TrafficBarCard.tsx`）、`layouts/`（框架布局）、`router/`（路由表）、`contexts/`（主题/语言/健康态上下文）、`api/`（Orval 客户端与自定义请求封装）、`utils/`（纯函数工具）、`constants/` & `types/`（常量与类型）、`i18n/`、`theme/`、`styles/`、`test/` |
| 分层门禁 | 通过 `.dependency-cruiser.cjs`（`npm run lint:deps`）强制单向依赖与零循环：`no-circular`（禁循环依赖）、`no-component-depend-on-page`、`no-utils-depend-on-ui`、`no-api-depend-on-ui`、`no-constants-depend-on-app`、`no-page-cross-depend`、`no-leaf-depend-on-router`；同时禁止 `..` 上级相对路径，统一 `@/` 别名 |
| 质量与覆盖 | ESLint（`lint`）、TypeScript（`typecheck`）、`check:i18n`（双语键对齐）、`check:comments`（文件头与函数 JSDoc 守卫）、Vitest V8 单文件覆盖率门禁（`perFile: true`，语句 ≥ 90% 且分支 ≥ 90%） |
| 主题与错误提示 | 支持深色/浅色主题切换（cookie `console-theme`）与中英文切换（`i18n/`）；全局提示统一由 Ant Design `message` / `Alert` 呈现 |

### 16.2 控制台 API 契约（前端实际消费的全部端点）

> 下列端点已全部实现，落地细节、决策与实测记录见 §16.10。
>
> 字段契约以 handler DTO 为 SSOT：`internal/api/openapi_components.go` 只注册类型名，
> `openapi_dto_schema.go` 反射生成 `components.schemas`，契约测试直接校验真实响应。
> 方案与验收见 [OpenAPI DTO SSOT](openapi-dto-ssot.md)。

| 端点 | 方法 | 用途 | 关键字段 |
|---|---|---|---|
| `/healthz` | GET | 顶栏 live 指示 + 概览卡片 + 授权面板 | 实测字段：status/configuration/database、auth_mode/auth_status/auth_expires_at/auth_refresh_expires_at/auth_user_id（脱敏"3***4"）、concurrency{active,limit}、response_retention；**gateway_auth_required 为可选字段，无鉴权时不输出**（setup.sh 按缺省即无鉴权处理） |
| `/auth/codefree/start` | POST | 发起 OAuth，返回 `{authorization_url, state, callback_url}` | 前端 `window.open` 弹窗（520x640）+ 阻断时降级本页跳转 |
| `/auth/codefree/status?state=` | GET | 轮询授权完成 `{completed}` | 每 2s、最多 180 次 |
| `/auth/codefree/complete` | POST | 粘贴回调 URL / 授权码完成登录，返回 `{completed:true}` | 面板内 textarea + 按钮；成功后清空输入并 `loadHealth()` |
| `/auth/codefree/logout` | POST | 删除本地授权文件 | confirm 后调用 |
| `/v1/models` | GET | 模型表 + 下拉填充 | data[]：id/name、context_length、max_input/output_tokens、capabilities{image,reasoning,tools} |
| `/console/api/models` | GET | 控制台内嵌页的模型列表（**免网关凭据**，与 `/v1/models` 同构） | 同 `/v1/models`；开了 `api_key` 后前端不再直连 `/v1/models`，否则接入管理页与模型管理页整体空白 |
| `/console/api/chat/completions` | POST | 控制台「对话补全」页（**免网关凭据**，复用 `/v1/chat/completions` 全部逻辑） | 请求/响应与 `/v1/chat/completions` 完全同构；页面不持 `api_key`，直连 `/v1` 会 401 |
| `/console/api/responses` | POST | 控制台「任务调用」页（免凭据，复用 `/v1/responses`） | 同上，流式与留档行为一致 |
| `/console/api/responses/{id}` | GET/DEL | 控制台历史详情/级联删除（免凭据） | 同 `/v1/responses/{id}` |
| `/console/api/settings` | GET/PUT | 桌面端系统设置（端口自动/手动，**免网关凭据，与其余 `/console/api/*` 同取舍**） | GET：port_mode(auto/fixed)/port/configurable/restart_required/default_port/min_port/max_port/listen_addr（当前实际监听地址，自动端口模式下推不出来）/version/build_time/platform；PUT 同构回显并带 `restart_required:true`；手动端口保存前试绑 `127.0.0.1:<port>`，占用回 400 `settings_port_in_use`（当前监听端口跳过探测）；非桌面形态 GET 回 `configurable:false`、PUT 回 501 |
| `/console/api/models/refresh` | POST | 手动同步上游目录 | 按钮置灰 + "正在从上游拉取…" |
| `/console/api/aliases` | GET/PUT | 别名读写 | 表格行内编辑，立即生效 |
| `/console/api/quota` | GET | 概览"上游额度"卡片（5 小时 / 7 天双窗口） | available/reason/message + quota{level,status,reason,five_hour,seven_day,work_start,work_end,work_time_zone,can_upgrade,next_level,next_upgrade_at,fetched_at}；读不到时 200 + available:false（reason: not_configured/unauthorized/upstream_error），前端按原因给一句人话；`?force=1` 跳过 20s 缓存 |
| `/console/api/model-usage` | GET | 概览"模型用量·近 24h"水平条形图 | data[]{model,count,prompt_tokens,completion_tokens} |
| `/console/api/request-history` | GET | 概览"近 1 小时请求分布"柱状图（5min 桶） | data[]{bucket,count}，标注峰值 |
| `/console/api/requests?limit=` | GET | 概览"最近请求"与历史页唯一请求表 | data[]{id,api,model,status,created_at,latency_ms,prompt_tokens,completion_tokens,total_tokens,error,response_id}；覆盖 chat/responses/anthropic，读 `requests` 摘要表；`response_id` 为空表示没有可查看的响应正文 |
| `/console/api/requests/{id}` | DELETE | 历史表行尾删除 | 同一事务删除请求摘要及其关联响应留档；记录不存在回 404 |
| `/console/api/responses?limit=&cursor=&q=` | GET | 保留的响应留档列表接口（控制台历史不再单独展示） | data[]{id,model,status,created_at,expires_at,parent_response_id,total/input/output_tokens}、next_cursor；供兼容与排障，详情由 `response_id` 按需读取 |
| `/v1/responses/{id}` | GET/DEL | 历史详情弹窗（pretty JSON）/ 级联删除 | DELETE 前置 confirm："删除该响应及其全部后代响应？" |

**为什么「最近请求」不再读 `/console/api/responses`**：Chat Completions 与 Anthropic 请求只写 `requests`
摘要表，不写 `responses` 归档；旧实现用响应归档渲染"最近请求"，于是新对话永远不可见，页面看起来像"不刷新"。
现在概览与历史页统一读 `/console/api/requests`，按 `api` 字段区分协议。历史页只有一张表：行尾
「查看」在同一弹窗里展示请求摘要与按 `response_id` 加载的响应正文，「删除」在同一事务里删除摘要与
关联留档。产品取舍调整为：**Chat 只落最终响应、不落请求体**（避免内联 base64 图片把 7 天留档库撑大），
Anthropic 仍只保留请求摘要；请求摘要表保存全部协议的 ID、模型、状态、token、耗时与 `response_id`。

### 16.3 授权交互（关键设计，必须复刻）

研发云回调在**隐藏 iframe** 中完成，无法向控制台 postMessage，因此采用**弹窗 + 服务端状态轮询**；
同时保留一条**粘贴完成**的兜底路径（v1.23 新增，与原版 1.12 客户端行为一致）：

```
1) 点击"登录 CodeFree" → 先 window.open("", "codefree2api-auth", popup 特性)
   （先开窗再请求，避免异步后被浏览器拦截弹窗）
2) POST /auth/codefree/start → {authorization_url, state, callback_url}
   前端把 state 记在 lastAuthState（粘贴完成时还要带回来）
3) popup.location.assign(authorization_url)；
   弹窗被拦截 → 降级 location.assign（整页跳转）
4) pollAuthorization(state)：每 2s GET /auth/codefree/status?state=
   → completed=true 即停轮询、loadHealth() 刷新、toast
   （网关消费一次性 state 后置 completed；180 次上限防死循环）
5) 兜底：授权页只显示回调 URL（没自动跳回本机）时，
   用户把整串地址或授权码粘进 #authPasteInput → POST /auth/codefree/complete {state, input}
   → 成功即清空输入、停轮询、loadHealth()；失败把服务端错误原文显示在 #authMessage
6) 兼容性：跨域导航后 popup 引用变 invalid proxy（closed 误报 true），
   故按窗口名 window.open("", name) 取回关闭
```

### 16.4 SSE 客户端实现（readSSE，必须复刻）

```js
// fetch + ReadableStream 手写 SSE，兼容 text/event-stream 与 OpenAI data-only 两种
async function readSSE(response, onEvent) {
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  while (true) {
    const { value, done } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, "\n");
    let boundary;
    while ((boundary = buffer.indexOf("\n\n")) >= 0) {   // 事件以空行分界
      const block = buffer.slice(0, boundary);
      buffer = buffer.slice(boundary + 2);
      const event = parseSSEBlock(block);                // event:/data: 行解析，: 注释跳过
      if (event) await onEvent(event);
    }
  }
  // flush 尾部残留
}
```

边界处理：CRLF 归一化、`\n\n` 分界、尾部无空行残留 flush、AbortController 中止（`AbortError` 显示"[已中止]"不报错）。

### 16.5 试聊视图规格

侧边栏只有一个「调试台」入口（`#playground`）。页内不拆成两个并列 tab，而是在表单首项用「接口协议」选择器切换「对话补全」与「任务调用」；两种协议复用同一套输入区，切换协议会清空上一协议输出与上一轮响应 ID，提示行显示各自实际调用的控制台端点。

**对话补全**：模型下拉（来自 /v1/models）、系统提示、用户消息、温度、最大输出长度、可选图片、流式输出开关；请求发往 `/console/api/chat/completions`。输出面板三 Tab——正文 / 原始事件 / 错误信息。流式聚合规则（后端测试样本应覆盖）：

```
delta.content           → 追加正文
delta.reasoning_content → 追加推理（灰字区）
delta.tool_calls[]      → 按 index 合并 {id, function{name, arguments 拼接}}
chunk.usage             → 最后一个覆盖显示
```

**任务调用**：模型、输入内容、指令、可选图片（带图时 input 转为 `[{role:"user",content:[input_text, input_image]}]`，无图保持字符串）、上一条响应 ID、推理强度、工具定义 JSON、保存响应开关与流式输出开关；请求发往 `/console/api/responses`。推理强度取「默认 / 低 / 中 / 高」，发送 `reasoning:{effort}`，后端映射为上游 `reasoning_effort`；工具定义为 OpenAI function 数组，发送前校验 JSON，非法时内联报错且不发请求；保存响应默认开启（`store:true`），开启后才能用本轮响应 ID 继续追问。该协议不接收 `temperature` / `max_tokens`，界面隐藏这两个控件，避免展示无效参数。事件处理：`response.created`（取 id）→ `response.output_text.delta`（追加）→ `response.completed`（取 final/usage）；事件流以原始事件尾迹显示（尾部 5000 字截断）。

### 16.6 内置 Markdown 渲染器（安全要点）

响应正文可切换"渲染 Markdown/查看原文"。实现为**手写渲染器**（无第三方库），安全与实现要点：

- 先 `escapeHTML` 全量转义，再解析——**不存在 XSS 通路**（链接只允许 `https?://` 且 `rel="noopener noreferrer"`）；
- 代码块/行内码用**私用区占位符**替换后处理（`\uE000B<idx>\uE000` / `\uE000I<idx>\uE000`——即二进制字符串里看到的神秘 token），最后回填 `<pre><code>` / `<code>`，避免内容被行内规则二次加工；
- 支持：标题 1–6、有序/无序列表（含续行缩进合并）、引用块、表格（对齐 `:---:`/`---:`）、hr、粗斜体/删除线/链接。

### 16.7 前端实现方式与语言（跨平台一致）

**当前实现（React 19 + TypeScript + Vite + Ant Design 6 + i18n）**：

1. **源码与构建**：前端源码位于 `src/web/console-src/`（对齐 `ZhiYu-Backend/frontend` 的 `tokens.css` 4px 栅格双主题体系、`global.css`、`ConfigProvider` 与 `i18next` 中英文多语言），经 `npm run build`（`tsc -b && vite build`）产出静态资产到 `src/web/console/dist/`；
2. **打包方式**：Go `//go:embed all:dist`（[embed.go](../../src/web/console/embed.go) 通过 `fs.Sub` 暴露根目录），双平台二进制内嵌同一份构建产物；
3. **服务方式**：`net/http.ServeMux`（[server.go](../../src/internal/api/server.go) 与 [console.go](../../src/internal/api/console.go)）提供 `/console/`、`/console/assets/{asset}` 与 `/console/{asset}`，严格校验单段/assets/ 路径防穿越，统一设置 `Content-Type`、`Cache-Control: no-store`、`X-Content-Type-Options: nosniff` 与 `Cross-Origin-Resource-Policy: same-origin`；
4. **前端工程化与 OpenAPI/Orval 契约对接**：
   - 后端以 handler DTO 为字段 SSOT：`openapi_dto_schema.go` 反射生成 `components.schemas`，`openapi_schemas.go` 只维护路径/参数/operationId；`GET /console/api/openapi.json` 暴露并经 `cmd/openapi` 导出至 `src/web/console-src/openapi.json`；
   - 前端通过 `orval.config.ts`（`npm run gen:api` / `make gen-api`）生成强类型请求客户端到 `src/api/generated/`；`pregen:api` 先清空目录避免已删除 schema 的陈旧文件残留，业务代码直接消费生成类型，配合 `src/api/mutator.ts`（`customFetch`）统一解包 JSON 与服务端错误；
   - 后端端点路径与前端路由分别集中于 `src/constants/api-paths.ts`（`API_PATHS`）与 `src/constants/routes.ts`（`ROUTE_KEYS` / `ROUTE_HASHES`），业务页面禁止散落硬编码路径；
   - 模型厂商图标统一使用 `@lobehub/icons-static-svg` 官方 SVG 资产（`ModelVendorIcon.tsx`）；
   - 模型目录接口 `GET /console/api/models` 与 `POST /console/api/models/refresh` 附带 `last_synced_at` 与 `auto_sync_interval_seconds`（3600s，启动同步 + 每小时自动刷新）；
5. **前端质量门禁**：配置 `tsc -b --noEmit`、ESLint（`complexity ≤ 10`、`max-lines-per-function` NBNC ≤ 50、禁止 `..` 相对路径导入）、`jscpd`（重复率 ≤ 3%）、注释规范检查（`check-comments.mjs`）以及 Vitest + `@testing-library/react` 单元测试（单文件语句与分支覆盖率均 ≥ 90%）。

**开发工作流**：

```bash
# 1. 前端开发与门禁检查（src/web/console-src/）
npm run typecheck && npm run lint && npm run check:comments && npm run check:dup && npm run test:coverage
# 2. 构建内嵌资产到 src/web/console/dist/
npm run build
# 3. 后端 Go 构建与全量构建（见 Makefile）
cd ../.. && make build-all && make win-package-py && make app
```

**兼容性要求**：Safari 16+ / Chrome（基于 `ReadableStream`、`navigator.clipboard`、`fetch` 等现代浏览器能力；SSE 走 `fetch` + `ReadableStream`）。

**行为规格落地清单**：

1. 视图覆盖 §16.1 七视图与顶栏 `AboutModal`（关于软件），支持 `zh-CN` / `en-US` 双语与浅色/深色毛玻璃主题；
2. 全部端点按 `API_PATHS` 与 §16.2 契约（注意健康检查为 `/healthz`，模型列表附带最后同步时间与自动同步周期）；
3. 授权交互按 §16.3（先开窗再请求防拦截、2s 轮询、不依赖 `postMessage`）；
4. SSE 按 §16.4 使用 `streamSseRequest`（`fetch` + `ReadableStream`，支持 POST 与中止信号）；
5. Markdown 按 §16.6 `renderSafeMarkdown` 实现（先转义后解析 + 私用区占位符，阻断 XSS）；
6. `origin()` 归一化：`localhost` → `127.0.0.1`（setup 命令展示用）；
7. 路由用 `#<view>` 形式（**不是** `#/<view>`），由 `ROUTE_KEYS` 统一派生；
8. 验收：TC-UI-01~07 逐条通过。

### 16.8 基线资产与对齐方式（本章的依据可复核）

原版控制台的四个前端文件已**逐字节归档**为基线，本章所有描述均可对着存档复核：

| 存档文件 | 字节 | SHA-256（前 16） | 用途 |
|---|---|---|---|
| `docs/assets/baseline/console-index.html` | 24,589 | `da3ff6e12faf702c` | 七视图骨架、三段导航、中文文案、dialog/toast 容器 |
| `docs/assets/baseline/console-app.css` | 28,521 | `236f11348f3e66f2` | 49 个 CSS 自定义属性、`theme-dark` 变量组、`.view/.nav-item/.activity-empty` 等类名 |
| `docs/assets/baseline/console-app.js` | 63,680 | `1a923e175fb603c1` | hash 路由、11 个端点调用、手写 SSE、手写 Markdown、授权弹窗轮询、主题 cookie |
| `docs/assets/baseline/console-favicon.svg` | 358 | `35044faffb957a55` | 站点图标 |

**三层对齐法（本实现按此验收）**：

| 层 | 对齐口径 | 验收 |
|---|---|---|
| 结构 | 7 个视图 id、三段 `nav-group`、七个 `data-view`、dialog/toast 容器数量一致 | 逐项对照存档 HTML，缺一即不合格 |
| 行为 | 11 个端点（§16.2）、SSE 分帧与中止、Markdown 占位符策略、授权"先开窗再请求 + 2s 轮询" | TC-UI-01~07 |
| 视觉 | 类名与 CSS 自定义属性命名一致（`--bg/--panel/--ink/--brand/--ok/--err/--line/--radius`…），本实现可换配色但**不改结构类名** | 手工比对 + 截图 |

**边界（重要）**：存档资产只用于**基线与行为对等**，不作为发布物直接分发——本实现前端为独立重写（Go `go:embed` 内嵌、文案 zh-CN、契约指向本网关实现），结构/交互一致但代码自有版权。若需与原版像素级一致，需另行确认授权（对应 G6 许可证结论）。

**v1.27 修「浅色模式下侧边栏不跟着变浅」**：`--sidebar-bg/--sidebar/--sidebar-dim` 三个变量原本只在 `:root` 里定义**深色**值（`#101a2b` / `#e8eefb` / `#93a4bf`），`body.theme-dark` 又覆盖一遍更深的同色系；于是切到浅色时内容区变亮、左侧菜单仍是一整块深蓝——变量命名看着像"分主题"，实际是"两套深色"。修法是把浅色作为**默认（`:root`）**、暗色只做覆盖，并补三个新变量把原先写死的白/半透明常量收进主题：`--sidebar-strong`（品牌字色，浅色 `#101a2b` / 暗色 `#fff`）、`--sidebar-hover`（悬停底）、`--sidebar-line`（底部与右侧分隔线）；侧边栏加 `border-right: 1px solid var(--sidebar-line)`，浅色下与内容区才分得开。`.nav-item.is-active` 仍固定为品牌蓝底白字（两种主题都成立，不需要变量化）。

**回归守卫 `theme_test.go`（`TestSidebarFollowsTheme`）**：前端没有构建链也没有 DOM 测试，这类"只在某种主题下出错"的配色问题只能靠读 CSS 的用例兜住。它断言四件事：① `:root` 的 `--sidebar-bg` 相对亮度 > 0.7（浅底）、`body.theme-dark` 的 < 0.15（深底）；② 两种主题下 `--sidebar` 与底色的 WCAG 对比度 ≥ 4.5:1；③ `--sidebar-dim`（11px 分组标题）对比度也 ≥ 4.5:1——这一条当场逼出了真问题：浅色下 `#7b8ca3` 只有 3.47:1，已改为 `#64748b`（5.0:1）；④ 两套主题块必须把 6 个 `--sidebar-*` 变量都定义齐（漏覆盖会残留另一套的底色/字色）。**负向对照**：把 `:root` 的两个值改回修复前的深蓝后，用例报 `--sidebar-bg=#101a2b 亮度 0.010 < 0.70` 并失败，改回即通过。视觉验收用真实渲染：静态快照（`index.html` + `app.css` 本地化后 headless 截图）与**运行中实例**各截一张浅色、一张暗色，浅色侧边栏为白底深字、当前项蓝底白字，暗色与修复前一致。

### 16.9 历史落地记录（v2.2 原生四文件阶段，现行实现见 §16.7）

本章规格已落为 5 个文件（4 个前端资产 + 1 个嵌入入口），全部位于 `src/web/console/`：

| 文件 | 字节 | 行数 | SHA-256（前 16） | 对应规格 |
|---|---|---|---|---|
| `index.html` | 22,144 | 388 | `6aa3705360f96ed2` | §16.1 七视图 / §16.5 试聊表单 |
| `app.css` | 17,516 | 459 | `3b0a870a50cbfc31` | §16.7 变量与类名、`theme-dark` 变量组、响应式断点 |
| `app.js` | 50,522 | 1,329 | `0004b5abd20da9b6` | §16.2 端点 / §16.3 授权 / §16.4 SSE / §16.6 Markdown |
| `favicon.svg` | 393 | 6 | `052e767c938273b4` | 站点图标（独立绘制，非基线拷贝） |
| `embed.go` | 890 | 23 | `8dec40d38157bb92` | `//go:embed index.html app.css app.js favicon.svg` + `FS()/Asset()/Names()` |

四件套合计 90,575 B（88.5 KB），比基线 117,148 B 小 22.7%（文案更紧凑、CSS 去重、无冗余注释），**结构等价而非字节等价**——符合 §16.8 三层对齐法。

**自测（v2.2 历史记录；对应 `tests/console` 已废弃，现行测试见 §16.7）**：当时的 `tests/console/`（jsdom，无浏览器）**`smoke.mjs` 75/75、`auth-flow.mjs` 24/24、`error-paths.mjs` 18/18** 通过，覆盖：

| 组 | 关键断言 | TC |
|---|---|---|
| 壳与路由 | 初始视图、`#<view>` 归一化、导航高亮、切换后 hash 同步 | TC-UI-01 |
| 概览 | `/healthz` 全字段、chip、用户 id 脱敏、并发/保留期、最近请求、模型用量、柱状图峰值；`/console/api/quota` 的 BYPASSED→"非工作时段·不限额"、NOT_STARTED→"未开始"、98%→告警色 | TC-UI-01 |
| Chat | SSE 增量聚合、**只消费 `reasoning_content`**（三别名去重）、usage 分片、耗时、`stream:true` 载荷 | TC-UI-02 / TC-CHAT-10 |
| Responses | `response.created` 取 ID、`output_text.delta` 聚合、事件计数、`store:true` 载荷 | TC-UI-02 |
| 历史 | cursor 列表、搜索筛选、详情 `<dialog>`、删除级联提示 | TC-UI-01 |
| 别名 | `PUT /console/api/aliases` 载荷形状、增删改即时渲染 | TC-UI-07 |
| 主题/工具 | `body.theme-dark` + `console-theme` cookie、命令含 `origin()` 归一化基址 | TC-UI-01 |
| 健壮性 | 全程零 `console.error`，桩数据按 §5.1.1 上游怪癖构造 | — |

**验收对照**：TC-UI-01（渲染与资源）✅、TC-UI-02（流式试聊 + reasoning）✅、TC-UI-07（别名）✅（前端侧）；TC-UI-03~06 的服务端依赖（`/setup.sh`、`/setup.ps1` 端点 + origin 改写 + 回环 Host 白名单）已实现并联测通过（§8.3），前端展示的命令模板与真实端点一致 —— 三项服务端侧闭合，**真实浏览器点击/渲染仍属 T-M3-02**，分别计数，不合并宣称完成。

**TC-SET 验收对照**：TC-SET-01（备份→配置→恢复）✅ `run.sh` C / `run.ps1` C / `parity` F~G；TC-SET-03（启动器生成与执行）✅ `run.sh` A / `run.ps1` A21~A23（Windows 权限位除外，见 §8.3 跳过说明）；TC-SET-04（rc 占位 key 防重复）✅ `run.sh` A/B / `run.ps1` A29~A30/B2；TC-SET-06（两脚本对拍）✅ `parity.py` 31 条。TC-SET-02（真实 Codex daemon 重启）、TC-SET-05（`omo auth check` + `omo --print` 真实调用）仍为 ⚠ 未验证：替身只覆盖调用契约。

**已知差异（刻意为之，不影响契约）**：

| 项 | 基线 | 本实现 | 理由 |
|---|---|---|---|
| 主题初值 | cookie 缺省即浅色 | 同（不跟随系统） | §16.1 复刻线上行为 |
| CSS 自定义属性数量 | 49 | 41 | 合并同类语义变量，类名与用途不变 |
| 别名 PUT 载荷 | （线上未抓全） | `{"aliases":{...}}` | 本网关自定契约，Go 侧按此实现 |
| 图标 | 基线 `favicon.svg` | 独立重绘 | 版权边界（§16.8） |

> 注：`embed.go` 依赖 `//go:embed`，`go build` 前必须保证四个资产文件同目录存在；CI 增加一条"`go vet ./src/web/console` + 缺失资产即失败"的守卫。


### 16.10 控制台后端数据面（v2.3 补齐记录）

§16.2 列出的 5 个端点在设计初期只有前端消费方，Go 侧没有实现——前端一上线就会拿到 404。
本轮把它们补齐，并把"统计"从"只有表结构"变成"真的在写"。

**端点与实现位置**

| 端点 | 方法 | 实现 | 数据来源 |
|---|---|---|---|
| `/console/api/models` | GET | `models.go: handleConsoleModels`（复用 `writeModelsList`） | `model.Catalog.List()` / `Aliases()` |
| `/console/api/chat/completions` | POST | `models.go: consoleRoute` 包装 `handleChatCompletions` | 同上（上下文标记跳过网关鉴权） |
| `/console/api/responses` | POST | 同上包装 `handleResponses` | 同上 |
| `/console/api/responses/{id}` | GET / DEL | 同上包装 `handleResponseByID` / `handleDeleteResponse` | 同上 |
| `/console/api/aliases` | GET / PUT | `console_api.go: handleConsoleAliases` | `model.Catalog`（`Aliases` / `SetAlias` / `DeleteAlias`） |
| `/console/api/responses` | GET | `handleConsoleResponses` | `store.ListResponses(limit, cursor)` |
| `/console/api/quota` | GET | `handleConsoleQuota` | `opts.Quota`（`cmd/server: quotaBackend` → `upstream.FetchQuota`，20s 缓存） |
| `/console/api/model-usage` | GET | `handleConsoleModelUsage` | `store.ModelUsage()` |
| `/console/api/request-history` | GET | `handleConsoleRequestHistory` | `store.RequestHistory(limit)` |
| `/console/api/models/refresh` | POST | 已有（T-M1-05） | 上游 E-02 |

**12 条实现决策**

| # | 决策 | 理由 |
|---|---|---|
| 1 | 别名 PUT 是**整体替换**而非逐条 CRUD | 前端本就是"整表编辑后保存"；逐条接口要处理半成功状态，反而更难用 |
| 2 | 替换顺序"先删后建" | 反过来会在重命名（a→b、b→a）时撞唯一键 |
| 3 | 别名键归一化为小写 | 与 `Catalog.Resolve` 的大小写不敏感一致，避免出现两个只差大小写的键 |
| 4 | 拒绝 `alias == canonical ID` | 静默遮蔽最难排查：以后模型升级会永远解析到旧绑定 |
| 5 | 拒绝非 ASCII 别名 | 别名会进 HTTP 请求体与日志，纯 ASCII 才不会有编码歧义 |
| 6 | 目标必须能被 `Resolve` 解析 | 允许"指向未知模型"等于把错误推迟到用户请求时 |
| 7 | 上限 200 条、键长 ≤64 | 防御性上限：别名表存在配置文件里，无上限可被用来撑爆磁盘 |
| 8 | `expires_at` 在响应里**推算**而库中不存列 | 保留期是策略（`ResponseRetention`），改策略时历史记录应一起变；存列会留下旧值 |
| 9 | 留档库未启用时三个端点返回 503 | 空数组会被读成"没有历史"，503 才能让控制台显示"未启用留档" |
| 10 | 请求分布固定 12 桶、升序、补零 | 前端用首/末桶画时间轴，缺桶会让横轴错位 |
| 11 | 摘要主键用 `trace_id` 而非新生成 UUID | 响应头、日志、上游头三处已有同一个 ID，用户报障能直接对上 |
| 12 | 摘要写入失败只打 Warn | 统计是旁路能力；把它变成 500 是本末倒置 |

**请求摘要的采集点**（`record.go`）

| 协议 | 采集 api 值 | token 来源 |
|---|---|---|
| `/v1/chat/completions` | `chat` | 上游 `usage.prompt_tokens/completion_tokens`（非流式整包、流式终片） |
| `/v1/messages` | `anthropic` | `input_tokens/output_tokens` |
| `/v1/responses` | `responses` | 同上（OpenAI 风格字段） |

失败也记：上游 401→502、429→429、排队超时→503，错误文案截断到 200 字符。

**实测（真实二进制 + mock 上游，2026-12-10）**

| 场景 | 命令 | 结果 |
|---|---|---|
| 初始别名 | `GET /console/api/aliases` | `{"data":{}}` |
| 写入别名 | `PUT {"aliases":{"GLM":"GLM-5.3-TokenPlan"}}` | `{"data":{"glm":"GLM-5.3-TokenPlan"}}`（键已小写） |
| 别名→canonical | `POST /v1/chat/completions {"model":"GLM"}` | 上游实收 `model=GLM-5.3-TokenPlan`（mock 回显验证） |
| 模型用量 | `GET /console/api/model-usage` | `[{"model":"GLM-5.3-TokenPlan","count":1,"prompt_tokens":1,"completion_tokens":1}]` |
| 请求分布 | `GET /console/api/request-history` | 12 桶，末桶 `count:1`，其余 0 |
| 响应留档 | `POST /v1/responses {"store":true}` → `GET /console/api/responses` | 1 条 `completed`，`expires_at - created_at = 168h` 整 |
| 默认不留档 | `store` 缺省时 | 历史为空（符合 §6.4「默认不落库」决策，不是缺陷） |

**单测**：`console_api_test.go`（8 组，含 5 个子用例）+ `record_test.go`（5 组），覆盖
别名归一化/整体替换/5 类非法输入/405/无目录 503、分页游标与 `expires_at`、三端点 503、
`count` 映射、12 桶补零与窗口过滤、三协议记账、写库失败不影响响应、未装配 recorder 不 panic。

> 仍未验证：真实浏览器渲染（jsdom 只验证逻辑）、记录表在长期运行下的清理与体积、`-race`。

### 16.11 桌面端系统设置（端口自动/手动，v2.4 落地记录）

**问题**：桌面版双击图标启动，没有命令行可加；端口固定 7864 时，一旦被别的程序占用，用户只能
去翻文档找 `-listen-addr`。控制台里又没有改端口的地方。

**方案**：菜单加「系统设置…」→ 打开控制台 `#settings` 页 → 选「自动 / 手动」→ 写入数据目录 `desktop.json` 并**在线热切换端口**（前端自动跳转到新地址）。

| 取舍 | 决定 | 理由 |
|---|---|---|
| 谁能写 | 只有桌面形态（`-desktop`）注入读写口；其余 GET 回 `configurable:false`、PUT 回 501 | 命令行/服务形态的端口由 `-listen-addr` 或 `config.yaml` 决定，多一个来源会让"到底谁覆盖了谁"说不清 |
| 是否热切换 | **是**，保存后在线热切换端口（先 `net.Listen` 新端口成功再延迟优雅关闭旧端口），同步刷新托盘/菜单栏控制台地址，前端轮询新端口就绪后自动跳转 | 避免用户手动重启进程；单实例锁与进程主线程全程不断开 |
| 与 `-listen-addr` 的优先级 | **显式参数优先**，设置页的值被忽略 | 用户临时换端口排障时，不该被上次保存的值抢回去 |
| 未保存过设置 | 沿用 `config.yaml`/默认值，不拿 `desktop.json` 的默认端口覆盖 | 否则"我在 config.yaml 改了端口却不生效"会变成新的坑 |
| 文件损坏 | 回默认值 + stderr 一句告警，**不阻断启动** | 一个坏 JSON 不该让桌面应用起不来；用户可在设置页重存 |
| 保存前是否查空闲 | **查**：试绑 `127.0.0.1:<port>` 后立即关闭，占用回 400 `settings_port_in_use`；目标是本进程当前监听端口时跳过（自动端口下 `cfg` 里是 `:0`，按 `Options.ListenAddr` 的运行时实际地址识别） | 挡掉"重启后必然起不来"的值；跳过当前端口是因为旧实例还占着它，误报只会让用户困惑 |

**数据文件**（`internal/desktop/settings.go`）

| 项 | 规格 |
|---|---|
| 路径 | `<数据目录>/desktop.json` |
| 字段 | `port_mode`：`auto`/`fixed`（未知值归一成 `fixed`）；`port`：`fixed` 时 1024–65535，越界/缺省回 7864 |
| 写入 | 临时文件 + `rename` 原子替换，文件 `0600`、目录 `0700` |
| 监听换算 | `auto` → `127.0.0.1:0`（内核挑空闲端口）；`fixed` → `127.0.0.1:<port>`；桌面端始终只绑回环 |

**启动顺序**：`bootstrap` 第 3.05 阶段（`app.cfg = cfg` 之后、横幅与监听之前）调用
`applyDesktopPortSettings`，因此横幅与 `/healthz` 用的就是最终地址；实际端口在监听成功后由
`newDesktopShell`/`consoleURL` 回填进菜单与控制台 URL，横幅对 `:0` 显示"自动（实际地址见日志或菜单）"。

**端点**：`GET/PUT /console/api/settings`（`internal/api/settings.go`），免网关凭据，与其余
`/console/api/*` 同一取舍；错误码：坏 JSON 400 `settings_bad_json`、端口越界 400
`settings_invalid_port`、端口被占 400 `settings_port_in_use`、落盘失败 500
`settings_write_failed`、非桌面形态 501 `settings_not_supported`。

**保存前探测的边界**：试绑只说明"此刻没人占"，桌面端要重启才真正绑定，中间仍可能被抢
（TOCTOU）——所以文案明说"这只是一次即时检查"，启动时 `EADDRINUSE` 那条带占用 PID 的提示
仍是最终兜底。`ProbePort` 在 `api.Options` 里可注入，测试不依赖真实的端口占用。

**实测（真实二进制，2026-12-13，macOS arm64）**

| 场景 | 结果 |
|---|---|
| `-desktop` + `desktop.json{"port_mode":"auto"}` | 监听 `127.0.0.1:63093`（随机空闲端口），`GET /console/api/settings` 回 `port_mode:"auto"`、`configurable:true` |
| 页面保存 `fixed/18080` | `PUT` 回 `restart_required:true`，`desktop.json` 落盘 `{"port_mode":"fixed","port":18080}` |
| 重启 | 监听 `127.0.0.1:18080`，`/healthz` 200 |
| 显式 `-listen-addr 127.0.0.1:18081` | 监听 18081（设置页的 18080 被忽略） |

**测试**：`internal/api/settings_test.go` 12 组（GET 默认/注入、PUT 405/坏 JSON/越界/端口被占/当前端口放行/auto 不探测/写失败/成功）、
`internal/desktop/settings_test.go` 9 组（默认值、归一化、校验、监听换算、读写原子性、`ProbePort` 真绑先占后放）、
`internal/bootstrap/desk_settings_test.go` 7 组（auto/fixed/无文件/显式优先/非桌面/坏文件/注入条件）、
`tests/console/smoke.mjs` 新增 7 条设置页断言（回显、禁用联动、保存载荷、重启提示、端口占用提示）。

> 未验证：Windows 真机托盘点击（两端派发代码同构，`desktop_shell_open_windows_test.go` 已断言目标
> 为 `ConsoleURL + "#settings"`）、macOS 真机菜单栏点击。

---

## 17. 分析完整性与遗留缺口（REA 证据链审计）

### 17.1 已确认事实（可直接开发）

| # | 事实 | 证据来源 | 置信 |
|---|---|---|---|
| 1 | Go 1.26.8 / CGO_ENABLED=0 / 全依赖清单与版本 | `inspect_go_binary` buildinfo（§1.2） | observed |
| 2 | 完整符号表（六包 130+ 函数名/文件名） | .rdata 符号提取 | observed |
| 3 | 上游端点 6 个（§5.1） | 字符串区 | observed |
| 4 | 三套 API 路由全集 + `/healthz` 字段 + 网关可选鉴权 | 在线 `/console` HTML+JS、`/setup.sh` 完整抓取 | observed（线上行为） |
| 5 | 前端四文件、七视图、11 个控制台 API、SSE/Markdown 实现细节 | 在线 `app.js` 全文 | observed |
| 6 | `/setup.sh` 完整安装器规格（§8.2，含备份清单/恢复/守护进程重启） | 在线抓取全文 400+ 行 | observed |
| 7 | OAuth PKCE + 轮询授权 + 三模式认证流程 | 符号 + app.js 在线行为 | observed |
| 8 | SQLite 表结构与 Cursor 分页 | 字符串 + 在线 API | observed |
| 9 | 常量：CLIENT_VERSION=1.9.0、GLM-5.3/GLM-5.2、gpt-5.6-{terra,sol,luna} | 字符串区 | observed |

### 17.2 遗留黑盒（开发期必须闭合）——v1.3 终版状态（2026-12-09 全部定论）

| # | 缺口 | 影响闭合方式 | 终版结论 |
|---|---|---|---|
| 1 | `codeFreeSignature` 签名算法 | ~~抓包+反汇编~~ codefree-o Bun 载体明文 JS | ✅ **闭合且交叉验证**：`X-Cf-Signature = HMAC-SHA256(key=base64decode(signingSecret), "METHOD\nappId\nts\nnonce")`（CLI 代码 `c6`）；服务端 .rdata 同现 `X-Cf-AppId/X-Cf-Timestamp/X-Cf-Nonce/X-Cf-Signature/codefreeClient/X-Codefree-Quota-Schema/X-Cf-Token/X-Trace-Id/subService/clientType`——两端同方案 |
| 2 | codefree-o 本地登录态 AES 派生 | 混淆模块解混淆 | 🔶 **定论：延后**。仅 auto 模式需要；网关自身 auth 文件为明文 JSON（version/user_id/client_id/access_token/refresh_token/expires/base_url），oauth 模式不依赖该黑盒。CLI 加密模块在 payload +5993617（createCipheriv import 处），需要时解混淆即可。**M1 里程碑 auto 可降级 oauth** |
| 3 | client_id/secret 常量值 | ~~.rdata 提取~~ | ✅ **闭合**：.rdata 三个常量并排——`2542334461226y3rzqmr`（= codeFreeClientID，与 auth 文件 client_id 一致）+ `2538b593b435ordz03y5`、`2538b1906b368ack1rfoh`（相邻候选 secret）。实现时直接从本机 .rdata 该区域提取。**安全提示：不要把 secret 写进公开文档/仓库** |
| 4 | 网关鉴权开启条件 | ~~抓包~~ | ✅ **闭合（证据定论）**：服务端二进制中 `gateway_auth_required` 仅 2 处命中且**均在 setup 脚本文本内**；live `/healthz` 无该字段——**当前版本服务端未实现网关鉴权，Bearer 任意值放行**。`gateway_auth_required` 是 setup.sh 的协议预留槽位。本实现按"可选鉴权"实现即可（§6.1） |
| 5 | 上游请求头全集 | 两端二进制字面量 + CLI 明文 JS | ✅ **闭合（v1.4）**：16 个头逐条给出必发/可选与取值见 §5.2 H-01~H-16；`subService=codefree_o_chat` 双重印证（Go 二进制唯一字面量 + CLI 默认作用域）；`clientType` 判定**非必需、默认省略**（CLI 不发即可用）。M4 只需做双平台行为对拍，不再"猜头" |
| 6 | Responses API 字段集 | ~~抓包~~ | ✅ **闭合（2026-12-09 实测）**：`POST /v1/responses`（store=true）→ `GET /v1/responses/{id}` 全链路成功。实测字段：`created_at`（epoch 秒）、`incomplete_details`、`parallel_tool_calls`、`output_text`（**网关便捷字段，非 OpenAI 标准**）、`usage.input_tokens_details.cached_tokens`、`usage.output_tokens_details.reasoning_tokens`、`usage.total_tokens`、`previous_response_id`、`status/error` |
| 7 | `/v1/messages` 在线确认 | ~~curl 验证~~ | ✅ **闭合（2026-12-09 实测）**：返回完整 Anthropic 结构；模型 `GLM-5.3-TokenPlan` |

**v1.3 新增事实**：
- 网关 auth 文件（`data/codefree-auth.json`）为明文 JSON：`{version, user_id, client_id, access_token, refresh_token, access_token_expires_at, refresh_token_expires_at, base_url}`；
- `/v1/models` 实测模型：`DeepSeek-V4.1-Flash-1017-TokenPlan`、`GLM-5.3-TokenPlan`、`Qwen3.8-27B-TokenPlan`、`TeleXing4.0-29B-A4B`，均带 `api_capabilities.anthropic_messages` 能力字段；
- 服务端常量区还有 `CODEFREE_CLIENT_VERSION`、`https://www.srdcloud.cn`、PKCE（`code_challenge`/`grant_type`）等字样，与 §5 一致。

**结论：§17.2 七项黑盒全部定论——两项实测闭合（#6/#7）、三项代码级闭合（#1/#3/#5）、一项证据定论（#4）、一项显式延后（#2，降级路径明确）。两平台（Windows + macOS）可全量开工。**

### 17.3 建议的补测动作（macOS 开工前一次性完成，约半天）

```bash
# 1) 在线验证 Anthropic API（闭合 17.2#7）
curl -s http://127.0.0.1:7864/v1/messages -H 'content-type: application/json' \
  -d '{"model":"GLM-5.3","max_tokens":16,"messages":[{"role":"user","content":"ping"}]}'
# 2) 提取 client_id/secret（闭合 #3）：在 .rdata 中定位 codeFreeClientID 邻近常量
# 3) mitmproxy 抓 Windows 版上游请求（闭合 #1/#5）：
#    固定 nonce 重放 → diff 出签名输入；确认头全集
# 4) Ghidra（macOS/Linux 侧 REA）反汇编 17.2#1/#2 两函数
```

### 17.4 结论

- **文档已覆盖**：架构、分层、配置、认证、三套 API 协议、前端、setup、桌面集成、存储、构建、里程碑、80+ 测试用例——**可以立即开工 M0/M2/M3**（这三块不依赖黑盒）。
- **开工前需闭合**：§17.2 的 #1/#3/#5（上游连通三要素），约半天工作量（§17.3）。
- **可延后闭合**：#2（auto 导入，可先降级 oauth）、#4（鉴权默认关闭）、#6（协议增量，迭代补齐）。
- **REA 分析路径回顾**：`inspect_go_binary`（构建元数据/依赖）→ 字符串/符号提取（端点/包结构/常量）→ 在线控制台抓取（前端/契约/安装器全文）——三步已把**可静态观察的事实全部挖尽**；剩余黑盒均为运行时算法（签名/解密），必须用抓包 + 反汇编闭合，这是方法论的边界，不是分析遗漏。

---

## 18. 与原版逐字段对拍（T-M4-01 / TC-DIFF-04、TC-DIFF-05）

> 实测时间：2026-12-10，本机 Windows。原版：`codefree2api-windows-amd64\codefree2api-server.exe`
> （sha256 `4cd099b8…7c245`）。重写版：`dist\windows-amd64\codefree2api-server.exe`（本轮构建）。
> 两边都以**全新未登录状态**启动（原版 `--auth-file` 指向临时目录里不存在的文件），
> 因此本节的"502"是真实的"没有凭据"路径，不是伪造。harness 见 §18.7。

### 18.1 为什么"照着文档实现"还要对拍

§15 的用例是**我们读出来的契约**，读的方式是"抓一次线上响应 + 看二进制里的字面量"。这种读法
有两个天生盲区：

1. **顺序**：文档记的是"各个错误长什么样"，没记"哪条先判"。例如未登录 + 未知模型，
   先回"去登录"还是先回"模型不存在"，客户端体验完全不同（一个让用户点登录，一个让用户改配置）。
2. **兜底**：文档记的是"正常情况下怎么回"，没记"依赖不可用时怎么回"。例如模型目录拿不到时
   回 503 还是回内置列表，只有真跑一遍才知道。

这两类问题单测发现不了——单测的期望值也是我们写的。所以 M4 的第一件事是把两边都当黑盒跑一遍，
用**同一份请求矩阵**逼出差异，再逐条判断"是对齐还是登记"。

### 18.2 对拍方法

- **同一份请求**：`tests/diff/probe.py` 的 32 个用例，覆盖三套 API 的错误面、控制台 JSON、
  SPA 回退、`setup.sh/ps1`、`/healthz`。
- **同一份判据**：`tests/diff/compare.py` 比状态码、媒体类型（只到分号前）、响应体类别、
  JSON 结构签名（所有键路径）、点名字段取值；**不比** `message` 文案、数组元素个数。
- **各用各的模型名**：两边内置目录不同（原版 `GLM-5.3`/`GLM-5.2`/`Qwen3.8-27B`/`DeepSeek-V4-Flash-0731`，
  我们 `…-TokenPlan` 系列），所以 `{model}` 占位符在两侧各自替换成本方 canonical ID。
  这不是"放宽比较"：目录差异本身在 §18.4 单独登记。
- **不复用登录态**：带真 token 跑会拿真凭据打上游，结果不可复现且有泄露风险；需要真实成功响应的
  用例（`TC-DIFF-01/02/03`）走 §18.5 的人工黑盒流程。

### 18.3 实测矩阵（32 用例）

错误体格式：OpenAI 族 `{"error":{"message","type","code","param"}}`；Anthropic 族
`{"type":"error","error":{"type","message"}}`（无 `code`/`param`，与原版一致）。

**路由与通用错误**

| 用例 | 请求 | 原版 | 我们 | 判定 |
|---|---|---|---|---|
| `unknown_path` | `GET /nope` | 404 `not_found` / `invalid_request_error` | 同 | 一致 |
| `chat_wrong_method` | `GET /v1/chat/completions` | 404 `not_found` | 同 | 一致 |
| `options_chat` | `OPTIONS /v1/chat/completions` | 404 `not_found` | 同 | 一致 |
| `console_api_unknown_post` | `POST /console/api/nope` | 404 JSON `not_found` | 同 | 一致 |
| `console_index` | `GET /console/` | 200 HTML | 同 | 一致 |
| `console_deeplink` | `GET /console/responses/xyz` | 200 HTML（SPA 回退） | 同 | 一致 |
| `console_model` | `GET /console/api/model` | 200 HTML（**注意**：原版把拼错的 API 也回 SPA；正确路径 `/console/api/models` 已注册为控制台模型列表） | 同 | 一致 |
| `console_request` | `GET /console/api/request` | 200 HTML | 同 | 一致 |
| `console_app_js` | `GET /console/app.js` | 200 文本 | 同 | 一致 |

> 关键结论：原版**不做"方法不匹配"和"路径拼错"的区分**，也没有 405——一律 404 JSON；
> 唯一例外是 `GET /console/*` 走 SPA 回退。我们的 `unknownRouteWriter` 就是为这条规律写的：
> 只在"业务处理器写出的 404/405 且没带 `Content-Type`"时改写，业务自己写的 JSON 404 原样放过。

**Chat（`/v1/chat/completions`）**

| 用例 | 请求 | 原版 | 我们 | 判定 |
|---|---|---|---|---|
| `chat_bad_json` | 非法 JSON | 400 `invalid_json` | 同 | 一致 |
| `chat_missing_model` | 缺 `model` | 400 `model_required` + `param=model` | 同 | 一致（本轮对齐） |
| `chat_unknown_model` | 目录外模型 | 400 `model_not_found` + `param=model` | 同 | 一致 |
| `chat_no_auth` | 合法模型、无凭据 | 502 `upstream_auth_required` / `upstream_error` | 同 | 一致（本轮对齐） |
| `chat_missing_messages` | 合法模型、缺 `messages`、无凭据 | 502 `upstream_auth_required`（**先判鉴权，不看 messages**） | 同 | 一致（本轮对齐） |

**Responses（`/v1/responses`）**

| 用例 | 请求 | 原版 | 我们 | 判定 |
|---|---|---|---|---|
| `responses_bad_json` | 非法 JSON | 400 `invalid_json` | 同 | 一致 |
| `responses_missing_model` | 缺 `model` | 400 `model_required` + `param=model` | 同 | 一致（本轮对齐） |
| `responses_get_missing` | `GET /v1/responses/nope` | 404 `response_not_found` | 同 | 一致 |
| `responses_delete_missing` | `DELETE /v1/responses/nope` | 404 `response_not_found` | 同 | 一致 |

**Anthropic（`/v1/messages`）**

| 用例 | 请求 | 原版 | 我们 | 判定 |
|---|---|---|---|---|
| `messages_bad_json` | 非法 JSON | 400 `type=invalid_request_error` | 同 | 一致 |
| `messages_missing_model` | 缺 `model` | 400 `type=invalid_request_error` | 同 | 一致 |
| `messages_no_auth` | 合法模型、无凭据 | 502 `type=api_error` | 同 | 一致（本轮对齐） |

**模型目录**

| 用例 | 请求 | 原版 | 我们 | 判定 |
|---|---|---|---|---|
| `models` | `GET /v1/models` | 503 `upstream_model_catalog_error` / `server_error` | **200 + 内置目录** | 已登记差异（§18.4-2） |
| `models_query` | `GET /v1/models?sub_service=…` | 同上 503 | 同上 200 | 已登记差异 |

**控制台 JSON**

| 用例 | 请求 | 原版 | 我们 | 判定 |
|---|---|---|---|---|
| `console_aliases` | `GET /console/api/aliases` | 200 `{aliases, supported}` | 同形状 | 一致（键集合） |
| `console_aliases_unknown_target` | `PUT` 目标不在目录 | 400 `invalid_target` + `param=aliases` | 同 | 一致（本轮对齐） |
| `console_aliases_empty_target` | `PUT` 目标为空 | 400 `invalid_target` + `param=aliases` | 同 | 一致（本轮对齐） |
| `console_responses` | `GET /console/api/responses` | 200 `{object, data, next_cursor}` | 同形状 | 一致（`next_cursor` 类型不同，§18.4-9） |
| `console_refresh` | `POST /console/api/models/refresh` | 503 `upstream_model_refresh_error` / `server_error` | 同 | 一致 |

**setup 与健康**

| 用例 | 请求 | 原版 | 我们 | 判定 |
|---|---|---|---|---|
| `setup_sh` | `GET /setup.sh` | 200 文本 | 同 | 一致 |
| `setup_ps1` | `GET /setup.ps1` | 200 文本 | 同 | 一致 |
| `setup_sh_foreign_host` | `GET /setup.sh` + `Host: evil.example` | **200**，且脚本 `DEFAULT_ORIGIN='http://evil.example'` | **403** `setup_host_rejected` | 已登记差异（§18.4-3） |
| `healthz` | `GET /healthz` | **503**，`auth_mode=oauth`、`auth_status=missing` | **200**，`auth_mode=auto`、`auth_status=missing` | 已登记差异（§18.4-1） |

汇总：**32 个用例，28 项一致，4 项已登记差异，0 项非预期差异。**

### 18.4 已登记的有意差异

"有意"= 有明确理由、写进白名单、行为变化会在 `make diff-test` 里报漂移。判据是"是否改变客户端的
行为"：只改文案的，要求一致；改了"要不要重试/换模型/弹登录"的，要么对齐，要么在此登记。

| # | 差异 | 原版 | 我们 | 理由 | 风险 |
|---|---|---|---|---|---|
| 1 | `/healthz` 就绪语义 | 未授权 → **503**，`auth_mode=oauth` | 未授权 → **200**，`auth_status=missing`，`auth_mode=auto` | 把"进程可用"与"上游已授权"分成两个信号：进程/DB 坏了才 503；上游没登录用 `auth_status` 表达。`auth_mode` 取配置值（默认 auto，可被 CLI/env 覆盖） | 有客户端把 503 当"必须登录"的探针；我们改用 `auth_status` 判定，安装器与前端已按此实现 |
| 2 | `/v1/models` 目录来源 | 目录不可用 → 503 | 内置兜底目录 → 200 | 客户端启动探测不能被上游抖动拖垮；兜底目录来自实测抓取（§17.2 末） | 兜底目录可能滞后于上游真实目录；`/console/api/models/refresh` 成功后覆盖 |
| 3 | `/setup.sh` Host 校验 | 任意 Host 都吐脚本，并把该 Host 写进 `DEFAULT_ORIGIN` | 非本机 Host → 403 `setup_host_rejected` | 原版这是**DNS rebinding 洞**：攻击者把域名解析到 127.0.0.1，诱导用户 `curl` 后拿到指向攻击者域名的配置，凭据被中继 | 用户若真用"域名反代网关"访问控制台，需要在配置里显式放行该 Host（文档 §8.2 已写） |
| 4 | 错误文案 | 英文 | 简体中文 | 本项目交付对象是中文用户；码/类型/参数全部与原文一致 | 按文案做断言的客户端会失效（极少见）；按 `code`/`type` 判断的不受影响 |
| 5 | `Content-Type` | `application/json` | `application/json; charset=utf-8` | 显式声明编码，避免浏览器按本地编码猜 | 严格比对完整头值的探针会报差异；按媒体类型解析的不受影响 |
| 6 | 别名默认值 | 预置 `gpt-5.6-luna/sol/terra → 三个真实模型` | 预置为空 | 原版预置的名字指向它的模型目录；我们的目录不同，硬套会指错模型。用户要兼容旧客户端时在控制台自己加 | 期望"开箱就有 gpt-5.6-* 别名"的用户需要手动配一次（`/setup.sh` 生成的配置直接用 canonical 名，不受影响） |
| 7 | `supported` 列表内容 | 4 个公开名 | 真实目录（`…-TokenPlan` 系列） | 展示"当前确实能用的模型"，与实际请求一致 | 无 |
| 8 | `next_cursor` 取值 | 整数偏移（`0` 表示末页） | 不透明串（`""` 表示末页） | 游标是服务端实现细节，客户端只该"原样回传"；不透明化后改分页策略不破坏契约 | 有客户端把 `next_cursor` 当数字比较/自增的会坏（已在前端按"是否为空"判断） |
| 9 | 控制台端点集合 | 11 个 | 13 个（多 `model-usage`、`request-history`） | §15.11 的统计需求 | 纯增量，不影响既有端点 |
| 10 | 前端资源 | 原版四文件（≈24.6 KB HTML） | 自研控制台（≈22.1 KB HTML） | 按 §16 设计重写，视图/交互对齐、体积更小 | 视觉与文案不完全相同；`/console` 的功能用例（TC-UI-*）单独覆盖 |
| 11 | `/v1/models` 条目字段 | `api_capabilities`（Anthropic 面能力）、`input_modalities`/`output_modalities`、`max_input_tokens` 等 | 窗口与能力字段齐全（`context_window`/`max_input_tokens`/`max_output_tokens`/`capabilities`），另有原版没有的 `display_name`（配了别名时还有 `aliases`）；但**没有** `api_capabilities` 与 `input_modalities`/`output_modalities` 三组 | 窗口与能力位按原版口径输出（2026-12-10 对拍 5 个模型逐项相等）；Anthropic 面的 `system_prompt_update`/`tool_update` 语义尚未实现，故不输出 `api_capabilities`，避免报一个我们不遵守的承诺 | 依赖 `api_capabilities` 判断 Anthropic 缓存行为的客户端拿不到键；按 `context_window`/`max_input_tokens` 做预算的客户端两边一致 |
| 12 | CLI 参数集合 | 11 项：`-auth-file` `-auth-mode` `-base-url` `-client-version` `-config` `-import-local-auth` `-listen-addr` `-max-concurrent` `-response-retention` `-sqlite-path`（**无** `-data-dir`/`-log-file`/`-log-level`/`-api-key`/`-desktop`/`-version`） | 17 项：原版 11 项 + `-data-dir`/`-log-file`/`-log-level`/`-api-key`/`-desktop`/`-version`/`-v` + `-h, --help` | 测试隔离（每个用例一个临时目录）、同机多实例、把库放到同步盘；日志级别与网关密钥需要可配置；桌面形态需要显式声明 | 只增不减：原版能用的调用方式我们都接受。**反过来的风险**是有人写脚本调 `-data-dir` 再拿去跑原版会失败 |
| 13 | 版本查询 | 无 `-version`/`-v`，且 `-help`/`--help` 以**退出码 1** 结束 | `-version`/`-v` 打印 `1.9.0 (windows/amd64, go1.26.12)` 并退出 0 | 打包冒烟、用户报障、`/healthz` 对不上时都要先确认"跑的是哪个二进制" | 用 `--help` 退出码判断"能不能启动"的脚本会得到不同结论 |

> **出处（2026-12-10 复验）**：`codefree2api-server.exe -help` 实测输出「Usage of codefree2api:」+ 11 个 flag，**退出码 1**；
> 其中 `-import-local-auth` 的说明后**没有** `(default true)`，即原版默认 **false**——我们曾把默认值写成 `true`
> 并在注释里声称"与原版一致"，本轮按实测改正（`DefaultImportLocalAuth = false`，`TestDefaults` 断言同步）。

### 18.5 本轮由对拍驱动修正的实现

对拍不是"看一眼报告"，每条差异都落到了代码里：

| # | 问题 | 修正 | 位置 |
|---|---|---|---|
| 1 | 缺 `model` 回 `invalid_request_error`，原版是 `model_required` | 改成同码，`chat` 与 `responses` 两处 | `api/chat.go`、`api/responses.go` |
| 2 | 未登录时先报"模型不存在"（因为本地目录里没有该模型），原版先报"去登录" | 模型解析后、语义校验前插入凭据判断；`messages`/`responses` 同样前置 | `api/chat.go`、`api/responses.go`、`api/anthropic.go` |
| 3 | 缺 `messages` 被归到 `invalid_json` | 拆出 `validateChatPayload`：`invalid_json` 只表示"读不出 JSON"，语义错误给 `invalid_request_error` + `param=messages` | `api/chat.go` |
| 4 | 别名四种拒绝各有各的码（`invalid_alias`） | 统一 `invalid_target` + `param=aliases`，原因写进 message | `api/console_api.go` |
| 5 | `/healthz` 未授权时缺 `auth_user_id`，且 `auth_status` 用内部词 `unauthenticated` | 键常驻（`""`/`null`）；对外词表把"没有凭据"翻译成 `missing` | `api/health.go` |
| 6 | 控制台别名返回 `{data:{}}` | 改为 `{aliases, supported}`（与 `app.js` 双向对齐） | `api/console_api.go`、`web/console/app.js` |
| 7 | 末页省略 `next_cursor` | 常驻（末页 `""`） | `api/console_api.go` |
| 8 | `/console/api/model` 404（因为规则里排除了 `/console/api/`） | 去掉排除：`GET /console/*` 一律 SPA 回退；方法不匹配由 mux 的 404 表达 | `api/errors.go` |
| 9 | `POST /console/api/aliases` 回 405 + `Allow` | 改 404 `not_found`（原版对所有方法不匹配都回 404） | `api/console_api.go` |
| 10 | 上游 401/406 统一叫 `upstream_auth_required` | 分流："本地没凭据"→`upstream_auth_required`；"凭据被拒/刷新失败"→`upstream_auth_refresh_failed`，两者都 502 `upstream_error` | `api/chat.go` 的 `writeUpstreamError`、`authMissing` |
| 11 | Anthropic 面鉴权失败回 `authentication_error` | 改 `api_error`（与原版一致） | `api/anthropic.go` |
| 12 | 目录同步失败没带 `type` | 503 `upstream_model_refresh_error` + `type=server_error` | `api/models_refresh.go` |

第 5 条的连带改动在展示层：`auth_status` 的值是契约（`missing`/`authorized`/`expired`/`environment`），
不能为了好看改值，所以前端加了 `authStatusLabel()` 做单向映射（`missing`→"未登录"、`expired`→"已过期，
需重新登录"、`environment`→"环境变量凭据"，未知状态原样透出）。同时把 `environment` 计入"已授权"
——凭据来自环境变量同样能用，若按状态字判成未授权，用户会被诱导去点登录、覆盖掉可用的环境凭据。
`tests/console/auth-flow.mjs` 的夹具随之从内部的 `unauthenticated` 改成对外真实的 `missing`（当前 24/24 通过）。

第 10 条是这次最有价值的一条：用户报的 `502 upstream_auth_refresh_failed` 在原版里**只**出现在
"有凭据但被上游拒绝"这一条路径上。我们此前既没有这个码，也没把两种失败分开，导致用户看到
"鉴权失败"却不知道该重新登录还是该改配置。现在两者分开，且 `/healthz` 的 `auth_status`
（`missing` / `expired` / `authorized` / `environment`）就是判断依据。

### 18.6 未覆盖项（不得据此声称"完全等价"）

| 未覆盖 | 原因 | 后续 |
|---|---|---|
| `TC-DIFF-01` 非流式成功响应逐字段 | 需要真实上游凭据；未登录只能验证错误面 | 人工黑盒：登录后同提示词双跑，按 §15.3 字段表核对（含 `usage`、`output_text`、`incomplete_details`） |
| `TC-DIFF-02` 流式事件序列 | 同上 | 人工黑盒：`sse` 抓两路事件流，比对 `data:` 事件类型序列与 `[DONE]` 收尾 |
| `TC-DIFF-03` 上游请求头/体 | 需要 mitmproxy 抓包 | 人工黑盒：固定 nonce 重放，diff 出签名输入与头全集（§5.2 H-01~H-16） |
| 上游 429 | 需要故障注入上游 | 已有单测（`upstream_rate_limited` + `Retry-After`），未与真上游对拍 |
| 网关 Bearer 鉴权 | 原版未实现该开关（§17.2-4） | 只对比"未开启"路径；开启路径是我们新增能力 |
| macOS 运行时 | 本机只有 Windows | v1.31 起不再"待 macOS 机器"：macOS 运行由 CI 的 macOS runner 跑一份 `probe-platform.py` 快照，再由 `parity` 作业与 Windows 侧相减（§18.9）；本机仍只能出 windows 侧那一份。Linux 不再参与（ADR-0005） |

### 18.7 复现方式

```bash
# 构建 + 对拍（原版路径用 REF 传）
make build
make diff-test REF=/path/to/codefree2api-server.exe
# 排查时保留临时目录（两边原始 JSON + 原版日志）
make diff-test-keep REF=/path/to/codefree2api-server.exe
```

harness 细节（32 个用例怎么加、白名单怎么写、比较规则）见 `tests/diff/README.md`。
判据一句话：**差异是否改变客户端行为**——只改文案的要求一致，改了"重试/换模型/弹登录"的
要么对齐代码，要么进白名单并写明理由。

对拍同时暴露了一类**文档缺陷**：RTM 把"双平台全 TC 回归"写成 `TC-DIFF-05`，与 §15.7 的
控制台对拍撞号；`TC-RSP-12`（流式 `function_call` 增量）则是"定义了却没人引用"。撞号和漏引用
都不会让测试变红，只会让人对着同一行问"到底测哪个"。因此新增守卫：

```bash
python3 scripts/gates/check-traceability.py    # make trace-check，已并入 make lint
```

它做三件事：TC 双向闭合（§15 定义的每一条都被 RTM 引用、RTM 引用的每一条都有定义，
`TC-CHAT-01~06` 这类范围写法会展开后再比）、编号零填充（`TC-<模块>-<两位>`、`IR-<三位>`、
`SR/AR-<三位>-<两位>`）、§15.N 章节号不跳号不重复。当前实测：**128 条 TC 双向闭合**
（§15.1~15.11 94 条 + §15.12 34 条）。

### 18.8 结论

- 入站契约（路由、状态码、错误码/类型/参数、控制台 JSON 形状、SPA 回退）在**未登录路径**上
  与原版一致，差异仅 4 项且全部有安全/可用性理由；
- 原版的两处"反直觉行为"已复刻并加了注释：方法不匹配回 404 而非 405、`GET /console/api/<拼错>`
  回 SPA；
- 原版的两处**缺陷**没有复刻：`/setup.sh` 的 DNS rebinding 洞、`/healthz` 把"上游未登录"当"进程
  未就绪"；
- 成功响应与流式事件序列仍属人工黑盒（§18.6），在 `TC-DIFF-01/02/03` 关闭前，文档只声称
  "错误面等价 + 形状等价"，不声称"逐字节等价"。

**任务状态**：`T-M4-01` 记 **联调**，不记关闭——错误面（32 用例）已全绿，但 `TC-DIFF-01/02/03`
需要真实凭据与 mitmproxy，按状态机只能停在"联调"。`TC-DIFF-04` 因目录来源属有意差异，同步停在
"联调（形状已对拍）"；`TC-DIFF-05`（控制台 JSON 形状）可关闭。台账见 RTM v1.14 主矩阵与 §5 索引。

### 18.9 双平台一致性对拍（IR-019 / SR-019-01,02 / TC-DIFF-06 / A-44，v1.31）

§18.1~18.8 对拍的是"**原版 vs 重写版**"（同一台机器）。IR-019 要的是另一种对拍：
"**同一份重写版，在 Windows 与 macOS 上各跑一次，结果必须一致**"。这条从 v1.2 立项起一直
是 `❌`，理由写的是"没有 macOS 机器"——但真正的缺口不是机器（CI 里一直有 macOS runner），
而是**没有任何一步把两台机器的结果放在一起相减**：windows 作业跑完出报告，macOS 上
`TC-DIFF-06` 从未被执行，两份结果从来没见面。

v1.31 把它拆成三段，每段都有"这台机器验不了"时的诚实出口：

| 段 | 命令 | 制品 | 缺口时怎么办 |
|---|---|---|---|
| 采集（Windows） | `python3 scripts/ops/coverage.py --run --json dist/reports/parity/coverage-windows.json` | 逐条 TC 的 `pass/fail/skip` | 单条跑不起来记 `ok=null` + 原因，不冒充通过 |
| 采集（macOS） | 同上，CI 的 `coverage-macos` 作业 | `coverage-macos.json` | 同上 |
| 相减 | `python3 scripts/gates/check-platform-parity.py --dir dist/reports/parity --write docs/reports/platform-parity.md` | 《双平台一致性对拍》 | 少于两份快照退出码 **3**（"本机验不了"），门禁记跳过 |

除 TC 结果，还要比**响应本身**：`scripts/ops/probe-platform.py` 在每台 runner 上用同一个二进制、
同一份临时数据目录起一次服务，跑 `tests/diff/probe.py` 的 32 例矩阵，产出
`probe-<平台>.json`；`check-platform-parity.py` 用 §18.3 里那套 `compare_case`（**同一份实现，
不另写一套归一化**）比：状态码、媒体类型、响应体类别、JSON 键集合，外加
`error.type`/`error.code`/`object`/`type` 四个稳定字段的取值。时间戳、`id`、耗时、数据目录路径
照 §18.4 归一化后不参与比较。

判定口径（这是"差异项零白名单"的落法）：

1. **只在两端物理存在的检查才参与对拍**。`tests/coverage/registry.json` 新增 `platforms`
   字段，只标 4 条：`TC-DIFF-04/05`（要 Windows 原版 exe）、`TC-BLD-03`/`TC-WIN-02`（要
   powershell 跑 `package.ps1`）。这是**检查的物理属性**，不是"结果不一样但先放过"。
2. 两端都跑了同一条：通过/失败必须一致，一侧失败即判"不一致"并退出码 1。
3. 一侧因环境缺失（runner 上没有 Chromium、没有图形会话）没跑：记"**未对拍**"并写明原因，
   单独计数，**不折算成一致**。
4. 黑盒用例集合两端必须相同，缺一条也算失败——否则"少跑一半用例"会伪装成"全部一致"。

本地只能跑采集与"未对拍"分支：`scripts/ci.py` 里 `parity` 步骤在本机恒为跳过（退出码 3），
这是设计如此，不是漏跑。真正的相减发生在 CI 的 `parity` 作业（`needs: build, coverage,
coverage-macos`，三平台 probe 快照 + 两份 TC 快照相减，报告作为 `platform-parity` 制品上传）。

**首次真跑结论（run `49071100389`，commit `7a575d0`，14 个 job 全绿）**：

| 项 | 结果 |
|---|---|
| TC 逐条对拍（Windows vs macOS，同一份 128 条登记表） | 一致 **104** / 不一致 **0** / 未对拍 **5** / 仅单平台 **6** |
| 黑盒响应矩阵（同 32 例，三平台各跑一遍） | 一致字段比较 **64** / 不一致 **0** / 缺用例 **0** |
| 报告 | `docs/reports/platform-parity.md`（由脚本生成，**不手改**） |

"未对拍 5 条"是 `TC-BLD-02`、`TC-MAC-07`、`TC-MIG-01,02,03`——它们在登记表里标"不可自动化"，
两侧都没执行，所以如实记未对拍而不是"一致"。"仅单平台 6 条"是 `platforms` 声明的物理独占
（要 Windows 原版 exe、要 powershell 跑 `package.ps1`）。两者都不参与相减，这是口径，不是白名单。

同一轮里 macOS 的 `build` 作业还给了 `SR-013-01` 的运行时证据：矩阵中 **darwin/amd64 制品在
arm64 runner 上通过**（`arch -x86_64`，Rosetta 2），与原生 darwin/arm64 一起把"另外两个制品的
运行时"补齐，剩下的只有 `universal` 合并（需 macOS `lipo`，属 R-06 打包项）。

#### 第一次在 macOS 上跑，红出来的是**测试自己**的三个可移植性缺陷（v1.31.1）

第一次接上 `coverage-macos` 作业时，macOS 侧 9 条 TC 失败（`TC-SET-01..06`、`TC-UI-03/04/05`）。
逐条查下去，没有一条是产品缺陷，全是"只在 Windows 上跑过"留下的假设：

| 症状 | 真实原因 | 修法 |
|---|---|---|
| 设置用例 `TC-SET-01..05` 全红（一个脚本失败连坐 8 条） | `expect_mode` 只用 `stat -c %a`（GNU），macOS 的 BSD `stat` 没有 `-c`，权限断言读成 `missing` | GNU/BSD 双写法回退（`stat -f %Lp`） |
| 同上（安装器侧） | `cp -p -- "$target" "$backup"` 在 macOS 上被当成非法选项 | 去掉 `--`（路径都是绝对路径，不会以 `-` 开头） |
| `TC-SET-06`（sh/ps1 对拍）红 | `setup.ps1` 是**给 Windows 写的**安装器；在 macOS 上比 sh 与 ps1，比出来的全是平台差异 | 非 Windows 直接退出码 3（"本环境跑不了"），登记表加 `platforms: ["windows"]` |
| 设置用例仍报「mock 网关未启动」，`gw.log` 一个字都没有 | `http.server.HTTPServer.server_bind` 会调 `socket.getfqdn()` 做反向 DNS；这台 runner 的反向解析被黑洞，进程卡在 bind 里既不写端口文件也不打印（Windows/Linux 上秒过） | 自建 `LoopbackHTTPServer` 覆盖 `server_bind`，跳过 `getfqdn`；`scripts/gates/check-soak.py` 的假上游同样处理 |
| 设置用例改完仍红，报 `port_file…: unbound variable` | `echo "…（port-file=$port_file）…"`：变量名后面紧跟全角括号，**macOS 的 bash 3.2 把 UTF-8 高位字节算进变量名**（Git Bash 的 bash 5 不算） | 统一写成 `${port_file}`；同类写法在 `setup.sh` 里还有 4 处，一并改掉 |

这四处的共同点：**检查本身是"机器无关"的写法，但只在一种机器上被执行过**。所以

- `coverage.py --run` 现在会把每条失败的最后 6 行输出压成一行摘要（原先只列 ID，
  CI 日志里只能靠猜；只留"最后一行"又被 bash 的 `Terminated: 15` 作业通知顶掉过一次）；
- 新增 `scripts/gates/check-shell-portability.py`，把这三类静态钉住：**变量紧跟非 ASCII**、
  `stat -c`（GNU）、`cp -p --`（GNU）、`readlink -f`、`sed -i '…'`。它自带负向对照
  （`--self-test` 的坏样本必须被报出来），接入 `scripts/ci.py` 与 CI 的 `guard` 作业；
  确实需要 GNU 写法的地方用行尾 `# noqa: shell-portability` 显式豁免（`run.sh` 的
  `stat -c || stat -f` 回退就是这种）。

### 18.10 只允许回环监听（IR-015 / TC-SEC-04 / A-34，v2.22）

TC-SEC-04 的验收口径在 v2.22 改为「非回环监听必须被拒绝」。这不是把原问题换个说法，而是
承认上一版「打印防火墙命令」没有闭合风险：Windows 侧的命令只有 CI 真跑过，macOS 的 pf anchor
从未被安装过，启动横幅里的提示则完全依赖用户自己复制执行。对本地自用网关来说，更可靠的边界
是**根本不监听非回环地址**，而不是先暴露再提醒用户去补规则。

| 层 | 现在的行为 | 验证 |
|---|---|---|
| `config.Validate` | 只接受 `127.0.0.1`、`localhost`、`[::1]` 与 `0~65535` 端口；`0.0.0.0`、`[::]`、空主机名、局域网 IP、普通域名直接返回错误 | `TC-CFG-02`、`TC-SEC-04` 的 `go test ./internal/config` 表驱动用例 |
| 启动装配 | `LoadWith` 失败即退出，不会先监听再打印告警；横幅不再生成防火墙建议 | `go test ./internal/bootstrap`（回环横幅用例） |
| 安装/文档 | 不再提供 `-print-firewall-command`；Windows 与 macOS 文档都不再要求放行入站规则 | 脚本/文档静态守卫与人工复核 |

**删除的旧实现**：`src/internal/platform/firewall.go`、`src/internal/bootstrap/firewall.go`、
`scripts/gates/check-firewall.py`、`packaging/product.json` 的 `macos_firewall_anchor`，以及
`scripts/ci.py` 的 `firewall` Step。`scripts/gates/check-version-ssot.py` 不再要求这些文件存在，
避免"删了功能但门禁还逼它复活"。

**仍然保留的边界**：`-api-key` 只保护 `/v1/*`，`/healthz`、`/console/` 与控制台 API 仍免鉴权；
因此「监听回环」是网络边界，不是完整鉴权。需要远程使用时，应在同机放反向代理（回源
`127.0.0.1:7864`）或走 SSH 隧道，并自行在代理层加认证。

### 18.11 长跑、库体积与"过期真的会被删"（IR-010 / SR-010-02 / A-27，v1.31）

上一轮 RTM 给 SR-010-02 的结论是「清理与级联单测通过；跨重启清理由
`TestRestartCleanupDropsExpired` 实测；**长期运行仍未验**」。这里的"长期"没法靠 CI 等一周，
但可以拆成三件**今天就能判**的事（`scripts/gates/check-soak.py`）：

| 判据 | 做法 | 不成立时的样子 |
|---|---|---|
| 稳定性 | 本地假上游 + 真网关，限速 40 req/s 持续 20 s（SSE 与非流各走一遍） | 出现任一非 200 / 读不到响应体 |
| 库不失控 | 每 2 s 采 `responses` 行数、库字节、进程 RSS；体积上限 64 MB | 行数 ≠ 成功留档数（多=重复写，少=静默丢档）或体积斜率不对 |
| 过期会被删 | 重启并 `--response-retention 1s`，`responses` 归零而 `requests` 保留 | 行数不变（清理没跑）或 `requests` 也被删（删库而非清理） |

本机实测（`--duration 20 --rps 40 --concurrency 6`）：**806 次请求全部成功**
（`/v1/responses` 726 + SSE chat 80），p95 **3 ms**，库 **4.9 MB**，`responses` 806 行
（与两类成功数之和严格相等），168h 重启后仍是 806 行，1s 重启后 0 行而 `requests` 保留 806 行。

早期调试中的失败暴露的都是**真问题**：

1. 首跑打的是 `/v1/chat/completions`，20880 次成功后 `responses` 表 0 行——因为 chat 面
   当时**不写留档**，写留档的是 `/v1/responses`（`previous_response_id` 语义需要它）。判据当时
   只算 `/v1/responses` 的成功数；v2.16 起 chat 最终响应也写入 `responses` 表，判据已改为
   「`responses` 行数 == `/v1/responses` 成功数 + chat 成功数」。
2. 第二次仍然 0 行：`/v1/responses` 的留档只在 `store: true` 时写入（`responses.go` 里
   `if req.Store`）。请求体补上 `store: true`，540 次成功 → 540 行，一行不多一行不少。

负向对照是**中间那次 168h 重启**：保留期没到，行数必须一条不少。没有这个对照，「1s 重启后表空了」
也可能是启动时把库删了重建——那就成了"删库"冒充"清理"。所以脚本还要求 `requests`
（用量历史）在清理后**仍在**：清理只该删过期留档，不该碰统计。

第三次跑还暴露了**测试台自己的**问题：不限速时 8 并发 25 秒打出 1 万+ 请求，Windows 上
临时端口/线程先被耗尽，假上游开始 reset，网关如实返回 502——那不是网关的缺陷，是施压方式的
缺陷。于是加了 `--rps` 令牌桶（默认 40 req/s）：soak 要的是"稳定持续"，不是"越快越好"，
限速后 2 秒一次的行数采样曲线才有解释力。

同时补了一个真实缺口：`run.go` 原来只在 `time.Ticker`（1 小时）里清，长期停机的实例重启后
要再等一小时才回收空间。现在启动先清一次（失败只告警），ticker 照旧。这一改动**由 1s 保留期
的重启断言直接验证**——没有启动清理，那条断言必然红。

### 18.12 跨平台迁移要两台 runner，不是一台机器拷两次（IR-014 / SR-014-01 / A-32 / TC-MIG-01,03，v1.31）

§19 / T-M4-03 验的是"同一台机器上把 data 目录拷到另一个路径、换一份二进制副本"。它能证明
「数据里没有绝对路径绑定」，**证明不了**「换个操作系统还能读」。TC-MIG-01（Windows→macOS）
与 TC-MIG-03（macOS→Windows）就卡在这句话上，理由一直写"需 macOS 真机"。

实际需要的是**一次跨 runner 的文件交换**，CI 里可以做：

```
build（三平台矩阵）──► 各自 --export dist/staging/migration/fixture-<os>.tar.gz + .json 清单
        │                                    │
        ├──► migration-win-to-mac（macos-latest）：download windows 工件 → --import → 9 项断言
        └──► migration-mac-to-win（windows-latest）：download macos 工件 → --import → 9 项断言
```

导出侧造的是**真数据**：别名（落 sqlite）、授权文件、留档行、config.yaml。导入侧不猜期望值，
它读清单（`data_dir` 用于泄漏扫描、`alias` 目标、授权文件 `sha256`、`responses_rows`），
9 项逐条判：解包出 data/、授权文件字节一致、数据内不含导出侧绝对路径、启动 `/healthz`、
`/v1/models` 非空、别名仍在、留档可查、日志无"迁移失败/数据库损坏"、留档行数不减少。

`--expect-fail` 是这条链路的负向对照：把清单里的别名目标改成不存在的名字再导入，**必须**报错。
本机已跑通这条负向对照（篡改后 `导入后别名仍在` 报 FAIL、脚本整体退出 0 表示"如预期失败"）。

本地 `scripts/ci.py` 只跑 `migexport` + `migimport`（同机），它证明"打包/解包/清单/回读"这条
链路是通的；**跨平台那一半只在 CI 的两个不同 runner 上成立**，文档不得用本机结果替代。
仍未闭合的是 TC-MIG-03 里的「ACL 自动修正」（R-12/§19.5）——迁移能跑通不等于权限能自动修好。

---

### 18.13 发布包注入全局签名密钥（2026-12-16）

**结论**：`CODEFREE_SIGNING_SECRET` 是客户端级全局密钥，不是账号级或会话级凭据。账号身份由
`codefree-auth.json` 里的 token 决定；签名只证明“请求来自 CodeFree 客户端”。因此发布包可以内置，
但必须明确它可被逆向提取，不能作为账号安全边界。

实现分三层：

1. `src/internal/upstream/sign.go` 增加 `var CompiledSigningSecret string`，源码默认空串；
   启动层按“环境变量/.env > 编译期注入”解析，缺两者仍可启动，只有调用上游时报错。
2. 发布构建从 GitHub Secret `CODEFREE_SIGNING_SECRET` 读取，经 `-ldflags -X` 注入：
   - `scripts/build/build-matrix.py`：四平台 CLI 与 `make-release.py` 共用；
   - `packaging/macos/bundle.sh`：macOS `.app`/DMG；
   - `packaging/windows/package.ps1`：Windows 桌面 exe/安装包。
3. GitHub Actions 把 Secret 传入 `reusable-windows.yml`、`reusable-macos.yml` 与
   `reusable-release.yml`；非 PR 发布缺少 Secret 时在打包前失败，避免发布“必然 406/额度不可用”的包。
   `live-signature` 仍用同一 Secret 复算真实抓包向量。

**安全边界**：安装包内的全局密钥可被 `strings`/逆向提取；轮换后必须重新构建发布包。源码、Git 仓库、
CI 日志仍不出现明文。当前本地 `.env` 仅用于开发与轮换覆盖，优先级高于编译期注入。

**验证**：Go 单测覆盖“编译期回退”和“环境变量优先”；构建后用发布二进制在无 `.env` 的数据目录启动，
额度接口应返回 `available:true`；审计守卫新增“源码不得写死 `CompiledSigningSecret`”。

---

## 19. 数据迁移与覆盖升级实测（T-M4-03 / TC-MIG-01、TC-MIG-02、TC-MIG-03）

> 入口：`python3 scripts/gates/check-migration.py --bin <网关二进制>`（Windows 无 `make` 时直接用这条命令；
> 有 `make` 时 `make migrate-test`）。脚本制品：`dist/reports/migration-check.json`。

### 19.1 要防的两类事故

"把 `data/` 拷到另一台机器就能用"这句话最容易在两个地方翻车：

1. **路径绑定**：库或配置里写死绝对路径（例如 `C:\Users\x\AppData\Roaming\...`），拷到 mac 后
   要么读不到、要么读到旧机器路径。这类问题在开发机上永远复现不了，只在用户迁移时炸。
2. **升级弃数据**：换二进制时顺手重建库、或把 schema 变更做成"重建表"，用户历史与别名静默消失。

因此检查不靠"看一眼代码觉得没问题"，而是**真的搬一次、真的换一次二进制**，最后把库当字节流扫
一遍确认没有旧路径。

> **v1.31 补充**：本节只覆盖"同一台机器换路径/换二进制"。真正的跨操作系统搬迁（TC-MIG-01/03）
> 由 CI 的 `migration-win-to-mac` / `migration-mac-to-win` 两个作业完成——Windows runner 导出、
> macOS runner 解包启动（反向亦然），判据与负向对照见 §18.12。本节结论不得用来代替它。

### 19.2 做法

| 阶段 | 动作 | 为什么这样设计 |
|---|---|---|
| A 首次运行 | 在 `machine-a/` 起服务，写授权文件（假 token，只验解析不碰上游）、`PUT /console/api/aliases` 写一个别名 | 别名**落库**，是最省事又真实的持久化探针；比伪造历史记录更接近用户真实使用 |
| B 搬家 | 整目录 `copytree` 到 `machine-b/`（不同路径） | 等价于"Windows `data/` 拷到 mac"，并顺带改变绝对路径 |
| C 泄漏扫描 | 按字节扫 `machine-b/` 全部文件，查是否含 `machine-a/` 的绝对路径（`/` 与 `\` 两种写法都试） | 这是"跨平台可迁移"的直接证据：数据里没有平台/路径绑定 |
| D 覆盖升级 | 把二进制**拷到另一个目录**再启动（模拟替换二进制） | 同时验证"路径变了"和"二进制换了"两件事，数据必须原样可用 |
| E 断言 | `/healthz` 200、别名仍在、`/console/api/responses` 可查、`/v1/models` 可用、日志无迁移/损坏告警 | 覆盖用户迁移后真正会碰到的入口 |

别名目标从 `/v1/models` 里**动态取第一个真实模型**：指向目录外模型会被网关按 `invalid_target`
拒绝（§18.3），硬编码模型名会让这条检查在不同目录的机器上误报——这是首轮实现踩到的真实坑。

### 19.3 实测结果（2026-12-10，windows/amd64，Go 1.26.12）

| # | 检查 | 结果 |
|---|---|---|
| 1 | 首次启动 `/healthz` | PASS（200） |
| 2 | 写入别名 `mig-alias` | PASS（200，目标取本机目录第一个模型） |
| 3 | 别名已生效 | PASS |
| 4 | 首次运行产生数据库 | PASS（`codefree2api.db`） |
| 5 | 数据目录拷贝 | PASS |
| 6 | **数据内不含旧绝对路径** | PASS（未发现路径绑定） |
| 7 | 搬家后启动 `/healthz` | PASS（200） |
| 8 | **搬家后别名仍在** | PASS |
| 9 | 搬家后历史可查询 | PASS（`/console/api/responses` 200） |
| 10 | 搬家后模型目录可用 | PASS（`/v1/models` 200） |
| 11 | 日志无迁移/损坏告警 | PASS |

**11/11 通过。** 反向自检（避免"检查器永远通过"）：往临时目录写一个含路径的文件后
`scan_for_paths` 必须报出该文件、干净目录必须报空——两条都成立，说明第 6 项不是空转。

### 19.4 为什么 SQLite 文件本身可以跨平台

存储用纯 Go 实现（`modernc.org/sqlite`，无 cgo），落盘是标准 SQLite 3 文件格式，字节序与平台无关；
时间以 RFC3339 文本或整数存储，不含本地时区偏移；路径一律**不落库**（数据目录只由启动参数决定，
库内只存相对标识）。`data/` 里其余文件是授权 JSON、日志与（可选的）响应留存，全部是文本或标准格式。
**唯一平台相关**的是文件权限：POSIX 上授权文件 0600，Windows 上靠 ACL 限制为当前用户——这是
**目标机器**在启动时自己设置的，不随文件搬家，因此不影响可迁移性，但也意味着"拷过去后权限由目标机
重设"，不能指望源机器的 ACL 跟着走。

### 19.5 未验证项（不要读成已通过）

- **真实 macOS ↔ Windows 双向迁移**：本机只有 Windows，`TC-MIG-01/03` 只能说"数据无路径绑定 + 同机
  异路径搬移可用"，不能说"mac 上验证过"。真正的跨平台验证需要 mac 机器（或 CI 的 macOS runner）各跑一遍。
- **Windows ACL 自动修正**：`TC-MIG-03` 要求"mac 数据拷入 Windows 后 ACL 自动修正"，本轮只验证了
  文件可读、服务可起。**v1.29 起"ACL 自动修正"不再是空话**：启动流程会对数据目录
  （`platform.EnsureDir`）与已存在的 auth 文件（`run.go` 5.2.1 步）各跑一次
  `HardenDir`/`HardenFile`，把源机器带过来的宽 DACL 换成"仅当前用户 + SYSTEM + 管理员"，
  机器证据见 §5.5.5。仍未断言的是"WAL/SHM/日志文件在迁移后也立刻收紧"这种边角——
  `codefree2api.db` 仍是 `MkdirAll(0700)` 的继承结果，只有 auth 文件与目录被显式收紧。
- **覆盖升级的 schema 版本升级路径**：本轮是"同版本二进制换路径"，没有跨 schema 版本迁移。
  > **v1.28 订正**：上面这句原写「尚未实现 `user_version` 递增迁移」，与 R-13 的结论**互相矛盾**——
  > `internal/store/schema.go` 一直有 `schema_migrations` 表 + 顺序迁移 + 事务化 `migrate()` + 「版本超前拒绝启动」，
  > 并在 v1.19 补了前向/回滚两个用例（R-13 已撤销）。真实缺口是「**跨真 schema 版本**的升级没有实测样本」，
  > 而不是「没有迁移框架」。
- **大库迁移**：未测百 MB 级库的拷贝耗时与启动耗时。

---

## 附录 A：修订记录

本表只记**文档结构**层面的版本；每个功能轮的实现变更（v1.x）记在
[需求追踪矩阵 附录 B](../requirements/rtm-ir-sr-ar.md)，两处不互相抄。

| 文档版本 | 日期 | 主要变更 |
|---|---|---|
| v2.0 | 2026-12-09 | 从 macOS 单平台扩为 Windows + macOS 单代码库 |
| v2.1 | 2026-12-09 | 新增 §14 架构分层、§15 测试用例、§16 前端设计、§17 黑盒审计 |
| v2.2 | 2026-12-09 | §16.9 前端已实现文件与自测，§16 全规格进入可执行状态 |
| v2.7 | 2026-12-13 | 用例编号 `UC-*` → `TC-*`（TC = Test Case，全仓 1124 处编号与 68 个文件一致改名）；§9.6 记入 macOS 菜单栏图标的人眼确认；覆盖工具与报告去掉编号前缀 |
| v2.6 | 2026-12-13 | 补附录 A/B/C；§3 目录树校准到 `packaging/` 与 dist 四桶；§15 解释 UC 含义 |
| v2.4 | 2026-12-09 | §11.2 注释守卫，配套《代码注释审计》 |
| v2.5 | 2026-12-09 | §4.6 服务装配与对外路由（含真实二进制冒烟） |
| v2.6 | 2026-12-13 | 新增附录 A/B/C；正文校准：`dist/` 四桶正名、`build/` → `packaging/`、门禁 43 步、§11 步骤清单与脚本路径 |
| v2.7 | 2026-12-13 | §16.1/§16.2 补「设置」视图与 `/console/api/settings`；新增 §16.11 桌面端端口设置落地记录（desktop.json、启动顺序、实测） |
| v2.8 | 2026-12-14 | 新增上游额度端点 E-07 与 `/console/api/quota`；概览页加「上游额度」卡片（5H/7D 双窗口）；`/console/api/settings` 补 `listen_addr`；「端口设置…」统一改「系统设置…」 |
| v2.9 | 2026-12-14 | §16 控制台 UI 视觉与布局升级（参考现代 SaaS 控制台令牌：概览首行 4 列 KPI 卡片、毛玻璃顶栏、无嵌套分割线列表、Segmented 分段器、语义边框 Tag 与 `#0B0D12` 纯净深色模式）；`theme_test.go` 扩展主画布与高亮态 WCAG ≥ 4.5:1 对比度检查 |
| v2.10 | 2026-12-14 | §16.11 桌面端系统设置支持保存后进程内热切换监听端口（`Options.SwitchPort` + `desk.SetConsoleURL`），前端轮询新端口就绪后自动跳转 |
| v2.11 | 2026-12-14 | 控制台二期易用性与视觉打磨：新增「关于软件」页与全站表格序号/token 单位；消除深色模式刷新白闪；概览首行 4 卡等高与最近请求直达详情；模型 ID 复制、调试台 `Cmd/Ctrl+Enter` 与输出复制/清空/Tab 角标、详情弹窗复制 JSON、设置页目标地址实时预览 |
| v2.12 | 2026-12-14 | 控制台 React+AntD 6 重构与工程化闭环：接入 OpenAPI 3.0.3（`GET /console/api/openapi.json`、`src/cmd/openapi/`）+ Orval 强类型客户端、`check:i18n` / `depcruise`（禁止 `..`）/ 单文件 ≥ 90% 覆盖率门禁；补充调试台多模态上传、模型自动同步时间戳、中英文一键切换、关于软件弹窗及全站用户可见文案去研发化治理 |
| v2.13 | 2026-12-15 | OpenAPI 契约改为 handler DTO SSOT：反射生成 `components.schemas`、真实响应契约测试、前端删除手写 `types/api.ts` 并直接消费 generated 类型；§16.2/§16.7 同步 |
| v2.14 | 2026-12-15 | 修复动态页读旧数据：新增 `/console/api/requests`（全部协议摘要），概览「最近请求」与历史页默认「请求历史」页签改读该端点；`/console/api/responses` 补 `q` 搜索；历史页拆「请求历史 / 响应归档」双页签并 30s 轮询。额度卡补非工作时段说明：上游对 `OUTSIDE_WORK_TIME` 请求不拦也不计入，已用数字冻结不是刷新失效 |
| v2.15 | 2026-12-15 | 控制台时间与请求状态修正：最近请求/请求分布悬浮提示统一显示完整 `YYYY-MM-DD HH:mm:ss`；历史与最近请求表重新分配列宽，模型名不再被截断；额度双窗口卡片加高；「响应归档」页签更名为「响应历史」并明确只含 Responses API 完整正文；HTTP 2xx 但 trace 带 `error` 的请求显示「已中断」、缺失 usage 显示 `—`，避免把客户端断流误报为成功且 0 token |
| v2.16 | 2026-12-15 | 「响应历史」补 Chat 最终响应留档：非流式直接存归一化 completion，流式按增量拼正文/思维链、按 index 合并 tool_calls，只存响应不存请求体；概览上下两行统一 12/12 栅格，使卡片竖直分界与顶部四张 KPI 卡的中缝对齐；最近请求表把协议收进请求 ID 行圆点，额度重置时间缩短为 `MM-DD HH:mm`（完整时间在 tooltip），额度/流量两张大卡最小高度 300px，双窗口面板标题与状态放在左上角，80px 环图配已用/上限、剩余额度与重置时间；概览与模型页去掉数据库、端点、解析等实现措辞，可见 Token 单位统一大写 |
| v2.17 | 2026-12-15 | 历史页合并为单表：去掉「请求历史 / 响应历史」双页签，响应历史行尾的「查看/删除」并入请求表；`requests` 表新增 `response_id`（迁移 v2）把摘要与响应留档关联，「查看」在一个弹窗里同时展示请求摘要和响应正文，没有留档时明确说明；新增 `DELETE /console/api/requests/{id}`，同一事务删除摘要与关联响应，避免留下打不开详情的半条记录 |
| v2.18 | 2026-12-15 | 文档清理：门禁步数校准为 44 步 / 35 通过 / 9 跳过（`--quick` 23 步、`--with-coverage` 45 步）；§15 覆盖率快照对齐 2026-12-15 报告（86 `auto` / 29 `partial` / 4 `creds` / 7 `os` / 2 `gui`，104 通过 / 3 环境跳过）；修正版本头、失效链接与 `tests/console` 的废弃说明；`make ci` 现在自动刷新 `docs/reports/ci-report.md` |
| v2.19 | 2026-12-15 | 二轮清理：§5.2 前端接线证据从已废弃的 `tests/console/auth-flow.mjs` 改为 `src/web/console-src` 的 Vitest；§15 可执行检查数 100 → 107，`TC-MIG-02` 未重复执行的原因改为报告约定；§16.9 标注为 v2.2 历史记录；校准 `TC-DIFF-06` 的当前结果表述 |
| v2.20 | 2026-12-15 | 三轮清理：§15 的 `TC-DIFF-06` 与 §12 的 `T-M4-05` 仍写“联调”，但 RTM 已按 run `49071100389` 关闭；两条状态改为 ✅ 并写明双平台一致 104 / 不一致 0、黑盒 64 项一致，本机只出“未对拍”分支 |
| v2.21 | 2026-12-16 | 产品元数据 SSOT：`packaging/product.json` 生成 Go/前端/Inno/WiX/macOS 常量；Inno 安装器的产品名、二进制、安装目录与开始菜单不再手写 |
| v2.22 | 2026-12-16 | 只允许回环监听：移除 `-print-firewall-command`、`platform/firewall.go`、启动横幅防火墙提示、`check-firewall.py` 与 macOS pf anchor；`Validate` 直接拒绝 `0.0.0.0`/`::`/空主机/局域网 IP/域名；TC-CFG-02、TC-SEC-04 改为拒绝语义；门禁 44 → 43 步；顺带修复 4 处 `$var` 紧跟中文的 bash 3.2 变量名解析错误 |
| v2.23 | 2026-12-16 | 发布包内置全局签名密钥：新增 `upstream.CompiledSigningSecret` 与启动回退；CI 从 GitHub Secret 经 macOS/Windows/矩阵构建的 `-ldflags -X` 注入；非 PR 发布缺少 Secret 直接失败；源码、仓库和日志仍不含明文；审计守卫改为禁止源码硬编码、允许编译期注入 |

## 附录 B：术语表

| 术语 | 含义 | 出处 |
|---|---|---|
| **IR / SR / AR** | 产品需求 / 系统需求 / 模块-函数级分配，编号 `IR-001`、`SR-003-01`、`AR-013-02` | [RTM](../requirements/rtm-ir-sr-ar.md) §1~§3 |
| **TC** | 测试用例，编号 `TC-CHAT-03`；定义权威在本文 §15，RTM §5 只是追溯索引 | §15 |
| **A-xx** | 验收点编号（附录 A 表），与 SR/AR 交叉引用 | RTM 附录 A |
| **T-Mx-xx** | 里程碑任务编号（M0~M5），与 §12 阶段表对应 | §12 |
| **R-xx** | 风险编号，状态列标明开放/已闭合 | §13 |
| **形态 B** | 桌面集成形态：Windows 托盘 + macOS 菜单栏，同一份 core 加平台壳 | §9 |
| **cf 令牌** | 发往上游的鉴权令牌（`Authorization: Bearer …`），非本机 API key | §5 |
| **单飞（singleflight）** | 并发请求合并为一次上游调用，其余等同一结果 | §5.5 |
| **幂等** | 同一请求重复发送结果一致（本项目的 `Idempotency-Key` 语义） | §6 |
| **对拍** | 双平台同一 TC 的响应逐字段比对，比较前先归一化平台差异字段 | §18 |
| **归一化** | 对拍前抹掉时间戳、随机 id、路径等不可比字段 | §18 |
| **桶（bucket）** | `dist/` 下的四类制品目录：`bin`/`staging`/`reports`/`release` | [工程目录规划](workspace-layout.md) §3 |
| **门禁（gate）** | `scripts/ci.py` 的一次完整检查（默认 43 步），CI 与本机跑同一份实现 | §11 |
| **迁移快照** | 迁移测试时对数据目录做的可回滚副本，落在 `dist/staging/migration/` | §19 |
| **模板图（template image）** | macOS 菜单栏图标的一种渲染模式，系统按明暗主题自动着色 | §9.5 |

## 附录 C：文档地图

| 文档 | 职责（唯一权威范围） | 什么时候读 |
|---|---|---|
| [文档体系总纲](../README.md) | L0：文档分层、唯一职责清单、阅读路径、编写与维护规范 | 想弄清"该读哪份/怎么改文档" |
| 本文 | 设计与实现：协议、转换、控制台、桌面、存储、构建、测试用例、前端 | 要改代码或判断"设计上该怎么做" |
| [需求追踪矩阵](../requirements/rtm-ir-sr-ar.md) | IR→SR→AR→TC→任务 的编号与状态、逐轮变更记录 | 要查"这条需求做到哪了" |
| [工程目录规划](workspace-layout.md) | 目录树、P1~P9 原则、布局守卫规则、迁移映射 | 要加文件/目录、怀疑路径放错 |
| [安装部署与使用指南](../guides/install-and-deploy.md) | 交付物位置、安装/授权/接入/自启/升级/排障 | 拿到包要装、或用户报"装不上" |
| [文档审计记录](document-audit.md) | 历史审计结论与遗留缺口（带时效声明，非当前状态） | 想知道某轮审计查过什么 |
| [代码质量](code-quality.md) / [注释审计](code-comment-audit.md) | 复杂度口径与注释规范的可执行判定 | 改门禁阈值或写注释前 |
| [ADR](../adr/) | 已定型的架构决策（单代码库、CGO 隔离、纯 Go SQLite、测试黑盒、弃 Linux） | 想推翻某个结构决定前 |
| [生成报告](../reports/) | `ci`/`build-matrix`/`coverage`/`platform-parity` 的最近一次机器结果 | 想看最近一次实测数据（勿手改） |

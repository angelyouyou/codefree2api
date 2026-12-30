# CodeFree2API

把 SRD Cloud CodeFree（`https://www.srdcloud.cn`）的模型能力暴露为 OpenAI / Responses / Anthropic 三套标准 API 的本地网关。
**单代码库，双平台制品**：Windows（amd64/arm64）+ macOS（Apple Silicon / Intel / universal）。核心逻辑 100% 平台无关，
差异仅收敛在桌面集成、数据目录解析、构建打包三处。

> **状态**：本机自用已跑通——真实账号下 OpenAI Chat / Responses / Anthropic 三套接口的非流式与流式均 200。
> 门禁 `python3 scripts/ci.py` 已增至 **43 步**；macOS 本机实测 **35 通过 / 0 失败 / 8 环境跳过**（跳过的
> 是 Windows 专属的资源/桌面包/安装包/冒烟、双平台逐字段比对——都记"环境跑不了"，不伪装成通过），`go test -race ./...` 全部 Go 包通过；128 条 TC 逐条执行，最近一次完整快照（2026-12-15）Windows 侧 **107 通过 / 0 失败**、macOS 真机 **104 通过 / 0 失败 / 3 环境跳过**；v1.54 的 TC-SEC-04 回环拒绝用例已单独通过，完整 coverage 待下次全量重跑。
> **不提供任何服务担保，也不替代官方客户端**，详见 §9 免责声明。

## 目录

- [1. 项目简介](#1-项目简介)
  - [1.1 项目目标](#11-项目目标)
  - [1.2 总体架构](#12-总体架构)
  - [1.3 原理介绍](#13-原理介绍)
    - [1.3.1 接入层](#131-接入层)
    - [1.3.2 转换层](#132-转换层)
    - [1.3.3 上游层](#133-上游层)
    - [1.3.4 存储层](#134-存储层)
    - [1.3.5 控制台](#135-控制台)
    - [1.3.6 平台层](#136-平台层)
- [2. 功能清单](#2-功能清单)
  - [2.1 API 兼容层](#21-api-兼容层)
  - [2.2 认证与授权](#22-认证与授权)
  - [2.3 控制台与接入](#23-控制台与接入)
  - [2.4 本地留档](#24-本地留档)
  - [2.5 桌面端](#25-桌面端)
  - [2.6 运维能力](#26-运维能力)
- [3. 支持的平台与制品](#3-支持的平台与制品)
  - [3.1 平台支持](#31-平台支持)
  - [3.2 制品矩阵](#32-制品矩阵)
  - [3.3 差异边界](#33-差异边界)
- [4. 安装与首次使用](#4-安装与首次使用)
  - [4.1 制品选择](#41-制品选择)
  - [4.2 Windows](#42-windows)
    - [4.2.1 安装包](#421-安装包)
    - [4.2.2 免安装版](#422-免安装版)
    - [4.2.3 命令行版](#423-命令行版)
    - [4.2.4 数据位置与卸载](#424-数据位置与卸载)
  - [4.3 macOS](#43-macos)
    - [4.3.1 DMG 安装](#431-dmg-安装)
    - [4.3.2 命令行版](#432-命令行版)
    - [4.3.3 首次打开被拦截](#433-首次打开被拦截)
    - [4.3.4 数据位置与卸载](#434-数据位置与卸载)
  - [4.4 首次授权](#44-首次授权)
  - [4.5 接入客户端](#45-接入客户端)
  - [4.6 开机自启](#46-开机自启)
    - [4.6.1 通用命令](#461-通用命令)
    - [4.6.2 Windows](#462-windows)
    - [4.6.3 macOS](#463-macos)
  - [4.7 升级与卸载](#47-升级与卸载)
- [5. 从源码构建](#5-从源码构建)
  - [5.1 环境要求](#51-环境要求)
  - [5.2 一键构建](#52-一键构建)
  - [5.3 构建命令](#53-构建命令)
  - [5.4 打包发布](#54-打包发布)
  - [5.5 门禁](#55-门禁)
- [6. 目录结构](#6-目录结构)
  - [6.1 顶层](#61-顶层)
  - [6.2 源码](#62-源码)
  - [6.3 测试与脚本](#63-测试与脚本)
  - [6.4 制品目录](#64-制品目录)
- [7. 运行与配置](#7-运行与配置)
  - [7.1 端口与监听](#71-端口与监听)
  - [7.2 数据目录](#72-数据目录)
  - [7.3 环境变量](#73-环境变量)
  - [7.4 日志与自检](#74-日志与自检)
- [8. 安全与隐私](#8-安全与隐私)
- [9. 免责声明与合规](#9-免责声明与合规)
- [10. 许可证](#10-许可证)
- [附录 A：文档地图](#附录-a文档地图)
- [附录 B：术语表](#附录-b术语表)
- [附录 C：修订记录](#附录-c修订记录)

## 1. 项目简介

### 1.1 项目目标

很多 AI 客户端（Codex、Claude Code、Cherry Studio、各类 IDE 插件）只认 OpenAI 或 Anthropic 的 HTTP 协议，
而 SRD Cloud CodeFree 提供的是自己的网页客户端与私有接口。项目目标是在**本机**起一个小服务，把两边接上：

```
你的客户端 ──OpenAI/Anthropic 协议──▶ 127.0.0.1:7864（本项目）──私有协议──▶ www.srdcloud.cn
```

它不做代理转发那么简单：协议语义、流式事件、思考内容、工具调用、用量统计都要按客户端期望的格式转换，
登录态与令牌刷新也要自己管。这些细节都在[设计文档](docs/design/design-and-implementation.md)里逐条写明。

### 1.2 总体架构

请求只走一条主链路，其余组件都是旁路：

```mermaid
flowchart LR
    C["客户端<br/>Codex · Claude Code · Cherry Studio"] -->|"OpenAI / Responses / Anthropic"| A["接入层 api/<br/>路由 · 鉴权 · 限流 · SSE"]
    A --> T["转换层<br/>三协议语义 ↔ 上游模型"]
    T --> U["上游层 upstream/<br/>签名 · SSE 解析"]
    U -->|"私有协议"| S[("www.srdcloud.cn")]
    A -.-> D[("存储层 store/<br/>请求历史 · 响应正文 · 用量")]
    T -.-> D
    W["Web 控制台 /console/"] -.->|"读留档"| D
    P["平台层 platform/<br/>数据目录 · 自启 · 通知"] -.-> W
```

一次调用的顺序：

1. **接入层**（`src/internal/api/`）按路径路由到三套协议之一，做鉴权、限流、请求体校验；
2. **转换层**把客户端请求翻成上游模型请求（模型名、角色、工具、思考开关），并准备把 SSE 事件翻回去；
3. **上游层**（`src/internal/upstream/`）加签、发请求、解析 SSE；令牌快过期时由 `src/internal/auth/` 刷新后重试；
4. 响应回程按原协议组装（流式逐事件写出），同时往**存储层**写一条留档；
5. **Web 控制台**（`src/web/console/`，`/console/`）与**桌面端**（`src/internal/desktopapp/` 的托盘/菜单栏）是旁路：
   控制台读存储层出页面，外壳调平台层做自启/通知/开浏览器，都不在请求链路上。

| 层 | 职责 | 代码位置 |
| --- | --- | --- |
| 接入层 | 四套 API 的路由、鉴权、限流、SSE 输出、错误码映射 | `src/internal/api/` |
| 转换层 | OpenAI / Responses / Anthropic 三种语义与上游模型的双向映射 | `src/internal/api/`（chat.go / responses*.go / anthropic*.go / wire.go） |
| 上游层 | 与 CodeFree 的私有协议：请求签名、SSE 解析 | `src/internal/upstream/`；令牌刷新在 `src/internal/auth/` |
| 存储层 | SQLite 留档：请求历史、响应正文、模型用量、别名 | `src/internal/store/` |
| 平台层 | 数据目录、单实例锁、自启、通知、开浏览器、文件权限 | `src/internal/platform/` |
| 外壳 | 窗口/托盘/菜单栏、Web 控制台静态资源 | `src/internal/desktopapp/`（含 `desktop_win_*_windows.go`）、`src/web/console/` |

> 前端控制台源码位于 `src/web/console-src/`，采用 **React + TypeScript + Ant Design 6 + Vite + i18n** 架构：通过 `cmd/openapi` 导出 OpenAPI 3.0.3 规范并用 **Orval** 生成 `src/api/` 类型化客户端，由 **dependency-cruiser** 强制校验单向分层（`pages → components / contexts / router → api / utils → constants / types`）与零循环依赖，构建产物输出到 `src/web/console/dist/` 由 Go `go:embed all:dist` 内嵌。

### 1.3 原理介绍

§1.2 是静态分层，下图是一次请求的完整链路，下面按层说明每层做了什么、为什么这样设计。

```mermaid
sequenceDiagram
    participant C as 客户端
    participant A as 接入层
    participant X as 转换层
    participant U as 上游层
    participant D as 存储层
    participant S as www.srdcloud.cn
    C->>A: POST /v1/chat/completions 或 /v1/responses、/v1/messages
    A->>A: 鉴权 / 并发闸门 / 请求体校验
    A->>X: 已解析请求
    X->>X: 模型别名 + 字段归一
    X->>U: 上游私有请求（签名 + 必发头）
    U->>S: HTTPS 流式请求
    S-->>U: SSE 帧
    U-->>X: 拼装半帧后的增量事件
    X-->>A: 按目标协议重新分帧
    A-->>C: SSE 逐帧输出
    X-->>D: 请求结束写摘要（旁路，失败只告警）
    Note over U,S: 令牌临近过期时先单飞刷新再发请求
```

细节与论证在设计文档对应章节。

#### 1.3.1 接入层

接入层负责**分发与校验**。网关只有一个监听地址（默认 `127.0.0.1:7864`），靠**路径**区分协议：`/v1/chat/completions`、
`/v1/responses`、`/v1/messages` 各自进入对应适配器，其余路径归控制台与静态资源。

请求进来先过三件事：可选的 `Authorization: Bearer` 鉴权、并发闸门（`max_concurrent`，超了直接 503
`server_busy`，而不是排队堆内存）、请求体校验（比如空 `messages` 直接 400）。三套协议的响应都走同一条
SSE 输出线：响应头、分帧、错误文案统一在 `wire.go` 定义，避免"某个面忘了 `X-Accel-Buffering`
被反向代理攒成一整段"。

#### 1.3.2 转换层

转换层做的是**双向映射**：上游只有一种私有请求形态（模型 + 消息 + 工具 + 采样参数），三套协议是三种"方言"。具体两件事：

1. **请求归一**：把 OpenAI / Responses / Anthropic 的字段翻成上游请求——模型名先过别名表，
   消息角色与内容块（文本 / 图片 / 工具调用 / 工具结果）摊平成上游认的结构；
   `max_tokens`、`temperature`、`tool_choice`、思考开关按各面语义映射。上游不支持的字段要么降级、
   要么明确报错，不静默丢弃。
2. **响应还原**：把上游的增量文本、推理段、工具调用，按目标协议重新分帧——OpenAI 是
   `chat.completion.chunk`，Responses 是 `response.output_text.delta` 等事件序列，Anthropic 是
   `content_block_delta`。结束原因与 `usage` 也在这一步归一：上游各家 usage 形状不同，缺的字段不臆造。

#### 1.3.3 上游层

上游层负责**签名与流式解析**。对上游的每次调用都要带两类东西：**签名**（HMAC，密钥由 `.env` 或 `CODEFREE_SIGNING_SECRET` 提供）与
**必发头**（`projectId`、`Clientversion`——缺后者上游会返回 HTTP 200 + `retCode:9`，表现为"回答是空的"）。
SSE 解析按行切帧，专门处理跨 chunk 的半帧与 CRLF；流内 `{"error":…}` 帧不会被当成正常结束。

错误在这一层分类：`APIError`（HTTP 状态 + 上游错误码）、`RateLimitError`（429 + `Retry-After`）、
网络错误，再由装配层翻译成统一的 `api.UpstreamError`，让上层只认一种错误类型。

令牌刷新是调用前的前置动作：访问令牌提前 60 秒刷新，且**单飞**——并发请求等同一把锁，
因为刷新令牌是一次性的，两个请求同时刷新会把对方挤下线。

#### 1.3.4 存储层

存储层负责**旁路留档**。留档用 SQLite 单文件（WAL 模式，读不阻塞写；`busy_timeout` 让并发写排队）。每次请求结束写一条摘要：
时间、协议、模型、状态码、耗时、token 用量、错误文本（截断）。写入是**旁路**——失败只告警，
绝不改变已经发给客户端的响应。

控制台列表读这张表：游标分页（`cursor` + `limit`；非法游标 400、读库失败 500），
详情按请求 ID 取响应正文。保留期到期后按时间清理，避免库无限增长。

#### 1.3.5 控制台

控制台前端源码位于 `src/web/console-src/`（React 19 + TypeScript + Vite + Ant Design 6 + `i18next` 中英文双语 + `@lobehub/icons-static-svg` 模型厂商图标），经 `npm run build`（或 `make console-build`）构建为静态资产落盘到 `src/web/console/dist/`，再由 Go `//go:embed all:dist` 嵌入双平台单一二进制；发行版用户无需安装 Node.js。路由采用 Hash（`#overview`、`#history`、`#playground`、`#auth`、`#models`、`#tools`、`#settings`），并在顶栏提供 `AboutModal`（关于软件）、主题/语言切换与在线状态展示；前后端契约由后端 [openapi.go](src/internal/api/openapi.go)（`GET /console/api/openapi.json` / `make gen-api`）导出并通过 Orval 生成强类型客户端。调试台的对话补全与任务调用直接消费网关自身的 SSE，等于把接入层当上游用一遍。

#### 1.3.6 平台层

平台层负责**差异收敛**。平台差异被压到两处：`internal/platform`（数据目录、单实例锁、通知、开浏览器、文件权限）与
`internal/desktopapp` 的桌面壳（Windows 托盘 / macOS 菜单栏 / 无桌面回退）；两平台自启配置在
`internal/autostart`。核心包不允许 import 平台 API，
需要时注入函数（例如 `auth.Hardener`），`check-package-boundary.py` 用依赖图守这条线。

数据目录的解析顺序是：`--data-dir` → `CODEFREE2API_DATA_DIR` → 平台默认（macOS `Application Support`、
Windows `%APPDATA%`）→ 可执行文件同目录 `data/`。配置文件只影响派生路径，不反过来改变自己的查找位置，
避免"配置在 A、数据在 B"的循环依赖。

## 2. 功能清单

### 2.1 API 兼容层

三套协议进来、一套上游出去：

```mermaid
flowchart LR
    O["OpenAI Chat<br/>/v1/chat/completions"] --> G["网关<br/>127.0.0.1:7864"]
    R["OpenAI Responses<br/>/v1/responses"] --> G
    N["Anthropic Messages<br/>/v1/messages"] --> G
    G -->|"统一转换"| U["上游模型<br/>DeepSeek · GLM · Qwen · Xing"]
```

| 能力 | 说明 |
| --- | --- |
| `POST /v1/chat/completions` | OpenAI Chat Completions，流式 / 非流式 |
| `POST /v1/responses` | OpenAI Responses API，流式 / 非流式 |
| `POST /v1/messages` | Anthropic Messages，流式 / 非流式 |
| `GET /v1/models` | 模型列表（含别名展开） |
| 语义转换 | 三种协议的字段、角色、工具调用、思考内容、结束原因、用量互转（细节见设计文档 §5–§8） |
| 错误映射 | 上游错误码/超时/限流 → 各协议标准错误体，客户端可正常识别与重试 |

### 2.2 认证与授权

- **OAuth PKCE 网页授权**：控制台「授权管理」页点「打开授权登录页」后走浏览器授权回调（远程或无浏览器环境支持手动粘贴授权页地址/授权码）；
- **自动导入本机登录态（默认关闭）**：在 `config.yaml` 里设 `import_local_auth: true` 后，若本机装过原版 `codefree-o` 且已登录，启动时读取其登录态，免二次登录；
- **环境变量凭据**：适合无浏览器的服务器/容器场景；
- **令牌自动刷新**：刷新令牌一次性，程序内部串行处理，避免与原版互相把对方挤下线（两侧不要同时用同一份授权）；
- **网关侧可选鉴权**：默认只监听回环；可设 `api_key` 让 `/v1/*` 要求 `Authorization: Bearer` 或 `x-api-key`。`/healthz`、`/console/*` 与 `/console/api/*` 仍免鉴权，不要把控制台直接暴露到公网。

### 2.3 控制台与接入

- `/console/`：基于 React + TypeScript + Ant Design 6 的单页控制台，提供中英文一键切换、深/浅色主题与「关于软件」弹窗：
  - **监控**：概览页（服务/授权/并发/留档 4 列 KPI、5 小时与 7 天双窗口配额环形图、近 1 小时请求趋势面积图、最近请求与 24 小时模型用量，支持 1 分钟自动刷新）与响应历史检索/详情弹窗；
  - **测试**：调试台支持「对话补全」（`/v1/chat/completions`）与「任务调用」（`/v1/responses`）、流式 SSE 输出、多模态图片上传、`Cmd/Ctrl+Enter` 快捷发送与结果复制；
  - **配置**：授权管理、模型管理（展示同步时间与周期、自动同步上游目录、模型别名映射）、接入管理（模型与客户端代码生成、`curl`/`PowerShell` 一键配置脚本 `/setup.sh`、`/setup.ps1`）与系统设置（桌面端端口自动/固定热切换）；
- OpenAPI 契约：`GET /console/api/openapi.json` 导出 OpenAPI 3.0.3 规范，前端通过 Orval 生成强类型客户端；
- 深链接回退：`/console/任意路径` 都返回控制台入口，便于前端路由；
- 控制台是内嵌静态资源（`go:embed`），不需要单独的 Web 服务器。

### 2.4 本地留档

SQLite 单文件库，存响应正文、请求历史、模型用量与别名；过期记录按策略清理。库与日志都在数据目录内，
随 `CODEFREE2API_DATA_DIR` 一起迁移。默认不写入任何绝对路径到日志（排障需要时另有开关，见设计文档 §10）。

### 2.5 桌面端

| 平台 | 形态 | 说明 |
| --- | --- | --- |
| Windows | 系统托盘 | 9 项菜单（打开页面 / 数据目录 / 日志 / 系统设置、授权状态、开机自启、退出等）；双击 exe 不弹控制台窗口；通知气泡；单实例 |
| macOS | 菜单栏（`NSStatusItem`） | 无 Dock 图标；菜单项与 Windows 对齐；`.app` 内含 `Info.plist`、图标与 ad-hoc 签名 |
| 两平台通用 | 无界面 CLI | 服务器、脚本、容器场景；前台运行，Ctrl+C 退出 |

桌面端的机制由 `-desktop-selftest`（Windows 9 项、macOS 8 项）自动验证；**外观与手感**（图标观感、
点击命中、窗口是否前置）只能人眼看，清单在设计文档 §9.6。macOS 菜单栏图标已由用户于 2026-12-13 真机确认显示正常。

### 2.6 运维能力

| 能力 | 入口 |
| --- | --- |
| 开机自启 | Windows 注册表 Run 键（被策略拒时依次降级到登录计划任务、「启动」文件夹 `.cmd`）；macOS LaunchAgent plist |
| 健康检查 | `GET /healthz`：进程、数据库、授权状态与到期时间（不吐令牌） |
| 结构化日志 | 数据目录下 `gateway.log`，JSON 行，字段脱敏 |
| 数据目录迁移 | 环境变量或 `--data-dir` 指定；迁移脚本 `make migrate-test` 做搬目录 + 换二进制的覆盖升级检查 |
| 单实例 | 重复启动直接退出并打印原因，不会出现两个进程抢同一份令牌 |
| 版本与自检 | `-version`、`-print-autostart status`、`-desktop-selftest` |

## 3. 支持的平台与制品

### 3.1 平台支持

| 平台 | 版本 | 架构 | 支持级别 |
| --- | --- | --- | --- |
| Windows | 10 / 11 / Server 2019+ | amd64、arm64 | 完整（CI 在 windows-latest 跑全量） |
| macOS | 13+ | Apple Silicon（arm64）、Intel（amd64）、universal | 完整（.app/DMG 需在 macOS 打包；菜单栏需 CGO） |
| Linux | — | — | **不支持**（能编译，不交付） |

### 3.2 制品矩阵

命名规则：`codefree2api_<version>_<os>_<arch>[_<form>].<ext>`，`<os>` 只用 `windows` / `macos`，
`<form>` 缺省为 CLI、桌面版 `desktop`、Inno 安装包 `desktop_setup`、MSI 安装包 `desktop`（`.msi`）。

| 制品 | 平台 | 形态 | 构建机 |
| --- | --- | --- | --- |
| `codefree2api_<version>_windows_<arch>_desktop_setup.exe` | Windows amd64/arm64 | Inno Setup 7.1 安装包（按用户装、开始菜单、卸载项、界面英文、未签名） | Windows + ISCC 7.1 |
| `codefree2api_<version>_windows_<arch>_desktop.msi` | Windows amd64/arm64 | MSI 安装包（按用户装、开始菜单、卸载项、未签名） | Windows + WiX 6 |
| `codefree2api_<version>_windows_<arch>_desktop.zip` | Windows amd64/arm64 | 绿色版桌面（托盘 exe + 自启脚本 + config 样例） | 任意平台（需 PowerShell） |
| `codefree2api_<version>_windows_<arch>.zip` | Windows amd64/arm64 | 命令行版（exe + README + 快速开始 + 使用说明 + 更新说明） | 任意平台（交叉编译） |
| `codefree2api_<version>_macos_<arch>.dmg` | macOS arm64 | 桌面版（含 `.app`，菜单栏，拖拽安装） | 仅 macOS（`hdiutil`/`codesign`） |
| `codefree2api_<version>_macos_<arch>.tar.gz` | macOS arm64/amd64 | 命令行版（二进制 + README + 快速开始 + 使用说明 + 更新说明 + 自启脚本） | 任意平台（交叉编译；真机复核运行） |
| `checksums.txt` / `manifest.json` | 通用 | 全部发布物的 SHA-256 与清单 | 打包脚本自校验 |

> CI 版本规则：`v*` 标签必须与根目录 `VERSION` 一致（如 `VERSION=1.2.3` 时只接受 `v1.2.3`），
> 其他分支/PR 使用 `ci-<commit 前 7 位>`；`build-and-probe`、桌面打包与发布作业共用这一版本号。
> 同一次运行的 CLI、Windows 桌面包/安装包和 macOS DMG 共用同一个版本号；标签发布的附件包含
> 四平台 CLI、Windows `desktop.zip` + `desktop_setup.exe` + `desktop.msi`、macOS DMG，
> 以及 `checksums.txt` 和 `manifest.json`。

> Windows 托盘**不需要 CGO**（`syscall.NewLazyDLL` 直接调 `user32`/`shell32`）；macOS 菜单栏需要 CGO
> （AppKit `NSStatusItem`），`CGO_ENABLED=0` 的 darwin 构建会显式回落为无图标形态。

### 3.3 差异边界

只允许以下三处出现平台分支，其余代码必须平台无关：

1. `src/internal/desktopapp/desktop*.go/.m/.h` —— Windows 托盘 / macOS 菜单栏（AppKit/CGO）/ 无桌面回退，以及自检与命令表测试；
2. `src/internal/platform/*_{windows,darwin,unix}.go` —— 数据目录、单实例锁、自启、通知、开浏览器、凭据权限；
3. `packaging/`、`deploy/`、`Makefile`、`.github/workflows/` —— 打包与 CI。

这条约束**有门禁**：`python scripts/gates/check-package-boundary.py` 用 `go list -deps` 逐个核心包验依赖图
（间接依赖也算），本地 `ci.py` 的 boundary 步与 GitHub Actions 的 `platform-isolation` job 跑同一份实现。
核心包需要平台能力时**注入函数**而不是 import（例如 `internal/auth` 通过 `auth.Hardener` 拿到权限收紧能力）。

## 4. 安装与首次使用

> 完整步骤（含迁移、排障、暴露到局域网的注意事项）见[安装、部署与使用指南](docs/guides/install-and-deploy.md)。
> 所有制品都在 `dist/release/`，**没有上传到任何分发服务器**。

### 4.1 制品选择

| 你的场景 | 选这个 |
| --- | --- |
| Windows 个人用户，想双击即用、托盘图标、开机自启 | `..._windows_<arch>_desktop_setup.exe`（Inno）、`..._desktop.msi`（MSI）或 `..._desktop.zip`（免安装） |
| Windows 服务器 / 脚本 / 无桌面环境 | `..._windows_<arch>.zip`（命令行版） |
| macOS 想要菜单栏与 `.app` | `..._macos_arm64.dmg` |
| macOS 服务器 / 终端用户 | `..._macos_<arch>.tar.gz`（命令行版） |
| 想自己改代码 | 见 §5 从源码构建 |

### 4.2 Windows

#### 4.2.1 安装包

1. 双击 `codefree2api_<version>_windows_<arch>_desktop_setup.exe` 或 `..._desktop.msi`；
2. 安装器**按当前用户装**（不要求管理员），沿用旧安装目录，升级不会搬家；
3. 装完从开始菜单启动「CodeFree 2API」，通知区域出现托盘图标；
4. 程序只监听 `127.0.0.1`，不需要放行 Windows 防火墙；若启动失败，托盘菜单「打开日志」能看到原因。

安装包**未签名**，SmartScreen 可能提示“未知发布者”；确认来源后可点「更多信息 → 仍要运行」。

#### 4.2.2 免安装版

`..._desktop.zip`：解压到任意目录，双击 `codefree2api-server.exe`，托盘出现图标；
包内 `install-autostart.cmd` / `uninstall-autostart.cmd` 可开关自启。

#### 4.2.3 命令行版

`..._windows_<arch>.zip`：解压后前台运行 `codefree2api-server.exe`，默认 `http://127.0.0.1:7864`；
**不支持** `-apply-autostart`（没有桌面端，会明确报错退出）。

#### 4.2.4 数据位置与卸载

- 数据目录：`%APPDATA%\codefree2api`（授权、历史记录都在这里）；
- 卸载：在「设置 → 应用」里卸载，卸载默认**不删**数据目录，需要时手动删。

### 4.3 macOS

#### 4.3.1 DMG 安装

双击挂载，把 `CodeFree 2API.app` 拖进「应用程序」，从启动台或 Finder 启动；菜单栏出现图标，无 Dock 图标。

#### 4.3.2 命令行版

`..._macos_<arch>.tar.gz`：解压后 `./codefree2api-server`；
用浏览器下载的包带 quarantine 标记时，先 `xattr -d com.apple.quarantine ./codefree2api-server`。

#### 4.3.3 首次打开被拦截

首次打开若被 Gatekeeper 拦，用「系统设置 → 隐私与安全性 → 仍要打开」，
或对 `.app` 执行 `xattr -dr com.apple.quarantine "/Applications/CodeFree 2API.app"`。

#### 4.3.4 数据位置与卸载

- 数据目录：`~/Library/Application Support/codefree2api`（授权、历史记录）；
- 卸载：把 `.app` 拖进废纸篓，并删除 `~/Library/LaunchAgents/com.codefree2api.agent.plist`（若开过自启）；
  数据目录需手动删，卸载器不代删。

### 4.4 首次授权

1. 浏览器打开 `http://127.0.0.1:7864/console/`；
2. 若本机装过原版且已登录，会自动导入授权，稍等即可；
3. 否则点「登录 CodeFree」完成网页授权（OAuth PKCE）；
4. **不要与原版同时使用同一份授权**：刷新令牌是一次性的，两边轮流刷新会把对方挤下线。

### 4.5 接入客户端

| 协议 | base_url | 说明 |
| --- | --- | --- |
| OpenAI Chat / Responses | `http://127.0.0.1:7864/v1` | Codex、Cherry Studio 等 |
| Anthropic Messages | `http://127.0.0.1:7864` | Claude Code 等 |

设置了 `api_key` 时，客户端里填同一个值作为 `Authorization: Bearer`。控制台「接入管理」页可复制一键命令，
也可直接下载脚本：`curl -fsS http://127.0.0.1:7864/setup.sh | sh`（Windows 用 `setup.ps1`）。

### 4.6 开机自启

#### 4.6.1 通用命令

自启配置由程序自己生成，脚本只是入口（避免菜单和脚本各写一份）：

```bash
# 打印将要写入的配置 / 查询当前状态
./codefree2api-server -print-autostart plist          # macOS LaunchAgent plist
.\codefree2api-server.exe -print-autostart run      # Windows 注册表 Run 值（首选）
.\codefree2api-server.exe -print-autostart schtasks  # Windows 计划任务参数（二级兜底）
./codefree2api-server -print-autostart status         # 开/未开

# 直接开关（托盘/菜单栏里的"开机自动启动"走同一份代码）
./codefree2api-server -apply-autostart on
./codefree2api-server -apply-autostart off
```

#### 4.6.2 Windows

自启按三层降级写：**注册表 Run 键**（`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`，
值名 `CodeFree2API`）→ **计划任务** → 当前用户「启动」文件夹的 `codefree2api.cmd`。
第一层是 Windows 的登录自启标准位，普通用户就能写，卸载删值即清理；受管机器若用组策略禁写
Run 键，才依次退到后两层，每次降级都会在 stderr 写一行说明。

安装包与程序内的开关**共用同一份配置**：勾选「开机自动启动」时 Inno Setup 直接写 Run 键
（`Tasks: autostart`，带 `uninsdeletevalue`），同时程序再执行一次 `-apply-autostart on`（幂等）；
卸载时 Inno 删值、程序再执行 `-apply-autostart off`，两遍都不留残条。

**你需要关注**：stderr 出现"改用计划任务"或"改用启动文件夹"，说明前一层被策略拒绝，
但自启仍然生效；区别只是触发方式不同（计划任务/登录脚本都在当前用户登录后运行）。
若三层全被禁用，只能找管理员。
**开发者需要关注**：三层共用 `desktop.RegistryRunValue` 与同一套 `-apply-autostart` 逻辑
（可用 `-print-autostart run|schtasks` 查看将写入什么）；新增自启方式时要同步三层与卸载清理，
别只改其中一支。

#### 4.6.3 macOS

写入 `~/Library/LaunchAgents/com.codefree2api.agent.plist`，登录时由 launchd 拉起；
关掉自启用 `-apply-autostart off`，或删掉该 plist。

### 4.7 升级与卸载

- **升级**：命令行版用新二进制覆盖同名文件；桌面版用新安装包覆盖安装（同一 AppId，开始菜单与卸载项不会重复）；
  数据目录里的授权与历史记录保留；
- **卸载**：Windows 见 4.2.4，macOS 见 4.3.4。

## 5. 从源码构建

### 5.1 环境要求

| 工具 | 版本 | 用途 |
| --- | --- | --- |
| Go | 1.26+（`src/go.mod` 要求 1.26.0；本机用 1.27.5 验证） | 编译 |
| Python | 3.10+ | 门禁脚本、打包、冒烟 |
| Node.js | 22+ | 控制台前端（React + Vite + Orval）构建、契约生成、单元测试与黑盒测试 |
| PowerShell | Windows 10+ 自带 5.1 | Windows 打包与安装器测试 |
| Inno Setup | 7.1.x（仅 Windows 出安装包） | `..._desktop_setup.exe` |
| WiX Toolset | 6.0.x（仅 Windows 出 MSI） | `..._desktop.msi` |
| Xcode 命令行工具 + `hdiutil` | 仅 macOS | `.app` / DMG（菜单栏需 CGO） |

### 5.2 一键构建

```bash
# 本平台 CLI 形态
make build
./dist/bin/$(go env GOOS)-$(go env GOARCH)/codefree2api-server

# 全套门禁（静态检查 → 单测 → 四平台构建 → 打包 → 冒烟，约 70–75 秒）
python3 scripts/ci.py
python3 scripts/ci.py --quick              # 只跑静态检查与单测
python3 scripts/ci.py --with-coverage      # 追加 128 条 TC 逐条执行（约 20 分钟）
python3 scripts/ci.py --with-release       # 追加四平台发布归档
```

Windows 上没有 `make` 也能跑同一条 `python scripts\ci.py`；本机跑不了的步骤会记"环境跳过"并写明原因。

```mermaid
flowchart LR
    E["环境就绪<br/>Go 1.26+ · Python 3.10+"] --> B["make build<br/>单平台 CLI"]
    B --> D["dist/bin/&lt;goos&gt;-&lt;goarch&gt;/"]
    D --> P["make release<br/>四平台归档 + checksums.txt"]
    P --> R["dist/release/"]
    C["python3 scripts/ci.py<br/>静态检查 → 单测 → 构建 → 打包 → 冒烟"] -.->|"逐项校验"| D
    C -.->|"逐项校验"| R
```

### 5.3 构建命令

| 命令 | 制品 | 说明 |
| --- | --- | --- |
| `make console-build` | `src/web/console/dist/` | 构建前端静态资源（`npm run build`） |
| `make gen-api` | `src/web/console-src/src/api/generated/` | 导出 OpenAPI 3.0.3 规范并通过 Orval 生成前端强类型客户端 |
| `make build` | `dist/bin/<goos>-<goarch>/codefree2api-server` | 本平台 CLI（依赖前端构建产物） |
| `make build-all` | 四平台二进制 | CGO=0，任意平台交叉编译 |
| `make universal` | macOS universal 二进制 | 仅 macOS（`lipo`） |
| `make app VERSION=<version>` | `.app` + DMG | 仅 macOS 真打包；`DRY=1` 只检查脚本逻辑 |
| `make app-assemble` | `.app` 结构样本 | 任意平台可跑（不签名） |
| `make win-package VERSION=<version>` | Windows 桌面版 zip | 需 PowerShell；回读 PE 子系统 |
| `make matrix VERSION=<version>` | 四平台制品元数据校验 + 报告 | 写 `docs/reports/build-matrix.md` |
| `make icons` | `.ico` / `.icns` / 预览图 + Windows 资源段 | 改图标后重跑 |
| `make sync-version` | 派生版本文件 + Windows 资源段 | 改 `VERSION` 后重跑 |
| `make sync-product` | Go/TS/Inno/WiX 产品元数据 + Windows 资源段 | 改 `packaging/product.json` 后重跑 |

### 5.4 打包发布

```bash
make release VERSION=<version>     # 四平台归档 + checksums.txt + manifest.json，并自校验/篡改自检
make win-package VERSION=<version> # Windows 桌面版 zip（托盘，GUI 子系统）
make app VERSION=<version>         # macOS .app + DMG（仅 macOS）
```

修改 `VERSION` 后先执行 `make sync-version`，把版本播种到 `winres`、manifest、Inno 与前端文件并重建 `.syso`；
修改 `packaging/product.json` 后执行 `make sync-product`，把产品名、二进制名、安装目录、开始菜单、端口等播种到 Go、前端、Inno/WiX 与 macOS 产品名头。
本地与 CI 的 `make lint` / `guard.sh` 会校验派生文件与 `VERSION`、`product.json` 一致。

CI 发布入口：把与根目录 `VERSION` 一致的 `v*` 标签推到 `main`（如 `VERSION=1.2.3` → `v1.2.3`），
`.github/workflows/ci.yml` 会在全部代码检查、双平台打包与一致性校验通过后自动创建 GitHub Release。
`workflow_dispatch` 只用于手动跑 CI/制品，不会创建 Release；本地发布仍用上面的 `make release`。

命名与包内清单见 §3.2 与《安装指南》§1；打包脚本会把归档重新打开、解出二进制重算 sha256，
任何不一致都以非零退出。

### 5.5 门禁

| 入口 | 内容 |
| --- | --- |
| `python3 scripts/ci.py` | 43 步：静态检查、边界、单测、四平台构建、打包、冒烟等 |
| `make test` | `go test ./...`（含跨目录黑盒测试的编排） |
| `make coverage` | 128 条 TC 逐条归属与真跑，写 `docs/reports/coverage.md` |
| `make trace-check` | 需求追踪矩阵守卫（TC 双向闭合、编号格式、章节号连续） |
| `python3 scripts/gates/check-layout.py` | 目录布局守卫（必备/禁用路径、dist 四个制品目录） |
| `python3 scripts/gates/check-version-ssot.py` | 版本号与产品元数据 SSOT 守卫（`VERSION`、`packaging/product.json`、`client_version.txt` 与构建/打包/前端/`winres` 一致） |
| `make diff-test REF=/path/to/original` | 与原版逐字段比对（需要原版可执行文件） |
| `npm --prefix src/web/console-src run ...` | 前端专项门禁：`check:i18n`（双语对齐）、`check:fonts`（中文字体回退）、`typecheck`、`lint`、`lint:deps`（禁止 `..` 与循环依赖）、`check:comments`、`check:dup`、`test:coverage`（单文件语句/分支 ≥ 90%）、`audit` |

报告生成物在 `docs/reports/`：`ci-report.md`、`build-matrix.md`、`coverage.md`、`platform-parity.md`。

## 6. 目录结构

仓库按职责分成**五个区**，一条构建流水线把它们串起来：

| 区 | 目录 | 职责 |
| --- | --- | --- |
| 源码区 | `src/` | 唯一可交付的 Go 代码（Go module 根） |
| 测试区 | `tests/` | 黑盒测试与 TC 登记，不参与构建 |
| 文档区 | `docs/` | 设计、需求、安装指南、ADR、生成报告 |
| 工具与部署 | `scripts/`、`packaging/`、`deploy/` | 门禁、打包、目标机部署资产 |
| 制品区 | `dist/` | 构建与打包写入的四个制品目录，不入版本控制 |

流水线：

```mermaid
flowchart LR
    S["源码区 src/"] -->|"构建<br/>Makefile / scripts/ci.py"| B["dist/bin"]
    B -->|"打包<br/>packaging/"| R["dist/release"]
    T["测试区 tests/"] -->|"门禁<br/>scripts/gates/"| P["dist/reports"]
    P -->|"记录"| D["docs/reports/"]
```

读法建议：先看 §6.1 掌握整体，改代码看 §6.2，改测试或门禁看 §6.3，找制品看 §6.4。

### 6.1 顶层

```
codefree2api/
├── README.md            # 本文件
├── VERSION              # 全局唯一默认版本号源文件（SSOT；无 v* tag 时由各脚本读取）
├── Makefile             # 构建总入口（在根目录执行，内部 cd src）
├── go.work              # go workspace：只有 use ./src
├── docs/                # 文档区（见附录 A）
├── src/                 # 源码区（Go module 根）
├── tests/               # 黑盒测试（无 go.mod）
├── packaging/           # 打包脚本与随包资源（不是构建制品）
├── deploy/              # 目标机部署资产（launchd / 自启脚本 / config 样例）
├── scripts/             # 门禁与开发辅助（ci.py / gates/ / build/ / release/ / ops/）
└── dist/                # 制品目录（不入版本控制）
```

### 6.2 源码

`cmd/` 是入口与工具，`internal/` 是主体；`internal/` 下每个包只看第一行注释就知道职责。
读代码建议从 `cmd/server/main.go` 进，沿 `internal/bootstrap/run.go` 的装配顺序读，再看 `internal/api/server.go`，最后跟一次请求进 `internal/upstream/`。

```
src/
├── cmd/server/          # 进程入口：main.go + Windows 资源段（.syso）
├── cmd/openapi/         # OpenAPI 3.0.3 规范导出工具（供 Orval 生成前端客户端）
├── cmd/winres/          # PE 资源段生成器（图标 + app.manifest / RT_MANIFEST 入库）
├── cmd/complexity/      # 函数规模门禁（圈复杂度 / NBNC）
├── internal/            # 核心逻辑（平台无关）+ 组合根/桌面壳
│   ├── bootstrap/       # 启动装配、服务循环、生命周期（被 main 调用）
│   ├── desktopapp/      # 桌面外壳：托盘/菜单栏/自检/自启
│   ├── api/             # 路由、鉴权、SSE、协议转换、控制台 API、OpenAPI 导出
│   ├── upstream/        # 上游私有协议与 SSE 解析
│   ├── auth/            # OAuth PKCE、令牌刷新、凭据权限收紧
│   ├── store/           # SQLite schema 与查询
│   ├── config/          # 配置加载、校验、优先级
│   ├── platform/        # 数据目录、单实例、自启、通知、开浏览器
│   └── ...              # model / obs / docaudit 等
├── web/console-src/     # 控制台前端源码（React + TypeScript + Vite + Ant Design 6 + Orval + i18n）
├── web/console/         # Go embed 包装（all:dist）与嵌入/主题单测
└── testdata/            # 就近测试样例
```

### 6.3 测试与脚本

`tests/` 是不带 `go.mod` 的黑盒层：它从外部起进程、发 HTTP、看写入磁盘的结果，因此能验真实二进制。
`scripts/` 是门禁与打包的实现，`packaging/` 与 `deploy/` 只放脚本与资源，不放制品。

| 目录 | 职责 |
| --- | --- |
| `src/web/console-src/` | 控制台 React 前端与 Vitest 测试（`npm test`；当前 49 例） |
| `tests/console/` | 已废弃的 jsdom 冒烟脚本（对应 v2.2 原生四文件）；现行测试见上一行 |
| `tests/diff/` | 与原版逐字段比对（compare / probe / run + expected.json） |
| `tests/setup/` | 安装器功能测试 + sh/ps1 两份脚本逐项比对 |
| `tests/coverage/` | `registry.json`：128 条 TC 的判据与归属 |
| `scripts/ci.py` | 一键门禁（43 步，含跳过原因） |
| `scripts/gates/` | 各专项守卫（布局、追溯、边界、PE 导入、图标、安装包语义等） |
| `scripts/build/` | 构建矩阵、图标生成、`sync-product.py` 产品元数据播种 |
| `scripts/release/` | 发布归档与校验 |
| `scripts/ops/` | `coverage.py`（TC 覆盖报告）等运维脚本 |
| `packaging/windows/` | `product.json` 派生的 `product.iss` / `product.wxi`；`package.ps1`（桌面 zip）、`installer.iss` + `build-installer.ps1`（Inno 安装包）、`installer.wxs` + `build-msi.ps1`（MSI） |
| `packaging/macos/` | `bundle.sh`（.app 装配 + 签名 + DMG）、DMG 背景图 |
| `packaging/icons/` | 图标真源与生成物 |
| `packaging/quickstart/` | 随包《快速开始》文本（版本用 `{version}` 占位） |
| `deploy/windows/` | `install-autostart.ps1` 等 |
| `deploy/macos/` | `install-autostart.sh` / `uninstall-autostart.sh` |

目录结构的权威说明只有一份：[docs/design/workspace-layout.md](docs/design/workspace-layout.md)
（四个制品目录的规则、命名规则、`check-layout.py` 的判据都在那里）。

### 6.4 制品目录

构建与打包**只往这四个目录里写**，其他位置出现制品即违规（`check-layout.py` 会拦）。

| 目录 | 内容 | 会不会入库 |
| --- | --- | --- |
| `dist/bin/<goos>-<goarch>/` | 交叉编译制品 | 否 |
| `dist/staging/` | 打包中间态（.app 组装、测试解压） | 否 |
| `dist/reports/` | 机器可读报告（ci-report.json、parity 快照） | 否 |
| `dist/release/` | 最终发布物（归档、DMG、setup.exe、MSI、checksums.txt） | 否 |

## 7. 运行与配置

### 7.1 端口与监听

- 默认监听 `127.0.0.1:7864`（仅本机可访问）；
- 改地址：`--listen-addr 127.0.0.1:8080`；
- 只允许回环地址：`0.0.0.0`、`::`、局域网 IP 与普通域名会在校验阶段直接拒绝，进程不会启动监听。

**桌面端（托盘/菜单栏）不想碰命令行**：菜单里点「系统设置…」会打开控制台「系统设置」页，可选

- **自动**：每次启动由系统挑一个空闲端口（适合端口常被别的程序占用的机器）；
- **手动**：填 1024–65535 之间的端口。

保存时会先试绑一次该端口：若正被别的程序（或本程序的旧实例）占用，界面当场提示换一个或选「自动」，
不会存下一个"重启后必然起不来"的值；当前正在用的端口不会被误报。
保存后写入数据目录的 `desktop.json`，并**在线热切换监听端口**，浏览器会自动跳转到新端口地址（无需手动重启进程）。
以 `--listen-addr` 启动时以参数为准，设置页的值不抢方向盘。命令行/服务形态没有这个入口：
它们的端口由参数或 `config.yaml` 决定。

### 7.2 数据目录

| 平台 | 默认位置 |
| --- | --- |
| Windows | `%APPDATA%\codefree2api` |
| macOS | `~/Library/Application Support/codefree2api` |

含授权文件 `codefree-auth.json`、配置 `config.yaml`、桌面端设置 `desktop.json`、SQLite 库、`gateway.log`。
可用 `CODEFREE2API_DATA_DIR` 或 `--data-dir` 改到别处；放在 FAT32/exFAT 上时权限无法收紧，程序会明确报错。

### 7.3 环境变量

| 变量 | 作用 |
| --- | --- |
| `CODEFREE2API_DATA_DIR` | 覆盖数据目录 |
| `CODEFREE_CLIENT_SECRET` | 覆盖内置的上游应用侧 client secret（等价 OAuth public client id） |
| `CODEFREE_SIGNING_SECRET` | 上游请求签名密钥；本地可写入 `.env`；**发布构建由 CI Secret 通过 `-ldflags -X` 注入**，源码不保存明文 |
| `CODEFREE_ENV_FILE` | 显式指定 `.env` 路径；默认查找当前目录、仓库根、可执行文件目录、数据目录 |

签名密钥推荐放在仓库根或数据目录的 `.env`（参考 `.env.example`），程序启动时自动加载，
真实环境变量优先；不再需要每次 `export`。**CI 下不读取 `.env`**（检测 `CI`/`GITHUB_ACTIONS`），
必须通过 CI Secret 或环境变量注入。发布构建会从 `CODEFREE_SIGNING_SECRET` 读取全局签名密钥并
通过 `-ldflags -X codefree2api/internal/upstream.CompiledSigningSecret=...` 注入二进制，
因此安装包开箱可用；源码与仓库仍不保存明文。发布流水线在非 PR 构建中缺少该 Secret 会直接失败，
避免产出无法调用上游的安装包。`live-signature` job 还会用它复算 6 组真实抓包向量。
`DefaultClientSecret` 是从公开客户端逆向得到的应用侧标识，不是账号凭据，见 §8。

### 7.4 日志与自检

```bash
./codefree2api-server -version                 # 确认跑的是哪个二进制
curl -s http://127.0.0.1:7864/healthz          # 进程/数据库/授权状态
curl -s http://127.0.0.1:7864/v1/models        # 模型列表
./codefree2api-server -desktop-selftest        # 桌面端自检（Windows 9 项；退出码 3 = 本会话无通知区域）
tail -f "$CODEFREE2API_DATA_DIR/gateway.log"   # 结构化日志
```

## 8. 安全与隐私

凭据是这个项目里唯一真正敏感的东西，处理方式是"默认收紧 + 可自查"：

| 事项 | 做法 |
| --- | --- |
| 令牌存放 | `codefree-auth.json`（access/refresh/cf 三套令牌）。目录 POSIX `0700` / Windows **受保护 DACL**；文件 `0600` / 同样三条 ACE（当前用户 + `SYSTEM` + `Administrators`），写入走"临时文件 + 收紧 + `Sync` + 原子重命名" |
| 自查权限（Windows） | `icacls "$env:APPDATA\codefree2api\codefree-auth.json"` —— 正常是**三行且都不带 `(I)`**；带 `(I)` 说明仍是父目录的继承权限，重启一次程序会自动修正并记日志 |
| 日志与 `/healthz` | 日志脱敏（`user_id` 形如 `3***4`），`/healthz` 只报状态与到期时间，**不吐令牌** |
| 监听地址 | 只绑回环 `127.0.0.1:7864`；`0.0.0.0` / `::` / 局域网 IP / 普通域名在 `Validate` 阶段直接拒绝 |
| 不入库的东西 | `codefree.json`、`codefree-auth.json`、`data/`、`*.db`、`*.log`、`dist/`、`.env` 均在 `.gitignore` 里——**仓库不含任何用户令牌、签名密钥或登录态** |

**签名密钥是客户端级全局密钥**：`internal/upstream/sign.go` 不保存明文默认值；
本地从 `.env` 或 `CODEFREE_SIGNING_SECRET` 加载，发布构建由 CI Secret 注入
`CompiledSigningSecret`。缺失时程序仍可启动，但调用上游会明确报错。它证明“请求来自 CodeFree
客户端”，不区分账号；账号身份与额度由 `codefree-auth.json` 里的 token 决定。发布包中的全局密钥
可被逆向提取，因此只能作为客户端门槛，不能当作账号安全边界；上游一旦轮换密钥，发布包需重新构建。
`internal/auth/cf.go` 的 `DefaultClientSecret` 同样来自公开客户端，不是账号凭据。

> 安全目标写的是"**同机普通账号之间隔离**"，不是"防管理员"：`Administrators`/root 永远能读。
> 数据目录放在 FAT32/exFAT 上时无法收紧 DACL，程序会**明确报错**而不是假装成功。

## 9. 免责声明与合规

- 本项目是**第三方互操作网关**，与上游服务商及其官方客户端**没有隶属、授权或支持关系**。
- 协议细节来自对公开可下载客户端的静态分析与本机抓包；仓库**不含**上游源码、上游二进制或其私有资源。
- 使用前提是**你自己拥有合法账号**。账号风控、服务条款（ToS）与当地法律风险由使用者自行承担；
  请勿用于绕过付费、共享账号、或对外提供公共服务。
- 代码按现状（AS-IS）提供，不保证可用性，也不承诺跟上上游改版——上游随时可能改协议，届时本项目可能直接失效。
- 图标等美术资源由 `scripts/build/gen-icons.py` 生成（本项目自有），不是上游资源的再分发。

## 10. 许可证

仓库尚未指定开源许可证（默认"保留所有权利"）。如果你要对外分发，请先选定一个（如 MIT / Apache-2.0）
并在根目录放置 `LICENSE`；在此之前，他人复制、修改、再分发均未获授权。

## 附录 A：文档地图

按阅读顺序：先看设计与需求，再看指南与门禁口径。

| 文档 | 位置 | 说明 |
| --- | --- | --- |
| 文档体系总纲 | [docs/README.md](docs/README.md) | 文档分层、唯一职责清单、阅读路径、编写与维护规范 |
| 逆向分析报告 | [docs/analysis/reverse-engineering-report.md](docs/analysis/reverse-engineering-report.md) | 原版二进制还原的架构、协议、符号 |
| 设计与实现文档 | [docs/design/design-and-implementation.md](docs/design/design-and-implementation.md) | 19 章完整设计（协议/转换/控制台/构建/测试/迁移） |
| 需求追踪矩阵 | [docs/requirements/rtm-ir-sr-ar.md](docs/requirements/rtm-ir-sr-ar.md) | IR→SR→AR→TC 全量追踪 + 任务状态（19 IR / 43 SR / 43 AR / 128 TC） |
| 安装部署与使用指南 | [docs/guides/install-and-deploy.md](docs/guides/install-and-deploy.md) | 拿到压缩包后怎么装、怎么登录、怎么接入客户端、怎么排障 |
| 用户使用说明 | [docs/guides/user-manual.md](docs/guides/user-manual.md) | 面向最终用户的操作手册（控制台内嵌中英文版，发布包附离线文本） |
| 版本发布说明 | [CHANGELOG.md](CHANGELOG.md) | 面向用户的版本变更记录；发版门禁校验当前版本章节 |
| 工程目录规划 | [docs/design/workspace-layout.md](docs/design/workspace-layout.md) | 本仓库目录职责、准入规则、构建入口 |
| 文档审计记录 | [docs/design/document-audit.md](docs/design/document-audit.md) | 可落地性/完整性/一致性审计结论与遗留缺口 |
| 代码注释审计 | [docs/design/code-comment-audit.md](docs/design/code-comment-audit.md) | 文件头 / 导出符号 / 测试函数注释的盘点 |
| 代码质量门禁 | [docs/design/code-quality.md](docs/design/code-quality.md) | 圈复杂度 ≤10 / NBNC ≤50 的口径、工具、豁免与坏味道清单 |
| 剩余工作规划 | [docs/design/remaining-work-plan.md](docs/design/remaining-work-plan.md) | 逐项关闭后剩余项的分类与优先级（带时效声明） |
| 架构决策记录 | [docs/adr/](docs/adr/) | ADR-0001 起，只增不改 |
| CI 报告（生成物） | [docs/reports/ci-report.md](docs/reports/ci-report.md) | 每次门禁跑的 43 步结果与耗时 |
| 用例覆盖（生成物） | [docs/reports/coverage.md](docs/reports/coverage.md) | 128 条 TC 的判据、归属与最近一次结果 |
| 构建矩阵（生成物） | [docs/reports/build-matrix.md](docs/reports/build-matrix.md) | 四平台制品的元数据校验结果 |
| 双平台结果比对（生成物） | [docs/reports/platform-parity.md](docs/reports/platform-parity.md) | 两平台 TC 结果相减与黑盒响应对齐情况 |

## 附录 B：术语表

| 序号 | 术语 | 英文全称 | 中文全称 | 术语说明 | 备注 |
| --- | --- | --- | --- | --- | --- |
| 1 | 上游 | Upstream Service | 上游服务 | `www.srdcloud.cn` 的 CodeFree 服务，本项目的模型来源 | 非官方客户端 |
| 2 | 网关 | Gateway | 网关 | 本机 `127.0.0.1:7864` 上的进程，把三套标准 API 转换为上游私有协议 | 单进程承载三种协议 |
| 3 | API | Application Programming Interface | 应用程序编程接口 | 客户端与网关之间的 HTTP 接口约定 | 见 §2.1 |
| 4 | SSE | Server-Sent Events | 服务器发送事件 | 流式响应的逐事件分帧格式，以 `data:` 帧传输 | 见 §2.1 |
| 5 | OAuth PKCE | OAuth 2.0 Proof Key for Code Exchange | 带代码交换证明的 OAuth | 网页登录流程，避免客户端密钥泄露 | 见 §4.4 |
| 6 | 访问令牌 | Access Token | 访问令牌 | 调用上游时携带的短期凭据 | 过期后由刷新令牌换新 |
| 7 | 刷新令牌 | Refresh Token | 刷新令牌 | 换取新访问令牌的长期凭据 | 一次性的，与原版同时用会互相挤下线 |
| 8 | 留档 | Archive | 本地留档 | 把请求历史、响应正文、模型用量写入 SQLite 供控制台查询 | 见 §2.4 |
| 9 | SQLite | SQLite | 嵌入式关系数据库 | 单文件数据库，无需独立服务进程 | 纯 Go 实现，`CGO=0` |
| 10 | 控制台 | Console | Web 控制台 | `/console/` 下的管理界面，静态资源用 `go:embed` 打进二进制 | 见 §2.3 |
| 11 | 托盘 | System Tray | 通知区域图标 | Windows 桌面形态的入口，点击图标打开菜单 | 见 §2.5 |
| 12 | 菜单栏 | Menu Bar | 菜单栏 | macOS 桌面形态的入口（`NSStatusItem`） | 需要 CGO，见 §2.5 |
| 13 | 桌面形态 | Desktop Shell | 桌面端 | Windows 托盘或 macOS 菜单栏外壳，双击即后台运行 | 形态 B，见 §3.1 |
| 14 | CLI | Command-Line Interface | 命令行界面 | 无桌面端的二进制形态，前台运行、Ctrl+C 退出 | 形态 A |
| 15 | TC | Test Case | 测试用例 | 编号 `TC-<模块>-<两位>`，共 128 条，每条有判据与归属 | 定义在设计文档 §15 |
| 16 | RTM | Requirements Traceability Matrix | 需求追踪矩阵 | IR→SR→AR→TC 的编号、状态与任务跟踪 | 见附录 A |
| 17 | IR | Interface Requirement | 接口需求 | 面向外部接口的需求，编号 `IR-<三位>` | 见 RTM §0 |
| 18 | SR | System Requirement | 系统需求 | 面向系统内部能力的需求，编号 `SR-<三位>-<两位>` | 见 RTM §0 |
| 19 | AR | Acceptance Requirement | 验收需求 | 可验收的条目，编号 `AR-<三位>-<两位>` | 见 RTM §0 |
| 20 | 门禁 | Gate | 门禁 | `scripts/ci.py` 与 `scripts/gates/*` 的自动检查，任一失败即红 | 见 §5.5 |
| 21 | 制品目录 | Artifact Directory | 制品目录 | `dist/` 下 `bin` / `staging` / `reports` / `release` 四类目录 | 见 §6.4 |
| 22 | 黑盒测试 | Black-box Test | 黑盒测试 | 从外部起进程、发 HTTP、看落库结果，不 import 内部包 | 见 §6.3 |
| 23 | 差分测试 | Differential Test | 差分测试 | 与官方客户端逐字段比对，验证兼容性 | 需要原版可执行文件 |
| 24 | PE | Portable Executable | Windows 可执行文件格式 | 打包脚本回读 PE 头，确认子系统与架构 | 见 §5.3 |
| 25 | DMG | Apple Disk Image | macOS 磁盘映像 | macOS 桌面版的发布格式 | 见 §3.2 |
| 26 | quarantine | Quarantine | 隔离标记 | macOS 给下载文件打的属性，首次运行需 `xattr` 去掉 | 见 §4.3.3 |
| 27 | AS-IS | As Is | 按现状 | 免责声明：不保证可用性，也不承诺跟上上游改版 | 见 §9 |

## 附录 C：修订记录

README 只记"读者能感知的结构变化"，逐轮细节在
[RTM 附录 B](docs/requirements/rtm-ir-sr-ar.md#附录-b修订记录) 与 git 历史里。

| 日期 | 变化 |
| --- | --- |
| 2026-12-13 | 大幅扩充：加 §1 简介与架构、§2 功能清单、§3 平台与制品、§4 安装、§5 构建、§6 目录、§7 运行配置；补目录（两级）、附录 A 文档地图 / B 术语表 / C 修订记录 |
| 2026-12-13 | 改为数字分级（1–10 + 附录 A/B/C）；标题去掉"跨平台网关"，产品名统一 `CodeFree2API`；用例编号 `UC-*` 改为 `TC-*`（Test Case），覆盖报告命令改为 `make coverage` |
| 2026-12-13 | 门禁步数 39 → 43；目录速览校准到 `packaging/` 与 `dist` 四个制品目录 |
| 2026-12-13 | §1.3 改为按架构分层的原理介绍并配链路图；§4.1 改名"制品选择"；§4.6.2/4.6.3 标题精简并补"需要关注什么"；删除 §2.7；"桌面外壳→桌面端""产物→制品"统一 |
| 2026-12-13 | §4.6.2 自启改述为"注册表 Run → 计划任务 → 启动文件夹"三层，并说明安装器写值与卸载清理 |
| 2026-12-13 | §4 拆成三级目录（Windows / macOS 各自分节）；§1.2 改 Mermaid 并补 §2.1/§5/§6 三张流程图；新增 §1.3 原理介绍（按架构六层说明机制）；附录 B 改为六列表（序号/术语/英文全称/中文全称/说明/备注）；"四桶"等口语统一改白话 |
| 2026-12-13 | 桌面端新增「端口设置…」菜单与控制台「设置」页：自动/手动端口写入 `desktop.json`，重启生效；§7.1/§7.2 与平台能力表同步 |
| 2026-12-13 | 校准文档事实：构建产物在 `dist/bin/<goos>-<goarch>/`；控制台 hash 路由与 12 个 `/console/api/*` 端点、`api_key` 只保护 `/v1/*`；自动导入登录态默认关闭；Windows 自启首选注册表 Run；配置文件名 `config.yaml`；CI 用时按 `docs/reports/ci-report.md` 改为约 70–75 秒 |
| 2026-12-14 | 概览页新增「上游额度」卡片：等级、5H/7D 双窗口进度（按 warningPercent 转橙、耗尽转红）、重置时刻与生效时段；数据来自 `GET /console/api/quota`（20 秒缓存）。设置页更名「系统设置」，并显示当前运行端口 |
| 2026-12-14 | 控制台 UI 升级（4 列 KPI、树形导航、Segmented、语义 Tag、一键复制、顶部居中 Toast）；桌面端系统设置支持保存后在线热切换端口并自动跳转新地址 |
| 2026-12-14 | 同步控制台与工程演进：补充调试台多模态/任务调用、模型自动同步、OpenAPI 3.0.3 + Orval 契约生成（`make gen-api` / `src/cmd/openapi/`）、Node.js 22 构建要求与前端门禁说明，校准「打开授权登录页」等用户可见文案 |
| 2026-12-14 | 新增「关于软件」页面、全站表格序号列与 token 单位、暗色模式防白闪、模型 ID 一键复制、调试台 `Cmd/Ctrl+Enter` 与输出复制/清空、设置页目标地址实时预览 |
| 2026-12-15 | 文档清理：门禁 43 → 44 步（本机 35 通过 / 9 跳过）；覆盖率与目录说明对齐当日报告；`tests/console` 标记为已废弃，前端测试统一指向 `src/web/console-src` 的 Vitest；`make ci` 自动刷新 CI 报告 |
| 2026-12-16 | 新增 `packaging/product.json` 产品元数据 SSOT 与 `make sync-product`：构建表、目录树、门禁说明同步补充 Go/前端/Inno/WiX/macOS 派生文件 |
| 2026-12-16 | 只允许回环监听：移除 `-print-firewall-command`、防火墙告警与 Windows/macOS 防火墙检查；门禁 44 → 43 步（本机 35 通过 / 8 跳过），非回环监听在 `Validate` 阶段直接拒绝 |

<!-- 由 scripts/build/sync-user-docs.py 从 docs/guides/user-manual.md 生成，请勿手工修改。 -->
# CodeFree 2API 使用说明

本手册面向使用桌面版或命令行版的用户，说明如何安装、启动、授权、接入客户端、查看日志以及升级程序。开发与构建说明请阅读仓库根目录的 `README.md`。

## 软件功能概览

CodeFree 2API 是运行在本机的本地网关，把 CodeFree 的模型能力转换为标准 API，主要提供：

- **多协议 API**：同时兼容 OpenAI Chat Completions、OpenAI Responses 与 Anthropic Messages，支持流式和非流式调用。
- **本地授权管理**：支持网页 OAuth PKCE 登录，也可以从本机已登录的 CodeFree 自动导入授权。
- **模型管理与接入**：维护模型目录与别名映射，在控制台为常见客户端生成一键接入命令或脚本。
- **接口调试**：在控制台直接测试对话补全、任务调用、流式输出和图片输入。
- **请求留档与监控**：查看服务状态、授权、并发、额度、请求趋势、模型用量，以及历史请求与响应。
- **桌面与命令行**：提供 Windows 托盘版、macOS 菜单栏版和命令行版，支持开机自启动与端口热切换。
- **控制台体验**：支持中英文界面、深色/浅色主题，以及内嵌使用帮助和发布说明。

## 1. 安装与启动

CodeFree 2API 在本机启动一个网关服务，默认监听 `http://127.0.0.1:7864`，仅本机可访问。

### 1.1 Windows 桌面版

1. 运行 `codefree2api_<版本>_windows_<架构>_desktop_setup.exe` 或安装 `.msi` 安装包；安装到当前用户目录，无需管理员权限。
2. 也可以直接解压桌面版 zip，双击 `codefree2api-server.exe` 绿色运行。
3. 启动后不弹命令行窗口，托盘图标出现在任务栏通知区。Windows 11 可能把新图标收进 `^` 溢出区，可拖到任务栏常显。
4. 右键托盘图标可以：打开页面、打开数据目录、打开日志、查看授权状态、开关开机自启动、退出。

### 1.2 macOS 应用版

1. 打开 DMG，将应用拖入「应用程序」，双击启动；菜单栏会出现应用图标，浏览器自动打开控制台。
2. 菜单栏图标可以打开页面、数据目录、日志、系统设置，查看授权状态，开关开机自启动或退出。
3. 如提示“无法验证开发者”，前往「系统设置 → 隐私与安全性」点击「仍要打开」。

### 1.3 命令行版

解压命令行包后直接运行 `codefree2api-server`（Windows 为 `codefree2api-server.exe`）。默认前台运行，按 `Ctrl+C` 停止。

```bash
# 指定监听地址
./codefree2api-server --listen-addr 127.0.0.1:8080

# 指定数据目录
./codefree2api-server --data-dir ~/cf2api-data

# 查看版本与帮助
./codefree2api-server -version
./codefree2api-server -h
```

## 2. 打开控制台并完成授权

在浏览器打开 `http://127.0.0.1:7864/console/`。

1. 如果本机已登录原版 CodeFree，程序启动时会自动导入授权。
2. 否则进入控制台「授权管理」页，点击「登录 CodeFree」并完成网页授权（OAuth PKCE）。
3. 授权状态会同步显示在控制台顶部状态、概览页、授权管理页以及桌面菜单栏/托盘菜单中。
4. 不要与原版 CodeFree 同时使用同一份授权：刷新令牌是一次性使用的，两边轮流刷新会导致对方掉线。

## 3. 控制台功能地图

控制台支持中文/英文界面与深色/浅色主题，左侧菜单包含四个分组：

- **运行监控**：服务概览（服务状态、授权、并发、响应留存、额度、请求趋势、最近请求、模型用量）与历史记录（请求与响应留档检索）。
- **接口测试**：接口调试（对话补全、任务调用、流式输出、图片输入）。
- **配置中心**：授权管理、模型管理（模型目录与别名映射）、接入管理（客户端一键接入命令与脚本）、系统设置（桌面端端口自动/固定热切换）。
- **关于软件**：点击右上角信息图标或进入「关于软件」页，可以查看版本、运行平台、构建时间、监听地址、授权模式，并点击「查看更新」进入发布说明页。
- **使用说明**：使用帮助（完整操作手册）与发布说明（各版本变更记录）。

升级到新版本后首次打开控制台，会弹出一次「本次更新」提示，展示当前版本的发布说明。点击「查看更新」可进入发布说明页。

## 4. 接入客户端

| 协议 | Base URL | 适用客户端示例 |
| --- | --- | --- |
| OpenAI Chat Completions / Responses | `http://127.0.0.1:7864/v1` | Codex、Cherry Studio、支持 OpenAI 协议的 IDE 插件 |
| Anthropic Messages | `http://127.0.0.1:7864` | Claude Code 等支持 Anthropic 协议的客户端 |

设置 `api_key` 后，客户端需填写同一个值作为 `Authorization: Bearer`（Anthropic 客户端使用 `x-api-key`）。

控制台「接入管理」页可以提供模型列表与各客户端的一键配置命令。也可以直接使用脚本：

```bash
curl -fsS http://127.0.0.1:7864/setup.sh | sh        # macOS / Linux
```

```powershell
irm http://127.0.0.1:7864/setup.ps1 | iex            # Windows PowerShell
```

## 5. 数据、日志与自检

### 5.1 数据目录

| 平台 | 默认位置 |
| --- | --- |
| Windows | `%APPDATA%\codefree2api` |
| macOS | `~/Library/Application Support/codefree2api` |

数据目录包含授权文件、`config.yaml`、`desktop.json`、SQLite 留档数据库与 `gateway.log`。可用环境变量 `CODEFREE2API_DATA_DIR` 或参数 `--data-dir` 修改位置。

### 5.2 日志与自检

日志默认写入数据目录下的 `gateway.log`（JSON 行，按天滚动）。桌面端可从托盘或菜单栏直接打开日志。

```bash
./codefree2api-server -version                  # 确认运行的二进制版本
curl -s http://127.0.0.1:7864/healthz           # 进程、数据库、授权状态
curl -s http://127.0.0.1:7864/v1/models         # 当前可用模型
./codefree2api-server -desktop-selftest         # 桌面端自检（Windows）
```

## 6. 升级、卸载与数据保留

- **升级**：命令行版用新版本二进制覆盖同名文件；Windows 桌面版使用新的安装包覆盖安装，macOS 替换应用即可。数据目录中的授权、配置、历史记录会保留。
- **卸载**：Windows 在「设置 → 应用」中卸载，macOS 将应用拖入废纸篓。卸载不会自动删除数据目录；如需彻底清理，请手动删除数据目录。
- 升级后控制台会显示一次「本次更新」提示；也可以随时在「使用说明 → 发布说明」或「关于软件 → 查看更新」查看完整记录。

## 7. 安全注意事项

- 网关只监听回环地址，非回环地址会在启动校验阶段被拒绝。需要远程访问时，请在同机部署反向代理或通过 SSH 隧道转发，并自行在代理层增加认证。
- 控制台与 `/healthz` 不提供客户端鉴权，不要将控制台直接暴露到公网。
- 授权令牌只保存在本机数据目录，不要把授权文件或日志发给他人。
- 不要把同一份授权同时提供给原版 CodeFree 与本程序。

## 8. 常见问题

**服务启动后浏览器打不开控制台？** 确认程序仍在运行，访问地址为 `http://127.0.0.1:7864/console/`；如修改过端口，请使用新端口。桌面端可在菜单中打开「系统设置」切换到自动端口。

**端口被占用？** 关闭占用该端口的程序，或通过「系统设置」改用自动端口/其他端口；命令行版使用 `--listen-addr 127.0.0.1:<端口>`。

**托盘或菜单栏看不到图标？** Windows 11 检查任务栏 `^` 溢出区；macOS 检查菜单栏是否被刘海或第三方工具隐藏。

**提示授权过期或请求失败？** 重新在「授权管理」页完成登录；检查本机系统时间与网络是否正常。

**如何确认当前版本？** 查看「关于软件」页、控制台状态栏或执行 `-version`；发布说明在「使用说明 → 发布说明」与随包 `更新说明.txt` 中。

## 9. 离线随包文档

发布包内附带以下离线文本，方便未打开控制台时查阅：

- `使用说明.txt`：本手册的中文纯文本版本；
- `更新说明.txt`：当前版本的发布说明。

更多文档与问题反馈请访问项目仓库页面。

## 附录 A：术语说明

| 序号 | 缩略语 | 英文全称 | 中文 | 术语介绍 |
| --- | --- | --- | --- | --- |
| 1 | API | Application Programming Interface | 应用程序编程接口 | 客户端与本地网关之间的 HTTP 接口约定 |
| 2 | CLI | Command-Line Interface | 命令行界面 | 无桌面窗口、在终端前台运行的交互方式 |
| 3 | Gateway | Gateway | 本地网关 | 运行在本机 `127.0.0.1` 的服务，把标准 API 请求转换到上游 |
| 4 | Base URL | Base URL | 接口地址 | 在客户端中填写的基础服务地址 |
| 5 | API Key | API Key | 接口密钥 | 客户端调用本机接口时用于身份校验的密钥 |
| 6 | OAuth PKCE | OAuth 2.0 Proof Key for Code Exchange | 带代码交换证明的 OAuth 2.0 授权 | 通过网页登录 CodeFree 的授权流程 |
| 7 | Access Token | Access Token | 访问令牌 | 调用上游时使用的短期凭据 |
| 8 | Refresh Token | Refresh Token | 刷新令牌 | 用于换取新访问令牌的凭据，只能使用一次 |
| 9 | SSE | Server-Sent Events | 服务器发送事件 | 流式响应的逐条事件传输格式 |
| 10 | Chat Completions | OpenAI Chat Completions API | OpenAI 对话补全接口 | 兼容 OpenAI 的对话补全协议 |
| 11 | Responses | OpenAI Responses API | OpenAI 响应接口 | 兼容 OpenAI Responses 的协议 |
| 12 | Messages | Anthropic Messages API | Anthropic 消息接口 | 兼容 Anthropic Claude 的消息协议 |
| 13 | Console | Console | Web 控制台 | 浏览器中管理服务、授权、模型和调试的界面 |
| 14 | Tray | System Tray | 系统托盘 | Windows 通知区域的程序图标与菜单入口 |
| 15 | Menu Bar | Menu Bar | 菜单栏 | macOS 顶部菜单栏中的程序图标与菜单入口 |
| 16 | DMG | Apple Disk Image | macOS 磁盘映像 | macOS 桌面应用的安装镜像格式 |
| 17 | MSI | Microsoft Installer | Windows 安装包格式 | 适合批量分发的 Windows 安装包 |
| 18 | SQLite | SQLite | 嵌入式关系数据库 | 以单文件保存授权、配置与请求留档的本地数据库 |
| 19 | Archive | Archive | 请求留档 | 保存历史请求、响应与用量供控制台查看 |
| 20 | Health Check | Health Check | 健康检查 | 用于确认服务和授权状态的检查接口（`/healthz`） |

## 附录 B：文档修订记录

| 版本 | 日期 | 修订说明 |
| --- | --- | --- |
| v1.0 | 2026-12-29 | 文档初版：包含安装与启动、授权、控制台功能地图、客户端接入、数据与日志、升级与卸载、安全、常见问题及离线文档说明 |
| v1.1 | 2026-12-30 | 更新菜单说明：新增「使用说明」菜单组，「版本发布说明」更名为「发布说明」 |
| v1.2 | 2026-12-30 | 开头新增「软件功能概览」；移除环境变量凭据模式与常用配置；补充术语说明与文档修订记录附录 |

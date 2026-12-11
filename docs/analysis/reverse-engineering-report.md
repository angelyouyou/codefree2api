# CodeFree2API 逆向分析报告

> 分析对象：`codefree2api-server.exe`（Windows amd64，14,334,464 字节）
> SHA-256：`4cd099b87ae60024cf19e67d1f17e38837cc6d59e1fdfb650de1dfff8db7c245`
> 分析工具：REA（rea-agents 7.0.0 MCP）— `inspect_go_binary` + 字符串/符号表提取
> 分析日期：2026-12-09

---

## 1. 项目定位与原理

### 1.1 一句话原理

CodeFree2API 是一个**本地 API 网关**：它把 SRD Cloud（研发云，`https://www.srdcloud.cn`）CodeFree 平台的模型能力，通过模拟 CodeFree-O CLI 客户端的身份与上游通信，对下游暴露为 **OpenAI / Anthropic 兼容的标准 API**，使 Codex、Claude Code、Cherry Studio 等标准客户端无需任何 SDK 即可接入。

### 1.2 构建元数据（Evidence）

| 项 | 值 |
|---|---|
| 语言/编译器 | Go 1.26.8（gc） |
| 构建模式 | `-buildmode=exe -trimpath=true`，`CGO_ENABLED=0` |
| 模块路径 | `codefree2api`（main 包：`codefree2api/cmd/server`） |
| 版本 | `v0.0.0-20261118020618-515bdd2ca71a+dirty` |
| VCS | git，revision `515bdd2ca71abf89c968391854a08cf56446bb6c`，2026-11-18，modified=true |
| 目标 | `GOOS=windows GOARCH=amd64 GOAMD64=v1` |

### 1.3 关键依赖（全部纯 Go、跨平台）

| 依赖 | 用途 |
|---|---|
| `modernc.org/sqlite` v1.39.1 | 纯 Go SQLite（响应/用量/别名持久化，无 CGO） |
| `getlantern/systray` v1.2.2 | 系统托盘（Windows 路径纯 syscall） |
| `gopkg.in/natefinch/lumberjack.v2` | 日志按日滚动 |
| `gopkg.in/yaml.v3` | config.yaml 解析 |
| `github.com/dustin/go-humanize` | 控制台可读数字 |
| `github.com/go-toast/toast` | Windows 通知 |
| `golang.org/x/sys`、`golang.org/x/exp` | 系统调用、扩展工具 |

**含义**：`CGO_ENABLED=0` + 全跨平台依赖 + 构建标签隔离平台代码，使得本项目天然具备 Windows/Linux/macOS 三平台编译能力。

---

## 2. 架构

### 2.1 分层架构图

```
┌─────────────────────────────────────────────────────────────────┐
│  客户端：Codex / Claude Code / Cherry Studio / 任意 OpenAI SDK    │
└───────────────┬─────────────────────────────────────────────────┘
                │ 127.0.0.1:7864（默认仅回环，无鉴权）
┌───────────────▼─────────────────────────────────────────────────┐
│ internal/api  ——  HTTP 网关层（net/http）                          │
│  ├─ /v1/chat/completions      OpenAI Chat（含 SSE 流式）          │
│  ├─ /v1/responses[/{id}]      OpenAI Responses（增/查/删）        │
│  ├─ /v1/messages              Anthropic Messages（含 count_tokens）│
│  ├─ /v1/models                模型列表                            │
│  ├─ /console…                 内嵌 Web 控制台（HTML/CSS/JS 内嵌）  │
│  ├─ /setup.sh /setup.ps1      Codex/Claude Code 一键接入脚本       │
│  ├─ /login/oauth-srdcloud-redirect + /oauth2callback  OAuth 回调  │
│  └─ 中间件：logging / recoverer / statusWriter / recordRequest    │
├─────────────────────────────────────────────────────────────────┤
│ internal/model ——  模型目录（发现 / 别名 / 解析 / 规范化）          │
├─────────────────────────────────────────────────────────────────┤
│ internal/store ——  SQLite 存储（modernc.org/sqlite）               │
│  ├─ responses（请求-响应留档，默认保留 168h）                       │
│  ├─ supported_models / model_aliases / request 历史 / model 用量  │
├─────────────────────────────────────────────────────────────────┤
│ internal/upstream ——  上游客户端 + 认证器                          │
│  ├─ Client.Chat            → 上游 completions（SSE）               │
│  ├─ Client.DiscoverModels  → 上游模型目录                          │
│  ├─ OAuthAuthenticator     → OAuth PKCE + 凭据刷新 + 本地导入      │
│  └─ environmentAuthenticator → 环境变量凭据                        │
├─────────────────────────────────────────────────────────────────┤
│ internal/config —— 配置（flags > env > yaml > 默认值）              │
├─────────────────────────────────────────────────────────────────┤
│ cmd/server —— 入口；tray_windows.go / notify_windows.go（平台标签）│
└───────────────┬─────────────────────────────────────────────────┘
                │ HTTPS（签名头 X-Cf-AppId / X-Cf-Nonce / Authorization）
┌───────────────▼─────────────────────────────────────────────────┐
│ 上游：https://www.srdcloud.cn                                     │
│  ├─ POST /api/acbackend/codechat/v1/completions      ← 对话上游   │
│  ├─ GET  /api/acbackend/modelmgr/v1/clients/codefree-o/versions/… │
│  ├─ GET  /api/acbackend/modelproviders/v1/providers  ← 模型发现   │
│  ├─ /oauth/authorize                                 ← OAuth 授权 │
│  ├─ /api/usercenterbackend/oauth/access_token        ← 换/刷 token │
│  └─ /api/usercenterbackend/user                      ← 用户信息   │
└─────────────────────────────────────────────────────────────────┘
```

### 2.2 源码文件布局（从符号表还原）

```
codefree2api/
├── cmd/server/
│   ├── main.go              # 入口：加载配置 → 打开存储 → 构建上游客户端 → 启动 HTTP → 托盘
│   ├── tray_windows.go      # Windows 系统托盘（构建标签隔离）
│   └── notify_windows.go    # Windows Toast 通知
└── internal/
    ├── api/
    │   ├── app.go           # App 结构、路由注册（routes）、中间件、健康检查
    │   ├── chat.go          # /v1/chat/completions（handleChat/streamChat/chatAggregator）
    │   ├── responses.go     # /v1/responses（handleResponsesCreate/Get/Delete）
    │   ├── responses_convert.go  # Responses ↔ Chat 协议转换
    │   ├── responses_stream.go   # responseStream：Responses SSE 事件机
    │   ├── anthropic.go     # /v1/messages（Anthropic↔OpenAI 双向转换 + anthropicMessageStream）
    │   ├── sse.go           # sseReader：上游 SSE 解析
    │   ├── console.go       # /console 静态资源与控制台 API（aliases/models/usage/history）
    │   ├── setup.go         # /setup.sh、/setup.ps1 生成（Codex/Claude Code 接入）
    │   └── errors.go        # 统一错误体（OpenAI/Anthropic 两种错误格式）
    ├── model/catalog.go     # Catalog：发现、提取、别名、canonical 解析
    ├── store/store.go       # Store：SQLite DAO（Put/Get/Chain/Cleanup/ModelUsage/…）
    ├── upstream/
    │   ├── auth.go          # OAuthAuthenticator：PKCE、exchangeCode、doRefresh、本地导入
    │   └── client.go        # Client：Acquire（令牌/并发闸）、Chat、DiscoverModels、setHeaders
    └── config/
        ├── config.go / file.go / load.go   # 四级配置合并
```

---

## 3. 设计要点

1. **协议适配器模式**：网关内部只保留一种"规范格式"（OpenAI Chat 消息），三套对外 API 均转换为该格式后走同一条上游链路：
   - Chat API：近似直通；
   - Responses API：`responses_convert.go` 做 Responses items ↔ Chat messages 的双向编解码；
   - Anthropic API：`anthropic*.go` 做内容块（text/tool_use/tool_result/image）↔ Chat 内容的逐块转换，流式侧由 `anthropicMessageStream` 把上游 chunk 重新编排为 `message_start / content_block_* / message_delta` 事件序列。
2. **认证器抽象**（`Authenticator` 接口 + `AuthenticatorForConfig` 工厂）：
   - `OAuthAuthenticator`：PKCE 网页授权 + refresh token 自动续期 + 本机 codefree-o 登录态导入；
   - `environmentAuthenticator`：环境变量直填（access_token/user_id/project_id）；
   - `EffectiveAuthMode`：auto/oauth/environment 三模式，auto 时优先本地导入、退回网页授权。
3. **凭据安全**：凭据（`cf_token`、`cf_refresh_token` 及各 `*_expires_in`）持久化为 `data/codefree-auth.json`，写入使用"临时文件 + 原子替换"（`writeOAuthCredential` 中的临时写/关闭流程）；从 codefree-o 导入时先解密其 AES-256-GCM 登录态（`decryptLocalRefreshToken`）再经 `exchangeLegacyAccessToken` 换取网关自己的凭据。
4. **并发与限流**：`Client.Acquire` 实现并发闸（`MAX_CONCURRENT`，默认 8）；`refreshFlight` 实现 token 刷新的单飞（singleflight），避免并发请求重复刷新。
5. **可观测性**：`statusWriter` 包装 ResponseWriter 捕获状态码；`logging`/`recordRequest` 中间件把每次请求写入 SQLite（`RecordRequest`）与结构化日志（JSON、lumberjack 每日滚动）；日志与健康检查**不输出任何 token 或提示词内容**（README 明示，符号 `maskUserID` 印证脱敏设计）。
6. **数据留档**：每次响应经 `saveResponse` 存入 SQLite，支持按 ID 回查/删除（`/v1/responses/{id}` GET/DELETE），保留期 `response_retention: 168h`，`Store.Cleanup` 定期清理；`Store.Chain` 支持 Responses API 的会话链。
7. **配置四级优先**：命令行参数 > 环境变量（`LISTEN_ADDR`、`CODEFREE_AUTH_MODE`、`SQLITE_PATH`、`LOG_FILE`、`CODEFREE_CONFIG_FILE`…）> `config.yaml`（稀疏合并）> 默认值；`Validate` 强制回环地址默认与非 https 上游限制（`SRDCLOUD_BASE_URL must use https://`，回环测试例外）。
8. **零依赖交付**：内嵌 Web 控制台（HTML/CSS/JS/图标全部编译进二进制，`serveConsoleAsset` 直接从内存输出），内嵌 setup 脚本模板（按请求 Host 动态生成 `http://<host>/setup.sh|ps1`，`scriptOrigin` + `validSetupHost` 校验防注入）。

---

## 4. 实现关键流程

### 4.1 OAuth 授权流程（`upstream/auth.go`）

```
StartAuthorization
  ├─ 生成 PKCE code_verifier / code_challenge
  ├─ state = base64url(http://127.0.0.1:<port>/oauth2callback?from=codefree-o&randomCode=<hex>)
  ├─ pendingAuthorization 暂存状态（HasPendingState）
  └─ 302 → https://www.srdcloud.cn/login/oauth/authorize
            ?client_id=…&redirect_uri=https://www.srdcloud.cn/login/oauth-srdcloud-redirect
            &response_type=code&state=<上面那串>&code_challenge_method=S256…
       ↓ 上游页面按 redirect_uri 回到自己的 /login/oauth-srdcloud-redirect
       ↓ 再按 state 里编码的地址跳到本机
handleCodeFreeCallback（/oauth2callback ← 旧地址 /login/oauth-srdcloud-redirect）
  ├─ 校验 state（"CodeFree OAuth state mismatch" 防 CSRF）
  ├─ exchangeCode：POST /api/usercenterbackend/oauth/access_token（grant=authorization_code + code_verifier）
  ├─ 获取 cf_token / cf_refresh_token / *_expires_in
  └─ saveCredential → data/codefree-auth.json（临时文件原子写 + 0600）
handleCodeFreeDone / DoneJS → 浏览器显示 oauth-done 页面并回调控制台
```

### 4.2 本地授权导入（auto 模式默认路径）

```
ImportLocalAuthorization
  ├─ 定位本机 codefree-o 登录态（defaultLocalAuthFile，~/.codefree-o/…/codefree.json）
  ├─ decodeLocalAuthState + decryptLocalRefreshToken（AES-256-GCM 解密 refresh token）
  ├─ exchangeLegacyAccessToken：用 refresh token 换取网关凭据
  └─ saveImportedCredential → 写入 auth 文件，控制台状态变"已授权"
```

### 4.3 令牌自动刷新（单飞）

```
Client.Acquire（每次上游请求前）
  └─ OAuthAuthenticator.Apply
       ├─ accessToken：有效期内直接返回 cf_token
       └─ 过期/将过期 → refreshFlight（singleflight 合并并发刷新）
            └─ doRefresh：grant=refresh_token → 更新凭据 → saveCredentialLocked
```

### 4.4 对话请求主链路（以 Anthropic `/v1/messages` 为例，最完整路径）

```
客户端 POST /v1/messages
  → handleAnthropicMessages
     ├─ decodeObjectBody 校验 Anthropic 请求体
     ├─ prepareAnthropicRequest：resolveResponseModel（别名→canonical 模型 ID）
     ├─ anthropicMessagesToChat：system/messages/tools/tool_choice 逐块转换为 OpenAI Chat
     ├─ upstream.Client.Acquire → Apply（取有效 token）
     ├─ setHeaders：Authorization Bearer + X-Cf-AppId + X-Cf-Nonce + 签名（codeFreeSignature）
     ├─ POST /api/acbackend/codechat/v1/completions（stream=true）
     ├─ sseReader.Next 逐事件读取上游 SSE
     ├─ 非流式：chatAggregator 聚合为完整响应 → buildAnthropicResponse
     └─ 流式：anthropicMessageStream
          ├─ start  → message_start + content_block_start
          ├─ add    → content_block_delta（text / reasoning_text / tool_input_json_delta）
          ├─ finish → content_block_stop + message_delta(stop_reason, usage) + message_stop
          └─ error  → anthropic 格式错误事件（anthropicErrorType 映射）
  → recordRequest：SQLite 记录请求元数据与用量（tokens 计入 ModelUsage）
  → saveResponse（可选留档）
```

`/v1/chat/completions` 与 `/v1/responses` 走同一上游链路，仅转换层不同：Responses 侧由 `responseStream` 生成 `response.created / response.output_text.delta / response.completed` 等事件，并支持 `previous_response_id`（`Store.Chain`）。

### 4.5 模型目录发现与同步

```
Catalog.Refresh
  ├─ DiscoverModels：
  │    ├─ GET /api/acbackend/modelmgr/v1/clients/codefree-o/versions/{client_version}
  │    └─ GET /api/acbackend/modelproviders/v1/providers
  ├─ extractRawModels / extractDiscoveredModels（解析 + merge model catalog responses）
  ├─ SetSupportedModels → SQLite（INSERT INTO supported_models(model_id, model_json)，含 '__all__' 汇总行）
  └─ 控制台"同步模型"按钮 → /console/api/models/refresh
内置已知模型（字符串证据）：GLM-5.2、GLM-5.3、gpt-5.6-terra、gpt-5.6-sol、gpt-5.6-luna 等
别名：/console/api/aliases（GET/PUT），Store.SaveModelAliases 持久化
```

### 4.6 一键接入 Codex / Claude Code（`api/setup.go`）

控制台"接入工具"页请求 `/setup.ps1`（Windows）或 `/setup.sh`（macOS/Linux），脚本按当前请求 Host 动态生成（`scriptOrigin`，仅信任合法 Host，`validSetupHost`），内容为：

- 验证 `/v1/models` 可用（失败给出 API key/授权排障提示）；
- Claude Code：导出 `ANTHROPIC_BASE_URL=http://<host>/v1`、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_MODEL`、`CLAUDE_CODE_MAX_CONTEXT_TOKENS` 等（`unset ANTHROPIC_API_KEY`）；
- Codex：写 `~/.codex/config.toml` 的 `experimental_bearer_token`、`model_catalog_json`（`codefree2api-models.json`，从 `/v1/models` 拉取生成）；
- 顺带更新 `~/.omo/agent/models.json`（OmO 客户端）。

### 4.7 启动流程（`cmd/server/main.go`）

```
Load 配置（flags>env>yaml>默认）→ Validate → Store.Open(SQLite, Ping) →
model.NewCatalog（加载 supported_models/aliases）→ upstream.New（AuthenticatorForConfig）→
api.New + routes → http.ListenAndServe(LISTEN_ADDR) →
Windows：systray 托盘（状态/打开控制台/打开日志/退出）；日志仅写文件（GUI 模式 stderr 不可用）
```

---

## 5. macOS 版可行性评估

**结论：二进制不可直接转换（AOT 的 PE → Mach-O 无翻译途径），但源码级移植成本接近零。**

| 条件 | 现状 |
|---|---|
| 纯 Go、`CGO_ENABLED=0` | ✅ 全部依赖跨平台 |
| 平台代码已用构建标签隔离 | ✅ `tray_windows.go` / `notify_windows.go` |
| SQLite 驱动 | ✅ modernc.org/sqlite 纯 Go，无 CGO |
| 托盘 | ⚠️ getlantern/systray macOS 后端走 Cocoa，需在 Mac 上 `CGO_ENABLED=1` + Xcode；无托盘的 CLI 版可直接交叉编译 |

**推荐路径**：
1. **取得源码后交叉编译**（任意机器）：
   ```bash
   GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o codefree2api-server ./cmd/server
   ```
   即得 `codefree2api-darwin-arm64`（CLI 服务形态，行为与 Windows 版除托盘外一致）。
2. **需要 mac 托盘**：在 Mac 上 `CGO_ENABLED=1 go build`（需 Xcode clang），补 `tray_darwin.go`（systray 已支持 macOS）。
3. **自研复刻**：本文第 2–4 章已给出完整协议细节（上游端点、OAuth 流程、三套 API 转换规则），足以用 Go 重写一个等价网关。

**已知局限**（本次分析的证据边界）：
- ~~签名算法 `codeFreeSignature` 的具体计算细节未还原~~ **→ 已闭合（2026-12-09 补充）**：经 codefree-o CLI（npm `@srdcloud/codefree-o` 1.12.0，Bun 1.3.9 单文件可执行、明文 JS）交叉验证，签名 = `HMAC-SHA256(key=base64decode(signingSecret), "METHOD\nappId\nts\nnonce")` → base64，头 `X-Cf-AppId/X-Cf-Timestamp/X-Cf-Nonce/X-Cf-Signature`；client_id 常量 `2542334461226y3rzqmr` 在原版 .rdata 与 auth 文件中一致。详见《macOS 版设计文档》§5.4/§17；
- 未反汇编函数体（本机无 Ghidra/IDA 提供方），其余结论来自 Go 构建元数据、完整符号表与内嵌字符串 + live 网关实测（`/v1/messages`、`/v1/responses`、`/v1/models` 已实测通过），属"observed"级证据；
- 内嵌 Web 控制台与 setup 脚本中的中文因 PE 资源里的 UTF-8 截断显示为 `?`，不影响对功能的判断；
- 模型目录为运行时从上游拉取，内置列表仅为兜底。

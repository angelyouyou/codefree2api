# 文档审计记录（可落地性 / 完整性 / 一致性）

> **体系定位**：L5 历史快照 · 读者：维护者（回看审计结论） · 索引：[docs/README.md](../README.md)

> 审计对象：`docs/analysis/`、`docs/requirements/`、`docs/design/`（含《设计文档》v2.0、《需求追踪矩阵》v1.2、《工程目录规划》v1.1）及根 `README.md`
> 审计日期：2026-12-09（首轮；后续批次追加至 2026-12-15）
> 审计方式：自动化结构校验（章节引用、编号全集、区间展开、双向追溯）+ 人工逐章可实施性评审
> 结论：**可进入 M0 编码**。发现 14 处不一致已当场修复；6 项内容缺口不阻塞开工，已指定闭合里程碑。
>
> ⚠️ **时效声明（v1.33 补）**：本文是**历史审计记录**（逐批追加，日期见各节）。其中的断言数、
> 脚本名与路径反映的是**当时**的状态；当前有效状态以 [需求追踪矩阵](../requirements/rtm-ir-sr-ar.md)
> 与《设计文档》为准。`check-layout.py` 不扫本文的路径字样，正是因为它要保留历史原文。

---

## 1. 审计方法

| # | 检查项 | 手段 | 判定标准 |
|---|---|---|---|
| M1 | 章节交叉引用有效性 | 正则提取全文 `§x.y`，与标题编号集合比对 | 无悬空引用 |
| M2 | 编号规范与唯一性 | 正则抽取 IR/SR/AR/TC/任务全集 | 零填充、前缀绑定、无重复无跳号 |
| M3 | 区间写法可机读 | 展开 `01~06`、`01,02,04` 简写后求差集 | 引用集 = 定义集 |
| M4 | 四向追溯闭合 | IR→SR→AR→任务→TC 双向差集 | 无孤儿、无缺挂 |
| M5 | 数量声明一致性 | 比对表头声明数与实际行数 | 完全相等 |
| M6 | 路径/符号时效性 | 扫描旧目录名、旧文件名、旧章节号 | 与实际工作区一致 |
| M7 | 可实施性 | 逐章确认"能否直接写出代码"：有无字段级规格、DDL、接口签名、状态机 | 有硬规格，非描述性语言 |

---

## 2. 已修复问题（14 项）

| # | 级别 | 位置 | 问题 | 修复 |
|---|---|---|---|---|
| 1 | P0 | RTM §2/§3/§6 | 声明 44 SR / 45 AR，实际唯一编号 **43 / 43** | 全部改为 43，并在 v1.3 修订说明中记录 |
| 2 | P0 | RTM §6 / README | 声明 **94 条 TC**，实际 = 《设计文档》87 + §15.12 新增 29 = **116** | 改为 116；README 同步 |
| 3 | P0 | RTM §4 | `T-M5-01,02` 简写，导致 T-M5-02 无独立编号、任务统计漏 1 | 展开为 `T-M5-01, T-M5-02`；任务总数校正为 **30** |
| 4 | P0 | RTM §4/附录A | `TC-ANT-01,02,04,10`、`TC-MDL-01,02,05` 等省略前缀简写，无法机器校验 | 24 行全部展开为完整编号（`TC-XXX-01, TC-XXX-02, …`） |
| 5 | P0 | RTM ↔ 设计文档 | 6 条用例（TC-ANT-03、TC-ANT-06、TC-AUTH-12、TC-CHAT-07、TC-CHAT-08、TC-SEC-03）在《设计文档》有定义但无 SR 承接 → 孤立用例 | 分别挂到 SR-003-01、SR-003-01、SR-005-01、SR-001-01、SR-016-01、SR-015-01 |
| 6 | P0 | 设计文档 §15 | 15 章只定义 87 条用例，平台集成/构建/迁移/鉴权类用例仅存在于矩阵，"文档不自包含" | 新增 **§15.12**（29 条，含预期结果），使设计文档自包含；RTM §5 降级为追溯索引，消除双份定义漂移 |
| 7 | P1 | 设计文档 §4.2 vs §4.3 | §4.3 引入 `--data-dir`/`CODEFREE2API_DATA_DIR`，§4.2 字段清单却没有该行；且 auth/db/log 默认值仍写 `./data/`，与三级探测矛盾 | 补 `data_dir` 行；三个路径默认值统一为 `<data_dir>/…` |
| 8 | P1 | 设计文档 §14.7 vs §4.3 | 部署视图把文件放在 `data/`、`logs/` 子目录，与 §4.3"用户目录即数据根、文件平铺"矛盾，且只画 macOS | 重写为双平台部署视图，目录结构对齐 §4.3，并注明"不再有 data//logs/ 子层" |
| 9 | P1 | 设计文档 §13 | 风险表首行仍写"签名算法未还原"，而 §5.4 已闭合 | 重写为 R-01~R-11 风险台账，补 7 条双平台风险（未签名 exe 误报、Gatekeeper、CGO 构建机、systray、路径/编码、命名互斥体作用域等），每条带**状态**列 |
| 10 | P1 | 设计文档 §14.2 | 分层表缺 `internal/platform` 与 `internal/desktop` 两层；未规定"核心包禁止依赖平台层" | 补两行，新增**平台无关硬约束**段，与 CI `platform-isolation` 作业对齐 |
| 11 | P1 | 设计文档 §14.3 | 接口清单无平台层签名，§14.2 却要求"接口注入" | 补 `DataDir / SetPrivateFile / Singleton / SetAutostart / Notifier / OpenBrowser / Desktop` 七组 Go 签名 |
| 12 | P2 | 设计文档 §14.1/§8.1/§16.x | 残留 `tray_darwin.go`、`web/console/` 等旧路径（5 处） | 统一为 `desktop_*.go`、`src/web/console/` |
| 13 | P2 | RTM 附录 A / §5 | A-42 引用不存在的 `§18`；§5 标题写"补入第 15 章"却与 15 章重复定义 | A-42 改为 `§9.1/§9.4`；§5 改为"索引"，定义权威指向 §15.12 |
| 14 | P2 | 设计文档 §12 / 目录规划 / Makefile | 里程碑无任务编号（与 RTM 的 T-* 无法对照）；`go.work` 已建但目录规划未列；`make lint` 只有 vet+gofmt，文档却写 vet+staticcheck | §12 重写为"阶段 × 任务编号"表（T-M0-01…T-M5-03）；目录树补 `go.work`；Makefile lint 增加 staticcheck（未安装则跳过）与 gofmt 失败即退 |

---

## 3. 复核结果（修复后）

| 检查 | 结果 |
|---|---|
| 章节交叉引用 | 《设计文档》全文 21 个 `§x.y` 引用**全部命中** ✅ |
| IR / SR / AR / 任务 / TC | 19 / 43 / 43 / 30 / **119** ✅（v1.4 新增 TC-CHAT-10/11/12） |
| IR→SR | 19 条 IR 均有 ≥1 SR ✅ |
| SR→AR→任务 | 43 SR 全部进主矩阵；43 AR 全部进主矩阵；30 个任务均有承载行 ✅ |
| TC↔SR 双向 | 定义 **119** = 引用 **119**；**零孤儿、零悬空** ✅（v1.4 复核） |
| 数量声明 | 表头、§6 审计、README、§15.12 汇总四处一致 ✅ |
| 路径时效性 | 无 `tray_*.go`、无裸 `web/console/`、无 `§18` ✅ |
| make 目标 | 文档引用的 9 个目标（build/build-all/universal/app/win-package/test/e2e/compat/lint）在 Makefile 中全部存在 ✅ |

---

## 4. 原缺口 G1~G7 的确定结论（2026-12-09 二次复核，全部闭合）

> 复核方式：原版 Go 二进制字符串/字面量静态提取 + codefree-o CLI 明文 JS 载荷提取 + 运行中网关 14 组探针 + 上游端点探针 + 基线资产导出。**结论均带证据，不再是"待办"。**

| # | 原缺口 | 结论 | 证据 | 落地影响 |
|---|---|---|---|---|
| G1 | 上游请求体字段级规格缺失 | **已闭合**：请求体为 OpenAI Chat 兼容格式且**宽松解析**，14 个字段（含未知字段）实测全部 200 | 经运行中网关逐字段探针：`temperature/top_p/max_tokens/stop/seed/presence_penalty/frequency_penalty/response_format/tools/reasoning_effort/n/logprobs/stream_options` + 未知字段 `codefree_probe_field` 均 **200** | 实现策略定为**透传优先、不裁剪**，写入 §5.1.1；"少传字段被 4xx"风险消除 |
| G2 | `subService` 取值未定 | **已闭合**：`subService = codefree_o_chat` | ① 原版 Go 二进制中 `codefree_o_chat` 出现 **1 次**，另三个候选（`codefree_o_sandbox_chat`/`cfs_desktop_chat`/`codefree_o_desktop_chat`）**0 次**；② CLI 明文 JS 默认作用域 `{app:"codefree-o",service:"codefree-o",subService:"codefree_o_chat"}` 一致 | §5.2 H-09 定稿；R-02 关闭 |
| G2b | `clientType` 取值未定 | **已闭合**：**非必需，默认省略** | CLI `_L` 构造上游请求头时不发送 `clientType`，直连上游仍正常 | §5.2 H-10；避免发送未经证实的值 |
| G2c | 模型目录端点末段不确定 | **已确定**：主端点改用 `modelproviders/v1/providers`，`modelmgr/...` 降为次选 | 上游探针：`/modelproviders/v1/providers` 返回 **406 鉴权失败**（路由存在）；`/modelmgr/.../versions` 返回 **501 接口未定义**（证明末段必填，但末段字面量在 Go 字符串表中被相邻字面量截断，无法静态读全） | §5.1 E-02/E-03 + R-02b；`/v1/models` 不再依赖不确定路径 |
| G3 | `setup.sh`/`setup.ps1` 无脚本全文 | **已闭合**：两个脚本的**真实全文**已从运行中的网关导出存档 | `GET /setup.sh` → 23.8 KB；`GET /setup.ps1` → 28 KB；落盘 `docs/assets/baseline/` | 不再是"复刻"，而是"以存档为基线逐动作重写"，M3 风险大幅下降 |
| G4 | 控制台七视图无视觉基线 | **已闭合（更优方案）**：直接存档原版**真实前端资产**，代替截图 | `GET /console/{index.html,app.js,app.css,favicon.svg}` → 24 KB + 62.2 KB + 27.9 KB + 0.3 KB，落盘 `docs/assets/baseline/` | 可实现 1:1 结构对齐；视觉验收可用同资产 diff |
| G5 | 未对 macOS 原版做静态逆向 | **缺口不成立**：原版**仅发布 Windows**，不存在 macOS 原版二进制 | 原版发布目录仅含 `codefree2api-server.exe`、`README-Windows.txt`、`tray_icon.ico`，无 `.app`/`.dmg`/darwin 制品 | 无需"逆向 macOS 版"；macOS 侧是**新增移植**，由 TC-DIFF-05 双平台对拍保证一致性 |
| G7 | §17 证据链只覆盖 Windows 版 | **同 G5**：证据链覆盖"协议（服务端同源）"，与客户端 OS 无关 | 上游为 `www.srdcloud.cn` 服务端，协议与客户端平台无关；CLI 载体跨平台通用（Bun 明文 JS） | §17 结论对 macOS 同样有效，无需补证 |
| G6 | 许可证未定 | **已确定（可逆）**：默认**不添加 LICENSE = 保留所有权利**，仅自用/内部使用 | ① 本项目是对第三方服务的互操作实现，公开发布可能触及上游服务条款；② 不声明许可即不授予他人分发权，法律上最保守；③ 若后续开源，推荐 **MIT**（与 Go 生态一致、义务最轻），需项目负责人书面确认后补 `LICENSE` | README 与目录树已注明"未定（默认保留所有权利）"；开源决策留待明确授权 |

### 4.1 v1.4 复核带出的连带修订（本次同步完成）

| # | 位置 | 修订 | 原因 |
|---|---|---|---|
| 1 | 《设计文档》§5.1 | 端点表加"证据"列，新增 E-01~E-06 编号；`modelmgr` 末段不确定 → 主端点改 `providers` | G1/G2c 闭合 |
| 2 | 《设计文档》§5.2 | 头表重写为 H-01~H-16，逐条"必发/可选/取值/证据"；`subService=codefree_o_chat`、`clientType` 改可选 | G2/G2b 闭合 |
| 3 | 《设计文档》§5.1.1（新增） | 请求体 14 组字段接受矩阵 + 响应完整样例 + 非标准点 N-01~N-07 | G1 闭合 |
| 4 | 《设计文档》§13 | R-02 关闭；新增 R-02b（模型目录末段待联调） | 风险台账同步 |
| 5 | 《设计文档》§15.4 | 新增 TC-CHAT-10/11/12（非标准流语义），用例总数 116 → 119 | 让 N-01/N-04/N-05 可验收 |
| 6 | 《设计文档》§17 行 5、§15.12 前置说明 | 去掉"mitmproxy 复核残余候选头"表述，改为"仅做双平台行为对拍" | 避免留"待办"口气 |
| 7 | RTM | 版本 v1.3 → v1.4；SR-001-01 增挂 3 条 TC；总数 116 → 119；覆盖审计更新 | 追溯闭合 |
| 8 | 本次事故修复 | 批量写入脚本误用字符级 `Replace`，把全文的竖线字符替换成空格；已按"列位置反演"算法从备份重建 374 行表格，并机器校验**全部表格列数一致** | 防止表格渲染失效 |
**结论：原 7 项缺口全部有确定结论，其中 6 项以证据闭合、1 项（G6）以"默认保守 + 可逆"决策闭合。文档层面已无"待定/待复核/候选"字样残留于协议规格。**
---

## 5. 可实施性评分（逐章）

| 章节 | 规格硬度 | 说明 |
|---|---|---|
| §5 上游协议 | ★★★★★ | 端点（含存在性实测）、头全集（含必发/可选判定）、签名算法、请求体字段接受矩阵、响应与流式非标准点 N-01~N-07 全部定稿 |
| §6 对外 API | ★★★★★ | 路由表 + 三套协议转换规则 + 错误体双格式，可直接编码 |
| §10 存储 | ★★★★★ | 四张表 DDL + 索引 + 聚合语义齐备 |
| §14 架构分层 | ★★★★☆ | 分层表、依赖规则、核心接口签名、时序图、并发模型、错误映射齐备（本次已补平台层） |
| §15 测试 | ★★★★★ | **119** 条用例均含预期结果，可直接转测试代码（含上游非标准流语义 TC-CHAT-10/11/12） |
| §16 前端 | ★★★★★ | 除原有规格外，原版真实前端资产（114 KB）已存档，可结构级 1:1 对齐（G4 闭合） |
| §8 接入器 | ★★★★★ | 两平台脚本真实全文已存档为基线（G3 闭合），按动作集重写即可 |
| §9 桌面集成 | ★★★★☆ | 两平台菜单项、生命周期、bundle/zip、自启接口齐备；签名/公证为发布期决策（R-06/R-07，已入风险台账） |
| §11 构建 | ★★★★★ | Makefile 与制品矩阵一一对应，CGO 边界明确 |
| §12 里程碑 | ★★★★★ | 阶段 × 任务编号 × 产出，与 RTM 对齐（本次修复） |

**总体**：G1~G7 全部闭合后，**M0~M5 全阶段均无文档级阻塞**。唯一开放项是发布期的代码签名/公证（R-06/R-07），属工程决策而非文档缺口。

---

## 6. 前端落地复核（v2.2 / RTM v1.5，2026-12-09）

§16 规格已按"结构等价、代码自有"落为 5 个文件，并按 §16.8 三层对齐法自验。本节的结论来自**可复跑的执行结果**，不是阅读推断。

| # | 复核项 | 方法 | 结果 |
|---|---|---|---|
| 1 | JS 语法与可加载性 | `node --check app.js` + jsdom 注入真实 `index.html` | ✅ 通过，boot 全程零 `console.error` |
| 2 | 结构对齐（§16.8 层 1） | HTML id 唯一性 + JS 引用 id 是否都存在 | ✅ 127 个 id 无重复；JS 引用 98 个，缺失 0 |
| 3 | 样式覆盖（§16.8 层 3） | HTML 用到的 class 是否都有 CSS 规则 | ✅ 77 个 class 全部有定义；CSS 花括号 166/166 平衡 |
| 4 | 行为对齐（§16.8 层 2） | `tests/console/smoke.mjs`：概览/路由/模型/授权/主题/工具/Chat/Responses/历史/别名/健壮性；`tests/ui/auth-flow.mjs`：登录/退出/粘贴完成 | ✅ **44/44 + 23/23 通过** |
| 5 | 上游怪癖落实（§5.1.1） | 桩数据按 N-01/N-02/N-04/N-05 构造后断言 | ✅ 只消费 `reasoning_content`；空 `finish_reason` 不提前结束；usage 独立分片与 `[DONE]` 正确处理 |
| 6 | Markdown 安全（§16.6） | 注入 `<img onerror>`/`<script>`、行内代码含 `<b>` | ✅ 全量转义；占位符无泄漏；代码块/表格/列表/引用渲染正确 |
| 7 | SSE 分帧（§16.4） | 跨 chunk 切断、CRLF、注释行、多行 `data`、缺尾随空行 | ✅ 5 类边界全部正确 |
| 8 | 文档一致性 | 表格列数（全 docs）、TC 定义 119 / RTM 引用 119、双向孤儿 | ✅ 0 处列数不一致；0 孤儿（3 处 `TC-XXX-*` 为示例字面量） |

**复核中发现并已修复的实现缺陷（4 项，均属"会真出错"类）**：

| # | 缺陷 | 后果 | 修复 |
|---|---|---|---|
| 1 | Markdown 段落未先转义 | 模型输出里的 `<script>`/`<img onerror>` 直接进 DOM → 存储型 XSS | `renderInline` 改为先 `escapeHTML` 再解析 |
| 2 | 行内代码占位符从未回填 | 页面出现 `\uE000I…` 乱码，且代码内 `<` 被当标签 | 渲染末尾统一 `PH_I → <code>` 回填，再回填代码块 |
| 3 | 表格分隔行要求 ≥3 个 `-` | 常见 `\|:--:\|` 表格退化为段落 | 放宽为 `-+`（与 CommonMark 一致） |
| 4 | `[hidden]` 被 `.card-pad{display:flex}` 覆盖 | 图片预览卡、加载更多按钮"隐藏"后仍显示 | 全局 `[hidden]{display:none !important}` |

另修：`#chatTools` 与工具结果 `<pre>` 的 id 冲突（后者改 `chatToolsOutput`）；初始加载未回写 `#overview`；`switchView` 冗余参数。

**未闭合项（如实记录，不虚报）**：TC-UI-03~06 依赖 `/setup.sh`/`setup.ps1` 的服务端生成（`internal/api` + 基线脚本参数化），前端只提供命令模板与展示位；TC-UI-08 的 Safari/Edge 实机验证需浏览器环境，jsdom 不能替代。

---

## 7. 首批 Go 代码落地复核（v2.3 / RTM v1.6，2026-12-09）

本节复核对象是 `src/internal/config`、`src/internal/platform`、`src/web/console/embed_test.go` 与构建脚本；结论同样来自**实际执行**。

### 7.1 执行结果

| # | 复核项 | 命令 | 结果 |
|---|---|---|---|
| 1 | 编译 | `go build ./src/...` | ✅ exit 0 |
| 2 | 静态检查 | `go vet ./src/...` | ✅ exit 0，无告警 |
| 3 | 单元测试 | `go test ./src/... -v -cover` | ✅ **33/33 通过**（config 25、platform 4、console 4）；config 覆盖率 **84.9%**，platform 62.5% |
| 4 | 五平台交叉编译 | `CGO_ENABLED=0 GOOS/GOARCH` × {windows/amd64, windows/arm64, darwin/arm64, darwin/amd64, linux/amd64} | ✅ 全部 exit 0（证明 4 个 `datadir_*.go` 构建标签互斥且完整） |
| 5 | 分层边界（§14.2） | `go list -deps ./src/internal/config \| grep internal/platform` | ✅ 无输出（CI 同款命令） |
| 6 | 控制台资产守卫 | `go test ./src/web/console/` | ✅ 4 用例：清单齐全、可读非空、路径穿越被拒、关键标记存在（缺资产/被截断即红） |
| 7 | 编码守卫 | `scripts/gates/check-encoding.ps1`（PS 5.1）与 `.sh`（bash 5.3） | ✅ 双向验证：正向通过；BOM 的 `.json`、CRLF 的 `.go`/`.sh` 均被拦下；带 BOM 的 `.ps1` 正确放行 |

### 7.2 本轮发现并修复的真实缺陷（8 项）

| # | 缺陷 | 后果 | 修复 |
|---|---|---|---|
| 1 | `internal/config` 直接 `import internal/platform` | 违反 §14.2 核心包边界，CI `platform-isolation` job 必红；也让 config 无法在非目标平台纯逻辑测试 | 改为 `Options.DataDirFunc`/`EnsureDirFunc` 注入，包内 `fallbackDataDir()`（仅 `os.UserConfigDir`）兜底 |
| 2 | `go.work` 带 UTF-8 BOM | `go` 报 `unexpected input character '\ufeff'`，整个工作区无法 build/vet | 去 BOM（字节级，不转码） |
| 3 | `Makefile` 带 BOM | GNU make 报 missing separator，`make build-all` 全废 | 去 BOM |
| 4 | `.github/workflows/ci.yml` 带 BOM | GitHub Actions 解析失败，CI 直接不触发 | 去 BOM |
| 5 | `tests/go.mod`、`tests/console/package.json` 带 BOM | 子模块/Node 包解析失败 | 去 BOM |
| 6 | `scripts/dev/dev.sh` 为 CRLF | macOS/Linux 上 `bash scripts/dev/dev.sh` 报 `bad interpreter: ...\r`，开发热启动不可用 | 转 LF |
| 7 | 4 篇 ADR + `workspace-layout.md` + `README.md` 带 BOM | 部分渲染器/diff 工具显示异常，且与后续"禁止 BOM"约定自相矛盾 | 去 BOM（6 个文件） |
| 8 | CI 自身不可执行：`go build ./cmd/server`、`go list ./internal/api` 引用尚不存在的包/目录 | M0 阶段 CI 必红，红灯变成噪声，真问题被淹没 | 加"目录不存在则跳过并说明"分支；`platform-isolation` 改为只检查 `go list ./internal/...` 已存在的包 |

### 7.3 未闭合项（如实记录）

- `internal/config` 的 `Load()`（无注入入口）依赖 `os.UserConfigDir()`：Windows/macOS 与 `platform.DataDir` 结果一致，Linux 上 `platform` 用 `$XDG_DATA_HOME`/`~/.local/share` 而 `os.UserConfigDir` 用 `~/.config` —— 生产装配由 `cmd/server` 注入，故不影响交付，但**单独调用 `Load()` 时 Linux 路径语义不同**，已在 §4.5 注明。
- 平台包的 4 个 `datadir_*.go` 仅 Windows 实现被本机执行覆盖（62.5%），macOS/Linux 分支只验证了**可编译**，未在真机执行；`TC-MAC-*` 仍需 macOS 实机（沿用 §11.3 验收清单）。
- `scripts/gates/check-encoding.sh` 在 CI 三 runner 上运行，但本机只用 Git bash 5.3（Cygwin）验证过；macOS 自带的 bash 3.2 兼容性已通过避免 `unset arr[-1]` 等 4.2+ 语法处理，未在 3.2 上实测。

---

## 8. 代码注释审计（v2.3+ / RTM v1.7，2026-12-09）

独立成文：《代码注释审计》`docs/design/code-comment-audit.md`（含规则定义、逐文件指标、逐流程核对与局限）。

| # | 复核项 | 方法 | 结果 |
|---|---|---|---|
| 1 | 注释规范守卫 | `go test ./src/internal/docaudit/ -run TestCommentRules` | ✅ 27 个 Go 文件 0 违规（首轮 36 处已修；第二批 12 个新文件一次性通过） |
| 2 | 守卫有效性（反证） | `TestGuardDetectsViolations`：合成源码必须报 4 处、补齐后归零 | ✅ 通过（防止"永远通过"的假绿） |
| 3 | 文件头覆盖 | R1 规则强制 | ✅ 15/15 |
| 4 | 导出符号/字段覆盖 | R2 规则强制 | ✅ 100%（`Config` 17 字段逐字段说明） |
| 5 | 关键流程注释 | 人工核对 8 条流程（七步流水线、稀疏合并、显式覆盖、数据目录定序、幂等校验、平台探测、资产内嵌…） | ✅ 与实现一致，无注释过期 |
| 6 | 接入 CI / 本地 | `ci.yml` 静态检查步骤 + `make lint` | ✅ 两处都执行同一命令 |

**本轮顺带发现并修复**：`flags.go`、`config_test.go` 未通过 `gofmt -l`（CI 静态检查必红的纯格式问题），已 `gofmt -w` 全仓。

**未覆盖（如实记录）**：注释"内容是否讲清 why"无法自动判定，只能人工抽查；前端 `app.js`（1,329 行）注释未纳入本轮，排入 M1 单列一轮；未引入 `golangci-lint`/`revive`（离线环境不可安装，且规则与自研守卫不完全一致）。

---

## 9. 第二批落地复核（`cmd/server` + `internal/api`，2026-12-09）

| # | 复核项 | 方法 | 结果 |
|---|---|---|---|
| 1 | 新增 8 个 Go 文件是否满足 R1~R4 | `go test ./src/internal/docaudit/` | ✅ 21 个文件 0 违规（新增文件一律带文件头与函数文档） |
| 2 | `/healthz` 契约是否与 §6.2 一致 | `internal/api` 13 用例 + 真实二进制 curl | ✅ 十项字段齐全；`gateway_auth_required` 无鉴权时**缺席**；未就绪 503 `degraded` |
| 3 | 零敏感 | 断言响应体不含 token 原文、用户 ID 脱敏 | ✅ 通过（`TestHealthFieldSetAndNoToken`） |
| 4 | 控制台资源可服务 | 真实二进制取四资产，比对字节数 | ✅ 22,144 / 17,516 / 50,522 / 393 B 与源文件一致 |
| 5 | 静态资源安全头 | curl -D 实测 | ✅ `no-store`、`nosniff`、`CORP: same-origin`、正确 MIME |
| 6 | 优雅关闭 | 进程内 `TestRunLifecycle`（可控信号源替身） | ✅ 退出码 0、端口释放、输出"已停止。" |
| 7 | 端口冲突提示 | `TestRunReportsPortInUse`（Windows 真实 WSAEADDRINUSE）+ `TestListenerPID_FindsSelf` 等 5 例 | ✅ 打印端口 + "端口已被占用" + 换端口建议 + **占用者 PID**（`iphlpapi` 查表，Unix 走 `lsof`） |
| 8 | 帮助文本与实际参数一致 | `TestUsageCoversAllFlagsAndEnv` | ✅ 修掉了 2 处漂移（漏 `-log-file`/`-api-key`；环境变量名写错） |

**新增发现的真实缺陷（本轮）**：

| # | 缺陷 | 后果 | 修复 |
|---|---|---|---|
| 1 | 手写 `-h` 漏 `-log-file`、`-api-key`，且环境变量名统一写成 `CODEFREE2API_*`（实际 `LISTEN_ADDR`/`MAX_CONCURRENT` 等无前缀） | 用户按帮助配置会失败，且误以为参数不存在 | 帮助改为 `config.WriteUsage()`/`config.EnvSummary()` 生成 + 回归用例 |
| 2 | `syscall.EADDRINUSE` 在 Windows 上与 WSA 错误码不等价 | 端口占用时不给提示，用户只看到英文 errno | 拆 `addrinuse_{windows,unix}.go`，Windows 用 10048；用例实测 |
| 3 | 首版 `lifecycle_test.go` 草稿里为"占住 import"写了 `var _ = fmt.Sprintf`、`var _ = unsafe.Pointer(nil)` 这类占位 | 典型的形式主义死代码，后来者会以为有用 | 删除占位与多余 import；只保留有实际作用的 `var _ io.Writer = (*syncBuffer)(nil)` 编译期断言 |

**未闭合项**：`/healthz` 的 200 分支要等留档库接入（届时 `DatabaseStatus` 注入 `"ok"`）。

---

## 10. 第三批复核（日志与可观测性，2026-12-09）

| # | 复核项 | 方法 | 结果 |
|---|---|---|---|
| 1 | JSON 行日志形状与字段顺序 | `TestJSONLineShapeAndOrder` | ✅ `ts/level/msg` 固定在前，单行一条 |
| 2 | 凭据绝不落盘 | `TestRedactionAndTruncation` + 真实二进制 grep | ✅ `access_token`/`X-Api-Key`/`Authorization` 写 `***`；`-api-key sk-gateway-SECRET-test` 在日志中零命中 |
| 3 | 按大小轮转 | `TestRotationKeepsBackups`/`TestRotationDisabled` | ✅ `.1` 出现、`.4` 不出现、当前文件 < MaxBytes、历史文件仍是完整 JSON 行；`MaxBackups<0` 时不轮转 |
| 4 | 并发不写出半行 | `TestConcurrentWritesAreWholeLines` | ✅ 24×40 = 960 行、逐行可解析 |
| 5 | 写盘失败不吞 | `TestWriteErrorIsRecordedAndCloseIsSafe` | ✅ `Err()` 记录首次错误、`Close()` 一并返回、关闭后不再写 |
| 6 | 请求日志级别映射 | `TestRequestLogLevels` | ✅ 2xx→info、4xx→warn、5xx→error |
| 7 | 不记查询串/请求体 | `TestRequestLogFieldsAndNoQuery` | ✅ `path` 剔除 `?api_key=…`；`auth` 只记 `bearer`/`api-key`/`none` |
| 8 | `/healthz` 不刷屏 | `TestHealthzLoggedAtDebug` + 实测 | ✅ 固定 debug（503 是预期状态） |
| 9 | SSE 不被中间件缓冲 | `TestStatusRecorderFlushes` | ✅ `Flush` 透传、`Unwrap` 可取原始 writer |
| 10 | `log_level` 三层可配且非法值拒绝启动 | `TestLogLevelDefaultsAndValidation` | ✅ 默认 `info`；flag/env/file 三层生效；`verbose` 在加载阶段即失败 |

**本轮修掉的真实缺陷**（日志批次）：

| # | 缺陷 | 后果 | 修复 |
|---|---|---|---|
| 1 | 首版中间件把 `/healthz` 的 503 记成 `error` | 控制台每 3 秒轮询 → 每分钟 20 条假警报，真故障被淹没 | 分支顺序调整：`/healthz` 优先判为 debug，并加用例固定该语义 |
| 2 | `logging.Close()` 只关文件不清 `out` | 关闭后仍在写已关 fd；`TestWriteErrorIsRecordedAndCloseIsSafe` 抓到 | `Close` 里 `l.out = nil`，关闭后写入静默丢弃 |
| 3 | 轮转权限断言 `0600` 在 Windows 上必失败（`os.OpenFile` 的 perm 只影响只读位） | 用例在 Windows 上是假红，掩盖真实问题 | 断言按 `runtime.GOOS` 区分；Windows 依赖 `%APPDATA%` 继承 ACL，已如实记录 |
| 4 | 设计文档写「`log/slog` + lumberjack 按日滚动」 | 与实现不一致（自研按大小切） | 更正设计文档两处，并在 RTM v1.9 记录"推翻旧决策" |



---

## 11. 第四批复核（留档库，2026-12-09）

| # | 复核项 | 方法 | 结果 |
|---|---|---|---|
| 1 | 建库与结构版本 | `TestOpenCreatesSchemaAndPragmas` | ✅ 5 张表齐全、版本=1、`journal_mode=wal`、`foreign_keys=1` |
| 2 | 损坏库的可操作报错 | `TestOpenReportsCorruptDatabase` + 真实二进制 | ✅ `errors.Is(err, ErrCorrupt)`；错误文本给出「改名为 codefree2api.db.bak 后重启」；进程退出码 2、无 panic |
| 3 | 删父即删子孙（TC-STO-02） | `TestChainAndCascadeDelete` | ✅ 三级链删 `r1` 后 `r1/r2/r3` 全部消失（外键级联，非应用层递归） |
| 4 | 游标分页（TC-STO-01） | `TestListResponsesPagination` | ✅ 120 条 → 50/50/20，无重复无漏项，含 4 条同毫秒数据；非法游标报错 |
| 5 | 写幂等 | `TestPutIsIdempotent` | ✅ 同 id 三次写入仅 1 行且取最后一次 |
| 6 | 过期清理 | `TestCleanupRemovesOnlyExpired` | ✅ 只删 200h 前那条，1h 内保留；非正 retention 被拒 |
| 7 | 摘要/历史/用量 | `TestRequestHistoryAndUsage` | ✅ 倒序取 2 条、同 id 覆盖生效、按模型聚合 tokens 正确 |
| 8 | 并发写 | `TestConcurrentWrites` | ✅ 8×25 条并发写入无 `SQLITE_BUSY`，行数精确 |
| 9 | 关闭安全 | `TestCloseIsSafe` | ✅ 重复关闭安全、关闭后 `Ping` 返回错误不 panic |
| 10 | 四平台无 CGO | `CGO_ENABLED=0 go build` × windows/darwin(arm64,amd64)/linux | ✅ 全部 exit 0，制品 10.35–11.03 MB |
| 11 | `/healthz` 语义 | `TestRunLifecycle` + 真实二进制 | ✅ 200 + `"database":"ok"` + `"auth_status":"unauthenticated"`；不再出现 `uninitialized` |

**本轮修掉的真实缺陷**：

| # | 缺陷 | 后果 | 修复 |
|---|---|---|---|
| 1 | DSN 用 `url.URL{Path: "C:/…"}` 生成 `file://C:/…` | Windows 上所有用例报 `invalid uri authority: C:`，留档库根本无法打开 | 路径先 `ToSlash` 再补前导 `/`，并加含空格路径用例 |
| 2 | `Open` 只用 `Ping` 验库 | 垃圾文件能"打开成功"，到第一条业务 SQL 才炸 | 打开后立刻查 `sqlite_master`，据关键字识别损坏并转成 `ErrCorrupt` |
| 3 | 启动日志里 `database` 硬编码 `uninitialized` | 日志与 `/healthz` 自相矛盾，排障时误导 | 改为真实状态 `ok`（库打不开时根本走不到这行） |
| 4 | 损坏提示写死 `gateway.db.bak` | 提示的库名与实际文件名不符，用户照着改名改不到 | 用 `filepath.Base(path)+".bak"` 生成真实文件名 |
| 5 | `TestRunLifecycle` 仍断言 `/healthz` 503 | 库接入后用例必然假红 | 改为断言 200/`database ok`/`auth_status`，并断言数据目录生成 `codefree2api.db` 与 `gateway.log` |

---

## 12. 第五批复核（模型目录与 `/v1/models`，2026-12-09）

| # | 复核项 | 方法 | 结果 |
|---|---|---|---|
| 1 | 空库回落内置目录 | `TestCatalogFallsBackToBuiltin` | ✅ 4 条、按 ID 升序、`List` 返回副本 |
| 2 | 别名解析 | `TestResolveAliasAndCaseInsensitive` | ✅ `glm`/`GLM`/` Glm ` 均解析到 canonical；canonical 本身大小写不敏感 |
| 3 | 未知模型 | `TestResolveUnknownModel` | ✅ `errors.Is(err, ErrUnknownModel)`、文本含 `unknown model` |
| 4 | 别名目标校验 | `TestSetAliasRejectsUnknownTarget` | ✅ 指向目录外模型被拒；空别名/空目标被拒 |
| 5 | 持久化往返 | `TestCatalogPersistsAcrossReopen` | ✅ 重开库后目录与别名仍在，`context_window`/能力位不丢 |
| 6 | 全量替换与计数 | `TestSyncCountsAndReplaces` | ✅ 新增计数正确、下架模型消失、空目录与取消 context 均报错且不清空现有目录 |
| 7 | 上游目录解析 | `TestParseCatalogShapes` | ✅ data 信封、裸数组、snake/camel、部分坏条目跳过、4 类坏输入报错 |
| 8 | 库内坏 JSON | `TestLoadSkipsCorruptRecord` | ✅ 跳过坏条目保留好条目 |
| 9 | 并发读 | `TestCatalogConcurrentAccess` | ✅ 8×20 混合读写无 panic、目录不变（`-race` 由 CI 覆盖） |
| 10 | `/v1/models` API | `TestModelsList` / `TestModelsWithoutCatalog` / `TestModelsRejectsPost` | ✅ 字段形状、别名归组、缺省 `owned_by`、空目录 200、POST 405 |
| 11 | 网关鉴权 | `TestModelsGatewayAuth` / `TestModelsNoGatewayAuthByDefault` | ✅ 无凭据/错凭据/截短密钥 401 + `invalid_api_key`；Bearer 与 x-api-key 均放行；未配置时放行 |
| 12 | 真实二进制 | `curl` 无凭据 vs Bearer | ✅ 401 → 200 + 4 条 data；启动日志 `模型目录已加载 models=4 builtin=true aliases=0` |

**本轮修掉的真实缺陷**：

| # | 缺陷 | 后果 | 修复 |
|---|---|---|---|
| 1 | `Sync` 用 `json.Marshal(Model)` 落库 | 存的是 Go 字段名（`ContextWindow`），`ParseModel` 读不回 → **重开库后上下文窗口全丢**（被 `TestCatalogPersistsAcrossReopen` 抓到） | 按上游字段名序列化（`wireModel`），与 `ParseModel` 对称 |
| 2 | `ParseModel` 忽略 `name` 作为展示名 | TeleXing 条目 `{model_id, name}` 的展示名退化成 ID | 展示名顺序改为 `display_name → name → id` |
| 3 | `catalog.go` 遗留自造的 `type usingBuiltinFlag = bool` 与未声明字段 | 编译不过 | 在 `Catalog` 上正式声明 `usingBuiltin` 字段 |
| 4 | `store/models.go` 的 `ensureModelTables` + `var _ = sql.Result(nil)` 死代码 | 噪音，且掩盖"迁移已保证表存在"的事实 | 删除 |

**一个刻意保留的"不完整"**：兜底目录不写 `context_window` 数值（省略字段）。TC-MDL-01 期望"每项含上下文/输入/输出 tokens"，在**未连接上游**时无法如实提供；写 0 或编造数值都会让客户端做出错误的截断决策。上游同步落地（M1）后自动补齐——这条记在此处以免后续被当成漏实现。

---

## 13. 第六批复核（单实例锁，2026-12-09）

| # | 复核项 | 方法 | 结果 |
|---|---|---|---|
| 1 | 重复获取被拒 | `TestSingletonRejectsSecondAcquire` | ✅ `errors.Is(err, ErrAlreadyRunning)`；文案含「实例」「数据目录」 |
| 2 | 释放后可再获取 | 同上 | ✅ 关掉再打开的正常路径 |
| 3 | 同实例重复 Acquire / 重复 Release | `TestSingletonReleaseIsIdempotent` | ✅ 均返回 nil（defer 多路径安全） |
| 4 | 空名称拒绝 | `TestNewSingletonRejectsEmptyName` | ✅ 不同程序共用同名锁会造成"互相顶掉"，直接拒绝 |
| 5 | 不同名称共存 | `TestSingletonDistinctNamesCoexist` | ✅ 同目录 alpha/beta 互不阻塞 |
| 6 | 锁文件位置与 pid | `TestLockFileLivesInDataDir`（unix） | ✅ 在数据目录内、存在、写入 pid、Release 后仍保留 |
| 7 | 名称注入路径 | `TestLockFileNameSanitized`（unix） | ✅ `../../evil/name` 无法逃出数据目录 |
| 8 | 启动顺序 | `TestSecondInstanceIsRejected`（cmd/server） | ✅ 第二个实例退出 0、不占端口、首实例仍健康、stderr 无错误 |
| 9 | 跨进程真实二进制 | Windows 双实例 smoke | ✅ 退出 0 + 中文原因 + 第二端口未监听 + 首实例 200 + info 日志一条 |

**本轮修掉的真实缺陷**：

| # | 缺陷 | 后果 | 修复 |
|---|---|---|---|
| 1 | Windows `Acquire` 先判 `err != nil` 再判 `ERROR_ALREADY_EXISTS` | 互斥体已存在时 `CreateMutex` **同时**返回有效句柄与 183 错误 → "已在运行"被误报成"创建互斥体失败"，重复启动变成启动失败 | 调整判定顺序，并关闭多余的"打开已有互斥体"句柄（防句柄泄漏） |
| 2 | 锁文件名固定为 `gateway.lock` | 同目录下不同逻辑实例会互相阻塞，且与文档「指定不同数据目录即可并存」自相矛盾 | 由实例名派生 `<name>.lock`，并过滤路径分隔符 |
| 3 | `NewSingleton(name)` 不含目录 | macOS 上无法让 `-data-dir` 不同的实例并存（迁移验证必踩） | 扩展为 `NewSingleton(name, dir)`，并在 §9.5 记录签名扩展理由 |
| 4 | 设计文档插入小节时误删 `## 10.` 标题前缀 | 存储设计章节标题变成裸文本行，目录/锚点失效 | 复原标题，并把小节从 9.4.1 改为 9.5（原 9.4 是开机自启动，语义相邻但不同） |

**仍未验证**：macOS flock 分支只做交叉编译（`GOOS=darwin` 构建 `exit 0`），未在 macOS 真机运行；待 macOS 真机可用后应复跑「双实例 + `kill -9` 后重启」两项。

---

## 14. 第七批复核（授权层 `internal/auth`，2026-12-09）

| # | 复核项 | 方法 | 结果 |
|---|---|---|---|
| 1 | 无凭据 → 未授权且不发请求 | `TestManagerWithoutCredentialIsUnauthenticated` | ✅ 状态 `unauthenticated`、上游调用 0 次 |
| 2 | 有效凭据 → authorized 且不刷新 | `TestManagerReadsValidFile` | ✅ 状态/`user_id` 正确，0 次请求 |
| 3 | 即将过期 → 自动刷新并落盘 | `TestManagerRefreshesExpiringCredential` | ✅ 1 次请求、`grant_type=refresh_token`、内存与磁盘同时更新、`expires_in` 换算成绝对时间 |
| 4 | 并发刷新合并 | `TestManagerRefreshIsSingleFlight` | ✅ 8 goroutine 仅 1 次上游请求（用闸门控制时序，非 sleep） |
| 5 | 刷新失败降级 | `TestManagerRefreshFailureMarksExpired` | ✅ `expired` + `ErrRefreshTokenExpired` + 可读错误 |
| 6 | 强制刷新 | `TestManagerForceRefreshAlwaysCalls` | ✅ 凭据新鲜时仍发请求（用户手动刷新语义） |
| 7 | environment 模式 | `TestEnvironmentMode` / `TestEnvironmentModeWithoutToken` | ✅ `environment` 状态、`expires_in` 换算、即使过期也不刷新、缺 token 即未授权 |
| 8 | 损坏/高版本文件 | `TestCorruptFileIsReported` / `TestFutureFileVersionRejected` | ✅ 启动报错并给「可删除该文件后重新登录」；`version>1` 拒绝 |
| 9 | 文件权限 | `TestSaveFilePermissions` | ✅ POSIX 0600；Windows 分平台断言（`Chmod` 只影响只读位，ACL 未实现，已记缺口） |
| 10 | 落盘往返与临时文件清理 | `TestSaveLoadRoundTrip` / `TestSaveFilePermissions` | ✅ 字段与时间不丢；无 `.tmp` 残留 |
| 11 | 登录/登出 | `TestSetCredentialAndLogout` / `TestSetCredentialRejectsEmptyToken` | ✅ 落盘 + 状态迁移；重复 Logout 幂等；空 token 拒绝 |
| 12 | JWT 兜底 | `TestJWTExpiryFallback` | ✅ 缺 `expires_in` 时用 `exp` 声明 |
| 13 | 缺 `cf_token` 的 200 响应 | `TestRefreshMissingTokenFails` | ✅ 判失败、旧文件保留 |
| 14 | 刷新令牌已过期 | `TestExpiredRefreshTokenShortCircuits` | ✅ 不发请求、直接 `ErrRefreshTokenExpired` |
| 15 | 真实二进制三场景 | `/healthz` + 损坏文件 | ✅ `unauthorized`/`authorized`（`u***6`、到期时间）/退出码 2；**响应与日志均无 token 原文**（grep 断言） |

**本轮修掉的真实缺陷**：

| # | 缺陷 | 后果 | 修复 |
|---|---|---|---|
| 1 | `Options.Logger` 为 nil 时直接调用 `Warn/Info` | 空指针 panic——**测试首个刷新用例就崩了**，生产上"未配日志器即未授权刷新"会崩在请求路径 | 构造时注入 `nopLogger`，兑现"nil 表示静默"的文档承诺 |
| 2 | `TestSaveFilePermissions` 在 Windows 上断言 0600 | Windows `Chmod` 只切只读位 → 用例必红，容易诱导人"改成跳过"，从而丢掉 POSIX 覆盖 | 分平台断言 + 在文档中明确 Windows ACL 是未实现缺口 |
| 3 | 刷新响应的 `expires_in` 兼容字段未处理 | 上游返回 `x_cf_token_expires_in` 时过期时间为零 → 永不提前刷新 → 用到 401 才发现 | `pickExpiresIn` 兼容旧字段名，并补 JWT `exp` 兜底 |

**未验证/已知缺口（本节是 2026-12-09 那一批的快照，不是当前状态）**：PKCE 授权跳转与回调未实现（`T-M1-01` 仍待开发）；Windows ACL 未收紧（同机其他用户可读 auth 文件）；上游 revoke 未调用（登出仅删本地）；真实上游刷新未跑过（无账号，全部走 httptest 桩）。
> **订正（v1.28）**：其中两条已经过期——PKCE 整条链路在 v1.23 落地并于 2026-12-12 用真实账号走通（`/login/oauth/authorize` + base64url `state` + `GET /oauth2callback` + 粘贴回调），真实上游刷新也在 v1.24 实测（双链轮换）。
> 仍然成立的是：**Windows ACL 未收紧**（下一轮单独做，涉及 `internal/auth` 落盘路径 + `icacls` 断言）、**上游没有 revoke 接口**（14 条候选路径全 501，登出只动本地，见 §5.5.3）。

---

## 15. 第八批复核（PKCE 登录链路，2026-12-09）

| # | 复核项 | 方法 | 结果 |
|---|---|---|---|
| 1 | PKCE 参数合规 | `TestNewPKCE` | ✅ verifier 长度落在 43–128、字符集合法、challenge=S256(verifier)、两次生成不重复 |
| 2 | 授权 URL 完整性 | `TestAuthorizeURL` | ✅ 6 个参数齐全、`code_challenge_method=S256`、**无 `client_secret`** |
| 3 | 缺参拒绝 | `TestAuthorizeURLRequiresParams` / `TestLoginFlowRejectsPublicRedirect` | ✅ 缺 client_id/redirect_uri、公网 redirect 均拒绝且不留会话 |
| 4 | redirect_uri 白名单 | `TestValidateRedirectURI` | ✅ 4 个合法（127.0.0.1/localhost/::1/https）、5 个非法（公网/局域网/缺端口/坏协议/不可解析） |
| 5 | 完整登录流程 | `TestLoginFlowComplete` | ✅ 提交 `grant_type=authorization_code` + `code_verifier`、不重复提交 challenge、有效期换算正确 |
| 6 | state 一次性 | `TestLoginFlowComplete` | ✅ 重放同一 state → `ErrStateMismatch` |
| 7 | 未知 state | `TestLoginFlowRejectsUnknownState` | ✅ 拒绝且**不发上游请求** |
| 8 | 空 code（用户拒绝） | `TestLoginFlowRejectsEmptyCode` | ✅ 明确报错 |
| 9 | 会话过期 | `TestLoginFlowExpiry` | ✅ `Pending=false`、`Complete` 失败 |
| 10 | 会话上限 | `TestLoginFlowCap` | ✅ 第 9 个返回 `ErrLoginCapReached` |
| 11 | 上游 401 | `TestLoginFlowExchangeUnauthorized` | ✅ 映射为「缺 client_secret」提示 |
| 12 | 缺 cf_token | `TestLoginFlowExchangeMissingToken` | ✅ 判失败 |
| 13 | secret 只在配置时提交 | `TestLoginFlowSecretOnlyWhenConfigured` | ✅ 公共客户端不带该字段 |
| 14 | HTTP 语义 | `TestAuthStartHandler` / `StatusHandler` / `LogoutHandler` | ✅ 200/400/500 正确、`Content-Type: application/json`、`redirect_uri` 由 Host 推导 |
| 15 | 未启用登录 | `TestAuthEndpointsWhenDisabled` | ✅ 4 个端点统一 501（不是 404/500） |
| 16 | 回调页 | `TestOAuthCallbackSuccess/Failure/AccessDenied` | ✅ HTML、成功/失败/用户拒绝三种文案；用户拒绝是 200 而非 5xx |
| 17 | 敏感信息 | `TestOAuthCallbackSuccess` / `TestAuthControllerErrorIsReadable` | ✅ 页面不回显 code/state；错误信息不含授权码 |
| 18 | HTML 注入 | `TestOAuthCallbackEscapesHTML` | ✅ `<script>` 被转义 |
| 19 | 适配层落盘 | `TestAuthControllerCompletesAndPersists` | ✅ 文件真正写入、`Status=authorized`、`user_id` 就位 |
| 20 | 适配层失败 | `TestAuthControllerCompleteFailure` / `RejectsUnknownState` | ✅ 不标记完成、不写文件、状态仍未授权 |
| 21 | 已完成集合 | `TestAuthControllerCompletedCap` | ✅ 裁剪到 64（FIFO），不会随登录次数增长 |
| 22 | 真实二进制 | `/start` → `/status` → 伪造回调 → `/logout` | ✅ 见设计 §5.3.1 实测表；日志无授权码 |

**本轮修掉的真实缺陷**：

| # | 缺陷 | 后果 | 修复 |
|---|---|---|---|
| 1 | 适配层只有 `flow` 没有 nil 守卫 | `newAuthController(nil, nil)` 后一次 `Start` 直接 panic（空适配器场景=配置异常时崩在请求路径） | 增加 `ErrAuthDisabled` 与三处 nil 检查 |
| 2 | 错误详情只取 `error` 码 | 上游回 `{"error":"server_error","error_description":"upstream busy"}` 时用户只看到 `server_error` | `error_description` 优先，其次 `error`，最后截断原文（`refresh.go` 与 `login.go` 同步） |
| 3 | `Start` 不返回 state，控制台无法轮询 | 前端只能从 URL 里自己 parse，且契约要求返回 `state` | 新增 `StartSession`，`Start` 保留为薄封装（不破坏已有调用） |

**未验证/已知缺口**：真实上游授权跳转未跑（需账号）；`codefree-o` 本地导入仍 🔶 延后。

---

## 16. 第九批复核（控制台登录接线，2026-12-09）

方法：jsdom + 受控 `fetch` 桩驱动**真实 `app.js`**（不重写逻辑），核对前端与 §6.2 端点契约。

| # | 复核项 | 结果 |
|---|---|---|
| 1 | 未授权首屏：标题「未授权」、登录可点、退出禁用、状态字 `unauthenticated` | ✅ |
| 2 | 点登录 → `POST /auth/codefree/start` 被调用 | ✅ |
| 3 | 弹窗被导航到 `authorization_url`（先 `window.open("", "codefree2api-auth")` 再 `location.assign`） | ✅ 断言 `navigations` 含 `oauth/authorize` |
| 4 | 发起后提示「请在弹窗中完成登录」 | ✅ |
| 5 | 2s 后开始轮询 `GET /auth/codefree/status?state=st-42` | ✅ `state` 原样带出 |
| 6 | `completed=true` 后停止轮询（再等 2.3s 计数不变） | ✅ |
| 7 | 健康状态刷新后按钮翻转（登录禁用、退出可点） | ✅ |
| 8 | 用户 ID 脱敏（`abcdef123456` → `a***6`） | ✅ |
| 9 | 点退出 → `POST /auth/codefree/logout`，状态回到未授权 | ✅ |
| 10 | 退出提示「已退出」 | ✅ |
| 11 | 全程无 `console.error` / jsdomError | ✅ |
| 12 | 原有 44 项控制台冒烟无回归 | ✅ 44/44 |

**结果**：`tests/ui/auth-flow.mjs` **23/23 通过**；`tests/console/smoke.mjs` **44/44 通过**。

**说明**：本次未发现前端缺陷——`app.js` 在 §16 设计阶段已实现 `login()` / `pollAuthorization()`（2s × 180 = 6 分钟上限）/ `logout()`，与本次新增的后端端点契约正好对上。此前缺的是**自动化脚本**，所以"前端写好了、后端没实现"这类不一致不会被发现；补上这 16 项后该缺口关闭。

**未验证**：真实浏览器下弹窗被拦截的整页跳转分支（jsdom 无法真实拦截）；真实上游授权跳转（需账号）。

## 17. 第十批复核（上游层 `internal/upstream` 与目录同步，2026-12-09）

**本批产出**：`src/internal/upstream/{sign,client,discover}.go`、`src/cmd/server/{upstream_wire,upstream_wire_test}.go`、
`src/internal/api/{models_refresh,models_refresh_test}.go`、`run.go` 开关（首次同步 + 每小时刷新）。

| # | 检查项 | 结论 |
|---|---|---|
| 1 | 签名实现与 §5.4 规格一致（四行消息、方法大写、base64 解码后作 key） | ✅ 用服务端**独立重算**签名比对，并有"若把 base64 文本当 key 则必失败"的反证 |
| 2 | 每请求 nonce 唯一 | ✅ 5 次请求 nonce 互不相同（防重放） |
| 3 | chat 专属头不泄漏到其他请求 | ✅ 非 chat 请求不发 `X-Codefree-Quota-Schema`/`codefreeClient`/`subService`/`modelName` |
| 4 | 错误分类 | ✅ 401/403/**406** → 鉴权失败；429 → `ErrRateLimited`；错误文本不含 token |
| 5 | 不跟随重定向 | ✅ `CheckRedirect` 返回 `ErrUseLastResponse`（避免 Authorization 泄给第三方） |
| 6 | 目录解析容错 | ✅ 5 种包装 + 纯字符串条目 + 去重合并；无法识别 → `ErrNoModels` 回退内置表 |
| 7 | 空目录不清空现有目录 | ✅ `Catalog.Sync` 拒绝空入参，错误文案说明"已保留现有目录" |
| 8 | 缺签名密钥不阻断启动 | ✅ 仅告警；刷新端点返回 502 并点名 `CODEFREE_SIGNING_SECRET` |
| 9 | 上游不可用不影响服务 | ✅ 真实二进制：`-base-url http://127.0.0.1:1` 启动后 `/healthz` = ok，`/v1/models` 用内置 4 条 |
| 10 | 每小时刷新不泄漏协程 | ✅ ticker 随 `ctx` 退出，关闭时 `<-catalogDone` 等待 |
| 11 | 控制台手动刷新端点 | ✅ `POST /console/api/models/refresh`（5 例：200/501/502/405/无凭据泄露），此前前端点一下就是 404 |
| 12 | 分层约束 | ✅ `upstream` 不 import `platform`/`auth`/`api`；`api` 不 import `upstream`（用 `ModelSync` 回调） |
| 13 | 注释规则 R1~R4 | ✅ 69 文件全过（含新增 9 文件） |
| 14 | 真实上游请求形状 | ✅ 实测得到 `{"Status":406,"Detail":"认证失败,可能原因:鉴权字段未传或鉴权路由不匹配"}`，已据此修正错误提取顺序（见 §5.4.1） |

**结果**：`go test ./src/...` **215 例全绿**；`upstream` 覆盖率 89.7%、`cmd/server` 78.7%、`api` 93.7%；
gofmt 无差异、`go vet` 0、编码守卫通过、三平台交叉编译通过（win 11,911,168 B / darwin-arm64 11,194,386 B / linux 11,792,546 B）。

**本批未解决（不阻塞下一步）**：E-02/E-03 的**成功**响应结构仍未实测（无账号与真实签名密钥）；
`/v1/chat/completions`、SSE 分帧、并发闸仍待 M1；Windows ACL 收紧与退出时上游撤销仍为已知缺口。

## 18. 第十一批复核（登录 404 根因与修复，2026-12-11）

起点是用户截图：控制台点「登录 CodeFree」后弹窗停在
`https://www.srdcloud.cn/404?client_id=2542334461226y3rzqmr&code_ch…`，控制台仍是「未授权」。
复核顺序是**先证伪我们的实现、再找权威形状**：

| # | 复核项 | 结论 |
|---|---|---|
| 1 | 上一版发出的 `redirect_uri` | ❌ 本机地址 `http://127.0.0.1:<port>/login/oauth-srdcloud-redirect`——本机随机端口不可能在上游注册 |
| 2 | 上一版发出的授权端点 | ❌ `/oauth/authorize`——上游 SPA 路由表里没有这个路径，服务端一律回 200 外壳再被前端渲染成 404 |
| 2b | 路由表实测（复算方法） | ✅ 抓 `https://www.srdcloud.cn/js/app.2e947c4e.js`（2,327,901 B），正则取 `{'path':'…'}` 得 **29 条**路由；含 oauth 的 10 条里 `/login/oauth/authorize` 与 `/login/oauth-srdcloud-redirect` 都在，**`/oauth/authorize` 不在**（`grep "oauth/authorize"` 的 3 次命中全在 `/login/oauth/authorize` 内部）。bundle 里上游自己的拼法 `(codeUrl\|\|'/')+'login/oauth/authorize?…'` 与我们同构 |
| 2c | 服务端不区分路径（排除"服务端 404"） | ✅ `curl` 直取旧/新两个路径均为 HTTP 200、0 跳转、同一份外壳（`<title>研发云，一站式云上开发</title>`），所以 404 只能是前端路由分支 |
| 3 | 权威形状来源 | ✅ 本机原版 `codefree-o` 1.12.0，用空 `OPENCODE_TEST_HOME` + `BROWSER=echo` 触发登录提示，逐字符取到 URL 与两条中文提示 |
| 4 | 更正后的端点/参数 | ✅ `/login/oauth/authorize` + `redirect_uri=https://www.srdcloud.cn/login/oauth-srdcloud-redirect` + `state=base64url(本机回调地址)`，与原版逐参数一致 |
| 5 | `randomCode` 熵 | ✅ 我们 4 字节（8 hex），原版 2 字节；state 对外可见，故意放大一倍 |
| 6 | 本机回调地址校验 | ✅ 只认 `127.0.0.1`/`localhost`/`::1` + 显式端口 + 无路径（`TestValidateLocalBase` 11 例） |
| 7 | 换 token 的 `redirect_uri` 必须与授权请求一致 | ✅ `TestStartSessionMatchesVendorShape` 断言两处逐字相同 |
| 8 | 回调页（`/oauth2callback`） | ✅ 真实二进制 200/400 + HTML；旧路径保留兼容 |
| 9 | 粘贴完成（URL 或裸码） | ✅ `ParseCallbackInput` 7 例 + `TestLoginFlowCompleteInput`（含 state 不一致 → `ErrStateMismatch`） |
| 10 | 真实上游是否接受新的换 token 形状 | ✅ 用伪造授权码打到真实上游，回 `HTTP 400（The code is incorrect or expired.）`——说明 `client_id`/`redirect_uri`/`code_verifier` 形状被接受，只差真码 |
| 11 | 控制台接线 | ✅ `#authPasteInput` + 「用粘贴的内容完成登录」；`auth-flow.mjs` 23/23（新增空输入/失败原文/成功清空 3 组） |
| 12 | 日志零泄露 | ✅ 无授权码、无长 state 原文（grep 断言） |

**结果**：`internal/auth`、`internal/api`、`cmd/server` 全绿；UI 23/23、控制台冒烟 44/44；真实二进制端点实测 7 项。
**未验证**：真实账号在浏览器里点完一整遍（本机没有可用的云端会话）；上游页面是否因云端会话状态给 404（云端侧，非本 URL 构造）。
**教训（已写进 §5.3 与 R-20）**：契约测试用桩时，桩**不校验** URL 形状，于是"端点写错"可以长时间全绿——凡涉及外部协议，必须有一处断言真实字面量形状。

## 19. 第十二批复核（cf 令牌链、真实账号端到端，2026-12-12）

**起点**：第十一批之后登录已经能走通，但 `/v1/chat/completions` 恒失败，
错误是上游 `{"optResult":101,"msg":"xCfToken is invalid for cfToken hmac validation"}`。
用户要求"用真实账号在浏览器里点完一整遍"，本轮就把"从头到尾一次成功"作为唯一目标，
期间用本地 MITM 代理抓原版客户端的完整请求，逐个字段对齐。

| # | 复核项 | 结论 |
|---|---|---|
| 1 | `X-Cf-Token` 到底该填什么 | ❌ 此前填的是登录响应里的 `id_token`（实测是**空串**），实际用 `access_token`(JWT) 兜底 → 上游判"HMAC 校验失败"；✅ 正确值来自 `GET /api/usercenterbackend/user` 的 `x_cf_token`（uuid） |
| 2 | 登录响应里有没有 cf 令牌 | ❌ 没有。授权码换取只给 `access_token`(JWT)/`refresh_token`/`uid`/`ori_*`/`id_token`(空)/`scope`(空) |
| 3 | cf 令牌的取得时机 | ✅ 必须在换取成功后**立刻**调 `/user`：同一 JWT 放几分钟再调固定 401 `{"message":"Bad credentials"}`（实测两次） |
| 4 | chat 请求要不要 `Authorization` | ❌ 抓包证明原版**不发**；我们此前发的 `Bearer <JWT>` 虽被容忍，但会在 JWT 过期后拖垮本可续期的 chat，已删除 |
| 5 | 标准刷新能不能续 cf 令牌 | ❌ `grant_type=refresh_token` 只续标准链；cf 链要 `grant_type=refresh_x_cf_token` + `x_cf_refresh_token` + **`client_secret`**（缺 → 400 `incorrect_client_credentials`） |
| 6 | 两条链的时长 | ✅ `x_cf_token` 1800s、`x_cf_refresh_token` 604800s；标准 `access_token` 86400s、`refresh_token` 864000s（均为字符串） |
| 7 | 刷新会不会轮换 | ✅ 两条链都轮换：实测过期后重启，`cf_token` 与 `cf_refresh_token` 同时换新并落盘 |
| 8 | 回调带不带 `state` | ❌ 不带（只有 `from`/`randomCode`/`code`）；本地回调改用 `randomCode` 反查，粘贴路径仍校验 `state` |
| 9 | 真实浏览器整遍登录 | ✅ Edge + CDP 驱动真实授权页（扫码/短信由用户完成）→ `auth_status=authorized`、`user_id=373814`、auth 文件 6 个 cf 字段齐全 |
| 10 | 真实对话（非流式） | ✅ **HTTP 200**，`finish_reason=length`（`max_tokens=16`）、`usage.total_tokens=49`、`model=DeepSeek-V4.1-Flash-1017-TokenPlan` |
| 11 | 真实对话（流式） | ✅ **HTTP 200**，逐条 `data:` 分片共 2801 B，未伪造 `[DONE]` |
| 12 | 自动续期 | ✅ 把 `cf_token_expires_at` 改成过期后重启，首个请求前自动续期（`refresh_x_cf_token`），chat 仍 200 |
| 13 | 登录时 cf 令牌取不到怎么办 | ✅ 刻意**不**让登录失败（授权码已消费），cf 留空、chat 报上游原文；`/user` 兜底**不放进**刷新路径（老 JWT 必 401） |
| 14 | 回归防线 | ✅ 新增 `internal/auth/cf_test.go` 7 例；改 `TestDoChatHeaders` 断言"chat 不发 Authorization"；全仓 `go test ./...` 全绿 |
| 15 | 文档诚实性 | ✅ 更正 §5.2 表头 H-01/H-02、重写 §5.3 步骤 4~6 与 §5.5（双链）、新增 §5.5.2；TC-CHAT-06 由"未验证"改"已实测"；RE 报告回调 state 一句改正 |
| 16 | 原版二进制佐证（用户建议用 REA 参考原版） | ✅ 直接扫描 `codefree2api-server.exe`（14,334,464 B）：`/api/usercenterbackend/user`、`refresh_x_cf_token`、`x_cf_token`×4、`x_cf_refresh_token`×3、`X-Cf-Token`、`codechat/v1/completions` 全部命中——原版与抓包得出的链路**同构**，不是我们独有的实现选择 |
| 17 | 标准刷新是否顺带换发 cf 令牌 | ✅ **已实测澄清（2026-12-12，真实账号）**：标准刷新（`grant_type=refresh_token`）的响应顶层只有 `access_token/expires_in/refresh_token/refresh_token_expires_in/token_type/scope/id_token/info/ori_session_id/ori_token/uid/state`，**不含任何 cf 字段**——所以"标准刷新能顺带续 cf 链"不成立。代码仍保留解析（原版二进制里有 `refresh_cf_token_expires_in`，属防御性兼容）：真的换了新 cf 令牌才按自身有效期采纳，没换发就沿用旧值且**不推进过期时间**（`TestStandardRefreshAdoptsCfFieldsWhenRotated` 两情形 + `TestStandardRefreshCfTokensWinOverCfBranch` 保护"后发优先"） |

**本批遗留（诚实边界）**：`/user` 返回里 `cf_token` 与 `x_cf_token` 的语义差别（
后者是 chat 用的，前者只出现在同一个响应里，实测两者同时存在但只验证了 `x_cf_token` 可用）；
`refresh_x_cf_token` 之外的撤销接口**经复核确认上游不存在**（见 20 批 1~6 行），登出因此只做本地硬保证；
codefree-o 本地导入（`-import-local-auth`）对真实 `codefree.json` 仍报 "refresh token has expired"（时间戳来自本机文件，非本轮引入）。

## 20. 第十三批复核（Responses/Anthropic 真实账号验收 + 登出撤销负结果，2026-12-12）

口径：**同一真实账号**（用户 373814，`auth_status=authorized`）在真实二进制上验收；
"撤销"一事先证伪再落地，避免把"没做的接口"写成"做了"。

| # | 复核点 | 结论 | 证据 |
|---|---|---|---|
| 1 | `/v1/responses` 非流式 | ✅ 200，`output_text` 有值、`usage{35,64,99}`；截断时 `status=incomplete` + `incomplete_details.reason=max_output_tokens`（`max_output_tokens=64` 的正确表现） | `rsp-out.json` |
| 2 | `/v1/responses` 流式 | ✅ 200，3537 B；`response.created`(seq 0) → `response.reasoning_text.delta`×12 → `response.output_text.delta` → `response.completed`(seq 15) → `data: [DONE]`；只发 `data:` 行、事件类型在 JSON 的 `type` 里（OpenAI SDK 按 `type` 分派） | `rsp-s-out.txt` |
| 3 | `store` 全链 | ✅ create 200（`resp_51235891dfa00674`）→ GET 200（同 id / `status=incomplete`）→ DELETE 200 → 再 GET **404** `{"code":"response_not_found"}` | `rsp-store-out.json`、`rsp-get2.json` |
| 4 | `/v1/messages` 非流式 | ✅ 200，`content=[thinking,text]`、`stop_reason=end_turn`、`usage{input 35, output 3}` | `ant-out.json` |
| 5 | `/v1/messages` 流式 | ✅ 200，786 B；`message_start → content_block_start → content_block_delta → content_block_stop → message_delta → message_stop` | `ant-s-out.txt` |
| 6 | `count_tokens` | ✅ 200 `{"input_tokens":9}`，不调上游 | `ant-tok.json` |
| 7 | Anthropic 工具往返（非流式/流式） | ✅ 均 200；`stop_reason=tool_use`、`tool_use.name=get_weather`、`input={"city":"杭州"}`；流式发两片 `input_json_delta`（`{"city": "杭州` + `"}`） | `ant-tool-out.json`、`ant-tool-s-out.txt` |
| 8 | thinking 块的 `signature` | ✅ 已补：非流式带 `signature`（`sha256(thinking)` 的 base64 占位，确定性可复现），流式在 `content_block_stop` 前补 `signature_delta` | 代码 `api/anthropic.go` 的 `thinkingSignature`；`TestAnthropicStream`（事件序 + 可复现）、`TestAnthropicToolUse`（非空签名） |
| 9 | 上游撤销接口是否存在 | ❌ **不存在**（三条独立证据）：① 14 条候选路径（`/oauth/revoke`、`/oauth/revoke_token`、`/oauth/logout`、`/logout`、`/oauth/token/revoke`、`/user/logout`、`/session/logout`、`/sso/logout`、`/user/session`、`/oauth2/revoke`、`/token/revoke`、`/account/logout`、`/unifyAccountLogout.do`、`/oauth/access_token/revoke`）全部 **501**「接口未定义或接口版本不正确」；② 换 token 端点对 `grant_type=revoke/revoke_token/logout/invalidate_token` 一律 **400** `{"error":"Not Found"}`；③ 原版二进制只用 `/api/usercenterbackend/oauth/access_token` 与 `/api/usercenterbackend/user` 两个上游端点，**没有任何 revoke URL**（前端 bundle 里 `logout` 的唯一命中是第三方 IdP `open.e.189.cn`，与本服务无关） | §5.5.3 证据表 |
| 10 | 登出落地 | ✅ `internal/auth/logout.go`：`epoch++` 作废在飞刷新 → 零覆盖 + 删除（`secureRemove`）→ 仅配置 `CODEFREE_REVOKE_URL` 时按 RFC 7009 尝试撤销（5s 超时、失败只 `warn`）；environment 模式不删不撤销 | `TestLogoutRevokesUpstreamWhenConfigured`、`TestLogoutWithoutRevokeURLSkipsNetwork`、`TestLogoutSucceedsWhenRevokeFails`、`TestLogoutDiscardsInFlightRefresh`、`TestSecureRemoveOverwritesThenDeletes` |
| 11 | 登出与刷新撞车（原实现真 bug） | ✅ 已修：刷新捕获出发时代的 `epoch`，落盘前发现变了就返回 `ErrLoggedOut`，**不写盘、不改状态**；否则"点了登出，令牌又被写回去" | `TestLogoutDiscardsInFlightRefresh`（断言 `ErrLoggedOut`、文件不复活、内存无令牌） |
| 12 | 登出真实链路（用真实凭据**副本**） | ✅ 登出前 `authorized` → `POST /auth/codefree/logout` **200** `{"status":"ok"}` → 后 `missing`、auth 文件消失 → chat **502** `upstream_auth_required`（与原版口径一致，非 crash） | 真实二进制 + `data-logout` 副本 |
| 13 | 撤销失败时的降级 | ✅ 配不可达 `CODEFREE_REVOKE_URL` 再登出：仍 **200**、文件已删；日志 `已退出登录并安全擦除本地凭据` + `上游撤销未成功（本地凭据已清除）`（含 `dial tcp … connection refused` 原文） | `data-logout2` 副本的 `gateway.log` |
| 14 | 诚实边界 | ⚠️ 登出**不会**让上游旧令牌失效（上游没有该能力）；thinking 的 `signature` 是占位串，上游不认，仅供客户端 schema 形状；原凭据未被销毁（测的是副本） | 本节第 9、10 行 |
| 15 | 标准刷新能否"顺带"救回 cf 链 | ❌ **不能**（2026-12-12 真实账号实测）：`grant_type=refresh_token` 返回 200，顶层只有 `access_token/expires_in/refresh_token/refresh_token_expires_in/token_type/scope/id_token/info/ori_session_id/ori_token/uid/state`，**没有任何 cf 字段**；据此纠正第 12 批第 17 行的说法（见 §5.5.4） | `std-refresh.json` 的字段清单 |
| 16 | cf 链 `invalid_client` 后如何恢复 | ⚠️ **只能重新登录**：cf 刷新令牌被上游提前作废（本例在成功续期后约 1 小时内），`/user` 又只认刚签发的 JWT；代码侧降级为 `expired` + 提示重登，不无意义重试 | §5.5.4 的三行负结果表 |
| 17 | Anthropic `signature` 的端到端形状 | ✅ 用**本地桩上游**经真实二进制验证：非流式 `thinking.signature = base64(sha256(thinking))` 且工具往返得到 `tool_use get_weather{"city":"杭州"}`；流式事件序 `message_start → cbs(thinking) → thinking_delta×2 → signature_delta → content_block_stop → cbs(text) → text_delta×2 → stop → message_delta → message_stop`，`signature_delta` **在 stop 之前**且签名等于 `sha256(累积 thinking)` | `stub_upstream.py` + `chk_stub.py`（临时脚本，不入库）；单测 `TestAnthropicStream`/`TestAnthropicToolUse` 覆盖同一断言 |
| 18 | 真实账号上重验 `signature` 为何改走桩 | ⚠️ 真实账号的 cf 链在 05:19 后失效（第 16 行），要重验必须由用户重新扫码登录；`signature` 是**网关侧**纯变换（与上游无关），桩上游足以证明形状 | 本次会话 |

**本批改判**：第十二批"`refresh_x_cf_token` 之外的撤销接口仍未实现"→ **改为"上游不存在撤销接口，已按本地硬保证落地 + 预留 `CODEFREE_REVOKE_URL`"**；第十二批第 17 行"标准刷新顺带换发 cf 令牌"→ **改为"实测标准刷新不返回 cf 字段，代码仅作防御性兼容"**。

## 21. 第十四批复核（2026-12-12 第三轮：重新登录后真账号全绿）

第一轮把真实账号的 cf 链跑死（§5.5.4 负结果），按结论请用户重新扫码授权，链立刻恢复；随后把
①里"真账号验收"的每一项重跑一遍，这次预算给够（`max_tokens`/`max_output_tokens`=512），
顺带把 `previous_response_id` 只在 `store:true` 下可用这条边界钉死。

| # | 复核点 | 结论 | 证据 |
|---|---|---|---|
| 1 | 恢复路径 | ✅ `/healthz` 由 `expired` → `authorized`，`user_id` 不变（`3***4`），重登立即可用；设计文档 §5.5.4 的结论成立 | `login-verify.log`、`/healthz` |
| 2 | chat 非流式 | ✅ 200、`finish_reason=stop`、`content` 含"收到"、`reasoning_content` 有值、`usage{42,80,122}` | `v2-chat-out.json` |
| 3 | chat 流式 | ✅ 200、36 个分片、拼接 `content` = "我是由…助手。收到"（推理段在前，正文在后） | `v2-chat-s-out.txt` |
| 4 | Responses 非流式 | ✅ 200、`status=completed`、`output=[message(output_text)]`、`usage{42,104,146}` | `v2-rsp-out.json` |
| 5 | Responses 流式 | ✅ 200、42 个事件（`created → reasoning_text.delta×36 → output_item.added → output_text.delta×2 → output_item.done → completed`），`usage{42,155,197}` | `v2-rsp-s-out.txt` |
| 6 | `output_item.added/done` 何时出现 | ✅ 只在真有正文增量时才发（`responses.go` 里 `chunk.Delta.Content != ""` 才开条目）；v1.24 那轮 15 个事件是因为推理段吃满预算、无正文——已在 TC-RSP-02 更正旧表述 | 代码 + 两轮实测对比 |
| 7 | `store:true` + `previous_response_id` | ✅ 200，`id=resp_44ccf00668a48787`，`GET /v1/responses/{id}` 200；追问"我刚才让你说的是哪两个字"回答 `收到`（回填父 id） | `v3-rsp-*.json` |
| 8 | `previous_response_id` 指向 `store:false` 的响应 | ✅ **400** `invalid_request_error`：`previous_response_id "resp_…" 不存在`（不静默丢上下文） | `v2-rsp-prev-out.json` |
| 9 | `max_output_tokens` 太小 | ✅ `status=incomplete` + `incomplete_details.reason=max_output_tokens`，`usage{35,64,99}`（正确透传，不是缺陷） | `v-rsp.json` |
| 10 | Anthropic 非流式 | ✅ 200、`content=[thinking(28 字), text("收到")]`、`signature` **44 字符**、`stop_reason=end_turn`、`usage{35,18}` | `v-ant.json` |
| 11 | Anthropic 流式 | ✅ 200、13 个事件；`signature_delta` 在位置 6、`content_block_stop` 在位置 7——**签名先于块关闭** | `v-ant-s.txt` |
| 12 | Anthropic 工具 | ✅ `stop_reason=tool_use`、`tool_use.name=get_weather`、`input={"city":"杭州"}` | `v-ant-tool.json` |
| 13 | `count_tokens` | ✅ 200、`{"input_tokens":1}`，不触发上游调用 | `v-ct.json` |
| 14 | 诚实边界（新发现） | ⚠️ `output_tokens_details.reasoning_tokens` **恒为 0**：上游 usage 没有 reasoning 计数，不臆造；`reasoning_text` 增量本身真实发出（36 片） | §6.4 |
| 15 | 仍需人/外部环境 | ⚠️ 真实 OpenAI/Anthropic SDK 直连、`previous_response_id` 跨进程重启、`thinking.signature` 被客户端回传校验——都不在本轮范围 | §6.3、§6.4 |
| 16 | 目录里 5 个模型是否都能用 | ✅ 逐个打 `chat`：`DeepSeek-V4.1-Flash-1017-TokenPlan`/`GLM-5.3-TokenPlan`/`Qwen3.8-27B-TokenPlan`/`TeleXing4.0-29B-A4B` 全部 **200 `stop`**，`Xing4.1-Preview` **200 `length`**（64 预算被 239 字推理吃满）；跨面抽测：Responses 走 GLM **200**、messages 走 Qwen **200**（`blocks=[text]`）、count_tokens 走 Xing4.1 **200** `{input_tokens:10}` | §5.1 模型矩阵表 |
| 17 | 不存在的模型 | ✅ **400** `model_not_found`（`param=model`），不落成 500 | `m-bogus-out.json` |
| 18 | 各家 `usage` 形状差异 | ⚠️ `prompt_tokens_details` 只有 DeepSeek/GLM 有，Qwen/TeleXing 上游就没给——网关**原样透传不补齐** | §5.1 |

**本批改判**：TC-RSP-02 的"实现不额外发 `output_item.added/done`"→ **改为"真有正文块时才发"**（旧表述把
"预算吃满、没正文"这一轮的特例当成了实现的固定行为）。
**遗留**：`signature` 仍是确定性占位（`base64(sha256(thinking))`），能满足 schema 但上游不认；
真实 Anthropic SDK 直连仍未验。

## 22. 第十五批复核（2026-12-12 第四轮：Windows 凭据权限落地 + 配置告警进日志）

用户批准的第三轮（"会改 internal/auth 的落盘路径"那一项）。复核口径是"文档里说的权限收紧，代码里到底有没有"，
所以先查证、再实现、最后用系统自带的 `icacls` 把权限读回来验。

| # | 复核点 | 结论 | 证据 |
|---|---|---|---|
| 1 | 文档里的权限承诺 | ⚠️ **两处硬伤**：① 引用指向 `§9.1`，而那一节讲的是桌面分层与构建标签，与文件权限无关；② 文档写的入口 `platform.SetPrivateFile` 在代码里**从来不存在**（全仓 grep 零命中） | `grep SetPrivateFile` |
| 2 | 升级前的真实权限 | ⚠️ `icacls` 三条 ACE 全带 `(I)`＝继承自 `%APPDATA%`；`os.Chmod(0o600)` 在 Windows 上只翻只读位 ⇒ v1.28 之前"凭据 0600"**在 Windows 上没兑现** | `icacls %APPDATA%\codefree2api\codefree-auth.json` |
| 3 | 收紧后（真实数据目录） | ✅ 三条 `(F)`、**无 `(I)`**（DACL 受保护），`gateway.log` 记「授权文件权限已收紧」；同一实例 `/healthz` 仍 `authorized`、chat 200 | 同上 + `acl-live.ps1` 输出 |
| 4 | 数据目录 | ✅ `(OI)(CI)(F)` 三条无 `(I)`；目录里**新建**的子文件自动继承同一套私有 ACE（不依赖调用方记得收紧） | `TestHardenDirSetsInheritablePrivateACL` |
| 5 | 负向对照（判据本身可信） | ✅ ① `icacls /grant *S-1-1-0:(R)` 把文件放开给 Everyone → 判据报「不该出现的 ACE」；② 未收紧的文件 → 判据报「存在继承来的 ACE」 | 2 例，故意先复现坏状态 |
| 6 | 端到端而不是只测 helper | ✅ `TestSaveFileHardensACL` 走一遍真实 `SaveFile`，再用 `icacls` 读回**文件和目录**两条；另有失败路径用例（不可建目录时必须报错） | `internal/auth` |
| 7 | 同轮新发现的缺口 | ⚠️ 配置告警只走 `printBanner`（stdout），桌面形态 `-H windowsgui` 没有控制台 ⇒「数据目录回退」「`import_local_auth=true` 不生效」这类告警**等于不存在**；已改为 `run.go` 4.1 步同时写结构化日志 | `TestRunLogsConfigWarnings` |
| 8 | 文档同步 | ✅ §4.2 权限表改写成"两平台真实动作 + 断言方式"；新增 §5.5.5（含 DACL 五步、三处调用点、真实 `icacls` 前后对比、诚实边界）；RTM 的 IR-006/IR-015/SR-006-02/A-16/TC-OPS-06 + 变更日志 v1.29；安装指南 §3 加"自己核对 `icacls`"与"别放 FAT32" | 本文件 §22 |
| 9 | 诚实边界 | ⚠️ 只测单机单账号（"第二个 OS 账号读不到"未做真机验证）；FAT32/exFAT 无 ACL，此时**明确报错**而非假装成功；`Administrators`/root 永远可读（目标是同机普通账号隔离）；`codefree2api.db`/`gateway.log` 仍只靠目录 `0700` 的继承结果，未单独收紧 | §5.5.5 |

**本批改判**：IR-006/IR-015 里「Windows ACL 收紧单列/未做」的措辞删除；IR-015 未闭合项收敛到
**只剩 TC-SEC-04（防火墙/入站规则）**——那是安装层动作，不在进程内。v1.54 起该功能已从产品删除，改为在 `Validate` 阶段拒绝非回环监听。
**遗留**：第二账号真机验证、FAT32 卷上的行为（预期是启动即报错，未实测）、
`codefree2api.db`/日志文件的显式 DACL。

## 23. 第十六批复核（2026-12-12 第五轮：仓库上云 + 首次 CI 复核）

推送这件事本身暴露了"本机全绿"的边界：本机是 Windows、没开 `-race`，而 GitHub 上跑的是
三平台 × `-race`。5 个 job 红，逐个查到 4 个真缺陷（不是环境噪音）。

| # | 复核点 | 结论 | 证据 |
|---|---|---|---|
| 1 | 分层门禁（`internal 核心包不得依赖 platform`） | ❌ 真违规：v1.29 让 `internal/auth` 直接 import `internal/platform`，本机门禁**没有这一条**，一推就红 | Actions job `platform-isolation`；本地 `go list -deps` 复现 |
| 2 | 修复方式 | ✅ 改成注入：`auth.Hardener{File,Dir}` + `cmd/server` 启动早期 `SetHardener(platform.HardenFile, platform.HardenDir)`；默认实现是 POSIX `chmod`（Windows 上不足），故 `run` 用例断言 `HardenerInjected()` | `internal/auth/perms.go`、`perms_test.go`（3 例） |
| 3 | 门禁口径对齐 | ✅ 新增 `scripts/gates/check-package-boundary.py`（`go list -deps` 真依赖图，间接依赖也算），本地 CI 第 2 步与 Actions job **同一份实现**；默认门禁 16 → 17 步 | 本机 17 步 16 通过/1 跳过/0 失败（126.1 s）；负向对照（把 platform 重新 import 回去 → exit 1） |
| 4 | UI 契约脚本 | ❌ `tests/ui/auth-flow.mjs` 硬编码 `C:/Users/constantine/...`，Linux/macOS runner 直接 `ENOENT` | 改 `new URL(..., import.meta.url)` 相对解析 |
| 5 | 生命周期用例 | ❌ 4 条用例写死 5 s 启动预算，`-race` 的 CI 上必超时（本机无 race ⇒ 一直绿） | 改 30 s + `CODEFREE_TEST_BOOT_TIMEOUT`，失败信息点明 race/冷缓存 |
| 6 | ACL 负向对照 | ❌ 前提不成立：GitHub Windows runner 的 `D:\a\_temp` 是受保护 DACL，新文件**没有**继承 ACE ⇒ 判据返回空、用例假红 | 改"先用 `HardenDir` 造可继承父目录"并加前置自检 |
| 7 | 上云结果 | ✅ `main` 14 提交 / 219 文件（仓库公开）；远端 `main` = 本地 `c31a532`；`.git/config` 无凭据残留（token 只走进程环境变量） | `git ls-remote`、GitHub API 文件树 219 blobs |

**本批改判**：`internal/auth` 的"不 import platform"从**声明**变成**有门禁的约束**（此前只是注释里的一句话，
而注释说的 `Persist` 选项在代码里并不存在——又一处文档自述不实）。
**遗留**：Actions 的 Go 版本、`setup-go` 缓存键、runner 上的 `-race` 时长都只验到"能跑通"，
未做长时间稳定性观察；`.github/workflows/ci.yml` 的 job 划分仍有三平台重复跑同一份单测的成本。

## 24. 第十七批复核（2026-12-12 第六轮：第二轮 CI 复核）

第二轮跑完，3 个 job 转绿（包边界、控制台契约、仓库守卫），剩下 5 个红全是
"**本机环境替我们把问题挡住了**"，不是产品功能坏了。

| # | 复核点 | 结论 | 证据 |
|---|---|---|---|
| 1 | `四平台交叉编译…本机冒烟`（windows/macos） | ❌ 就绪预算写死 15 s；runner 上"刚链接的二进制 + 冷缓存 + macOS 首次运行检查"超出预算，报出来是 `ready:false`——像制品起不来 | `scripts/build/build-matrix.py`：默认 60 s + `CODEFREE_WAIT_READY`，失败打印退出码与输出尾部 |
| 2 | `数据迁移与覆盖升级`（ubuntu） | ❌ 同一类：`服务未就绪` 也是 15 s 预算 | `scripts/gates/check-migration.py` 同步改；本机 11 项复跑通过 |
| 3 | 形态 B 桌面集成（windows） | ❌ 自启只认"启动文件夹脚本"。GitHub Windows runner 上 schtasks **成功**（有权限），脚本不存在 ⇒ 假红 | 改为脚本存在性 + `schtasks /Query /TN codefree2api` 两条一起判；落在计划任务时跳过"原样执行登录脚本"；新增"关闭后计划任务已删除" |
| 4 | 形态 B 桌面集成（macos） | ❌ `bundle.sh: line 146: VERSION）: unbound variable`——macOS 自带 bash 3.2 把紧跟的中文 `）` 当成变量名的一部分（`set -u` 直接退出）；Windows 的 Git Bash 同一行无事 | heredoc 里 `$VERSION` → `${VERSION}`；同文件另两处 `$ICON_SRC`/`$APP_DIR` 一起加花括号；`bash -n` + `--no-sign` 组装后 `快速开始.txt` 渲染为 `dev` |
| 5 | TC 覆盖 job | ❌ 两个问题叠加：① `parity.py` 只探测 `powershell`，Linux runner 只有 `pwsh` ⇒ 直接非零退出，TC-SET-06 记成失败；② 这 128 条里的脚本检查多数按 Windows 环境写成，放 ubuntu 上本来也验不了 | `parity.py` 依次探测 `powershell→pwsh→powershell.exe`，都缺则 **exit 3**；`coverage.py` 把 3 记"环境跳过"；job 改 `runs-on: windows-latest`（Linux 侧信号由三平台单测矩阵提供） |
| 6 | 清理与残留 | ⚠️ 上一轮失败留下的实例占着 7865/7393（`terminate` 之后仍在监听），把下一轮变成"起不来"的假红 | 冒烟改 `pick_free_port()` + `stop_process()`（terminate→kill→taskkill /T），并用"端口是否释放"做断言；本轮实测自动改用 7866，收尾断言通过 |
| 7 | 本机复核 | ✅ 迁移检查 11 项 / 对等检查 31 项 / 结果矩阵四平台 + 本机冒烟 / 桌面包冒烟 **54 项 0 失败** | 见《设计文档》§11 第 10–13 条 |

**本批改判**：把"CI 红 = 产品坏"这条默认假设改成"先分环境因素"。四处都是同一类错误——
**预算/路径/工具名写成了本机的事实**。也说明"本机 17 步全绿"只能证明本机能跑通，
跨平台信号必须靠 runner，而 runner 的第一次红几乎必然要花一轮去修"测试自身的可移植性"。
**遗留**：macOS 真机上的菜单栏、DMG 外观、签名仍未验（R-12）；Ubuntu 上 TC 覆盖不再跑，
"Linux 侧 TC 全绿"这件事**没有**被验证过（诚实地说是没测，不是通过）。

## 25. 第十八批复核（2026-12-12 第七轮：迁移检查红——一条真缺陷 + 检查自身的假绿）

第三轮里 8 个 job 只剩 3 个红，其中 ubuntu/macOS 的 `数据迁移与覆盖升级` 是**唯一一条真缺陷**。

| # | 复核点 | 结论 | 证据 |
|---|---|---|---|
| 1 | `数据内不含旧绝对路径`（ubuntu/macOS） | ❌ **产品侧真缺陷**：`store` 在"留档库已就绪"日志里写库文件绝对路径，而 `gateway.log` 本身就在数据目录里 ⇒ 目录搬走时旧机器路径被一起拷走，正是 TC-MIG-01/03 要防的 | `src/internal/store/store.go`：改为 `"file", filepath.Base(path)`；`gateway.log` 首行实测 `{"msg":"留档库已就绪","file":"codefree2api.db",...}` |
| 2 | 为什么本机 / Windows runner 一直是绿的 | ⚠️ **检查自身假绿**：Windows 把 `C:\...\cf-migrate-xxxx` 解析成 8.3 短名（`CONSTA~1\...\CF864F~1`），检查按长路径扫字节扫不到 ⇒ 同一泄漏 Linux 红、Windows 绿，纯属运气 | 负向对照：造"用短名写出的泄漏文件"，旧写法扫不到、新写法命中；`windows_short_path()` 用 `GetShortPathNameW`，长名/短名/两种分隔符都当针 |
| 3 | 同一泄漏会不会再回来 | ✅ 加了用例 | 新增 `src/internal/store/log_no_path_test.go`：`TestOpenLogsNoAbsolutePath` 断言日志不含数据目录绝对路径（含"为什么这条值得单独一条用例"的注释） |
| 4 | 本机复核 | ✅ 迁移检查 11 项全过；`go test ./internal/store` ok；短名负向对照通过（命中 + 不误报） | 见上 |
| 5 | 快照：日志里写绝对路径还有别处吗 | ✅ 顺带收掉 | 同文件"检测到原版留档库"那条告警也改为只记文件名 |
| 6 | 只修一处够不够 | ❌ 不够：第四轮 CI（759d830）ubuntu/macOS 仍红在 `gateway.log`，命中的是"授权文件权限已收紧"那条 | `cmd/server/run.go` 一次性把 5 个路径字段都改成 `filepath.Base`（`data_dir`/`sqlite_path`/`auth_file`×2/`local_auth_file`）；`TestRunLifecycle` 加"日志不得含数据目录绝对路径"断言 |

**本批改判**：这一条说明"检查通过"要能自证——**按长路径扫字节**这种写法在 Windows 上天然会漏，
而漏的方向恰好是"看起来更安全"（绿）。结论：凡是"扫某段文本找泄漏"的检查，必须穷举同一路径的
多种写法，并且要有一条"故意造泄漏"的负向对照，否则无从判断它是真的没泄漏、还是根本扫不到。
**遗留**：跨机器真机搬运（Windows↔macOS 实拷）仍需两台机器，本机只证明了"数据里没有路径绑定"。

## 26. 第十九批复核（2026-12-12 第八轮：全绿收尾）

| # | 复核点 | 结论 | 证据 |
|---|---|---|---|
| 1 | run `48986093610`（`b9a0144`）结论 | ✅ 10/10 job success，含「发布打包与 checksums」 | 14:33:17Z→14:39:58Z，6 分 41 秒 |
| 2 | 修复是否只让 CI 变绿（有没有放宽检查） | ✅ 没有：检查更严了（长名/短名/两种分隔符都扫），产品侧改的是"日志不写绝对路径" | `scripts/gates/check-migration.py`、`store.go`、`run.go` |
| 3 | 单测是否覆盖了同类回归 | ✅ 两条断言：`TestOpenLogsNoAbsolutePath`（store）、`TestRunLifecycle` 的"日志不得含数据目录绝对路径" | 见上 |
| 4 | 发布制品真的产出了吗 | ✅ 4 个 artifact：release（20.0 MB）、desktop-windows（16.2 MB）、desktop-macos（20.4 MB）、coverage（6.9 KB） | run artifacts API |

**本批改判**：这轮的价值不在"变绿"，而在**绿的原因被查清楚了**——一处产品缺陷 + 一处检查自身
的假绿，且两者都能用负向对照证明。四轮里每轮都只暴露一层，说明"本机 17 步全绿"对跨平台信号
几乎没有预测力，之后凡是跨平台行为都应先在 runner 上跑一遍再断言。
**遗留（比全绿更重要）**：macOS 真机运行时（菜单栏 R-12、Finder 图标观感、DMG 外观、
launchctl 登录触发、`open` 双击）仍未验；代码签名/公证未做；Windows↔macOS 真机互拷未验；
"Linux 侧 TC 覆盖真跑"未验（job 已固定在 windows-latest）。

## 27. 第二十批复核（2026-12-12 第九轮：RTM 状态清账）

用户问「还有未完成的需求吗」，查下来发现不是需求没做完，而是**文档比代码落后一代**。

| # | 复核点 | 结论 | 证据 |
|---|---|---|---|
| 1 | §3（AR 分配表）与附录 A 的「待开发」 | ❌ 22 条陈旧状态，与代码事实相反 | 逐条核对：控制台四文件注入、`/setup.sh`+`/setup.ps1` 全套动作、api-key 双模式、Makefile 目标、`HardenFile/HardenDir`、并发闸门、`Shutdown`、端口包装、CI 矩阵、`compare.py`、`tool_choice`、`previous_response_id`、environment 模式均已实现 |
| 2 | 两处「原计划没照做」是否如实写了 | ✅ 写了 | AR-017-03：`versioninfo.json` 未采用，图标由 `cmd/winres` 注入 `.rsrc`；AR-019-01：未建 `tests/e2e`，改由 `scripts/ci.py` 等承担 |
| 3 | SR-006-01（60s 提前刷新 + 并发只刷 1 次） | ✅ 实现且有用例 | `DefaultRefreshMargin = 60s`、`refreshMu` 单飞、`auth_test.go` 断言「并发刷新应合并为 1 次请求」 |
| 4 | TC-UI-08（Safari/Edge 回归） | ⏸ 环境项，不是代码缺口 | 控制台只用 ES2020 + 标准 DOM，Chrome 侧自动化已覆盖；Safari 需要 Mac |
| 5 | IR-018 括注「Windows ACL 待下一轮」 | ❌ 陈旧 | 已改为 v1.29.0 落地（纯 `syscall` DACL + `auth.SetHardener` 注入 + 9 项用例） |
| 6 | 清账后真正未完成的项 | ✅ 只剩三类 | ① codefree-o 自动导入（延后 M1）；② macOS 菜单栏 NSStatusItem（R-12）；③ 只能真机/人工验的一批（DMG 外观、双击 `open`、launchctl 登录触发、Finder 图标观感、Safari/Edge 回归、Windows↔macOS 实机互拷、签名与公证） |

**本批改判**：状态列长期不动的根因不是懒，而是**没有把"文档状态"纳入门禁**——代码有 CI 守着，
文档只靠人记得改。这次的代价是「一提问就发现二十多条假待办」，比漏写更糟：它会让人误判进度。
处置是给每条改写都挂可指认的证据（文件/函数/用例名），而不是把「待开发」一律改成「已关闭」。
**遗留**：仍没有自动化手段把「TC 状态」和「真实测试结果」绑起来（`coverage.py` 只做归属统计），
文档状态的准确性依旧依赖复核自觉。

## 28. 第二十一批复核（2026-12-12 第十轮：把「只能机器验」的四类真跑掉）

用户要求「对未完成的部分规划进行实现」。这轮没有加功能，只做两件事：把能机器验的验掉，
把不能验的写清楚由谁在哪台机器上关。规划见 `docs/design/remaining-work-plan.md`（30 项分四类）。

| # | 复核点 | 结论 | 证据 |
|---|---|---|---|
| 1 | 「控制台只在 jsdom 里测过」 | ✅ 真实 Edge 无头回归通过（正向 5/5，负向 4/4 全红） | `scripts/gates/check-console-browser.py`：起真服务 + `--headless=new --virtual-time-budget=8000 --dump-dom`；判据是首屏占位「正在加载最近请求…」被 app.js 换掉 |
| 2 | 负向对照为何不用「不存在的控制台路径」 | ⚠️ 那会恒真——原版对 `/console/<任意>` 都回 index.html | `internal/api/errors.go` 的深链接 SPA 回退；改用 `/healthz` 做对照，4 项断言全红 |
| 3 | 「干净机器解压即用」缺的那一半 | ✅ 制品只导入 `kernel32.dll`，无 CRT 依赖 | `scripts/gates/check-pe-imports.py` 手动解析 PE 导入表；负向对照用 `python.exe`（vcruntime140 + 5 个 api-ms-win-crt）能检出 |
| 4 | 链式回填/清理/120 条分页的「跨进程未测」 | ✅ 三例跨重启测试 | `src/cmd/server/restart_test.go`：同数据目录起→停→起，分别验链尾指回链首、120 条 limit=2 翻 60 页无重无漏、过期行被清而新行仍在 |
| 5 | 「`-race` 未跑」 | ❌ 表述只对本机成立 | CI 的 `build` job **三平台**早已 `go test ./... -race -count=1`；本机无 gcc，所以订正为「结论来自 CI，本机从未执行」，不是新增 job |
| 6 | 两个新脚本如何进门禁 | ✅ 已接入 `scripts/ci.py` | 新增 `peimports`、`console-browser` 两步；`Step.exit3_skip` 把退出码 3 映射为跳过——「本机没装浏览器」不是代码问题，不该染红门禁 |

**本批改判**：这轮最有价值的发现是第 5 条——**我们自己的台账把「本机没跑」误写成「没人跑」**，
于是凭空多出一条「待办」。凡写「未验证」之前，先问一句「在哪台机器上没验证」，比补测试更省。
其次是第 2 条：负向对照的输入选错会让检查恒真，这类「检查器的假绿」比产品缺陷更难发现。
**遗留**：仍需 macOS 真机才能关的 7 项、需人眼/资质的 6 项（见规划文档 §1.3/§1.4），
以及 2 项真代码缺口（codefree-o 自动导入、macOS 菜单栏）——它们不是本轮能靠「多写一个脚本」解决的。

**追加事故（同日）：接进 `ci.py` ≠ 接进 CI**。第一次真跑 `34c5b2d`（run `48993990348`）时，
三平台的「单元测试与构建」全红——`ci.yml` 是另一套步骤清单，根本不执行 `scripts/ci.py`，
所以「本机 18 步全绿」对 CI 没有任何约束力。补进 `build` job 后又红了一次，这次日志只有
「服务没起来」：脚本把子进程 stdout/stderr 丢了 `DEVNULL`，等于自愿放弃唯一能判断的信息。
三处改完（输出写 `gateway.out` 且失败时打印尾部、就绪预算 20s→60s 并可用
`CODEFREE_WAIT_READY` 放宽、等待循环里发现子进程已退出就立刻报退出码）之后，`411ada4`
的 run `48995062865` 与同一 commit 的第二次 attempt 均 **10/10 success**。
**同一个「就绪预算太紧」的坑这是第三次**（v1.29.2 的 `build-matrix.py` 与
`check-migration.py` 各一次），所以新脚本一律用 60s 默认值 + 环境变量覆盖，不再按个案调。

## 29. 复核：两个「真代码缺口」（2026-12-13）

用户把《剩余工作规划》§1.1 剩下的两行原样贴回来，等于问「这两项到底是做不到，还是没做」。
本轮逐条查证，一个推进到验收，一个拿到清晰的反面证据。

| # | 原判断 | 复核结论 | 证据 |
|---|---|---|---|
| 1 | macOS 菜单栏「Windows 上写不出可验证的 AppKit，等有 Mac 再做」（R-12） | ❌ 前提对、推论错 | 前提（Windows 上编不了 Objective-C）成立；但 `macos-latest` runner 能 `CGO_ENABLED=1 go build -tags desktop` 并真跑 `-desktop-selftest`，所以「没有可验证环境」是错的。已实现并在 CI 里验 |
| 2 | 菜单栏要 9 项自检（照抄 Windows 清单） | ⚠️ 实际做了 8 项，且第 8 项是负向对照 | 与 Windows 那份相比少了「命令表在弹菜单前就绪」——macOS 的派发是「下标 → 模型 → 动作」，不存在弹菜单时才建表的问题；多的那条是「`removeStatusItem` 后查不到」（GUI 接口极易恒真） |
| 3 | `desktop_stub.go` 约束改成 `!(desktop && windows) \|\| (desktop && darwin)` 就行（§9.3 原清单） | ❌ 会制造「编不过的交叉编译」 | 那样一来 `GOOS=darwin -tags desktop CGO_ENABLED=0` 既没有实现、stub 也被排除 → 未定义符号。改为 `... && cgo`：本机实测四种组合（无标签 / windows+desktop / darwin 无标签 / darwin+desktop+CGO=0）全部编过 |
| 4 | `bundle.sh` 保持 `CGO_ENABLED=0` 是「不让没装 Xcode 的 Mac 打不了包」 | ❌ 理由已失效 | 用 0 打出来的 `.app` 会静默回落到 stub——用户拿到「桌面版」却没有图标，且没有任何提示。改成 1，并把「需要 Command Line Tools」写进脚本头注释与安装指南 |
| 5 | codefree-o 自动导入：没有真实样本，任何实现都只能靠猜 | ✅ 现在有样本，且格式已解出 | 真实样本 `~/.codefree-o/.local/share/codefree.json`；blob = `v1:<iv 12B>:<ct 13B>:<tag 16B>`，AES-256-GCM，明文 13 字节可打印（`base64` 解出后逐段验过长度） |
| 6 | 密钥派生「逆向一下就有了」 | ❌ 1040 组 KDF 全未命中 | Go 脚本跑 PBKDF2-HMAC-SHA256（6 档迭代）× 密码 {userId `373814`、主机名、用户名、`codefree-o`、空串…} × 盐 {iv、`codefree-o`、`srvcloud`、`v1`、空…} + HKDF-SHA256 + 裸 SHA-256，nonce=iv、tag=末 16 字节：全部失败。CLI 侧 JS 被混淆（字符串数组 + 轮转解码器，目标区间内**没有 `atob`**，说明内联了自定义 base64），算法未读出 |
| 8 | 新增 `.m` 后「本机四种组合全绿」 | ❌ 假绿：非 darwin 宿主不把 .m 算进包 | 本机 `GOOS=darwin CGO_ENABLED=0 go build` 全过，推上去 macOS runner 立刻红：`Objective-C source files not allowed when not using cgo or SWIG: desktop_darwin.m`。修法是给 .m 加 `//go:build desktop && cgo`（Go 1.17 起对 .c/.m 生效），并新增 `scripts/gates/check-darwin-cgo-gating.py` 用 `go list` 断言四种构建的文件组合 |
| 7 | 「格式解出来了」能不能就写代码 | ❌ 不能 | 没有密钥派生就只能猜；**猜错的解密比「明说不支持」更坏**——它会静默把用户导入到错误账号，或把「解不开」误报成「格式不对」。行为保持：横幅/日志/告警三处明说「按 oauth 处理」 |

**本批改判**：第 1、3、4 条是同一类错误的三个切面——**把「我这台机器上做不到」写成「没有可验证的办法」**。
R-12 的决策记录里明写着「等有 Mac」，但真正缺的不是一台 Mac，而是「有人在 macOS 上跑构建」；
GitHub 的 macOS runner 一直都在，只是没人把它用起来。第 6 条则是反向的教训：
格式解出来会让人产生「快成了」的错觉，但密码学链路里**少一环就等于零**，此时诚实的
「不支持」比一个 90% 正确的解密更有价值。

**遗留**：`IR-005`/`SR-005-02`/`AR-005-02`/`A-13` 仍开放（缺密钥派生）；
macOS 菜单栏的人眼四项（图标观感、浏览器前置、深浅色反相、注销重登自启）仍需真机。

## 30. 事后校正（2026-12-15）

本节只记录本审计快照之后的事实变化，不改写上文当时的结论：

- **IR-005 已关闭**：§29 写作时「缺密钥派生」仍开放；后续版本已支持从 codefree-o 数据目录导入
  （含真实样本验证），RTM v1.30 起 `IR-005` / `SR-005-02` / `AR-005-02` / `A-13` 标为 ✅。§29 的
  「遗留」只代表 2026-12-13 当时状态。
- **`tests/console` 已废弃**：§4、§18 引用的 jsdom `smoke.mjs` / `auth-flow.mjs` 对应 v2.2 原生
  四文件；React + Vite 重构后资产已移除，现行前端测试在 `src/web/console-src/src/test/`（Vitest），
  旧脚本不再由 CI 执行。历史断言数字保留，不作为当前证据。
- **门禁与覆盖率快照已更新**：当前 `scripts/ci.py` 为 43 步，2026-12-16 本机 35 通过 / 0 失败 /
  8 环境跳过；覆盖率登记表为 87 `auto` / 28 `partial` / 4 `creds` / 7 `os` / 2 `gui`；上一轮完整执行 104 通过 /
  3 环境跳过，v1.54 的 `TC-SEC-04` 由单独 `go test ./internal/config` 验证。详见 `docs/reports/ci-report.md` 与 `docs/reports/coverage.md`。

## 31. 二轮清理（2026-12-15）

首轮清理提交后，又做了一遍"活跃陈述、当前数字、文档索引"的交叉核对，追加修正：

- **代码规模当前值**：`code-quality.md` 顶部从 1920 个函数校准为 **2381 个函数 / 0 超限 / 0 豁免**，
  重复代码 **0.60%（124/20680 行）**；历史首版数字保留在变更记录里。
- **注释审计口径**：`code-comment-audit.md` 顶部 90 文件 / 19455 行是首轮快照，补提示指向第十六批的
  **147 个 Go 文件 / 34983 行**，并注明旧的原生前端四资产已随 React 重构移除。
- **安装指南版本来源**：`install-and-deploy.md` 原写"打包脚本缺省 `dev`"，与脚本实际读取根 `VERSION`
  不符；改为 `VERSION` 为 SSOT、`make` 优先 `git describe`、无 tag 回退 `VERSION`，并同步 TC 覆盖日期。
- **脚本索引**：`scripts/README.md` 补 `build/package-windows.py` 与 `ci/` 下全部组合步骤
  （`build-and-probe`、`desktop-verify`、`package-macos`、`run-migration-import`、`run-soft-gate`）。
- **孤儿文档**：`deep-code-audit-2026-12-15.md` 此前无任何入口，已收录进 `docs/README.md` 的 L5
  清单，并在文末追加 staticcheck 已接入、2381 函数、覆盖率口径的后续校正。
- **状态矛盾**：`TC-DIFF-06` 在 RTM 的 SR 行已按 run `49071100389` 关闭，但 RTM 的 TC 表与
  设计文档 §12/§15 仍写“联调”；三处统一为 ✅ 关闭，并保留“本机只能出未对拍分支”的边界。
- **格式修复**：拆开 RTM 修订记录中粘在 v1.24 段尾的 `v1.23` 条目；对拍报告里的
  `scripts/check-platform-parity.py` 旧路径改为 `scripts/gates/`；剩余工作规划的版本头补上
  "v1.29.6 快照 + v1.30–v1.33 补记"。

验证：`make lint` 退出 0；Markdown 相对链接 0 处失效；`git diff --check` 无空白错误。

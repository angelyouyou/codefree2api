# 控制台前端契约测试（tests/console）

对 `src/web/console/` 的四个前端文件做**无浏览器**冒烟验证：用 jsdom 加载真实
`index.html`，注入真实 `app.js`，用受控 `fetch` 桩替换网关，逐条断言《设计与实现文档》
§16 的行为契约。不引入构建步骤，不改动被测代码。

两份脚本同住一个 package（一套依赖、一次安装）：

| 脚本 | 覆盖 | 断言数 |
|---|---|---|
| `smoke.mjs` | 七个视图渲染、`/healthz` 字段消费、模型列表、别名 PUT 载荷、历史搜索与详情弹窗、SSE 测试页、主题切换 | 48 |
| `auth-flow.mjs` | 授权链路：未授权首屏、点登录调 `start`、弹窗导航到 `/login/oauth/authorize`、2s 轮询带 `state`、`completed` 后停止、按钮翻转、用户脱敏、**粘贴回调 URL 完成登录**（成功/失败/空输入）、退出、无控制台错误 | 24 |
| `error-paths.mjs` | 异常路径：503/端点 5xx、流内 `error` 帧、请求中止、Markdown XSS、CRLF 跨 chunk、半帧收尾、`fetch` 抛 TypeError | 18 |

三份都是"jsdom + 受控 fetch 桩"，差别只在被测行为：`smoke.mjs` 看契约面，
`auth-flow.mjs` 看交互时序。曾经它们各自一个目录、各带一份
`package.json`（jsdom 还一个 ^26 一个 ^27）——同一件事两份依赖，版本迟早漂移，已合并。

- 用例来源：§16.1（七视图/hash 路由）、§16.2（11 个端点）、§16.3（授权交互）、
  §16.4（SSE 分帧）、§16.5（试聊视图）、§16.6（Markdown 安全）、§16.7（落地清单）。
- 覆盖 TC：TC-UI-01（控制台渲染与资源加载）、TC-UI-02（流式试聊 + reasoning 展示）、
  TC-UI-07（别名增删改）。
- 不覆盖：TC-UI-03~06（`/setup.sh` 生成与校验）——那部分属服务端 `internal/api` 与
  `docs/assets/baseline/setup*`，需 Go 侧实现后另测。

## 为什么不用浏览器

控制台是原生 ES2020 + `go:embed`，没有构建链。jsdom 能在 CI 里以毫秒级跑完全部断言，
并且**失败信息能精确到某个 DOM 节点**；真浏览器（Playwright 等）留给 §15 的端到端验收
（需要真实上游账号）。控制台在真 Chromium 里的首屏回归另有
`scripts/gates/check-console-browser.py`（CI 一步，环境缺浏览器时记跳过）。

## 运行

```bash
cd tests/console
npm install           # 仅 jsdom 一个 devDependency
npm test              # 44 项契约冒烟 = smoke.mjs
npm run test:auth     # 23 项授权链路 = auth-flow.mjs
npm run test:all      # 两份都跑（CI 里的用法）
```

Windows 上若 `node` 不在 PATH，可直接用任意 Node ≥ 20 执行。

## 当前结果

`smoke.mjs` 44/44 通过（2026-12-09），`auth-flow.mjs` 23/23 通过（2026-12-11）。

覆盖点（smoke）：

| 组 | 断言 |
|---|---|
| 壳与路由 | 初始视图、`#overview` 归一化、导航高亮、视图切换后 hash |
| 概览 | `/healthz` 字段渲染、chip 状态、用户 id 脱敏、并发/保留期、在线指示、最近请求、模型用量、并发柱状图与峰值文案 |
| 模型目录 | `/v1/models` 表行与能力标签、三个下拉填充、别名表加载、模型 ID 一键复制按钮 |
| 授权 | 已授权态标题、登录禁用/退出可用 |
| 主题 | `html.theme-dark` / `body.theme-dark` 与 `console-theme` cookie |
| 工具页 | 命令包含归一化基址、Codex 配置含模型、Windows 安装命令 |
| Chat | SSE 增量聚合、**仅消费 `reasoning_content`（三别名去重）**、usage 渲染、耗时、请求体 `stream:true`、思考过程角标与清空输出 |
| Responses | `response.created` 取 ID、`output_text.delta` 聚合、事件计数、usage、请求体 `store:true` |
| 历史 | 行数、搜索筛选、详情 dialog 打开与复制内容按钮 |
| 别名 | `PUT /console/api/aliases` 载荷形状 |
| 设置与关于 | 端口设置回显/保存/热切换跳转、目标地址实时预览、关于软件页版本/平台/本地构建时间 |
| 健壮性 | 全程无 `console.error`/jsdomError |

## 维护约定

- 断言失败以 `FAIL <名称> <- <实际值>` 打印并以退出码 1 结束，便于 CI 判断。
- 时间相关断言使用「等一个 2s 周期再验证」而不是假定时器：假的定时器会把
  "轮询间隔写错"这类真实缺陷掩盖掉（本次正是靠真实间隔发现了间隔与取消逻辑）。
- 桩数据必须与 §5.1.1 的上游怪癖一致（`finish_reason: ""`、独立 usage 分片、
  三别名 reasoning、`data: [DONE]`），改协议先改桩再改实现。
- 桩返回的 JSON 必须与 §6.2 契约**逐字段一致**；契约变更时先改桩，测试变红即为提醒。
- 新增前端端点时同步补断言，并更新 §16.2 端点表；两端不一致即视为契约破坏。
- 本测试**不**校验视觉，像素级比对见 §16.8 三层对齐法的"视觉"行。
- UTF-8 无 BOM、LF 换行（与仓库编码守卫一致）。

# 控制台前端测试（jsdom）

用 jsdom 加载**真实的** `src/web/console/{index.html,app.js}`，用受控 `fetch` 桩替代后端，
验证前端行为契约与"前端 ↔ 后端端点形状"是否一致。不引入构建步骤，不改动被测代码。

本目录只放**授权链路**的交互测试；七个视图的综合冒烟在 `tests/console/smoke.mjs`。

## 为什么不用浏览器

控制台是原生 ES2020 + `go:embed`，没有构建链。jsdom 能在 CI 里以毫秒级跑完全部断言，
并且**失败信息能精确到某个 DOM 节点**；真浏览器（Playwright 等）留给 §15 的端到端验收
（`tests/e2e`，需要真实上游账号）。

## 前置

- Node.js ≥ 20（开发机实测 v26）
- `npm install`（或 `pnpm install`）安装 `jsdom`

```bash
cd tests/ui
npm install
npm test          # = auth-flow.mjs
```

## 脚本职责

| 脚本 | 覆盖 | 断言数 |
|---|---|---|
| `auth-flow.mjs` | 未授权首屏、点登录调 `start`、弹窗导航到 `/login/oauth/authorize`、2s 轮询带 `state`、`completed` 后停止、按钮翻转、用户脱敏、**粘贴回调 URL 完成登录**（成功/失败/空输入）、退出、无控制台错误 | 23 |

`tests/console/smoke.mjs`（44 项）覆盖另外一层：七个视图渲染、`/healthz` 字段消费、
模型列表、别名 PUT 载荷、历史搜索与详情弹窗、SSE 测试页、主题切换。

## 约定

- 断言失败以 `FAIL <名称> <- <实际值>` 打印并以退出码 1 结束，便于 CI 判断。
- 时间相关断言使用「等一个 2s 周期再验证」而不是假定时器：假的定时器会把
  "轮询间隔写错"这类真实缺陷掩盖掉（本次正是靠真实间隔发现了间隔与取消逻辑）。
- 桩返回的 JSON 必须与 §6.2 契约**逐字段一致**；契约变更时先改桩，测试变红即为提醒。
- UTF-8 无 BOM、LF 换行（与仓库编码守卫一致）。

# 控制台前端契约测试（tests/console）

对 `src/web/console/` 的四个前端文件做**无浏览器**冒烟验证：用 jsdom 加载真实
`index.html`，注入真实 `app.js`，用受控 `fetch` 桩替换网关，逐条断言《设计与实现文档》
§16 的行为契约。

- 用例来源：§16.1（七视图/hash 路由）、§16.2（11 个端点）、§16.3（授权交互）、
  §16.4（SSE 分帧）、§16.5（试聊视图）、§16.6（Markdown 安全）、§16.7（落地清单）。
- 覆盖 UC：UC-UI-01（控制台渲染与资源加载）、UC-UI-02（流式试聊 + reasoning 展示）、
  UC-UI-07（别名增删改）。
- 不覆盖：UC-UI-03~06（`/setup.sh` 生成与校验）——那部分属服务端 `internal/api` 与
  `docs/assets/baseline/setup*`，需 Go 侧实现后另测。

## 运行

```bash
cd tests/console
pnpm install          # 仅 jsdom 一个 devDependency
node smoke.mjs        # 或 pnpm test
```

Windows 上若 `node` 不在 PATH，可直接用任意 Node ≥ 20 执行。

## 当前结果

44/44 通过（2026-12-09）。覆盖点包括：

| 组 | 断言 |
|---|---|
| 壳与路由 | 初始视图、`#overview` 归一化、导航高亮、视图切换后 hash |
| 概览 | `/healthz` 字段渲染、chip 状态、用户 id 脱敏、并发/保留期、在线指示、最近请求、模型用量、并发柱状图与峰值文案 |
| 模型目录 | `/v1/models` 表行与能力标签、三个下拉填充、别名表加载 |
| 授权 | 已授权态标题、登录禁用/退出可用 |
| 主题 | `body.theme-dark` 与 `console-theme` cookie |
| 工具页 | 命令包含归一化基址、Codex 配置含模型、Windows 安装命令 |
| Chat | SSE 增量聚合、**仅消费 `reasoning_content`（三别名去重）**、usage 渲染、耗时、请求体 `stream:true` |
| Responses | `response.created` 取 ID、`output_text.delta` 聚合、事件计数、usage、请求体 `store:true` |
| 历史 | 行数、搜索筛选、详情 dialog 打开 |
| 别名 | `PUT /console/api/aliases` 载荷形状 |
| 健壮性 | 全程无 `console.error`/jsdomError |

## 维护约定

- 桩数据必须与 §5.1.1 的上游怪癖一致（`finish_reason: ""`、独立 usage 分片、
  三别名 reasoning、`data: [DONE]`），改协议先改本文件再改实现。
- 新增前端端点时同步补断言，并更新 §16.2 端点表；两端不一致即视为契约破坏。
- 本测试**不**校验视觉，像素级比对见 §16.8 三层对齐法的"视觉"行。

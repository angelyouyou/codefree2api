# 控制台前端契约测试（tests/console，已废弃）

> **状态：已废弃，不再由 CI 执行。** 本目录的 `smoke.mjs`、`auth-flow.mjs`、`error-paths.mjs`
> 是 v2.2「原生四文件」阶段的 jsdom 冒烟脚本，读取 `src/web/console/{index.html,app.js}`。
> 控制台重构为 React 19 + Vite + Ant Design 6 后，这些静态资产已由 `src/web/console/dist/`
> 的构建产物替代，脚本现在会直接 `ENOENT` 失败；保留目录只为追溯历史断言。

## 现行测试在哪里

| 入口 | 内容 |
|---|---|
| `src/web/console-src/src/test/` | Vitest + Testing Library：页面、轮询、API 客户端、历史搜索等 41 例 |
| `npm --prefix src/web/console-src test` | 本地单元测试 |
| `npm --prefix src/web/console-src run test:coverage` | 单文件语句/分支覆盖率 ≥ 90% |
| `scripts/gates/check-console-browser.py` | 真 Chromium 首屏回归（无浏览器时记跳过） |

CI 的 `console-lint` / `console-test` 两步跑的是上面这套；`tests/console` 不在门禁里。

## 历史

- 这些脚本最初覆盖 §16.1~§16.7 的七视图、授权轮询、SSE 分帧、Markdown XSS 与异常路径，
  曾以 `smoke.mjs` 48 项、`auth-flow.mjs` 24 项、`error-paths.mjs` 18 项通过。
- 早期的另一份 jsdom 目录曾与 `tests/console/` 重复维护依赖，后来合并到本目录（ADR-0006）。
- React 重构后测试迁入前端工程；本目录不再新增用例，后续可整体删除。

# ADR-0006：tests/ 是黑盒脚本集合，不是第二个 Go module

- 状态：已接受
- 日期：2026-12-13
- 关联：ADR-0004（被本 ADR 废止第 2 条）、ADR-0001

> **后续变化（2026-12-15）**：控制台改为 React + Vite 后，`tests/console/` 的 jsdom 脚本
> 因所读静态资产被构建产物替代而废弃，前端测试迁到 `src/web/console-src/src/test/`（Vitest）。
> 本 ADR 的核心决策（`tests/` 不建 Go module、黑盒脚本优先）不变，仅具体前端测试位置变化。

## 背景

ADR-0004 在做目录规划时，把 `tests/` 定为独立 Go module（`module codefree2api/tests`，
`replace codefree2api => ../src`），理由是"测试以黑盒外部视角编写，天然避免测试代码反向依赖
内部实现"。设计意图没问题，但它假设了一件事：**`tests/` 里会写 Go 代码**。

实际演进的结果是：

- `go.work` 写的是 `use ./src ./tests`，可 `tests/go.mod` 在本机从未被创建过——
  目录里只有 `console/`（Node）、`diff/`、`setup/`（Python）、`coverage/`（JSON 数据）；
- 全部 Go 测试都住在 `src/` 包内（`_test.go`），走标准 `go test ./...`；
- 黑盒验证通过"起真进程 + HTTP 请求 + 读产物文件"完成，语言是 Python/Node，
  这些脚本**不可能** import `src/internal/*`，黑盒约束由语言边界本身保证，不需要 module 边界；
- 一个空的 `go.work` `use` 条目会让 IDE 报"目录里没有 go.mod"，`go work sync` 也要为不存在的
  module 维护 `go.work.sum`——纯粹是噪音。

换句话说：ADR-0004 要保护的属性（测试不依赖内部实现）真实存在，但保护它的不是 module 边界，
而是"测试根本不写 Go"。保留这个 module 等于保留一个永不使用的闸门，还要求每次 workspace 变动
都维护它。

## 决策

1. **`tests/` 不再有 `go.mod`**；`go.work` 只写 `use ./src`；
2. `tests/` 按语言与职责分目录，各自用本语言的方式运行：
   - `tests/console/`：Node + jsdom，一个 `package.json`（lock 入库），两个脚本
     `smoke.mjs`（44 项契约）与 `auth-flow.mjs`（23 项授权交互）；
   - `tests/diff/`：Python，与原版二进制逐字段对拍；
   - `tests/setup/`：Python + sh/ps1，安装器功能测试与双胞胎对拍；
   - `tests/coverage/registry.json`：128 条 TC 的判据与归属数据，由 `scripts/ops/coverage.py` 消费；
3. 新增黑盒验证**优先写脚本**，不为了"用 Go 写测试"而在 `tests/` 重新引入 module；
4. 原本分散在两个目录的前端测试合并进 `tests/console/`（一套 jsdom 依赖、一份 lock），
   不再为同一件事维护两份 `package.json`。

## 后果

- 好处：`go.work` 与实际目录一致；少一个 module 的 `go.sum`/`replace` 维护；
  `go test ./...` 的行为不再依赖"测试 module 是否被同步"；前端测试依赖只有一份，版本不会漂移。
- 代价：`tests/` 里如果将来真要写 Go 代码（例如需要复用 `net/http/httptest` 的进程内测试），
  得先在 `src/` 内建包级测试，或另起 ADR 论证——不能顺手加个 `go.mod` 就开工。
- 机器守卫：`scripts/gates/check-layout.py` 把 `tests/go.mod` 列为禁用路径，
  并要求 `go.work` 含 `use ./src` 且不含 `use ./tests`；`go.work.sum` 必须入库。

## 验证

- `go work edit -json` 只列出 `./src`；
- `python3 scripts/gates/check-layout.py` 通过（含"`tests/go.mod` 不存在"一条）；
- `cd tests/console && npm run test:all` → 44 + 23 全通过；
- CI 的 `console` 作业只在一个目录里安装依赖并跑 `npm run test:all`。

> **已废止（2026-12-13）**：本 ADR 的第 2 条（`tests/` 为独立 module）已被
> [ADR-0006](0006-tests-are-blackbox-scripts.md) 取代——`tests/` 下从未真正出现 Go 代码，
> 独立 module 只剩下一个空 `go.mod` 与 `replace` 的维护成本。第 1 条（源码集中在 `src/`）
> 与第 3 条（根目录分区）继续有效。正文保留原文，不追改。

# ADR-0004：源码集中于 src/，测试为独立 module

- 状态：已废止（2026-12-13，第 2 条由 ADR-0006 取代；第 1、3 条仍有效）
- 日期：2026-12-09
- 关联：ADR-0001、[ADR-0006](0006-tests-are-blackbox-scripts.md)

## 背景

工程目录需要同时容纳文档、前后端、部署、测试。Go 社区惯例是把 `cmd/`、`internal/` 放在仓库根。但本项目根目录还需突出 `docs/`、`build/`、`deploy/`、`dist/`，源码若平铺会淹没这些区域。

## 决策

1. **全部源码集中在 `src/`，`src/` 即 Go module 根**（`src/go.mod`，module `codefree2api`）；
2. **`tests/` 为独立 module**（`module codefree2api/tests`），通过
   `replace codefree2api => ../src` 引用主模块；
3. 根目录只保留：`README.md`、`Makefile`、`.gitignore`、`docs/`、`src/`、`tests/`、`build/`、`deploy/`、`scripts/`、`dist/`、`.github/`。

## 理由

- 源码集中，根目录语义清晰（文档 / 源码 / 测试 / 构建 / 部署 / 产物六区）；
- `tests` 独立 module 强制**黑盒视角**：只能通过 HTTP 与进程交互，无法误 import `internal` 私有实现，避免测试与实现耦合；
- 前端 `src/web/console/` 位于 module 内，`go:embed` 只能引用同目录树，位置正确；
- `make` 在根目录统一入口，内部 `cd src`，对使用者无感。

## 后果

- 所有 Go 命令需带目录（`cd src && ...`），已封装进 `Makefile` 与 `scripts/`；
- 两个 `go.sum`（`src/`、`tests/`）需分别 `go mod tidy`；
- IDE 需以 `src/` 为 Go workspace 根，或在根加 `go.work`（推荐：`go work use ./src ./tests`）。

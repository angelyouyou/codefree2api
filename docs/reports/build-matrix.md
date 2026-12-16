# 构建矩阵（四平台制品元数据校验）

> 生成于 `2026-12-16 16:56:12 +0800`；由 `scripts/build/build-matrix.py` 自动生成，勿手改。
> 判据：读 `go version -m` 断言内嵌 GOOS/GOARCH 与 CGO_ENABLED=0，按文件头魔数确认格式，本机架构可运行的目标再跑一次启动冒烟。

| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|---|
| `windows/amd64` | 14676992 | `af095e99b05349ab` | windows/amd64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/amd64 制品） |
| `windows/arm64` | 13656064 | `a2b2fad6dd588d6c` | windows/arm64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/arm64 制品） |
| `darwin/amd64` | 14682736 | `8994cbfe2d97bb95` | darwin/amd64 | 0 | ok（cffaedfe） | 通过（Rosetta 2（darwin/amd64 制品跑在 arm64 宿主上））：`/healthz` 200、`/v1/models` 4 条 |
| `darwin/arm64` | 13946130 | `7846e03335914b95` | darwin/arm64 | 0 | ok（cffaedfe） | 通过：`/healthz` 200、`/v1/models` 4 条、SIGTERM |

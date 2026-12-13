# 构建矩阵（四平台制品元数据校验）

> 生成于 `2026-12-13 21:47:12 +0800`；由 `scripts/build/build-matrix.py` 自动生成，勿手改。
> 判据：读 `go version -m` 断言内嵌 GOOS/GOARCH 与 CGO_ENABLED=0，按文件头魔数确认格式，本机架构可运行的目标再跑一次启动冒烟。

| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|---|
| `windows/amd64` | 13071360 | `adb166fd194cdc87` | windows/amd64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/amd64 制品） |
| `windows/arm64` | 12066816 | `3585fef9624eb1ae` | windows/arm64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/arm64 制品） |
| `darwin/amd64` | 13093504 | `b154c87d6e78ce00` | darwin/amd64 | 0 | ok（cffaedfe） | 通过（Rosetta 2（darwin/amd64 制品跑在 arm64 宿主上））：`/healthz` 200、`/v1/models` 4 条 |
| `darwin/arm64` | 12340354 | `a012d3ddd4a20e8f` | darwin/arm64 | 0 | ok（cffaedfe） | 通过：`/healthz` 200、`/v1/models` 4 条、SIGTERM |

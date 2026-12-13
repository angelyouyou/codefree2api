> 生成于 `2026-12-13 20:19:16 +0800`；由 `scripts/build/build-matrix.py` 自动生成，勿手改。

| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|---|
| `windows/amd64` | 13071360 | `ceb96f73cb4e8721` | windows/amd64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/amd64 产物） |
| `windows/arm64` | 12066816 | `f251f28af851a610` | windows/arm64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/arm64 产物） |
| `darwin/amd64` | 13093504 | `7cfe404a061d7df8` | darwin/amd64 | 0 | ok（cffaedfe） | 通过（Rosetta 2（darwin/amd64 产物跑在 arm64 宿主上））：`/healthz` 200、`/v1/models` 4 条 |
| `darwin/arm64` | 12340354 | `5cc76d5a953805b3` | darwin/arm64 | 0 | ok（cffaedfe） | 通过：`/healthz` 200、`/v1/models` 4 条、SIGTERM |

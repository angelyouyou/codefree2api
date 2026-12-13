> 生成于 `2026-12-13 20:00:27 +0800`；由 `scripts/build-matrix.py` 自动生成，勿手改。

| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|---|
| `windows/amd64` | 13068800 | `18831efac7b25981` | windows/amd64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/amd64 产物） |
| `windows/arm64` | 12064768 | `ff03bc0821147833` | windows/arm64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/arm64 产物） |
| `darwin/amd64` | 13089392 | `bd42f24c1f89ccff` | darwin/amd64 | 0 | ok（cffaedfe） | 通过（Rosetta 2（darwin/amd64 产物跑在 arm64 宿主上））：`/healthz` 200、`/v1/models` 4 条 |
| `darwin/arm64` | 12340338 | `41fe941e4f43b9ae` | darwin/arm64 | 0 | ok（cffaedfe） | 通过：`/healthz` 200、`/v1/models` 4 条、SIGTERM |

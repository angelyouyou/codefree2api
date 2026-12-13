| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|---|
| `windows/amd64` | 13066752 | `48c3738eac8788a8` | windows/amd64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/amd64 产物） |
| `windows/arm64` | 12061696 | `2bcf7d90eb536675` | windows/arm64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/arm64 产物） |
| `darwin/amd64` | 13085328 | `90d8002237b4d58d` | darwin/amd64 | 0 | ok（cffaedfe） | 通过（Rosetta 2（darwin/amd64 产物跑在 arm64 宿主上））：`/healthz` 200、`/v1/models` 4 条 |
| `darwin/arm64` | 12340354 | `f15abc6a7b4fedca` | darwin/arm64 | 0 | ok（cffaedfe） | 通过：`/healthz` 200、`/v1/models` 4 条、SIGTERM |

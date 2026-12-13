| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|---|
| `windows/amd64` | 12472832 | `67ff18a348f1f052` | windows/amd64 | 0 | ok（4d5a） | 通过：`/healthz` 200、`/v1/models` 4 条、terminate（Windows 无法投递 SIGTERM，退出码不断言） |
| `windows/arm64` | 11543040 | `2e8bce00a031c07a` | windows/arm64 | 0 | ok（4d5a） | 未执行（宿主是 windows/amd64，没有运行 windows/arm64 产物的手段） |
| `darwin/amd64` | 12461152 | `d70989a076dee08b` | darwin/amd64 | 0 | ok（cffaedfe） | 未执行（本机是 windows/amd64，无法运行 darwin/amd64 产物） |
| `darwin/arm64` | 11769106 | `25b3e1e6c0d5a412` | darwin/arm64 | 0 | ok（cffaedfe） | 未执行（本机是 windows/amd64，无法运行 darwin/arm64 产物） |

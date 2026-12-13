| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|---|
| `windows/amd64` | 12472832 | `d2c1509097ead988` | windows/amd64 | 0 | ok（4d5a） | 通过：`/healthz` 200、`/v1/models` 4 条、terminate（Windows 无法投递 SIGTERM，退出码不断言） |
| `windows/arm64` | 11543040 | `b217a8bbd2e2d90b` | windows/arm64 | 0 | ok（4d5a） | 未执行（宿主是 windows/amd64，没有运行 windows/arm64 产物的手段） |
| `darwin/amd64` | 12461152 | `89a6f13312dc5f59` | darwin/amd64 | 0 | ok（cffaedfe） | 未执行（本机是 windows/amd64，无法运行 darwin/amd64 产物） |
| `darwin/arm64` | 11769106 | `23cb6e718f1673ae` | darwin/arm64 | 0 | ok（cffaedfe） | 未执行（本机是 windows/amd64，无法运行 darwin/arm64 产物） |

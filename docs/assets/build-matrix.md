| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|---|
| `windows/amd64` | 12412928 | `8a0add5139da806d` | windows/amd64 | 0 | ok（4d5a） | 通过：`/healthz` 200、`/v1/models` 4 条、terminate（Windows 无法投递 SIGTERM，退出码不断言） |
| `windows/arm64` | 11488768 | `9ca70eca4809fa0f` | windows/arm64 | 0 | ok（4d5a） | 未执行（本机是 windows/amd64，无法运行 windows/arm64 产物） |
| `darwin/amd64` | 12415552 | `c38f6d8c99ac1780` | darwin/amd64 | 0 | ok（cffaedfe） | 未执行（本机是 windows/amd64，无法运行 darwin/amd64 产物） |
| `darwin/arm64` | 11735506 | `aa77d3a6d0e5ac78` | darwin/arm64 | 0 | ok（cffaedfe） | 未执行（本机是 windows/amd64，无法运行 darwin/arm64 产物） |

| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|---|
| `windows/amd64` | 12431360 | `37dae2a10ec56638` | windows/amd64 | 0 | ok（4d5a） | 通过：`/healthz` 200、`/v1/models` 4 条、terminate（Windows 无法投递 SIGTERM，退出码不断言） |
| `windows/arm64` | 11506176 | `5d57f3ce8cff5d6b` | windows/arm64 | 0 | ok（4d5a） | 未执行（本机是 windows/amd64，无法运行 windows/arm64 产物） |
| `darwin/amd64` | 12419712 | `97e1b8583cbf10b4` | darwin/amd64 | 0 | ok（cffaedfe） | 未执行（本机是 windows/amd64，无法运行 darwin/amd64 产物） |
| `darwin/arm64` | 11735570 | `4fa55954dab431cd` | darwin/arm64 | 0 | ok（cffaedfe） | 未执行（本机是 windows/amd64，无法运行 darwin/arm64 产物） |

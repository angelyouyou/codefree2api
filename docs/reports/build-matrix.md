| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |
|---|---|---|---|---|---|---|
| `windows/amd64` | 13068800 | `b52fff8b5f79d7d0` | windows/amd64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/amd64 产物） |
| `windows/arm64` | 12064768 | `c136ee273c42b388` | windows/arm64 | 0 | ok（4d5a） | 未执行（本机是 darwin/arm64，无法运行 windows/arm64 产物） |
| `darwin/amd64` | 13089424 | `44f9c89cb6f5bafb` | darwin/amd64 | 0 | ok（cffaedfe） | 通过（Rosetta 2（darwin/amd64 产物跑在 arm64 宿主上））：`/healthz` 200、`/v1/models` 4 条 |
| `darwin/arm64` | 12340370 | `73d1a4a1da3d1b6d` | darwin/arm64 | 0 | ok（cffaedfe） | 通过：`/healthz` 200、`/v1/models` 4 条、SIGTERM |

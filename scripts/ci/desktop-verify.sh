#!/usr/bin/env bash
# 桌面端无标签回退、desktop 单测，以及 macOS 下的 CGO AppKit 构建与自检。
set -euo pipefail

mode="${1:-stub-and-desktop}"
server_name="$(python3 -c 'import sys; sys.path.insert(0, "scripts"); import layout; print(layout.server_name())')"

(
    cd src
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o ../dist/staging/desktop/plain/"$server_name" ./cmd/server
    CGO_ENABLED=0 go test ./internal/desktopapp -run 'TestStubDesktopRunReturnsImmediately' -count=1
    CGO_ENABLED=0 go build -trimpath -tags desktop -ldflags "-s -w" -o ../dist/staging/desktop/tagged/"$server_name" ./cmd/server
    CGO_ENABLED=0 go vet -tags desktop ./...
    CGO_ENABLED=0 go test -tags desktop ./internal/desktopapp ./internal/desktop -count=1
)

if [ "$mode" = "macos" ]; then
    (
        cd src
        CGO_ENABLED=1 go build -trimpath -tags desktop -ldflags "-s -w" -o ../dist/staging/desktop/macos/"$server_name" ./cmd/server
        CGO_ENABLED=1 go vet -tags desktop ./...
    )
    bash scripts/ci/run-soft-gate.sh "菜单栏自检因环境不具备（无图形会话）而跳过" ./dist/staging/desktop/macos/"$server_name" -desktop-selftest
fi

#!/usr/bin/env bash
# 本机热启动（macOS）：编译到 dist 并前台运行，自动打开控制台
set -euo pipefail
LISTEN="${1:-127.0.0.1:7864}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
OS="$(cd "$ROOT/src" && go env GOOS)"; ARCH="$(cd "$ROOT/src" && go env GOARCH)"
OUT="$ROOT/dist/bin/$OS-$ARCH"; mkdir -p "$OUT"
( cd "$ROOT/src" && go build -trimpath -ldflags "-s -w" -o "$OUT/codefree2api-server" ./cmd/server )
( sleep 2; open "http://$LISTEN/console" >/dev/null 2>&1 || true ) &
exec "$OUT/codefree2api-server" --listen-addr "$LISTEN"

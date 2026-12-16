#!/usr/bin/env bash
# 本机热启动（macOS）：编译到 dist 并前台运行，自动打开控制台
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
PRODUCT_JSON="$ROOT/packaging/product.json"
BIN_NAME="$(sed -n 's/.*"binary_name":[[:space:]]*"\([^"]*\)".*/\1/p' "$PRODUCT_JSON")"
PORT="$(sed -n 's/.*"default_port":[[:space:]]*\([0-9]*\).*/\1/p' "$PRODUCT_JSON")"
LISTEN="${1:-127.0.0.1:$PORT}"
OS="$(cd "$ROOT/src" && go env GOOS)"; ARCH="$(cd "$ROOT/src" && go env GOARCH)"
OUT="$ROOT/dist/bin/$OS-$ARCH"; mkdir -p "$OUT"
( cd "$ROOT/src" && go build -trimpath -ldflags "-s -w" -o "$OUT/$BIN_NAME" ./cmd/server )
( sleep 2; open "http://$LISTEN/console" >/dev/null 2>&1 || true ) &
exec "$OUT/$BIN_NAME" --listen-addr "$LISTEN"

#!/usr/bin/env bash
# uninstall-autostart.sh —— 关闭 macOS 登录自启（LaunchAgent）。
#
# 同 install-autostart.sh：逻辑只在程序里（`-apply-autostart off` 会卸载并删掉 plist，
# 再兜底 `launchctl remove`）。脚本不重复实现，避免两份行为漂移。
#
# 用法：
#   bash uninstall-autostart.sh                            # 用同目录的 codefree2api-server
#   bash uninstall-autostart.sh ./codefree2api-server      # 指定命令行版二进制
#   bash uninstall-autostart.sh /Applications/CodeFree\ 2API.app
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
PRODUCT_JSON="$ROOT/packaging/product.json"
product_field() {
    sed -n "s/.*\"$1\":[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p" "$PRODUCT_JSON"
}
BINARY_NAME="$(product_field binary_name)"
DISPLAY_NAME="$(product_field display_name)"

resolve_exe() {
    local arg="${1:-}"
    if [ -z "$arg" ]; then
        local here
        here="$(cd "$(dirname "$0")" && pwd)"
        if [ -x "$here/$BINARY_NAME" ]; then
            printf '%s\n' "$here/$BINARY_NAME"
            return 0
        fi
        arg="/Applications/$DISPLAY_NAME.app"
    fi
    case "$arg" in
        *.app) printf '%s\n' "$arg/Contents/MacOS/$BINARY_NAME" ;;
        *) printf '%s\n' "$arg" ;;
    esac
}

EXE="$(resolve_exe "${1:-}")"

if [ ! -x "$EXE" ]; then
    echo "错误：找不到可执行文件 $EXE" >&2
    echo "      命令行版请把二进制路径作为参数传入，或用 make app 生成 .app。" >&2
    exit 2
fi

exec "$EXE" -apply-autostart off

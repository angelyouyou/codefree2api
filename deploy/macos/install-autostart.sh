#!/usr/bin/env bash
# install-autostart.sh —— 开启 macOS 登录自启（LaunchAgent）。
#
# 本脚本只是 `codefree2api-server -apply-autostart on` 的包装：
# 自启的 plist 生成、launchctl 加载/卸载都在程序里（internal/autostart），
# 脚本再写一遍 XML 必然漂移（改个参数只改一边）。脚本存在的意义只有两个：
#   1) 用户可以双击/一条命令搞定，不记参数；
#   2) .app 用户可以直接把应用包路径丢进来。
#
# 用法：
#   bash install-autostart.sh                                  # 用同目录的 codefree2api-server
#   bash install-autostart.sh ./codefree2api-server            # 指定命令行版二进制
#   bash install-autostart.sh /Applications/CodeFree\ 2API.app # 指定 .app
#   bash install-autostart.sh --status                         # 查询当前状态
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
PRODUCT_JSON="$ROOT/packaging/product.json"
product_field() {
    sed -n "s/.*\"$1\":[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p" "$PRODUCT_JSON"
}
BINARY_NAME="$(product_field binary_name)"
DISPLAY_NAME="$(product_field display_name)"

# 支持三种目标：不给参数（同目录二进制）、直接给二进制、给 .app 包。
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

if [ "${1:-}" = "--status" ]; then
    exec "$EXE" -print-autostart status
fi

if [ ! -x "$EXE" ]; then
    echo "错误：找不到可执行文件 $EXE" >&2
    echo "      命令行版请把二进制路径作为参数传入，或用 make app 生成 .app。" >&2
    exit 2
fi

exec "$EXE" -apply-autostart on

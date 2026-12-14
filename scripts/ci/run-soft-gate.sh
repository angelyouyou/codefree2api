#!/usr/bin/env bash
# 执行带"退出码 3 = 环境不具备跳过"约定的门禁命令。
set -uo pipefail

msg="${1:?用法: run-soft-gate.sh <skip-notice> <cmd...>}"
shift

"$@"
code=$?
if [ "$code" -eq 3 ]; then
    echo "::notice::$msg"
    exit 0
fi
exit "$code"

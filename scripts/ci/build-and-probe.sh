#!/usr/bin/env bash
# 四平台交叉编译、产物存在检查、自迁移导出、黑盒探测及平台专项校验。
set -euo pipefail

os_tag="${1:?用法: build-and-probe.sh <windows-latest|macos-latest> [version]}"
# 与发布作业共用 scripts/ci/release-version.sh；本机没有 GitHub 上下文时回退根目录 VERSION。
ver="${2:-$(bash scripts/ci/release-version.sh 2>/dev/null || tr -d ' \t\r\n' < VERSION)}"

python scripts/build/build-matrix.py --version "$ver"
bin=$(python scripts/build/hostbin.py)
test -f "$bin" || { echo "::error::矩阵步骤没有产出 $bin"; exit 1; }

python scripts/gates/check-migration.py --bin "$bin"
python scripts/gates/check-migration.py --bin "$bin" --export "dist/staging/migration/fixture-${os_tag}.tar.gz"
python scripts/ops/probe-platform.py --bin "$bin"

if [ "$os_tag" = "windows-latest" ]; then
    python scripts/gates/check-firewall.py --bin "$bin"
elif [ "$os_tag" = "macos-latest" ]; then
    python scripts/gates/check-soak.py --bin "$bin" --duration 30 --rps 40 --concurrency 6
fi

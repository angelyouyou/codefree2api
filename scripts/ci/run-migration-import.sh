#!/usr/bin/env bash
# 解包跨平台迁移夹具并在本机二进制上启动验证，随后执行篡改清单的负向对照。
set -euo pipefail

fixture="${1:?用法: run-migration-import.sh <fixture.tar.gz> [bin]}"
bin="${2:-$(python scripts/build/hostbin.py)}"

python scripts/gates/check-migration.py --bin "$bin" --import "$fixture"

dir="$(dirname "$fixture")"
cp "$fixture" "$dir/tampered.tar.gz"
cp "$fixture.json" "$dir/tampered.tar.gz.json"
python scripts/release/tamper-manifest.py "$dir/tampered.tar.gz.json"
python scripts/gates/check-migration.py --bin "$bin" --import "$dir/tampered.tar.gz" --expect-fail

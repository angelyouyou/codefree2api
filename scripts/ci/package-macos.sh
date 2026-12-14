#!/usr/bin/env bash
# 打包 macOS .app + DMG，并回读校验 DMG 布局。
set -euo pipefail

ver="${1:?用法: package-macos.sh <version>}"
bash packaging/macos/bundle.sh --version "$ver" --out dist/release --stage dist/staging/macos
python scripts/gates/check-dmg-layout.py dist/release

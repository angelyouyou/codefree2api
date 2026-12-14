#!/usr/bin/env bash
# 四平台发布打包、合并 Windows setup.exe 并追加 SHA-256 校验和。
set -euo pipefail

ver="ci-${GITHUB_SHA::7}"
if [[ "${GITHUB_REF:-}" == refs/tags/* ]]; then
    ver="${GITHUB_REF_NAME}"
fi

python scripts/release/make-release.py --version "$ver"
find dist/staging/desktop-win -name "*_desktop_setup.exe" -exec cp {} dist/release/ \;
(cd dist/release && sha256sum *_desktop_setup.exe >> checksums.txt)
ls -lh dist/release/codefree2api_*

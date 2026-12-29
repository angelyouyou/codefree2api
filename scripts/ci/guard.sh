#!/usr/bin/env bash
# 仓库前置静态守卫（编码 / 需求追踪 / 布局 / SSOT / 注释 / 复杂度 / 魔鬼数字 / 重复代码）。
set -euo pipefail

PYTHON="${PYTHON:-python3}"

bash scripts/gates/check-encoding.sh
bash scripts/ci/release-version.sh --self-test
"$PYTHON" scripts/gates/check-traceability.py
"$PYTHON" -m compileall -q scripts packaging
"$PYTHON" scripts/gates/check-layout.py --self-test
"$PYTHON" scripts/gates/check-layout.py
"$PYTHON" scripts/gates/check-audit-regressions.py --self-test
"$PYTHON" scripts/gates/check-audit-regressions.py
"$PYTHON" scripts/gates/check-msi-pipeline.py
"$PYTHON" scripts/gates/check-version-ssot.py
"$PYTHON" scripts/build/sync-product.py --check
"$PYTHON" scripts/gates/check-user-docs.py
"$PYTHON" tests/packaging/test_package_docs.py
"$PYTHON" scripts/gates/check-winres.py --go go
(cd src && go test ./internal/docaudit/ -run TestCommentRules -count=1)
"$PYTHON" scripts/gates/check-complexity.py --go go
"$PYTHON" scripts/gates/check-go-magic.py
"$PYTHON" scripts/gates/check-duplication.py

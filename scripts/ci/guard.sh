#!/usr/bin/env bash
# 仓库前置静态守卫（编码 / 需求追踪 / 布局 / SSOT / 注释 / 复杂度 / 魔鬼数字 / 重复代码）。
set -euo pipefail

bash scripts/gates/check-encoding.sh
bash scripts/ci/release-version.sh --self-test
python scripts/gates/check-traceability.py
python -m compileall -q scripts packaging
python scripts/gates/check-layout.py --self-test
python scripts/gates/check-layout.py
python scripts/gates/check-audit-regressions.py --self-test
python scripts/gates/check-audit-regressions.py
python scripts/gates/check-version-ssot.py
(cd src && go test ./internal/docaudit/ -run TestCommentRules -count=1)
python scripts/gates/check-complexity.py --go go
python scripts/gates/check-go-magic.py
python scripts/gates/check-duplication.py

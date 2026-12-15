#!/usr/bin/env bash
# Go 核心后端单元测试（-race）、覆盖率门禁、静态检查与 CGO 门控。
set -euo pipefail

(cd src && go test ./... -race -count=1)
python scripts/gates/check-go-coverage.py
(cd src && go vet ./... && test -z "$(gofmt -l .)" || { gofmt -l .; exit 1; })
python scripts/gates/check-darwin-cgo-gating.py
python scripts/gates/check-audit-regressions.py --self-test
python scripts/gates/check-audit-regressions.py

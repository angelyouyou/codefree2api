#!/usr/bin/env bash
# 前端 OpenAPI 契约防漂移、8 项质量门禁与 Vite 构建。
set -euo pipefail

cd src/web/console-src
npm ci --no-audit --no-fund
(cd ../.. && go test ./internal/api -run 'OpenAPI' -count=1)
(cd ../.. && go run ./cmd/openapi)
npm run gen:api
git diff --exit-code openapi.json src/api/generated
npm run check:i18n
npm run typecheck
npm run lint
npm run lint:deps
npm run check:comments
npm run check:dup
npm run audit
npm run test:coverage
npm run build

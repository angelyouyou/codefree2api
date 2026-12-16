#!/usr/bin/env bash
# 前端 OpenAPI 契约防漂移、8 项质量门禁与 Vite 构建。
set -euo pipefail

cd src/web/console-src
npm ci --no-audit --no-fund

# 先构建 dist：src/web/console/embed.go 用 `//go:embed all:dist` 内嵌前端，
# 新检出没有 dist 时，下面任何 go test/go run 都会在编译期失败。
# 构建完成后再用后端导出重新生成 OpenAPI 客户端，并用 git diff 断言没有漂移；
# 若 diff 为空，这里的 dist 就是与当前 generated 源码一致的最终产物。
npm run build

(cd ../.. && go test ./internal/api -run 'OpenAPI' -count=1)
(cd ../.. && go run ./cmd/openapi)
npm run gen:api
git diff --exit-code openapi.json src/api/generated
npm run check:i18n
npm run check:fonts
npm run typecheck
npm run lint
npm run lint:deps
npm run check:comments
npm run check:dup
npm run audit
npm run test:coverage

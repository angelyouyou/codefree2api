# CodeFree2API 跨平台构建入口
# 用法：make <target>，在仓库根执行；Go 命令内部 cd src。
# Windows 无 make 时用 scripts/dev/dev.ps1 或直接 go build。

SHELL := /bin/bash
ARCH ?= amd64
VERSION ?= $(shell tr -d ' \t\r\n' < VERSION)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
BIN_NAME := $(shell sed -n 's/.*"binary_name":[[:space:]]*"\([^"]*\)".*/\1/p' packaging/product.json)
DISPLAY_NAME := $(shell sed -n 's/.*"display_name":[[:space:]]*"\([^"]*\)".*/\1/p' packaging/product.json)
ARTIFACT_PREFIX := $(shell sed -n 's/.*"artifact_prefix":[[:space:]]*"\([^"]*\)".*/\1/p' packaging/product.json)
APP_NAME := $(DISPLAY_NAME).app
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.buildTime=$(BUILD_TIME)
GOFLAGS := -trimpath

ifeq ($(OS),Windows_NT)
	EXE := .exe
else
	EXE :=
endif

STATICCHECK := $(shell command -v staticcheck 2>/dev/null || printf '%s/bin/staticcheck' "$$(go env GOPATH)")
HOST_OS   := $(shell cd src && go env GOOS)
HOST_ARCH := $(shell cd src && go env GOARCH)
DIST      := dist
BIN       := $(DIST)/bin
STAGE     := $(DIST)/staging
REPORT    := $(DIST)/reports
OUT       := $(DIST)/release

.PHONY: all console-build gen-api build build-all universal app win-package win-package-py desktop-check icons sync-version sync-product sync-docs release test matrix migrate-test diff-test diff-test-keep lint trace-check coverage ci fmt tidy clean help

all: build

## 导出后端 OpenAPI 3.0.3 规范并生成前端 Orval 客户端
gen-api:
	cd src && go run ./cmd/openapi
	npm --prefix src/web/console-src run gen:api

CONSOLE_SRCS := $(shell find src/web/console-src/src src/web/console-src/index.html src/web/console-src/package.json src/web/console-src/package-lock.json src/web/console-src/vite.config.ts -type f 2>/dev/null)

## 前端控制台构建（React + Vite + Ant Design 6 -> src/web/console/dist）
.PHONY: console-build
console-build:
	@if [ ! -d src/web/console-src/node_modules ]; then cd src/web/console-src && npm ci; fi
	cd src/web/console-src && npm run build

src/web/console/dist/index.html: $(CONSOLE_SRCS)
	@if [ ! -d src/web/console-src/node_modules ]; then cd src/web/console-src && npm ci; fi
	cd src/web/console-src && npm run build

## 本平台构建
build: src/web/console/dist/index.html
	cd src && CGO_ENABLED=0 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" \
	  -o ../$(BIN)/$(HOST_OS)-$(HOST_ARCH)/$(BIN_NAME)$(EXE) ./cmd/server

## 全平台 CLI（CGO=0，可在任意机器交叉编译）
build-all: src/web/console/dist/index.html
	cd src && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o ../$(BIN)/windows-amd64/$(BIN_NAME).exe ./cmd/server
	cd src && CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o ../$(BIN)/windows-arm64/$(BIN_NAME).exe ./cmd/server
	cd src && CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o ../$(BIN)/darwin-arm64/$(BIN_NAME)   ./cmd/server
	cd src && CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o ../$(BIN)/darwin-amd64/$(BIN_NAME)   ./cmd/server

## macOS universal（仅 macOS）
universal: build-all
	lipo -create $(BIN)/darwin-arm64/$(BIN_NAME) $(BIN)/darwin-amd64/$(BIN_NAME) \
	  -output $(BIN)/darwin-universal/$(BIN_NAME)

## macOS .app + DMG（真打包仅 macOS；其他平台用 DRY=1 检查脚本逻辑）
## 注意：macOS 菜单栏已实现（desktop_darwin.m / AppKit NSStatusItem，需 CGO_ENABLED=1）；
## 在 macOS 上打包会用 CGO=1 编出「带菜单栏、无 Dock」的 .app，并出 DMG（ad-hoc 签名、未公证）。
app: src/web/console/dist/index.html
	bash packaging/macos/bundle.sh --version "$(VERSION)" --out "$(OUT)" --stage "$(STAGE)/macos" $(if $(DRY),--dry-run,)

## macOS .app 离线组装 + 结构校验（任意平台可跑；不签名、不出 DMG）
## 校验项见 scripts/gates/check-macos-bundle.py 表头（7 项断言 + 3 个负向对照）
app-assemble:
	bash packaging/macos/bundle.sh --version "$(VERSION)" --out "$(OUT)" --stage "$(STAGE)/macos" --no-sign
	python3 scripts/gates/check-macos-bundle.py --app "$(STAGE)/macos/$(APP_NAME)" --version "$(VERSION)"

## Windows zip（带托盘 + -H windowsgui，打包后回读校验 PE 子系统）
win-package: src/web/console/dist/index.html
	powershell -NoProfile -ExecutionPolicy Bypass -File packaging/windows/package.ps1 -Version "$(VERSION)" -Arch "$(ARCH)" -OutDir "$(OUT)"

## 同上，但不依赖 PowerShell：macOS/Linux 上交叉编译 + Python 打包，产物同名同结构。
## 包内文本（快速开始.txt、两个自启 .cmd）仍从 package.ps1 提取，不另存一份。
win-package-py: src/web/console/dist/index.html
	python3 scripts/build/package-windows.py --version "$(VERSION)" --arch all --out "$(OUT)"

## 桌面外壳编译检查（不需要 Windows 运行时；CI 用）
desktop-check: src/web/console/dist/index.html
	cd src && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags desktop $(GOFLAGS) \
	  -ldflags "$(LDFLAGS)" -o ../$(BIN)/windows-amd64/$(ARTIFACT_PREFIX)-desktop.exe ./cmd/server
	cd src && GOOS=darwin GOARCH=arm64 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" \
	  -o ../$(BIN)/darwin-arm64/$(BIN_NAME) ./cmd/server

## 四平台构建矩阵：构建 + 元数据/格式校验 + 本机冒烟 + 留证
matrix:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/build/build-matrix.py \
	  --version "$(VERSION)" --markdown docs/reports/build-matrix.md

## 发布打包：四平台归档 + checksums.txt + 篡改自检
release:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/release/make-release.py --version "$(VERSION)"

## 数据迁移与覆盖升级检查：搬目录 + 换二进制，扫绝对路径泄漏
migrate-test: src/web/console/dist/index.html
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/gates/check-migration.py \
	  --bin "$(BIN)/$(HOST_OS)-$(HOST_ARCH)/$(BIN_NAME)$(EXE)"

## 测试
test: src/web/console/dist/index.html
	cd src && go test ./... -race

## 与原版逐字段对拍（需要原版可执行文件；REF 指向它）
diff-test: src/web/console/dist/index.html
	cd src && CGO_ENABLED=0 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" \
	  -o ../$(BIN)/$(HOST_OS)-$(HOST_ARCH)/$(BIN_NAME)$(EXE) ./cmd/server
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" tests/diff/run.py \
	  --ref "$${REF:?用法：make diff-test REF=/路径/$(BIN_NAME).exe}" \
	  --ours "$(BIN)/$(HOST_OS)-$(HOST_ARCH)/$(BIN_NAME)$(EXE)" --python "$$PYTHON"

## 同上，但保留临时目录与两边原始结果（排查差异时用）
diff-test-keep:
	cd src && CGO_ENABLED=0 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" \
	  -o ../$(BIN)/$(HOST_OS)-$(HOST_ARCH)/$(BIN_NAME)$(EXE) ./cmd/server
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" tests/diff/run.py --keep \
	  --ref "$${REF:?用法：make diff-test-keep REF=/路径/$(BIN_NAME).exe}" \
	  --ours "$(BIN)/$(HOST_OS)-$(HOST_ARCH)/$(BIN_NAME)$(EXE)" --python "$$PYTHON"

## 安装器功能测试（隔离 HOME + mock 网关；PYTHON 指向本机 python3）
setup-test: src/web/console/dist/index.html
	PYTHON=$${PYTHON:-python3} bash tests/setup/run.sh

## 安装器 Windows 功能测试（PowerShell 版，需 powershell.exe 或 pwsh）
setup-test-ps1:
	PYTHON=$${PYTHON:-python3} powershell -NoProfile -ExecutionPolicy Bypass -File tests/setup/run.ps1

## 两个安装器的等价性对拍（sh vs ps1，双胞胎 HOME）
setup-parity:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" tests/setup/parity.py

## 测试用例覆盖报告（TC）：128 条逐条归属 + 真跑可执行检查 + 写 docs/reports/coverage.md
coverage:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/ops/coverage.py --run --write docs/reports/coverage.md

## 版本：把根目录 VERSION 播种到 winres / manifest / Inno / 前端，并重建 .syso
sync-version:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/build/sync-version.py
	cd src && go run ./cmd/winres
	@echo "提示：改了 VERSION 记得一起提交派生文件与 src/cmd/server/rsrc_windows_*.syso"

## 用户文档：把手册与 CHANGELOG 同步到控制台内嵌内容与随包离线文本
sync-docs:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/build/sync-user-docs.py

## 产品元数据：把 packaging/product.json 播种到 Go/TS/Inno/WiX，并重建 .syso
sync-product:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/build/sync-product.py
	cd src && go run ./cmd/winres
	@echo "提示：改了产品名/二进制名/安装目录记得一起提交派生文件与 src/cmd/server/rsrc_windows_*.syso"

## 图标：重画 .ico/.icns/预览图，并重新生成 Windows 资源段（.syso）
icons:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/build/gen-icons.py
	cd src && go run ./cmd/winres
	@echo "提示：改了图标记得一起提交 packaging/icons/ 与 src/cmd/server/rsrc_windows_*.syso"

## 追踪矩阵守卫：TC 双向闭合 + 编号零填充 + §15.N 连续
trace-check:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/gates/check-traceability.py
## 一键：静态检查 → 单测 → 四平台构建 → 打包 → 冒烟（本机平台全量；COVERAGE=1 追加用例覆盖，RELEASE=1 追加发布归档）
ci:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/ci.py --version "$(VERSION)" \
	  --markdown docs/reports/ci-report.md \
	  $(if $(COVERAGE),--with-coverage,) $(if $(RELEASE),--with-release,)

## 同上但不打包、不起服务（改代码时快速自检）
ci-quick:
	PYTHON=$${PYTHON:-python3}; "$$PYTHON" scripts/ci.py --quick --version "$(VERSION)"


## 质量
lint:
	@bash scripts/gates/check-encoding.sh
	@$(MAKE) --no-print-directory trace-check
	@python3 scripts/gates/check-layout.py
	@python3 scripts/gates/check-package-boundary.py
	@python3 scripts/gates/check-audit-regressions.py --self-test
	@python3 scripts/gates/check-audit-regressions.py
	@python3 scripts/gates/check-msi-pipeline.py
	@python3 scripts/gates/check-version-ssot.py
	@python3 scripts/build/sync-product.py --check
	@python3 scripts/gates/check-user-docs.py
	@python3 tests/packaging/test_package_docs.py
	@python3 scripts/gates/check-winres.py --go go
	cd src && go vet ./...
	cd src && go test ./internal/docaudit/ -run TestCommentRules -count=1
	@python3 scripts/gates/check-complexity.py --top 10
	@python3 scripts/gates/check-duplication.py
	@if [ -x "$(STATICCHECK)" ]; then \
	  cd src && "$(STATICCHECK)" ./...; \
	else \
	  echo "staticcheck 未安装，跳过（go install honnef.co/go/tools/cmd/staticcheck@latest）"; \
	fi
	@cd src && unformatted=$$(gofmt -l .); \
	  if [ -n "$$unformatted" ]; then echo "gofmt 需要格式化："; echo "$$unformatted"; exit 1; fi
fmt:
	cd src && gofmt -w .

tidy:
	cd src && go mod tidy

clean:
	rm -rf $(DIST)

help:
	@grep -E '^## ' Makefile | sed 's/## //'

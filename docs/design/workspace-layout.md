# 工程目录规划（Workspace Layout）

> **体系定位**：L3 实现规范 · 上位 [设计文档](design-and-implementation.md) §1.2 · 读者：开发 · 索引：[docs/README.md](../README.md)

> 本文件是**目录结构的唯一权威说明**。`README.md` 与《设计与实现文档》只放三行摘要 + 链接，
> 不再各自抄一棵树——抄一份就会过期一份（v1.1 的树里 `tests/fixtures`、`scripts/lint.sh`、
> `deploy/windows/install.ps1` 三处都已不存在；其中最后一项在 v1.31.5 随 PowerShell 安装路径
> 一并废弃）。
> 机器可执行的版本是 `scripts/gates/check-layout.py`（接入 `make lint`、`scripts/ci.py` 与 CI `guard` 作业）。
>
> 版本：v1.5（2026-12-15，二轮清理：目录树补齐 `scripts/ci` 与 `scripts/tools`，测试目录说明同步）
> 设计原则见《设计与实现文档》§1.2 双平台原则

---

## 1. 规划原则

| # | 原则 | 落地 |
|---|---|---|
| P1 | **单一代码库、双平台制品** | 一个 Go module，`GOOS/GOARCH` 决定制品；不建 `-mac`/`-win` 分叉 |
| P2 | **源码集中一个目录** | 全部 Go 源码与前端源码在 `src/`；根目录只留文档、构建、部署、脚本、测试、制品 |
| P3 | **平台差异只允许三处** | ① `src/internal/desktopapp/*_windows.go`、`*_darwin.go`（构建标签）；② `src/internal/platform/`；③ `packaging/`、`deploy/`、Makefile |
| P4 | **核心逻辑零平台依赖** | `src/internal/{api,model,store,contract,upstream,config}` 禁止 import Windows/Cocoa 相关包；`api/model` 也不得绕过端口直接 import `store` |
| P5 | **文档与代码同仓** | `docs/` 按"分析→需求→设计→ADR→指南"分层；生成报告单独一层 |
| P6 | **前端独立工程 + 内嵌构建产物** | `src/web/console-src/`（React + Vite + Ant Design 6）构建输出到 `src/web/console/dist/` 由 `go:embed all:dist` 内嵌 |
| P7 | **测试是黑盒脚本，不是第二个 module** | `tests/` 只有 Python/Node 黑盒脚本与夹具，没有 `go.mod`；`go.work` 只 `use ./src`（ADR-0006，废止 ADR-0004） |
| P8 | **制品只有一个根、四个目录** | `dist/{bin,staging,reports,release}`，见 §3；`dist/` 整体入库忽略 |
| P9 | **"目标机执行的东西"与"打包脚本"分家** | 安装/卸载/自启/配置样例在 `deploy/`；打包脚本与随包资源在 `packaging/` |

---

## 2. 目录树（只列职责，不逐文件枚举）

```
codefree2api/
├── README.md                       # 首页：文档索引、快速开始、制品矩阵摘要
├── LICENSE                         # 未定（默认保留所有权利）
├── VERSION                         # 全局唯一默认版本号源文件（SSOT；无 v* tag 时由各脚本读取）
├── Makefile                        # 构建总入口（在根目录执行，内部 cd src）
├── go.work                         # go workspace：只有 use ./src（ADR-0006）
├── go.work.sum                     # workspace 校验和（入库；否则每台机器各生成一份）
├── .gitignore  .editorconfig  .gitattributes
│
├── docs/                           # ── 文档区 ───────────────────────────────
│   ├── analysis/                   # 逆向分析报告（历史快照，不改写）
│   ├── requirements/               # rtm-ir-sr-ar.md：IR→SR→AR→TC 矩阵 + 状态
│   ├── design/                     # 设计与实现、本文件、注释审计、文档审计、剩余工作
│   ├── guides/                     # install-and-deploy.md：用户安装与部署
│   ├── adr/                        # 0001~0006；ADR 只增不改，废止在头部标注
│   ├── reports/                    # 生成物：build-matrix / ci-report / platform-parity / coverage
│   └── assets/                     # 静态素材：baseline/（安装脚本基线等）；不放生成物
│
├── src/                            # ══ 源码区（Go module 根）════════════════
│   ├── go.mod  go.sum
│   ├── cmd/server/                 # 进程入口 main.go + Windows 资源段
│   ├── cmd/winres/                 # PE 资源段生成器（图标 + app.manifest / RT_MANIFEST 入库的生成工具）
│   ├── cmd/openapi/                # OpenAPI 3.0.3 规范导出工具（供前端 Orval 生成客户端）
│   ├── cmd/complexity/             # 函数规模门禁（圈复杂度 / NBNC；见 code-quality.md）
│   ├── internal/                   # 核心（平台无关）+ platform/（唯一平台差异层）
│   │   ├── product/                # product.json 生成的产品常量（Go/前端/Inno/WiX 同源）
│   │   ├── bootstrap/              # 启动装配、服务循环、生命周期（被 main 调用）
│   │   ├── contract/               # 跨层持久化记录与端口 DTO（api/model/store 共享）
│   │   ├── autostart/              # 两平台自启配置生成与 macOS 安装
│   │   └── desktopapp/             # 桌面外壳（托盘/菜单栏/自检/平台自启落地）
│   ├── web/console-src/            # 控制台前端源码（React + TS + Vite + Ant Design 6 + Orval + i18n；分层见 dependency-cruiser）
│   ├── web/console/                # Go embed 包装（all:dist）与嵌入/主题单测
│   └── testdata/                   # 就近夹具（Go test 约定）
│
├── tests/                          # ══ 黑盒测试（无 go.mod）════════════════
│   ├── console/                    # 已废弃：v2.2 原生四文件的 jsdom 脚本；现行测试在 src/web/console-src
│   ├── diff/                       # 与原版逐字段对拍（compare/probe/run + expected.json）
│   ├── setup/                      # 安装器功能测试 + sh/ps1 双胞胎对拍
│   └── coverage/                   # registry.json（128 条 TC 的判据与归属）
│
├── packaging/                      # ── 打包脚本与随包资源（不是构建制品）──
│   ├── icons/                      # 图标真源与生成物（gen-icons.py 产出 .ico/.icns/png）
│   ├── macos/                      # bundle.sh（.app 装配 + 签名 + DMG）、dmg-background.png
│   ├── windows/                    # package.ps1（-tags desktop + -H windowsgui + zip 回读校验）
│   │                               # installer.iss / build-installer.ps1（Inno Setup 7.1 安装包）
│   │                               # product.iss / product.wxi（由 sync-product.py 生成，勿手改）
│   └── quickstart/                 # 随包"快速开始"文本（cli-windows / cli-macos）
│
├── deploy/                         # ── 目标机部署（在用户机器上执行）──────────
│   ├── README.md                   # 两种形态怎么选 + 为什么脚本都很薄
│   ├── macos/                      # install-autostart.sh / uninstall-autostart.sh（launchd）
│   └── windows/                    # install-autostart.ps1
│                                   # config.yaml.example（随包发布的配置样例）
│                                   # （安装/卸载由 packaging/windows/installer.iss 的 setup.exe 承担）
│
├── scripts/                        # ── 开发辅助与门禁（按职责分目录）──────────
│   ├── ci.py                       # 一键门禁（静态检查→单测→构建→打包→冒烟）
│   ├── layout.py                   # dist 分桶的唯一定义（被所有脚本 import）
│   ├── README.md                   # 目录职责、脚本索引与新增脚本约定
│   ├── gates/                      # 只读断言：check-*.{py,sh,ps1}（编码/追踪/布局/…）
│   ├── build/                      # build-matrix.py  hostbin.py  gen-icons.py  sync-product.py
│   ├── ci/                         # GitHub Actions 复用的组合步骤（guard / go-verify / 打包 / 发布）
│   ├── release/                    # make-release.py  tamper-manifest.py
│   ├── ops/                        # probe-platform.py  coverage.py
│   ├── dev/                        # dev.{sh,ps1}（本机热启）
│   └── tools/                      # 一次性诊断（quota.py 只读查上游额度）
│
├── dist/                           # ── 制品（.gitignore，四个目录，见 §3）────────
│   ├── bin/<goos>-<goarch>/        # 编译制品
│   ├── staging/                    # 中间物（.app 装配、迁移夹具、win-package 暂存、desktop 试编）
│   ├── reports/                    # 机器可读结果（+ parity/ 子目录）
│   └── release/                    # 唯一可交付目录（zip / dmg / checksums.txt / manifest.json）
│
└── .github/workflows/ci.yml        # CI：guard / build / migration / coverage / parity / release / …
```

---

## 3. `dist/` 的四个目录（制品只走这四个门）

| 桶 | 放什么 | 谁写 | 谁读 | 入库 |
|---|---|---|---|---|
| `dist/bin/<goos>-<goarch>/` | `codefree2api-server[.exe]`、`codefree2api-desktop.exe` | `make build`/`build-all`、`build-matrix.py`、`ci.py` 的 hostbin | 冒烟、迁移、探测、打包脚本 | 否 | <!-- layout-guard:ok -->
| `dist/staging/` | `macos/`（.app 装配）、`migration/`（夹具 tar.gz + 清单）、`win-package-<arch>/`（打包暂存）、`desktop/`（CI 试编） | `bundle.sh --stage`、`check-migration.py --export`、`package.ps1`、CI desktop 作业 | 结构校验、跨平台迁移作业 | 否 | <!-- layout-guard:ok -->
| `dist/reports/` | `build-matrix.json`、`ci-report.json`、`migration-check.json`、`parity/{probe-*.json,coverage-*.json}` | 对应脚本的 `--json`/`--out` 默认值 | 对拍、CI 制品上传、生成文档 | 否 | <!-- layout-guard:ok -->
| `dist/release/` | `codefree2api_<ver>_<os>_<arch>[.zip|.tar.gz]`、`codefree2api_<ver>_macos_<arch>.dmg`、`codefree2api_<ver>_windows_<arch>_desktop.zip`、`checksums.txt`、`manifest.json` | `make-release.py`、`bundle.sh`、`package.ps1` | 发布/交付，**人只从这里拿东西** | 否 | <!-- layout-guard:ok -->

**命名规则（交付件必须一致）**：`<product>_<version>_<os>_<arch>[_<form>].<ext>`。
用下划线分隔（goreleaser 的默认风格），`<os>` 只用 `windows` / `macos`，不混用 Go 的 `darwin`；
`<form>` 缺省是 CLI，托盘/菜单栏桌面包写 `desktop`，安装包写 `desktop_setup`。
例：`codefree2api_1.34.0_windows_amd64.zip`（CLI）、`codefree2api_1.34.0_windows_amd64_desktop.zip`、
`codefree2api_1.34.0_windows_amd64_desktop_setup.exe`、`codefree2api_1.34.0_macos_arm64.dmg`。
`checksums.txt` 覆盖 `release/` 下的**全部**发布物（含 DMG 与桌面包 zip），不再只有四平台归档。
CI 的 `<version>` 由 `scripts/ci/release-version.sh` 统一生成：`v*` 标签必须与根目录 `VERSION` 一致，
其他运行使用 `ci-<commit 前 7 位>`；`build-and-probe`、Windows/macOS 桌面作业与发布作业共用它，
禁止再按 `run_number` 或完整 `github.sha` 单独生成。

**禁用的旧名字**（`scripts/gates/check-layout.py` 会拦）：

| 旧路径 | 现在 |
|---|---|
| `dist/<goos>-<goarch>/` | `dist/bin/<goos>-<goarch>/` | <!-- layout-guard:ok -->
| 角色命名的 `dist/host/` | `dist/bin/<本机 goos-goarch>/`（与矩阵同一份，不再多编一份） | <!-- layout-guard:ok -->
| `dist/assemble/macos/` | `dist/staging/macos/` | <!-- layout-guard:ok -->
| `dist/parity/`、`dist/migration/` | `dist/reports/parity/`、`dist/staging/migration/` | <!-- layout-guard:ok -->
| `dist/stage/`、`dist/out/`、`dist/report/` | `dist/staging/`、`dist/release/`、`dist/reports/` | <!-- layout-guard:ok -->
| 根下 `dist/*.json` | `dist/reports/*.json` | <!-- layout-guard:ok -->

**架构口径**：`make universal` 仍保留（本机 `lipo` 调试用），但**不是交付物**——
DMG 按 arch 各出一个，`.app` 里装的是本机架构的二进制；跨架构 cgo 需要目标平台工具链，
仓库不假装能交叉产出 universal。

---

## 4. `packaging/` 与 `deploy/` 的分工

一句话：**`packaging/` 在这台开发机上跑（打包），`deploy/` 在用户机器上跑。**

> 这个目录原名 `build/`，但它装的是**打包脚本与随包资源**（bundle.sh、package.ps1、
> installer.iss、图标源、快速开始文本），不是构建中间制品——中间制品在 `dist/staging/`。
> 叫 `build/` 会让人以为里面是编译输出，所以改名 `packaging/`。

| 目录 | 判定标准 | 例子 |
|---|---|---|
| `packaging/` | 产出交付件；依赖 Go/Node/PowerShell 开发环境 | `package.ps1`、`bundle.sh`、图标源与生成物、随包快速开始 |
| `deploy/` | 自启/配置样例；目标机上执行，尽量只依赖系统自带工具 | `install-autostart.sh/ps1`、`config.yaml.example`（Windows 装/卸由 Inno 安装包承担） |

`packaging/windows/package.ps1` 只负责**打包**（zip 是绿色版，不再带安装脚本）；配置样例从
`deploy/windows/` 读取（`$DeployDir`），键覆盖率由 `src/internal/config/example_test.go` 守着，
所以它必须留在能被 Go 测试读到的 `deploy/windows/config.yaml.example`
（相对 `src/internal/config` 是 `../../../deploy/windows/config.yaml.example`）。

---

## 5. 测试：一个前端 package + 四类黑盒脚本

`tests/` 没有 `go.mod`。原因不是"省一个文件"，而是：**测试全部通过 HTTP/进程/文件系统与被测对象交互**，
没有任何 Go 代码 import 被测包，独立 module 的唯一收益（黑盒强制）在这里已经由语言边界天然保证。
ADR-0004 的前提（`tests/` 下有 Go module）在 `src/` 集中化之后就不成立了，ADR-0006 记录废止。

| 目录 | 语言 | 跑法 |
|---|---|---|
| `src/web/console-src/` | TypeScript + React + Vitest | `npm --prefix src/web/console-src test`（49 例，CI 的 `console-test` 步骤） |
| `tests/console/` | Node + jsdom（历史） | **已废弃**：脚本读的是 v2.2 的 `src/web/console/{index.html,app.js}`，这些资产已被 Vite 构建产物替代，`npm test` 不再可跑；保留仅供追溯 |
| `tests/diff/` | Python | `make diff-test REF=/路径/原版`（逐字段对拍） |
| `tests/setup/` | Python + sh/ps1 | `make setup-test` / `make setup-parity` |
| `tests/coverage/` | JSON 数据 | `make coverage`（`coverage.py` 读它） |

`tests/console` 在 v2.2 原生四文件阶段承担 jsdom 契约冒烟；React + Vite 重构后，这批脚本
读取的静态资产已不存在，测试已迁到 `src/web/console-src/src/test/`（Vitest）。旧目录暂保留
以追溯历史断言，不作为门禁，也不再接受新用例。

---

## 6. 文档分树

| 目录 | 内容性质 | 能否手改 |
|---|---|---|
| `docs/analysis/` | 逆向分析快照 | 不改写（历史证据） |
| `docs/requirements/` | IR→SR→AR→TC 矩阵与状态 | 状态列随任务更新 |
| `docs/design/` | 设计与实现、本文件、注释/文档审计 | 可以，且必须与代码同 PR |
| `docs/guides/` | 面向使用者的安装/部署说明 | 可以 |
| `docs/adr/` | 决策记录，只增不改；废止在头部写"已废止 + 替代 ADR" | 不改正文 |
| `docs/reports/` | **生成物**（matrix/ci/parity/tc 四份） | 不手改，由脚本生成 |
| `docs/assets/` | 静态素材与基线（`baseline/`） | 可以 |

生成物与静态素材分家的判据：**能否被一条命令重新生成**。能 → `docs/reports/`；
不能（人画的图、基线文本）→ `docs/assets/`。

---

## 7. 构建入口（根目录 Makefile）

| 目标 | 制品 | 平台限制 |
|---|---|---|
| `make build` | `dist/bin/<本机 os-arch>/codefree2api-server[.exe]` | 任意机 |
| `make build-all` | `dist/bin/{windows-amd64,windows-arm64,darwin-arm64,darwin-amd64}/` | 任意机（CGO=0） |
| `make universal` | `dist/bin/darwin-universal/codefree2api-server`（仅调试，不交付） | 仅 macOS（`lipo`） |
| `make app` | `.app` 装配到 `dist/staging/macos/`，DMG 到 `dist/release/` | 仅 macOS（CGO=1） |
| `make app-assemble` | `dist/staging/macos/CodeFree 2API.app` + 结构校验 | 任意机（`--no-sign`） |
| `make win-package` | `dist/release/codefree2api_<ver>_windows_<arch>_desktop.zip` | Windows |
| `make matrix` | `dist/reports/build-matrix.json` + `docs/reports/build-matrix.md` | 任意机 + Python 3 |
| `make release` | `dist/release/` 四平台归档 + `checksums.txt` | 任意机 |
| `make sync-product` | Go/TS/Inno/WiX 产品常量 + Windows 资源段 | 任意机 + Go/Python 3 |
| `make test` | — | 任意机（`cd src && go test ./... -race`） |
| `make lint` | — | 任意机（编码 / 追踪 / 布局 / vet / 注释 / gofmt / 函数规模） |
| `make ci` | — | 任意机（Windows/macOS；Linux 直接拒绝，ADR-0005） |

---

## 8. 布局守卫

`python3 scripts/gates/check-layout.py` 检查四件事（并自带正向/负向对照 `--self-test`）：

1. **必备路径**存在：`deploy/windows/{install-autostart.ps1,config.yaml.example}`、
   `packaging/windows/{package.ps1,installer.iss,build-installer.ps1}`、`docs/reports/*`、`tests/console/*`、
   `scripts/layout.py`、`scripts/build/hostbin.py`、`go.work`、`go.work.sum`、本文件；
2. **禁用路径**不存在：`deploy/linux`、`tests/ui`、`tests/go.mod`、旧 `dist/` 分桶、 <!-- layout-guard:ok -->
   `packaging/windows/{install.ps1,uninstall.ps1,config.yaml.example}`、`docs/assets/*.md` 四份报告；
3. **旧字样**不再出现于当前有效文件（scripts / packaging / deploy / tests / .github / Makefile /
   README / 本文件 / 设计文档 / 安装指南）；历史快照（`docs/analysis/`、
   `docs/design/document-audit.md`、`docs/requirements/rtm-ir-sr-ar.md` 的变更记录）不扫；
4. **`dist/` 下只允许四个目录**（跑过构建时生效）。

历史文档里描述当时路径的句子已就地归一化为当前布局（语义不变）；只有上述三处快照保留原文。

函数规模（圈复杂度 / NBNC）不在本守卫里：口径与工具见 `docs/design/code-quality.md`，
由 `scripts/gates/check-complexity.py`（`make lint` / `ci.py` / CI `guard` 作业）单独把关。

---

## 9. 版本控制约定

| 项 | 规则 |
|---|---|
| 分支 | `main`；`feat/<sr-id>-<slug>`、`fix/<sr-id>-<slug>` |
| 提交 | `区域: 摘要`（如 `refactor(platform): 废弃 Linux 支持`）；首行含追踪矩阵编号时用 `<type>(SR-xxx-xx):` |
| 版本号 | `vMAJOR.MINOR.PATCH`，与上游 `client_version` 解耦 |
| 制品校验 | 发布附 `checksums.txt`（sha256），`make-release.py` 会重新解包复核 |
| 机密 | 禁止提交 secret；token 只放本机凭据存储 |
| 换行/编码 | `.gitattributes`：文本走 LF（含 `*.iss`）；`*.ps1`/`*.cmd`/`*.bat` 用 `-text`；`.syso`/`.ico`/`.exe`/压缩包声明为 binary |
| 生成物入库例外 | `src/cmd/server/rsrc_windows_*.syso` 是 `go build` 的资源段输入，**必须入库**（由 `make icons` 重新生成）；这是唯一入库的编译型生成物 |

---

## 10. 历史迁移映射（只读，供查旧记录）

| 现有文件（原工作区） | 新位置 |
|---|---|
| `codefree2api-逆向分析报告.md` | `docs/analysis/reverse-engineering-report.md` |
| `codefree2api-macOS版设计与实现文档.md` | `docs/design/design-and-implementation.md`（v2.0 跨平台） |
| `codefree2api-macOS-需求追踪矩阵-IR-SR-AR.md` | `docs/requirements/rtm-ir-sr-ar.md` |

2026-12-13 的布局调整（本版）：

| 旧位置 | 新位置 | 理由 |
|---|---|---|
| `packaging/windows/{install.ps1,uninstall.ps1,config.yaml.example}` | `deploy/windows/` | 目标机执行的东西归 deploy（P9）；其中两个安装脚本已在 v1.31.5 废弃 |
| `tests/ui/` | 并入 `tests/console/` | 同一件事两套依赖 | <!-- layout-guard:ok -->
| `docs/assets/{build-matrix,ci-report,platform-parity,coverage}.md` | `docs/reports/` | 生成物与静态素材分家 |
| `dist/<平台>/`、`dist/host/`、`dist/assemble/`、`dist/release/`、`dist/parity/`、`dist/migration/`、根下 `dist/*.json` | `dist/{bin,staging,reports,release}` | 五种语义平铺 → 四桶（P8）；四桶先叫 stage/report/out，同日正名为 staging/reports/release | <!-- layout-guard:ok -->

本文件旧版 §8「落地进度」快照已删除：它逐行列 2026-12-09 的文件状态，三个月内必然过期，
且与 `docs/requirements/rtm-ir-sr-ar.md` 重复。需要查当时状态请用
`git log -- docs/design/workspace-layout.md` 找回历史版本。

---

## 11. 修订记录

| 版本 | 日期 | 变更 |
|---|---|---|
| v1.0 | 2026-12-09 | 初版：目录分层（`src/` `tests/` `docs/` `dist/`）、P1~P7 原则 |
| v1.1 | 2026-12-10 | 报告分树（`docs/assets/` → 生成物进 `docs/reports/`）、`tests/ui/` 并入 `tests/console/`、布局守卫接入 `make lint`/CI | <!-- layout-guard:ok -->
| v1.2 | 2026-12-13 | `dist/` 四桶（`stage`/`report`/`out`）；安装脚本归 `deploy/`（P9）；废除 `build/` 命名 |
| v1.3 | 2026-12-13 | 四桶正名 `staging`/`reports`/`release`；`build/` 改名 `packaging/`；守卫新增"脚本不得自拼 ROOT"（`scripts/layout.py` 是唯一来源）、旧字样补反斜杠写法 |
| v1.4 | 2026-12-15 | `tests/console` 标记为已废弃（静态资产已移除，脚本不可运行）；测试表改用 `src/web/console-src` 的 Vitest 入口 |
| v1.5 | 2026-12-15 | 目录树补齐 `scripts/ci`（GitHub Actions 组合步骤）与 `scripts/tools`（一次性诊断），避免脚本索引与真实目录不一致 |
| v1.6 | 2026-12-16 | 补充 `packaging/product.json` 派生的 Go/前端/Inno/WiX 文件与 `make sync-product` 入口，目录树与构建表同步 |

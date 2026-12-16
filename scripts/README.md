# scripts/ 目录说明

脚本按**职责**分目录，不再平铺。改脚本前先看这一页，避免把新文件塞回根目录。

```
scripts/
├── ci.py               # 一键门禁入口：静态检查 → 单测 → 构建 → 打包 → 冒烟
├── layout.py           # 公共布局常量（dist 四桶路径），被所有脚本 import
├── gates/              # 静态门禁：只读仓库，失败即停
├── build/              # 构建与制品矩阵
├── ci/                 # GitHub Actions 作业复用的组合步骤（guard / go-verify / 打包 / 发布）
├── release/            # 发布归档与防篡改
├── ops/                # 覆盖率统计、平台探针
├── dev/                # 本机开发入口
└── tools/              # 一次性诊断工具（如只读查上游额度）
```

## gates/ —— 静态门禁

这些脚本**不产生交付物**，只做断言；`ci.py --quick` 会跑其中除构建/打包/长跑之外的静态门禁。

| 脚本 | 守什么 |
|---|---|
| `check-encoding.sh` / `.ps1` | 无 BOM；源码 LF；含中文的 `.ps1` 必须带 BOM（PS 5.1 按 ANSI 解码） |
| `check-layout.py` | `dist/` 只有 `bin/ staging/ reports/ release/`；目录归属固定；旧路径不得复活 |
| `check-traceability.py` | 128 条 TC 与需求/测试双向闭合 |
| `check-complexity.py` | 函数圈复杂度 ≤10、NBNC ≤50（基线 1 + 判定点口径见 `src/cmd/complexity`） |
| `check-duplication.py` | Go 源码重复片段 |
| `check-gofmt.py` | gofmt -l 为空 |
| `check-go-coverage.py` | 核心 Go 包语句覆盖率 ≥ 90.0%（按语句数汇总，排除 bootstrap/desktopapp 装配层） |
| `check-go-magic.py` | Go 魔鬼数字与裸字符串门禁（默认控制台重点文件；其余文件按位置参数传入） |
| `check-shell-portability.py` | bash 5 + GNU 写法在 macOS bash 3.2 上也能跑 |
| `check-package-boundary.py` | internal 包不得循环依赖/越界 import；`api`/`model` 不得直接依赖 `store`，`api` 不得依赖 `desktop` |
| `check-audit-regressions.py` | 审计结论的结构不变量：`cmd/server` 只做入口、SSE 头只在 `sse.go`、前端定时器只在 `usePolling`、防火墙/自启归属不回退 |
| `check-migration.py` | 换二进制后旧 `data/` 仍可读（用真制品跑导入导出） |
| `check-encoding.ps1` | 上面 shell 版的 PowerShell 等价物（Windows runner 用） |
| `check-console-browser.py` | 控制台首屏真浏览器冒烟（无 Chromium 时退 3 跳过） |
| `check-darwin-cgo-gating.py` | `.m` 只在 `desktop && cgo` 下参与编译 |
| `check-dmg-layout.py` | DMG 的 `.DS_Store` 布局回读与自检 |
| `check-exe-icon.py` | Windows exe 图标资源（PE 节）核对 |
| `check-firewall.py` | Windows 防火墙规则真建/回读/删净（需提权，CI 专用） |
| `check-inno-installer.py` | Inno Setup 脚本语义与编译器版本 |
| `check-msi-pipeline.py` | MSI 构建、安装验证与发布链路完整性 |
| `check-macos-bundle.py` | `.app` 结构 7 项断言 + 负向对照 |
| `check-package-smoke.py` | 打包制品启动冒烟 |
| `check-pe-imports.py` | Windows exe 只依赖系统 DLL |
| `check-platform-parity.py` | Windows/macOS 两侧 TC 快照逐条对拍 |
| `check-version-ssot.py` | `VERSION` 与 `packaging/product.json` 为版本/产品元数据唯一源，构建/打包/前端/winres 保持一致；提示用 `make sync-version` / `make sync-product` 修复 |
| `check-soak.py` | 长跑/泄漏探针 |
| `check-winres.py` | `.syso` 版本资源与图标 |
| `check-layout.py --self-test` | 负向对照：坏样本必须被报出来 |

约定：会"读现场再判断"的关键门禁都配负向对照（`--self-test`），坏样本必须被报出来，否则门禁本身没被验证过。

## build/ —— 构建与制品

| 脚本 | 用途 |
|---|---|
| `build-matrix.py` | 四平台交叉编译 + 元数据校验 + 本机冒烟 + `docs/reports/build-matrix.md` |
| `sync-version.py` | 从根目录 `VERSION` 播种 `winres`、manifest、Inno 与前端版本文件 |
| `sync-product.py` | 从 `packaging/product.json` 播种 Go 常量、前端常量、Inno/WiX 变量、macOS 产品名头与内嵌脚本默认端口 |
| `hostbin.py` | 当前平台制品路径（供冒烟步骤定位） |
| `gen-icons.py` | 从 SVG 生成 `.ico` / `.icns` / `.syso` 所需图标 |
| `package-windows.py` | Windows 桌面 zip / 安装包（Inno Setup）打包，含 PE 与包内条目的硬校验 |

## release/ —— 发布

| 脚本 | 用途 |
|---|---|
| `make-release.py` | 四平台归档 + `SHA256SUMS` + 清单 |
| `tamper-manifest.py` | 校验发布清单未被篡改 |

## ops/ —— 统计与探针

| 脚本 | 用途 |
|---|---|
| `coverage.py` | 128 条 TC 逐条执行并生成 `docs/reports/coverage.md` |
| `probe-platform.py` | 黑盒探测各平台网关行为，供 parity 对拍 |

## dev/ —— 本机开发

| 脚本 | 用途 |
|---|---|
| `dev.sh` / `dev.ps1` | 起本地网关（默认 `127.0.0.1:7864`），带热重载参数 |

## ci/ —— CI 组合步骤

GitHub Actions 的 job 直接调用这些 shell 脚本，保证远端与本机跑同一组命令；
`scripts/ci.py` 仍是本机的一键入口，两者共用 `gates/` 下的断言。

| 脚本 | 用途 |
|---|---|
| `guard.sh` | 前置静态守卫（编码 / 追溯 / 布局 / SSOT / 注释 / 复杂度 / 魔鬼数字 / 重复） |
| `go-verify.sh` | `go test -race`、覆盖率门禁、vet/gofmt、CGO 门控 |
| `console.sh` | 前端 typecheck / lint / 测试 / 构建 |
| `build-and-probe.sh` | 四平台交叉编译、产物存在检查、迁移导出与黑盒探测 |
| `desktop-verify.sh` | 桌面端单测、macOS AppKit/CGO 构建与菜单栏自检 |
| `package-macos.sh` | 打包 `.app` + DMG，并回读 DMG 布局 |
| `release-version.sh` | 生成桌面作业与发布脚本共用的统一版本号（标签名 / `ci-<sha>`） |
| `install-wix.ps1` | 安装 WiX 6.0.2 并注册 MSI 扩展 |
| `test-msi.ps1` | 在原生架构 runner 上真装真卸 MSI |
| `run-migration-import.sh` | 导入跨平台迁移夹具并用本机二进制启动，随后做篡改清单负向对照 |
| `run-soft-gate.sh` | 统一执行"退出码 3 = 环境不具备、记跳过"的门禁命令 |
| `release.sh` | 四平台发布归档、合并 Windows zip/setup/MSI 与 macOS DMG，并生成校验和 |

## tools/ —— 一次性诊断

| 脚本 | 用途 |
|---|---|
| `quota.py` | 只读查询上游 5H/7D 额度，用于核对控制台展示；本地从 `.env`、CI 从环境变量读取签名密钥（见 `docs/analysis/upstream-quota-billing.md`） |

## 新增脚本的约定

1. **放对目录**：产生交付物 → `build/` 或 `release/`；只读断言 → `gates/`；可复用统计/探针 → `ops/`；人工一次性诊断 → `tools/`。
2. **顶层 `import layout`**：公共模块 `layout.py` 在 `scripts/`，子目录脚本必须先
   `sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))`。
3. **仓库根**：`ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))`
   （脚本在 `scripts/<子目录>/`，比 `layout.py` 多一层）。
4. **退出码**：0 通过；1 失败；3 "本机没有可验对象"（`ci.py` 记为跳过并保留原因）。
5. **stdio**：显式 `reconfigure(encoding="utf-8")`，否则 Windows 控制台按 cp936 输出乱码。
6. **路径引用**：文档/工作流里一律写全路径 `scripts/gates/check-xxx.py`，不要只写文件名。

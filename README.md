# CodeFree2API

把 SRD Cloud CodeFree（`https://www.srdcloud.cn`）的模型能力暴露为 OpenAI / Responses / Anthropic 三套标准 API 的本地网关。

**单代码库，双平台产物**：Windows（amd64/arm64）+ macOS（Apple Silicon / Intel / universal）。核心逻辑 100% 平台无关，差异仅收敛在桌面集成、数据目录解析、构建打包三处。

> **状态**：本机自用已跑通——真实账号下 OpenAI Chat / Responses / Anthropic 三套接口的非流式与流式均 200。
> 门禁 `python scripts/ci.py` 已增至 **43 步**；macOS 本机实测 **34 通过 / 0 失败 / 9 环境跳过**（跳过的
> 是 Windows 专属步骤、双平台对拍、以及本机沙箱不允许的两项：Chromium 起不了自己的沙箱、`hdiutil`
> 建盘被拒——两项都记"环境跑不了"，不伪装成通过），`go test -race ./...` 16 包全绿；128 条 TC 逐条执行，
> Windows 侧 **107 通过 / 0 失败**、macOS 真机 **104 通过 / 0 失败 / 3 环境跳过**（Windows 专属用例），其余需真实凭据或人工目视。
> **不提供任何服务担保，也不替代官方客户端**，详见文末免责声明。

## 1. 快速开始

```bash
# 构建本平台 CLI 形态
make build

# 运行（默认 127.0.0.1:7864）
./dist/$(go env GOOS)-$(go env GOARCH)/codefree2api-server

# 浏览器打开控制台
open http://127.0.0.1:7864/console      # macOS
start http://127.0.0.1:7864/console     # Windows
```

Windows 上没有 `make` 也能一键跑完整套（构建 + 测试 + 打包 + 冒烟）：

```powershell
python scripts\ci.py                  # 全量（约 2.5 分钟：静态检查→单测→四平台构建→打包→冒烟）
python scripts\ci.py --quick          # 只跑静态检查与单测
python scripts\ci.py --with-coverage  # 追加 128 条 TC 逐条执行（约 20 分钟）
```

macOS 上用同一条命令（`python3 scripts/ci.py`）：本机能跑的那部分自动执行、跑不了的自动跳过
并写明原因——双平台产物只验构建与元数据，运行时必须在目标平台复核。

Windows 无 `make` 时：

```powershell
cd src
go build -trimpath -ldflags "-s -w" -o ..\dist\windows-amd64\codefree2api-server.exe .\cmd\server
```

## 2. 双平台产物矩阵

| 产物 | 平台 | CGO | 桌面集成 | 构建机 |
|---|---|---|---|---|
| `codefree2api-server` | Windows amd64/arm64 | 0 | 无（形态 A，控制台窗口） | 任意（交叉编译） |
| `codefree2api-server.exe`（GUI 子系统） | Windows amd64/arm64 | 0 | 托盘，无控制台窗口（形态 B） | 任意（`-tags desktop` + `-ldflags "-H windowsgui"`） |
| `codefree2api-server` | macOS arm64/amd64/universal | 0 | 无（形态 A） | 任意（`universal` 需 macOS 的 `lipo`） |
| `CodeFree 2API.app` | macOS | 1（AppKit 菜单栏） | 服务 + 菜单栏 + 打开控制台 | 真打包仅 macOS |
| `codefree2api-<ver>-windows-<arch>-desktop.zip` | Windows | 0 | 托盘 exe + 自启脚本 + 快速开始 | 任意（需 PowerShell） |
| `codefree2api-<ver>-windows-<arch>-desktop-setup.exe` | Windows | 0 | 托盘 exe 的 Inno Setup 7.1 安装包（按用户装、开始菜单、卸载项；界面英文、未签名） | Windows + Inno Setup 7.1.x（CI 预装 7.1.1） |
| `codefree2api-<ver>.dmg` | macOS | 0 | 拖拽安装 | 仅 macOS |

> Windows 托盘**不需要 CGO**：它用 `syscall.NewLazyDLL` 直接调 `user32`/`shell32`。
> 早期设计假设要链 C 运行时，实际落地后这个约束消失了——`make desktop-check` 因此能在任意平台跑。
> macOS 菜单栏（AppKit/`NSStatusItem`）确实需要 CGO，且**已经实现**（`src/cmd/server/desktop_darwin.m`，macOS CI 上编译 + 8 项自检）；`CGO_ENABLED=0` 的 darwin 构建会显式回落为无图标形态。

详见设计文档 §11 构建、测试与验收。

## 3. 桌面形态与开机自启

自启配置由程序自己生成，脚本只是入口（避免菜单和脚本各写一份、改一处漏一处）：

```powershell
# 打印将要写入的配置 / 查询当前状态
.\codefree2api-server.exe -print-autostart plist      # macOS LaunchAgent plist
.\codefree2api-server.exe -print-autostart schtasks    # Windows 计划任务参数
.\codefree2api-server.exe -print-autostart status      # 开/未开

# 直接开关（托盘菜单的"开机自动启动"走同一份代码）
.\codefree2api-server.exe -apply-autostart on
.\codefree2api-server.exe -apply-autostart off
```

Windows 先试计划任务；受管机器上普通用户常被拒（`Access is denied`），此时自动改写到
当前用户"启动"文件夹的 `codefree2api.cmd`，并在 stderr 说明走了兜底路径。

打包与部署脚本：

| 场景 | 命令 |
| --- | --- |
| Windows 发布包 | `powershell -NoProfile -ExecutionPolicy Bypass -File packaging\windows\package.ps1 -Version 1.34.0` |
| macOS 打包（仅 macOS） | `bash packaging/macos/bundle.sh --version 1.34.0`；任意平台可加 `--dry-run` 只看结构 |
| 部署脚本 | `deploy/windows/install-autostart.ps1`、`deploy/macos/{install,uninstall}-autostart.sh` |
| 产物冒烟（解压后真跑） | `python scripts/gates/check-package-smoke.py`（Windows；48 项：包内 exe 起服务、自启落盘、**原样执行"启动"脚本看服务真起来**、**托盘自检 9 项**、**投递 WM_COMMAND 验证菜单动作真执行**、plist/Info.plist 可解析） |

> **Linux 不在交付范围**（[ADR-0005](docs/adr/0005-drop-linux-support.md)）：没有构建目标、发布包、
> systemd 单元或防火墙命令，CI 也不在 Linux 上跑。代码在 Linux 上仍能编译（仅为让依赖图检查不报
> "文件缺失"），但启动时会明确报"当前操作系统不在交付范围内"并退出。

桌面外壳的自检：`codefree2api-server.exe -desktop-selftest` —— 问 Shell 要图标的真实屏幕坐标、
把真 HMENU 读回来与菜单模型逐项比对、并用"删除后再查必须查不到"做负向对照（9 项，
退出码 3 = 本会话没有通知区域）。它证明"图标注册了、菜单对了"，不证明"好看/好点"。

桌面外壳的人工验收清单在设计文档 §9.6（Windows 侧待勾选；macOS 菜单栏图标已于 2026-12-13 由用户
确认显示正常，其余人眼项——鼠标点下去那一下、窗口是否到前台等——仍只能靠人眼看，自动化测不了）。

## 4. 目录速览

```
docs/        文档（analysis / requirements / design / guides / adr / assets / reports）
src/         源码区（Go module 根）
  cmd/         入口（含平台桌面集成，构建标签隔离）
  internal/    核心逻辑（全部平台无关）+ platform 平台抽象层
  web/         内嵌控制台前端（go:embed）
tests/       黑盒测试（console / diff / setup / coverage，无 go.mod）
packaging/   打包脚本与随包资源（icons / macos / quickstart / windows）
deploy/      目标机部署（launchd / 自启脚本 / config 样例）
scripts/     门禁与开发辅助（ci.py / layout.py / gates/ build/ release/ ops/ dev/，索引见 scripts/README.md）
dist/        产物四桶：bin/<goos>-<goarch> / staging / reports / release（不入版本控制）
```

目录结构的权威说明只有一份：[docs/design/workspace-layout.md](docs/design/workspace-layout.md)
（四桶规则、命名规则、`scripts/gates/check-layout.py` 的判据都在那里）。

## 5. 平台差异边界（重要约束）

只允许以下三处出现平台分支，其余代码必须平台无关：

1. `src/cmd/server/desktop.go` + `desktop_windows.go` + `desktop_stub.go` + `desktop_darwin.go/.m/.h` —— Windows 托盘 / macOS 菜单栏（AppKit/CGO）/ 回退；
   `desktop_selftest_windows.go` + `desktop_selftest_stub.go` —— `-desktop-selftest` 自检（9 项）；`desktop_actions_windows_test.go` / `desktop_shell_open_windows_test.go` —— 命令表时序与"打开"目标字符串的回归；`src/internal/desktop/icons.go` + `scripts/build/gen-icons.py` —— 图标字节与出图脚本；
2. `src/internal/platform/*_{windows,darwin,unix}.go` —— 数据目录、单实例锁、自启、通知、开浏览器、凭据权限（`securefile_*.go`）；
3. `packaging/`、`deploy/`、`Makefile`、`.github/workflows/` —— 打包与 CI。

这条约束**有门禁**，不是靠自觉：`python scripts/gates/check-package-boundary.py` 用 `go list -deps` 逐个核心包验依赖图
（间接依赖也算），本地 `python scripts/ci.py` 的 boundary 步与 GitHub Actions 的 `platform-isolation` job 跑的是同一份实现。
核心包需要平台能力时**注入函数**而不是 import：例如 `internal/auth` 通过 `auth.Hardener`（`internal/auth/perms.go`）
拿到"收紧权限"，由 `cmd/server` 用 `platform.HardenFile/HardenDir` 接线。

## 6. 安全与隐私

凭据是这个项目里唯一真正敏感的东西，处理方式是"默认收紧 + 可自查"：

| 事项 | 做法 |
|---|---|
| 令牌落盘 | `codefree-auth.json`（access/refresh/cf 三套令牌）。目录 POSIX `0700` / Windows **受保护 DACL**；文件 `0600` / 同样三条 ACE（当前用户 + `SYSTEM` + `Administrators`），写入走"临时文件 + 收紧 + `Sync` + 原子重命名" |
| 自查权限（Windows） | `icacls "$env:APPDATA\codefree2api\codefree-auth.json"` —— 正常是**三行且都不带 `(I)`**；带 `(I)` 说明仍是父目录的继承权限，重启一次程序会自动修正并记日志 |
| 日志与 `/healthz` | 日志脱敏（`user_id` 形如 `3***4`），`/healthz` 只报状态与到期时间，**不吐令牌** |
| 监听地址 | 默认只绑回环 `127.0.0.1:7864`；改绑非回环且未设 `--api-key` 时启动告警 |
| 不入库的东西 | `codefree.json`、`codefree-auth.json`、`data/`、`*.db`、`*.log`、`dist/` 均在 `.gitignore` 里——**仓库不含任何用户令牌或登录态** |

**仓库里那两个上游常量是什么**：`internal/auth/cf.go` 的 `DefaultClientSecret` 与
`internal/upstream/sign.go` 的 `DefaultSigningSecret` 是从**公开可下载的原版客户端**里逆向得到的
应用侧标识（等于 OAuth 的 public client id / 请求签名盐），**不是任何人的账号凭据**，也不是我们的私钥。
它们是程序开箱即用的前提，因此随仓库公开；若要换用自己的应用凭据，用环境变量覆盖：
`CODEFREE_CLIENT_SECRET`、`CODEFREE_SIGNING_SECRET`。

> 安全目标写的是"**同机普通账号之间隔离**"，不是"防管理员"：`Administrators`/root 永远能读。
> 数据目录放在 FAT32/exFAT 上时无法收紧 DACL，程序会**明确报错**而不是假装成功。

## 7. 免责声明与合规

- 本项目是**第三方互操作网关**，与上游服务商及其官方客户端**没有隶属、授权或支持关系**。
- 协议细节来自对公开可下载客户端的静态分析与本机抓包；仓库**不含**上游源码、上游二进制或其私有资源。
- 使用前提是**你自己拥有合法账号**。账号风控、服务条款（ToS）与当地法律风险由使用者自行承担；
  请勿用于绕过付费、共享账号、或对外提供公共服务。
- 代码按现状（AS-IS）提供，不保证可用性，也不承诺跟上上游改版——上游随时可能改协议，届时本项目可能直接失效。
- 图标等美术资源由 `scripts/build/gen-icons.py` 生成（本项目自有），不是上游资源的再分发。

## 8. 许可证

仓库尚未指定开源许可证（默认"保留所有权利"）。如果你要对外分发，请先选定一个（如 MIT / Apache-2.0）
并在根目录放置 `LICENSE`；在此之前，他人复制、修改、再分发均未获授权。

## 附录 A：文档地图

按阅读顺序：先看设计与需求，再看指南与门禁口径。

| 文档 | 位置 | 说明 |
|---|---|---|
| 逆向分析报告 | [docs/analysis/reverse-engineering-report.md](docs/analysis/reverse-engineering-report.md) | 原版二进制还原的架构、协议、符号 |
| 设计与实现文档 | [docs/design/design-and-implementation.md](docs/design/design-and-implementation.md) | 19 章完整设计（协议/转换/控制台/构建/测试/迁移） |
| 需求追踪矩阵 | [docs/requirements/rtm-ir-sr-ar.md](docs/requirements/rtm-ir-sr-ar.md) | IR→SR→AR→TC 全量追踪 + 任务状态（19 IR / 43 SR / 43 AR / 128 TC） |
| 安装部署与使用指南 | [docs/guides/install-and-deploy.md](docs/guides/install-and-deploy.md) | 拿到压缩包后怎么装、怎么登录、怎么接入客户端、怎么排障 |
| 工程目录规划 | [docs/design/workspace-layout.md](docs/design/workspace-layout.md) | 本仓库目录职责、准入规则、构建入口 |
| 文档审计记录 | [docs/design/document-audit.md](docs/design/document-audit.md) | 可落地性/完整性/一致性审计结论与遗留缺口 |
| 代码质量门禁 | [docs/design/code-quality.md](docs/design/code-quality.md) | 圈复杂度 ≤10 / NBNC ≤50 的口径、工具、豁免与坏味道清单 |
| 架构决策记录 | [docs/adr/](docs/adr/) | ADR-0001 起 |
| CI 报告（生成物） | [docs/reports/ci-report.md](docs/reports/ci-report.md) | 每次门禁跑的 43 步结果与耗时 |
| TC 覆盖（生成物） | [docs/reports/coverage.md](docs/reports/coverage.md) | 128 条用例的判据、归属与最近一次结果 |
| 构建矩阵（生成物） | [docs/reports/build-matrix.md](docs/reports/build-matrix.md) | 四平台产物的元数据校验结果 |

## 附录 B：修订记录

README 只记"读者能感知的结构变化"，逐轮细节在
[RTM 附录 B](docs/requirements/rtm-ir-sr-ar.md#附录-b修订记录) 与 git 历史里。

| 日期 | 变化 |
| --- | --- |
| 2026-12-13 | 改为数字分级（1–8 + 附录 A/B），"文档索引"并入附录 A；标题去掉"跨平台网关"，产品名统一 `CodeFree2API`；用例编号 `UC-*` 改为 `TC-*`（Test Case），覆盖报告命令改为 `make coverage` |
| 2026-12-13 | 门禁步数 39 → 43；目录速览校准到 `packaging/` 与 `dist` 四桶 |

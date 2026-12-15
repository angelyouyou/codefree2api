# ADR-0001：单一 Go 代码库支撑 Windows + macOS 双平台

- 状态：已接受
- 日期：2026-12-09
- 决策者：架构组

## 背景

需同时交付 Windows 与 macOS 版本。可选路径：

- **A. 两套代码库**（各写一遍，或用不同语言）；
- **B. 单代码库 + 构建标签**（Go 交叉编译 + 少量平台分支）；
- **C. 单代码库 + 运行时插件**（dlopen / 外部进程）。

## 决策

采用 **B：单一 Go 代码库 + 构建标签**。平台差异只允许出现在三处：

1. `src/internal/desktopapp/desktop_{windows,darwin,stub}.go`（桌面集成；组合根在 `src/internal/bootstrap/`）；
2. `src/internal/platform/*_{windows,darwin,unix}.go`（数据目录、单实例、自启、通知、浏览器）；
3. `build/`、`deploy/`、`Makefile`、`.github/workflows/`（打包与 CI）。

## 理由

- 上游协议、三套 API 转换、存储、配置、控制台占全部代码的 >95%，与 OS 无关；
- Go 的 `GOOS/GOARCH` 交叉编译使"一次编写、四平台产物"成本极低（CGO=0 时）；
- 两套代码库会导致协议实现漂移——本项目最贵的资产正是已逆向定稿的签名/头/端点语义（《设计文档》§5）；
- 构建标签是编译期裁剪，无运行时开销，也不需要插件 ABI 稳定性。

## 后果

- **必须**：`internal/{api,model,store,upstream,config}` 禁止引入任何 OS 相关 import；CI 增加"平台无关包不得引用 os 特定符号"的检查（`go list -deps` 白名单）。
- **必须**：新增平台能力时先加 `internal/platform` 接口 + 三份实现，再在业务层调用。
- **代价**：GUI 集成（托盘/菜单栏）在 CGO=1 时无法交叉编译，必须在目标平台本机构建；CI 需 windows 与 macos runner。
- **缓解**：提供 `desktop_stub.go`，使 `CGO_ENABLED=0` 或无 GUI 环境下仍可编译出形态 A 产物，不会因桌面代码缺失而构建失败。

## 备选方案未采纳原因

- **A（两套库）**：协议语义会漂移，回归成本翻倍。
- **C（运行时插件）**：Go 插件仅支持 Linux/macOS 且 ABI 脆弱，Windows 不可用。

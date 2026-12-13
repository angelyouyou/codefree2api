# 一键构建与测试报告

由 `python3 scripts/ci.py` 生成，平台 `darwin`，版本 `dev`，通过 16 / 失败 0 / 跳过 5，用时 15.6s。

跳过＝当前平台无法执行（跨平台产物只验元数据），不是失败；边界见文末。

| # | 步骤 | 结果 | 用时 | 说明 |
|---|---|---|---|---|
| 1 | 编码守卫（无 BOM、源码 LF） | 通过 | 1.9s |  |
| 2 | 需求追踪闭合（128 条 UC 双向） | 通过 | 0.0s |  |
| 3 | 脚本语法（scripts/ 与 build/ 的 python 全部可编译） | 通过 | 0.0s |  |
| 4 | 包边界（internal 核心包不依赖 platform 层） | 通过 | 0.4s |  |
| 5 | 文档审计（注释规则 / 编号 / 状态列） | 通过 | 0.3s |  |
| 6 | go vet（含 desktop tag） | 通过 | 0.2s |  |
| 7 | go vet（-tags desktop） | 通过 | 0.2s |  |
| 8 | gofmt 无未格式化文件 | 通过 | 0.1s |  |
| 9 | macOS 菜单栏文件门控（.m 只在 desktop+cgo 下参与） | 通过 | 0.3s |  |
| 10 | go test ./... | 通过 | 2.7s |  |
| 11 | 四平台构建矩阵（win/darwin × amd64/arm64） | 通过 | 0.9s |  |
| 12 | Windows 资源（.syso 与源图同步 + exe 内 .rsrc 核对） | 跳过 | 0.0s | 当前平台无法执行 |
| 13 | PE 导入表（只依赖系统 DLL，无 VC 运行库） | 通过 | 0.0s |  |
| 14 | 控制台真实浏览器回归（Chromium 无头，首屏占位被 JS 替换） | 通过 | 2.9s |  |
| 15 | 安装/卸载脚本（临时目录真装真卸，不污染注册表） | 跳过 | 0.0s | 当前平台无法执行 |
| 16 | Windows amd64 桌面包（托盘 + -H windowsgui + 8 个条目） | 跳过 | 0.0s | 需要 Windows PowerShell |
| 17 | Windows arm64 桌面包（托盘 + -H windowsgui + 8 个条目） | 跳过 | 0.0s | 需要 Windows PowerShell |
| 18 | macOS .app 离线组装（--no-sign，任意平台） | 通过 | 0.3s |  |
| 19 | .app 结构校验（7 项 + 4 个负向对照） | 通过 | 0.1s |  |
| 20 | macOS .app 签名 / DMG | 通过 | 5.4s |  |
| 21 | 桌面包冒烟（解压后逐项实跑 + 托盘自检 9 项；断言数看输出） | 跳过 | 0.0s | 当前平台无法执行 |

## 平台边界

- Windows 产物：本机只验了构建与元数据（PE、GOOS/GOARCH、CGO=0），**运行时未执行**。
- Windows 运行时（托盘、-H windowsgui、桌面包冒烟）必须在 Windows 上跑同一条命令复核。
- macOS 开机自启已实现（internal/autostart：写 plist + launchctl），8 例单测本机跑通；本机真机 `-apply-autostart on/off` 开/关/查/清理全通过（2026-12-13：plist 落盘 788B、`launchctl list` 出现 com.codefree2api.agent、off 后移除）；仅『注销重登是否真拉起』需人工跑一次（UC-MAC-05）。
- macOS 菜单栏（AppKit/NSStatusItem）**已实现**并在本机真机编译；`-desktop-selftest` 8 项（含负向对照）本机通过——菜单栏项注册、模板图标、菜单结构与动作映射均为机器判定。人眼项（图标观感、深浅色反相、点击后浏览器前置、注销重登自启）仍未验，见 RTM 的 UC-MAC-01/02/03/04。
- macOS 的 `.app` 图标已接线（`build/icons/Icon.icns` → `Contents/Resources/AppIcon.icns` + `CFBundleIconFile`），结构由「.app 结构校验（7 项 + 4 个负向对照）」这一步保证；但"Finder 里看起来对不对"只能人眼看，DMG 外观本机可出包后人工看。
- macOS 的 ad-hoc `codesign` 与 DMG 打包本机真跑通过（第 20 步）；**正式签名与公证**需 Apple Developer 账号（$99/年），仍未做——下载物首次运行要 `xattr -d com.apple.quarantine`，见《安装指南》§5。

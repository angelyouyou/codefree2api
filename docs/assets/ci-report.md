# 一键构建与测试报告

由 `python3 scripts/ci.py` 生成，平台 `win32`，版本 `dev`，通过 18 / 失败 0 / 跳过 1，用时 118.3s。

跳过＝当前平台无法执行（跨平台产物只验元数据），不是失败；边界见文末。

| # | 步骤 | 结果 | 用时 | 说明 |
|---|---|---|---|---|
| 1 | 编码守卫（无 BOM、源码 LF） | 通过 | 61.4s |  |
| 2 | 需求追踪闭合（128 条 UC 双向） | 通过 | 0.1s |  |
| 3 | 包边界（internal 核心包不依赖 platform 层） | 通过 | 2.1s |  |
| 4 | 文档审计（注释规则 / 编号 / 状态列） | 通过 | 2.1s |  |
| 5 | go vet（含 desktop tag） | 通过 | 0.7s |  |
| 6 | go vet（-tags desktop） | 通过 | 0.8s |  |
| 7 | gofmt 无未格式化文件 | 通过 | 0.2s |  |
| 8 | go test ./... | 通过 | 9.1s |  |
| 9 | 四平台构建矩阵（win/darwin × amd64/arm64） | 通过 | 6.7s |  |
| 10 | Windows 资源（.syso 与源图同步 + exe 内 .rsrc 核对） | 通过 | 0.4s |  |
| 11 | PE 导入表（只依赖系统 DLL，无 VC 运行库） | 通过 | 0.1s |  |
| 12 | 控制台真实浏览器回归（Chromium 无头，首屏占位被 JS 替换） | 通过 | 2.8s |  |
| 13 | 安装/卸载脚本（临时目录真装真卸，不污染注册表） | 通过 | 8.5s |  |
| 14 | Windows amd64 桌面包（托盘 + -H windowsgui + 8 个条目） | 通过 | 3.2s |  |
| 15 | Windows arm64 桌面包（托盘 + -H windowsgui + 8 个条目） | 通过 | 3.3s |  |
| 16 | macOS .app 离线组装（--no-sign，任意平台） | 通过 | 4.6s |  |
| 17 | .app 结构校验（7 项 + 4 个负向对照） | 通过 | 0.3s |  |
| 18 | macOS .app 签名 / DMG | 跳过 | 0.0s | 需要 macOS 的 hdiutil/codesign |
| 19 | 桌面包冒烟（解压后逐项实跑 + 托盘自检 9 项；断言数看输出） | 通过 | 12.0s |  |

## 平台边界

- macOS 产物：本机只验了构建与元数据（Mach-O、GOOS/GOARCH、CGO=0），**运行时未执行**。
- macOS 运行时（菜单栏、open、真机安装、.app/DMG）必须在 macOS 上跑同一条命令复核。
- macOS 开机自启已实现（internal/autostart：写 plist + launchctl，8 例单测在 Windows 上跑通），真机 launchctl 与登录触发未验。
- macOS 菜单栏（AppKit/NSStatusItem）**已实现**（v1.29.7）：`desktop` job 在 macOS 上用 `CGO_ENABLED=1` 构建并跑 `-desktop-selftest`（8 项，退出码 3 = 无图形会话记跳过，不当失败）。仍未验的是人眼项：图标观感、深浅色反相、点击后浏览器前置、注销重登自启（见 RTM 的 UC-MAC-03/04/05 与 §9.6）。
- macOS 的 `.app` 图标已接线（`build/icons/Icon.icns` → `Contents/Resources/AppIcon.icns` + `CFBundleIconFile`），结构由「.app 结构校验（7 项 + 4 个负向对照）」这一步保证；但"Finder 里看起来对不对"只能人眼看，且 DMG 外观需 macOS。
- Windows 的 exe 文件图标已进 PE `.rsrc`（第 9 步逐张比对字节，58 项断言），但"资源管理器里看起来对不对"只能人眼看（§9.6 人工验收清单）。
- 代码签名（Authenticode / codesign / 公证）均未做：Windows 会触发 SmartScreen，macOS 需 `xattr -d com.apple.quarantine`，见《安装指南》§5。

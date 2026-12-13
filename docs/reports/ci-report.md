# 一键构建与测试报告

由 `python3 scripts/ci.py` 生成于 `2026-12-13T21:41:37+0800`，平台 `darwin`，版本 `dev`，通过 34 / 失败 0 / 跳过 9，用时 74.7s。

跳过＝当前平台无法执行（跨平台制品只验元数据），不是失败；边界见文末。

| # | 步骤 | 结果 | 用时 | 说明 |
|---|---|---|---|---|
| 1 | 编码守卫（无 BOM、源码 LF） | 通过 | 1.6s |  |
| 2 | shell 可移植性自检（坏样本必须被报出来） | 通过 | 0.0s |  |
| 3 | shell 可移植性（全仓库扫描） | 通过 | 0.0s |  |
| 4 | 需求追踪闭合（128 条 TC 双向） | 通过 | 0.0s |  |
| 5 | 布局守卫负向对照（坏样本必须被报出来） | 通过 | 0.0s |  |
| 6 | 仓库布局（dist 四个目录 + 目录归属 + 旧路径不得复活） | 通过 | 0.1s |  |
| 7 | 脚本语法（scripts/ 与 build/ 的 python 全部可编译） | 通过 | 0.0s |  |
| 8 | DMG 布局校验自检（坏样本必须被报出来） | 通过 | 0.0s |  |
| 9 | 安装包脚本语义自检（坏样本必须被报出来） | 通过 | 0.0s |  |
| 10 | 安装包脚本语义（按用户装 / 目录一致 / 卸载关自启 / 7.1+ 编译期断言） | 通过 | 0.0s |  |
| 11 | 包边界（internal 核心包不依赖 platform 层） | 通过 | 0.4s |  |
| 12 | 文档审计（注释规则 / 编号 / 状态列） | 通过 | 0.3s |  |
| 13 | go vet（含 desktop tag） | 通过 | 0.2s |  |
| 14 | go vet（-tags desktop） | 通过 | 0.8s |  |
| 15 | gofmt 无未格式化文件 | 通过 | 0.1s |  |
| 16 | 函数规模（圈复杂度≤10，NBNC≤50） | 通过 | 0.1s |  |
| 17 | 重复代码（重复行占比 ≤3%） | 通过 | 1.5s |  |
| 18 | macOS 菜单栏文件门控（.m 只在 desktop+cgo 下参与） | 通过 | 0.3s |  |
| 19 | go test ./... | 通过 | 4.2s |  |
| 20 | 控制台契约（jsdom：概览/模型/工具/Chat/Responses/历史 48 项） | 通过 | 1.6s |  |
| 21 | 控制台授权链路（jsdom：过期/登录/粘贴/退出 24 项） | 通过 | 8.1s |  |
| 22 | 控制台异常路径（jsdom：503/5xx/中止/半帧/XSS 18 项） | 通过 | 1.7s |  |
| 23 | 四平台构建矩阵（win/darwin × amd64/arm64） | 通过 | 3.6s |  |
| 24 | Windows 资源（.syso 与源图同步 + exe 内 .rsrc 核对） | 跳过 | 0.0s | 当前平台无法执行 |
| 25 | PE 导入表（只依赖系统 DLL，无 VC 运行库） | 通过 | 0.0s |  |
| 26 | 控制台真实浏览器回归（Chromium 无头，首屏占位被 JS 替换） | 通过 | 1.9s |  |
| 27 | 构建本机目标制品（黑盒探测用） | 通过 | 0.4s |  |
| 28 | 平台黑盒探测（未授权路径矩阵 → dist/reports/parity/probe-<平台>.json） | 通过 | 1.3s |  |
| 29 | 双平台一致性对拍（两侧快照相减） | 跳过 | 0.0s | 本机只有单平台快照；跨平台对拍在 CI 的 parity 作业里做 |
| 30 | 防火墙入站规则（真建 → 回读 7 项 → 删净 → 2 项负向对照） | 跳过 | 0.0s | 非 Windows，或当前 shell 未提权 |
| 31 | 长跑与留档清理（本地假上游施压 + 168h/1s 对照） | 通过 | 23.0s |  |
| 32 | 导出可搬运数据目录（别名 + 授权文件 + 留档 + 清单） | 通过 | 0.6s |  |
| 33 | 导入刚导出的数据目录（换路径启动 + 逐项回读） | 通过 | 0.5s |  |
| 34 | Windows amd64 桌面包（托盘 + -H windowsgui + 8 个条目） | 跳过 | 0.0s | 需要 Windows PowerShell |
| 35 | Windows arm64 桌面包（托盘 + -H windowsgui + 8 个条目） | 跳过 | 0.0s | 需要 Windows PowerShell |
| 36 | Windows amd64 安装包（Inno Setup 7.1，setup.exe） | 跳过 | 0.0s | 需要 Inno Setup 7.1.x 的 ISCC.exe（没装时退出码 3 记跳过） |
| 37 | Windows arm64 安装包（Inno Setup 7.1，setup.exe） | 跳过 | 0.0s | 需要 Inno Setup 7.1.x 的 ISCC.exe（没装时退出码 3 记跳过） |
| 38 | 安装包端到端（静默装/卸 + 卸载项 + 数据保留） | 跳过 | 0.0s | 需要上一步先产出 setup.exe；没有则退出码 3 记跳过 |
| 39 | macOS .app 离线组装（--no-sign，任意平台） | 通过 | 1.3s |  |
| 40 | .app 结构校验（7 项 + 4 个负向对照） | 通过 | 0.1s |  |
| 41 | macOS .app 签名 / DMG | 通过 | 18.0s |  |
| 42 | DMG 布局回读（.DS_Store 坐标 / 背景 / 窗口） | 通过 | 2.8s |  |
| 43 | 桌面包冒烟（解压后逐项实跑 + 托盘自检 9 项；断言数看输出） | 跳过 | 0.0s | 当前平台无法执行 |

## 平台边界

- Windows 制品：本机只验了构建与元数据（PE、GOOS/GOARCH、CGO=0），**运行时未执行**。
- Windows 运行时（托盘、-H windowsgui、桌面包冒烟）必须在 Windows 上跑同一条命令复核。
- macOS 开机自启已实现（internal/autostart：写 plist + launchctl，8 例单测在 Windows 上跑通），真机 launchctl 与登录触发未验。
- macOS 菜单栏（AppKit/NSStatusItem）**已实现**（src/cmd/server/desktop_darwin.go/.m/.h），但**本机编不了 cgo**：它的编译与 8 项自检由 CI 的 desktop job 在 macOS 上做（`CGO_ENABLED=1 go build -tags desktop` + `-desktop-selftest`）。本机能验的只有 `CGO_ENABLED=0` 的回退构建（stub）与 `.app` 结构样本。真机人眼项（图标观感、深浅色反相、点击后浏览器前置、注销重登自启）仍未验，见 RTM 的 TC-MAC-01/02/03/06/07。
- macOS 的 `.app` 图标已接线（`packaging/icons/Icon.icns` → `Contents/Resources/AppIcon.icns` + `CFBundleIconFile`），结构由「.app 结构校验（7 项 + 4 个负向对照）」这一步保证；但"Finder 里看起来对不对"只能人眼看，且 DMG 外观需 macOS。
- 代码签名（Authenticode / codesign / 公证）均未做：Windows 会触发 SmartScreen，macOS 需 `xattr -d com.apple.quarantine`，见《安装指南》§5。

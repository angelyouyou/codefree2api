# 剩余工作规划（清账后 30 项欠账）

> 文档版本：**v1.29.6**（2026-12-12）
> 上游依据：[需求追踪矩阵 §1~§6](../requirements/rtm-ir-sr-ar.md)、[第十八~二十批复核](document-audit.md)
> 口径：本文件只管「RTM 里仍未关闭的条目怎么关」，不重复需求正文。状态列含义与 RTM §0 一致。

## 0. 一句话结论

清账（v1.29.5）之后 RTM 里还剩约 30 项未关闭，**其中真正要写代码的只有 2 项**（codefree-o
自动导入、macOS 菜单栏），其余是「等机器」「等人眼」「等资质」。所以本轮规划的重点不是写功能，
而是**把能在 Windows 开发机 + GitHub Actions 上验证的那部分验证掉**，把不能验证的写清楚由谁、
在哪台机器上关。

## 1. 四类欠账与处置

### 1.1 真代码缺口（1 项：卡在密钥派生）

| 编号 | 内容 | 为什么本轮不做 | 关闭条件 |
|---|---|---|---|
| IR-005 / SR-005-02 / AR-005-02 / A-13 / T-M1-02 | codefree-o 自动导入（读 `codefree.json`、解密 refresh token、无则降级 oauth） | 落盘格式**已解出**（真实样本 `~/.codefree-o/.local/share/codefree.json` 的 `v1:<iv12>:<ct13>:<tag16>` = AES-256-GCM，明文 13 字节可打印）；卡在**密钥派生**——1040 种 KDF 组合（PBKDF2-SHA256 6 档迭代 × 密码 {userId/主机名/用户名/`codefree-o`…} × 盐 {iv/`codefree-o`/`srvcloud`…} + HKDF-SHA256 + 裸 SHA-256，nonce=iv、tag=末 16 字节）全部未命中，CLI 侧 JavaScript 被混淆（字符串数组 + 轮转解码器，且目标区间内没有 `atob`，说明内联了自定义 base64），算法尚未读出。**不写猜测式解密**：猜错比「明说不支持」更坏 | 有真实样本（✅ 已有）+ 密钥派生确认 + 3 条 UC（`UC-AUTH-05` 起） |
| IR-013 / SR-013-02 / AR-013-02 / A-31 / UC-MAC-01/02/03 / T-M5-01 | macOS 菜单栏 `NSStatusItem`（无 Dock、模板图标、`open` 控制台） | 需要 macOS SDK + cgo，Windows 上连编译都做不到（R-12 已定「有 Mac 时再做」） | ✅ 已实现（v1.29.7）：`desktop_darwin.go/.m/.h` + `desktop_selftest_darwin.go`；macOS CI 上 `CGO_ENABLED=1` 构建 + 8 项自检。剩余只有真机人眼项 |

### 1.2 能在本机/CI 验证的（本轮实现，4 项）

| # | 欠账 | 本轮做法 | 关闭的 RTM 条目 |
|---|---|---|---|
| 1 | 「控制台只在 jsdom 里测过，真实浏览器没跑」 | 新增 `scripts/check-console-browser.py`：起真服务，用本机 Edge/Chrome 无头加载 `/console/`，断言「JS 真跑完了」（加载占位被替换掉、活动列表有内容） | SR-007-01、A-17 的「真实浏览器未测」；UC-UI-08 的 Edge 侧 |
| 2 | 「干净机器上解压即跑」只差复验 | 新增 `scripts/check-pe-imports.py`：解析 PE 导入表，断言**只依赖系统 DLL**（没有 `vcruntime*`、`msvcp*`、`api-ms-win-crt*`） | UC-BLD-03 / A-45 的「无 VC 运行库」一半 |
| 3 | 链式回填「跨进程重启未测」、清理「跨重启未验」、留档「120 条未压测」 | 新增 `scripts/check-restart.py`：同一数据目录起→停→起，断言 `previous_response_id` 链仍在、过期留档被清、120 条分页逐页走完 | SR-002-02、SR-010-02、A-27、UC-STO-01 |
| 4 | 「`-race` 跑不了（本机无 C 编译器）」 | 核查 CI 配置后发现 `build` job 的**三平台矩阵早在跑 `go test ./... -race -count=1`**，所以本轮不是新增 job，而是把这条事实写进台账；本机确实没有 gcc，如实标「只有 CI 验」 | IR-016、A-35、UC-OPS-03 |

### 1.3 只能等机器的（7 项，本轮只更新台账）

UC-MAC-04（`.app` 的 stop 脚本）、UC-MAC-05 + SR-018-03 + A-43（`launchctl` 真加载）、
UC-MAC-06/07（DMG 出包与离线降级）、SR-014-01 + A-32 + UC-MIG-01/03（Windows↔macOS 实机互拷）、
SR-019-01/02 + UC-DIFF-06 + A-44 + IR-019（双平台 128 条一致）、SR-013-01 + A-30 + UC-BLD-02
（另外三个产物的运行时）、SR-007-02 + A-18 + UC-UI-08 的 Safari 侧。

**处置**：不写「进行中」这种假状态；保持 `⏸ 等待环境` 并在本文件登记「要什么机器」。
CI 的 `desktop-macos-latest` job 现在会**真的**在 macOS 上 `CGO_ENABLED=1` 构建菜单栏并跑 8 项自检（v1.29.7 落地）——
它就能顺手验掉 UC-MAC-01/02/03，这是本轮之后最省力的路径。

### 1.4 等人眼 / 等资质的（6 项，本轮只更新台账）

| 项 | 为什么机器替不了 |
|---|---|
| Windows §9.6 四步（图标观感、菜单观感、点击效果、注销重登） | 「好看不好看」「点了有没有反应」是人眼判断；机器只能验到「句柄非默认、菜单项一致」 |
| A-45 / UC-BLD-03 干净机器整包跑 | CI runner 是干净机器，但它不会双击；本轮把「依赖」这一半机器化（见 1.2-#2） |
| UC-MAC-06 DMG 外观、Finder 图标观感 | 需要 macOS + 人眼 |
| IR-015 / UC-SEC-04 防火墙入站规则 | 安装层动作且要管理员；进程内做不了，脚本层的 `New-NetFirewallRule` 又必须在提升权限下才可验 |
| Windows Authenticode 签名 | 需要代码签名证书（要买/要企业资质） |
| macOS `codesign` + notarization | 需要 Apple Developer 账号（$99/年） |

### 1.5 一条被误当「已通过」的项

**IR-019 是 `❌ 未达成`，不是「差不多」**：128 条 UC 只在 windows/amd64 上跑满过（107 条可执行
检查全过、`blocked` 清零），macOS 侧的 `UC-DIFF-06` 从未执行。等 1.3 的 macOS 机器到位才能改判。

## 2. 本轮的验收方式

新增的 4 项都要**同时**满足三条，缺一条就不算完成：

1. 能在本机 `python scripts/ci.py` 里作为独立步骤跑，失败会让门禁红；
2. 有**负向对照**（故意构造坏输入，证明检查真的会红，而不是恒绿）；
3. 结果写进 RTM 对应条目的状态列，并注明「机器验到哪一步、还差什么」。

第 4 项（`-race`）例外：本机没有 C 编译器；核查后发现 CI 的**三平台 `build` job 早已在跑
`go test ./... -race -count=1`**，所以结论来自 CI 而不是本机——文档里只写「CI 验过，本机从未执行」。

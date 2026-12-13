# UC 覆盖报告（§15 全量 128 条）

> 由 `scripts/ops/uc-coverage.py` 生成，登记表在 `tests/coverage/uc-coverage.json`。生成时间：2026-12-13 21:04，耗时 115.8s。

> 判定口径：`自动可跑` = 指向的测试/脚本执行通过即认为该用例通过；`部分自动化` = 主干已断言、缺口写在备注里；其余四类是**当前无法在 CI 里证明**的用例，按原因分类，不做"已通过"表述。

## 1. 总览

| 归属 | 条数 | 占比 | 含义 |
|---|---|---|---|
| 自动可跑 | 86 | 67% | `auto` |
| 部分自动化 | 29 | 23% | `partial` |
| 需要真实凭据 | 4 | 3% | `creds` |
| 需要目标平台真机 | 7 | 5% | `os` |
| 需要真实界面/浏览器 | 2 | 2% | `gui` |
| 依赖未实现功能 | 0 | 0% | `blocked` |
| **合计** | **128** | 100% | — |

## 2. 按模块分布

| 模块 | 自动可跑 | 部分自动化 | 需要真实凭据 | 需要目标平台真机 | 需要真实界面/浏览器 | 依赖未实现功能 | 合计 |
|---|---|---|---|---|---|---|---|
| ANT | 11 | 0 | 0 | 0 | 0 | 0 | 11 |
| AUT | 4 | 0 | 0 | 0 | 0 | 0 | 4 |
| AUTH | 9 | 3 | 1 | 0 | 0 | 0 | 13 |
| BLD | 2 | 3 | 0 | 0 | 0 | 0 | 5 |
| CFG | 10 | 0 | 0 | 0 | 0 | 0 | 10 |
| CHAT | 9 | 3 | 0 | 0 | 0 | 0 | 12 |
| DIFF | 0 | 2 | 3 | 1 | 0 | 0 | 6 |
| MAC | 0 | 3 | 0 | 4 | 0 | 0 | 7 |
| MDL | 7 | 2 | 0 | 0 | 0 | 0 | 9 |
| MIG | 1 | 2 | 0 | 0 | 0 | 0 | 3 |
| OPS | 4 | 2 | 0 | 2 | 0 | 0 | 8 |
| RSP | 11 | 1 | 0 | 0 | 0 | 0 | 12 |
| SEC | 3 | 1 | 0 | 0 | 0 | 0 | 4 |
| SET | 4 | 2 | 0 | 0 | 0 | 0 | 6 |
| STO | 7 | 0 | 0 | 0 | 0 | 0 | 7 |
| UI | 4 | 2 | 0 | 0 | 2 | 0 | 8 |
| WIN | 0 | 3 | 0 | 0 | 0 | 0 | 3 |

## 3. 逐条明细

| UC | 优先级 | 归属 | 依据（测试 / 脚本） | 本次执行 | 备注 |
|---|---|---|---|---|---|
| UC-CFG-01 | P0 | 自动可跑 | `go test ./internal/config -run ^TestLoadDefaults_UC_CFG_01$` | ✅ 通过 |  |
| UC-CFG-02 | P0 | 自动可跑 | `go test ./internal/config -run ^TestNonLoopbackWarning_UC_CFG_02$` | ✅ 通过 |  |
| UC-CFG-03 | P0 | 自动可跑 | `go test ./internal/config -run ^TestFlagBeatsEnv_UC_CFG_03$` | ✅ 通过 |  |
| UC-CFG-04 | P1 | 自动可跑 | `go test ./internal/config -run ^TestFileOnly_UC_CFG_04$` | ✅ 通过 |  |
| UC-CFG-05 | P1 | 自动可跑 | `go test ./internal/config -run ^TestEnvBeatsFile_UC_CFG_05$` | ✅ 通过 |  |
| UC-CFG-06 | P1 | 自动可跑 | `go test ./internal/config -run ^TestSparseMerge_UC_CFG_06$` | ✅ 通过 |  |
| UC-CFG-07 | P0 | 自动可跑 | `go test ./internal/config -run ^TestBaseURLRequiresHTTPS_UC_CFG_07$` | ✅ 通过 |  |
| UC-CFG-08 | P2 | 自动可跑 | `go test ./internal/config -run ^TestBaseURLLoopbackAllowed_UC_CFG_08$` | ✅ 通过 |  |
| UC-CFG-09 | P1 | 自动可跑 | `go test ./internal/config -run ^TestInvalidYAML_UC_CFG_09$` | ✅ 通过 |  |
| UC-CFG-10 | P2 | 自动可跑 | `go test ./internal/config -run ^TestMissingExplicitConfig_UC_CFG_10$` | ✅ 通过 |  |
| UC-AUTH-01 | P0 | 自动可跑 | `go test ./internal/auth -run '^(TestAuthorizeURL|TestStartSessionMatchesVendorShape|TestParseCallbackInput|TestLoginFlowCompleteInput)$'` | ✅ 通过 | 授权 URL 形状（上游 /login/oauth/authorize + 上游 redirect_uri + state 编码本机回调）与粘贴解析均断言 |
| UC-AUTH-02 | P0 | 自动可跑 | `go test ./internal/api -run '^(TestOAuthCallbackSuccess|TestOAuthCallbackNewPath|TestAuthCompleteHandler|TestAuthCompleteHandlerErrors)$'` | ✅ 通过 | 本机回调与粘贴（complete）两条完成路径均断言 |
| UC-AUTH-03 | P0 | 自动可跑 | `go test ./internal/api -run ^TestOAuthCallbackFailure$` | ✅ 通过 |  |
| UC-AUTH-04 | P0 | 自动可跑 | `go test ./internal/auth -run '^(TestSaveFilePermissions|TestSaveFileHardensACL)$'` | ✅ 通过 | JSON 字段完整性（access/refresh/cf + 四个毫秒时间）与落盘权限均断言：POSIX 侧断 0600 位；Windows 侧用 icacls 读回 DACL，要求恰有 3 条非继承 ACE（当前用户 / SYSTEM / 管理员） |
| UC-AUTH-05 | P0 | 需要真实凭据 | `—` | — | 真实样本已找到（~/.codefree-o/.local/share/codefree.json，blob 为 v1:<iv12>:<ct13>:<tag16> 的 AES-256-GCM），但密钥派生未明（1040 组 KDF 网格未命中），故仍无法自动化 |
| UC-AUTH-06 | P1 | 部分自动化 | `go test ./internal/auth -run ^TestManagerWithoutCredentialIsUnauthenticated$` | ✅ 通过 | 无凭据→未授权 已断言；"探测到 codefree-o 后自动降级"需真机安装 codefree-o |
| UC-AUTH-07 | P0 | 自动可跑 | `go test ./internal/auth -run ^TestManagerRefreshesExpiringCredential$` | ✅ 通过 |  |
| UC-AUTH-08 | P0 | 自动可跑 | `go test ./internal/auth -run ^TestManagerRefreshIsSingleFlight$` | ✅ 通过 |  |
| UC-AUTH-09 | P1 | 自动可跑 | `go test ./internal/auth -run ^TestManagerRefreshFailureMarksExpired$` | ✅ 通过 |  |
| UC-AUTH-10 | P1 | 部分自动化 | `go test ./internal/auth -run ^TestEnvironmentMode$` | ✅ 通过 | 状态与环境变量取值已断言；"请求成功"需真实凭据 |
| UC-AUTH-11 | P1 | 自动可跑 | `go test ./internal/auth -run ^TestEnvironmentModeWithoutToken$` | ✅ 通过 |  |
| UC-AUTH-12 | P2 | 部分自动化 | `go test ./cmd/server -run ^TestAuthControllerLogout$` | ✅ 通过 | 本地文件删除与状态切换已断言；调用上游撤销端点需真实 token |
| UC-AUTH-13 | P2 | 自动可跑 | `go test ./internal/auth -run ^TestCorruptFileIsReported$` | ✅ 通过 |  |
| UC-MDL-01 | P0 | 自动可跑 | `go test ./internal/api -run ^TestModelsList$` | ✅ 通过 |  |
| UC-MDL-02 | P0 | 自动可跑 | `go test ./internal/api -run ^TestModelsRefreshOK$` | ✅ 通过 |  |
| UC-MDL-03 | P0 | 部分自动化 | `go test ./internal/api -run ^TestChatResolvesAlias$` | ✅ 通过 | 别名→canonical 的转换已断言；"上游收到哪个 ID"需抓包，归 UC-DIFF-03 |
| UC-MDL-04 | P1 | 自动可跑 | `go test ./internal/api -run ^TestChatUnknownModel$` | ✅ 通过 |  |
| UC-MDL-05 | P1 | 自动可跑 | `go test ./internal/api -run ^TestModelsRefreshUpstreamFailure$` | ✅ 通过 |  |
| UC-MDL-06 | P2 | 自动可跑 | `go test ./internal/model -run ^TestResolveAliasAndCaseInsensitive$` | ✅ 通过 |  |
| UC-MDL-07 | P2 | 部分自动化 | `go test ./internal/model -run ^TestCatalogConcurrentAccess$` | ✅ 通过 | 并发正确性已断言；`-race` 需要 C 编译器（UC-OPS-03） |
| UC-MDL-08 | P1 | 自动可跑 | `go test ./internal/api -run ^TestConsoleAliasesRoundTrip$` | ✅ 通过 |  |
| UC-MDL-09 | P1 | 自动可跑 | `go test ./internal/api -run ^TestConsoleAliasesValidation$` | ✅ 通过 |  |
| UC-CHAT-01 | P0 | 自动可跑 | `go test ./internal/api -run ^TestChatNonStreamNormalizes$` | ✅ 通过 |  |
| UC-CHAT-02 | P0 | 自动可跑 | `go test ./internal/api -run ^TestChatStreamSequence$` | ✅ 通过 |  |
| UC-CHAT-03 | P0 | 部分自动化 | `go test ./internal/api -run ^TestChatNonStreamNormalizes$` | ✅ 通过 | 多轮 messages 拼装已断言；"上游 body 逐字段一致"需抓包（UC-DIFF-03） |
| UC-CHAT-04 | P1 | 部分自动化 | `go test ./internal/upstream -run ^TestChatNonStream$` | ✅ 通过 | tools/tool_choice 透传已断言；真实上游返回 tool_calls 的往返需凭据 |
| UC-CHAT-05 | P0 | 自动可跑 | `go test ./internal/api -run ^TestStreamClientDisconnectReleasesSlot$` | ✅ 通过 |  |
| UC-CHAT-06 | P1 | 部分自动化 | `go test ./internal/api -run ^TestChatStreamTruncated$` | ✅ 通过 | 本地截断分支已断言；上游真截断（finish_reason=length）需凭据 |
| UC-CHAT-07 | P1 | 自动可跑 | `go test ./internal/api -run ^TestChatRequestValidation$` | ✅ 通过 |  |
| UC-CHAT-08 | P2 | 自动可跑 | `go test ./internal/api -run ^TestRateLimitRetryAfter$` | ✅ 通过 |  |
| UC-CHAT-09 | P2 | 自动可跑 | `go test ./internal/api -run ^TestLimiterQueues$` | ✅ 通过 |  |
| UC-CHAT-10 | P0 | 自动可跑 | `go test ./internal/api -run ^TestDecodeChunkReasoningAliases$` | ✅ 通过 |  |
| UC-CHAT-11 | P0 | 自动可跑 | `go test ./internal/api -run ^TestChatStreamSequence$` | ✅ 通过 | 空 finish_reason 不判结束的用例在该测试内 |
| UC-CHAT-12 | P0 | 自动可跑 | `go test ./internal/api -run ^TestDecodeChunkUsageOnly$` | ✅ 通过 |  |
| UC-RSP-01 | P0 | 自动可跑 | `go test ./internal/api -run ^TestResponsesNonStream$` | ✅ 通过 |  |
| UC-RSP-02 | P0 | 自动可跑 | `go test ./internal/api -run ^TestResponsesStream$` | ✅ 通过 |  |
| UC-RSP-03 | P0 | 自动可跑 | `go test ./internal/api -run ^TestResponsesGetAndDelete$` | ✅ 通过 |  |
| UC-RSP-04 | P0 | 自动可跑 | `go test ./internal/api -run ^TestResponsesGetAndDelete$` | ✅ 通过 |  |
| UC-RSP-05 | P0 | 自动可跑 | `go test ./internal/api -run ^TestResponsesChain$` | ✅ 通过 |  |
| UC-RSP-06 | P0 | 自动可跑 | `go test ./internal/api -run ^TestResponsesChainMissing$` | ✅ 通过 |  |
| UC-RSP-07 | P1 | 自动可跑 | `go test ./internal/api -run ^TestResponsesInputItems$` | ✅ 通过 |  |
| UC-RSP-08 | P1 | 自动可跑 | `go test ./internal/api -run ^TestResponsesInstructions$` | ✅ 通过 |  |
| UC-RSP-09 | P1 | 部分自动化 | `go test ./internal/api -run ^TestResponsesStream$` | ✅ 通过 | 事件序列骨架已断言；reasoning_text.delta 需真实 reasoning 响应 |
| UC-RSP-10 | P2 | 自动可跑 | `go test ./internal/api -run ^TestResponsesChainWithoutStore$` | ✅ 通过 |  |
| UC-RSP-11 | P2 | 自动可跑 | `go test ./internal/store -run ^TestCleanupRemovesOnlyExpired$` | ✅ 通过 |  |
| UC-RSP-12 | P1 | 自动可跑 | `go test ./internal/api -run ^TestResponsesStreamFunctionCall$` | ✅ 通过 |  |
| UC-ANT-01 | P0 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicNonStream$` | ✅ 通过 |  |
| UC-ANT-02 | P0 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicStream$` | ✅ 通过 |  |
| UC-ANT-03 | P0 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicValidation$` | ✅ 通过 |  |
| UC-ANT-04 | P0 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicRequestConversion$` | ✅ 通过 |  |
| UC-ANT-05 | P0 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicToolAndImageConversion$` | ✅ 通过 |  |
| UC-ANT-06 | P1 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicToolAndImageConversion$` | ✅ 通过 |  |
| UC-ANT-07 | P1 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicStopReason$` | ✅ 通过 |  |
| UC-ANT-08 | P1 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicCountTokens$` | ✅ 通过 |  |
| UC-ANT-09 | P1 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicStreamToolUse$` | ✅ 通过 |  |
| UC-ANT-10 | P2 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicStreamUpstreamBroken$` | ✅ 通过 |  |
| UC-ANT-11 | P2 | 自动可跑 | `go test ./internal/api -run ^TestAnthropicUpstreamErrors$` | ✅ 通过 |  |
| UC-DIFF-01 | P0 | 需要真实凭据 | `—` | — | 需真实凭据 + 原版二进制逐字段对拍（tests/diff/run.py，32 用例中的 chat_nonstream） |
| UC-DIFF-02 | P0 | 需要真实凭据 | `—` | — | 需真实凭据 + 原版二进制流式事件序列对拍 |
| UC-DIFF-03 | P0 | 需要真实凭据 | `—` | — | 需 mitmproxy 抓两版本上游请求（头/体除 nonce/时间戳/签名外一致） |
| UC-DIFF-04 | P1 | 部分自动化 | `python tests/diff/run.py --ref <原版二进制>` | — | 已对拍通过（模型集合一致，登记差异见 tests/diff/expected.json）；重跑需原版二进制（只有 windows/amd64 的 exe，故本检查只在 Windows 上存在） |
| UC-DIFF-05 | P1 | 部分自动化 | `python tests/diff/run.py --ref <原版二进制>` | — | 控制台三端点字段结构已对拍；`next_cursor` 取值类型是有意差异（§18.4）；原版只有 Windows 产物 |
| UC-DIFF-06 | P0 | 需要目标平台真机 | `python scripts/gates/check-platform-parity.py --dir dist/reports/parity` | — | 全 UC 双平台回归 + 归一化对拍：由 windows/macos 两侧各自 `uc-coverage.py --run --json` 产出快照，再由 `check-platform-parity.py` 逐条比对（同一份黑盒探测响应也一并比对） |
| UC-UI-01 | P0 | 自动可跑 | `node tests/console/smoke.mjs` | ✅ 通过 |  |
| UC-UI-02 | P0 | 需要真实界面/浏览器 | `—` | — | 流式增量渲染与 reasoning 灰字需真实浏览器（T-M3-02） |
| UC-UI-03 | P0 | 自动可跑 | `bash tests/setup/run.sh` | ✅ 通过 |  |
| UC-UI-04 | P0 | 部分自动化 | `bash tests/setup/run.sh` | ✅ 通过 | 环境变量导出与接入片段已断言；Claude Code 真实对话需客户端 |
| UC-UI-05 | P1 | 部分自动化 | `bash tests/setup/run.sh` | ✅ 通过 | config.toml 与 models.json 已断言；真实 codex daemon 需真机 |
| UC-UI-06 | P1 | 自动可跑 | `go test ./internal/api -run ^TestSetupScriptsRejectForeignHost$` | ✅ 通过 |  |
| UC-UI-07 | P2 | 自动可跑 | `node tests/console/smoke.mjs` | ✅ 通过 |  |
| UC-UI-08 | P1 | 需要真实界面/浏览器 | `—` | — | Safari 16 / Edge 全功能回归需对应浏览器 |
| UC-MAC-01 | P0 | 部分自动化 | `go test ./internal/desktop ./cmd/server -run 'UC_MAC_01|UC_WIN_01'` | ✅ 通过 | 菜单模型平台无关、已单测；AppKit 渲染已实现（desktop_darwin.go/.m），macOS CI 上 -desktop-selftest 8 项覆盖「NSStatusItem 有效 / 已进状态栏 / 菜单逐项与模型一致 / 动作全有实现 / 移除后查不到」 |
| UC-MAC-02 | P0 | 需要目标平台真机 | `—` | — | 深/浅色与 Retina 渲染：自检可机器判定「图标是模板图（setTemplate:YES）」，实际反相观感与 Retina 效果仍需 macOS 真机人眼 |
| UC-MAC-03 | P1 | 需要目标平台真机 | `—` | — | 深/浅色模式切换（模板图标自适应）：实现方式已定并落地（SF Symbol + setTemplate:YES，不自绘两套颜色），切换后的肉眼效果需真机；原先错挂的 launchd plist 用例属于 UC-MAC-05（自启），已纠正 |
| UC-MAC-04 | P1 | 需要目标平台真机 | `—` | — | 需 macOS 真机验证优雅退出 |
| UC-MAC-05 | P1 | 部分自动化 | `go test ./internal/autostart -run '^Test(Install|Remove|Enabled)'` | ✅ 通过 | 自启逻辑（写 plist + launchctl unload/load -w + 状态双重判定）已在 internal/autostart 单测 8 例；真机 launchctl 与登录触发需 macOS，未验 |
| UC-MAC-06 | P2 | 需要目标平台真机 | `—` | — | 需 macOS + 签名/DMG（T-M5-01） |
| UC-MAC-07 | P2 | 部分自动化 | `—` | — | 断网仍可本地服务由单测覆盖；菜单栏已实现且不介入 HTTP 路径（自检不依赖上游），但「授权状态显示上游不可达」的界面呈现仍需 macOS 真机 |
| UC-SEC-01 | P0 | 自动可跑 | `go test ./internal/api -run ^(TestHealthFieldSetAndNoToken|TestRequestLogFieldsAndNoQuery|TestModelsRefreshErrorHasNoToken)$` | ✅ 通过 |  |
| UC-SEC-02 | P0 | 自动可跑 | `go test ./internal/auth -run '^(TestSaveFilePermissions|TestSaveFileHardensACL)$'` | ✅ 通过 | 凭据文件与数据目录均为私有权限：POSIX chmod 0600/0700；Windows 走 DACL（SE_DACL_PROTECTED + 仅当前用户/SYSTEM/管理员），由 icacls 实测断言；macOS 真机复核仍在 M5 清单里 |
| UC-SEC-03 | P0 | 自动可跑 | `go test ./internal/api -run ^TestSetupScriptsRejectForeignHost$` | ✅ 通过 |  |
| UC-SEC-04 | P1 | 部分自动化 | `—` | — | 告警与命令文案由 go test（横幅 + FirewallAdviceFor 三平台）覆盖；「真建入站规则 → 回读 7 项 → 删净」由 CI 的 windows-latest 作业跑 scripts/gates/check-firewall.py（本机无法提权，故此条不登记为可执行）；macOS pf / Linux ufw 只验证文案（§18.10） |
| UC-OPS-01 | P0 | 部分自动化 | `go test ./cmd/server -run ^TestRunReleasesListenerAfterStop$` | ✅ 通过 | 停监听/关库/日志 flush 已断言；Windows 无法投递 SIGTERM，POSIX 上的 10s 退出待 CI |
| UC-OPS-02 | P1 | 自动可跑 | `go test ./internal/store -run ^TestOpenReportsCorruptDatabase$` | ✅ 通过 |  |
| UC-OPS-03 | P2 | 需要目标平台真机 | `—` | — | 本机无 C 编译器；CI 的 build job 三平台矩阵已跑 `go test ./... -race -count=1`（结论来自 CI，本机从未执行） |
| UC-OPS-04 | P1 | 自动可跑 | `go test ./cmd/server -run '^TestRunReportsPortInUse$|^TestListenerPID'` | ✅ 通过 |  |
| UC-OPS-05 | P0 | 自动可跑 | `go test ./internal/platform -run ^TestDataDir$` | ✅ 通过 |  |
| UC-OPS-06 | P1 | 自动可跑 | `go test ./internal/platform -run '^Test(Harden|ACLChecker)'` | ✅ 通过 | HardenFile/HardenDir 在 Windows 上写 DACL、POSIX 上 chmod；5 个用例含 2 个负向对照（放开给 Everyone / 保留继承 ACE 都必须被判红），防止"检查器永远说 OK" |
| UC-OPS-07 | P1 | 需要目标平台真机 | `—` | — | macOS flock 单实例需 macOS 真机 |
| UC-OPS-08 | P1 | 部分自动化 | `go test ./internal/desktop -run ^TestAutostartSpecValidation_UC_OPS_08$` | ✅ 通过 | 自启规格校验已单测；Windows 实测为“计划任务被拒→启动文件夹脚本”，macOS 侧未运行（R-12） |
| UC-SET-01 | P0 | 自动可跑 | `bash tests/setup/run.sh` | ✅ 通过 |  |
| UC-SET-02 | P0 | 部分自动化 | `bash tests/setup/run.sh` | ✅ 通过 | daemon 运行中配置与重启后校验已用替身覆盖；真实 codex daemon 未测 |
| UC-SET-03 | P0 | 自动可跑 | `bash tests/setup/run.sh` | ✅ 通过 |  |
| UC-SET-04 | P0 | 自动可跑 | `bash tests/setup/run.sh` | ✅ 通过 |  |
| UC-SET-05 | P1 | 部分自动化 | `bash tests/setup/run.sh` | ✅ 通过 | `omo` 用替身覆盖调用契约；真实 omo 二进制未测 |
| UC-SET-06 | P0 | 自动可跑 | `python tests/setup/parity.py` | ⏭ 跳过：本环境缺少 powershell/pwsh，无法做 sh/ps1 对等验证 | `setup.sh` 与 `setup.ps1` 的对拍只在 Windows 上有意义（ps1 安装器专为 Windows 写，`$env:USERPROFILE`/`-Action` 那套在 macOS 上比出来的全是平台差异）。macOS/Linux 上脚本如实退 3，覆盖率记「环境跳过」而不是失败。 |
| UC-AUT-01 | P0 | 自动可跑 | `go test ./internal/api -run ^TestModelsNoGatewayAuthByDefault$` | ✅ 通过 |  |
| UC-AUT-02 | P0 | 自动可跑 | `go test ./internal/api -run ^TestModelsGatewayAuth$` | ✅ 通过 |  |
| UC-AUT-03 | P0 | 自动可跑 | `go test ./internal/api -run ^TestHealthReportsGatewayAuthWhenEnabled$` | ✅ 通过 |  |
| UC-AUT-04 | P1 | 自动可跑 | `go test ./internal/api -run ^TestConsoleStaysOpenWithGatewayAuth$` | ✅ 通过 |  |
| UC-STO-01 | P1 | 自动可跑 | `go test ./internal/store -run ^TestListResponsesPagination$` | ✅ 通过 |  |
| UC-STO-02 | P0 | 自动可跑 | `go test ./internal/store -run ^TestChainAndCascadeDelete$` | ✅ 通过 |  |
| UC-STO-03 | P1 | 自动可跑 | `go test ./internal/api -run ^TestRecordChatSuccess$` | ✅ 通过 |  |
| UC-STO-04 | P1 | 自动可跑 | `go test ./internal/api -run ^TestRecordUpstreamFailure$` | ✅ 通过 |  |
| UC-STO-05 | P2 | 自动可跑 | `go test ./internal/api -run ^TestRecordFailureDoesNotAffectResponse$` | ✅ 通过 |  |
| UC-STO-06 | P1 | 自动可跑 | `go test ./internal/api -run ^TestConsoleRequestHistoryBuckets$` | ✅ 通过 |  |
| UC-STO-07 | P1 | 自动可跑 | `go test ./internal/api -run ^TestConsoleDataUnavailable$` | ✅ 通过 |  |
| UC-BLD-01 | P0 | 自动可跑 | `python scripts/build/build-matrix.py --version cov` | ✅ 通过 | 本平台产物 + 启动冒烟在 build-matrix.py 内 |
| UC-BLD-02 | P0 | 部分自动化 | `python scripts/build/build-matrix.py --version cov` | — | 四产物已产出并校验；跨平台运行时由 CI 三 runner 覆盖（T-M4-05 后仍非本机） |
| UC-BLD-03 | P0 | 部分自动化 | `powershell -NoProfile -ExecutionPolicy Bypass -File packaging/windows/package.ps1 -Version cov -OutDir dist/staging/cov/win` | ⏭ 环境缺 powershell，未执行 | Windows 发布包真产出（-H windowsgui + PE 子系统回读 + zip 重开校验），本机实测 51 项冒烟（含投递 WM_COMMAND 验菜单动作、包内文本文件无 BOM 且 *.ps1 必须有 BOM、8 个条目）、安装/卸载往返 20 项断言、exe 内 .rsrc 图标 58 项断言；托盘图标与 exe 文件图标均已内嵌；macOS DMG 未做（R-12） |
| UC-BLD-04 | P0 | 部分自动化 | `go test ./cmd/server -run ^TestStubDesktopRunReturnsImmediately_UC_BLD_04$` | ✅ 通过 | desktop_stub 已落地（!(desktop && windows) 构建即降级）；本机无 make，仅等价命令实测 |
| UC-BLD-05 | P1 | 自动可跑 | `python scripts/release/make-release.py --version cov --out dist/staging/cov/release` | ✅ 通过 |  |
| UC-WIN-01 | P0 | 部分自动化 | `go test ./internal/desktop ./cmd/server -run 'UC_WIN_01|UC_MAC_01|UC_BLD_04'` | ✅ 通过 | 菜单模型/地址推导有单测；托盘侧机器证据四处：①`-desktop-selftest` 9 项（图标注册且有屏幕坐标、HMENU 读回逐项一致、命令表早于弹菜单就绪、NIM_DELETE 负向对照、自带图标句柄）；②发布包冒烟按窗口类名投 `WM_COMMAND`（自启真翻转并复原、quit 后进程自己退出 exit=0 且端口释放）；③`TestInitActions_UC_WIN_01`（`-tags desktop`，本脚本不带标签故未纳入批次，CI 的 desktop 作业会跑）；④`TestDispatchOpenActions_SendExactTargets`（同上标签）证明"打开控制台/数据目录"交给 Shell 的目标逐字正确，负向对照证明"授权状态"与未知 ID 一次都不调 Shell。图标外观、鼠标命中那一下、窗口是否到前台、注销重登仍需人工（§9.6） |
| UC-WIN-02 | P0 | 部分自动化 | `powershell -NoProfile -ExecutionPolicy Bypass -File packaging/windows/package.ps1 -Version cov -OutDir dist/staging/cov/win` | ⏭ 环境缺 powershell，未执行 | 互斥体单实例已测；-H windowsgui 由打包脚本回读 PE 子系统=2；发行包双击未人工复验（§9.6） |
| UC-WIN-03 | P0 | 部分自动化 | `go test ./internal/desktop -run ^TestScheduledTaskArgs_UC_WIN_03$` | ✅ 通过 | schtasks 参数生成已单测；创建/删除真实计划任务的链路本机实测结论为“普通用户被拒绝→退到启动文件夹脚本”，见 R-12 |
| UC-MIG-01 | P0 | 部分自动化 | `—` | — | 跨平台搬迁由 CI 的 migration-win-to-mac 作业真做：Windows runner 导出数据目录（别名+授权文件+留档+清单），macOS runner 解包启动并回读 9 项，另加「篡改清单必须导入失败」负向对照（§18.12）。本机只验同机搬目录（T-M4-03）；登记表仍在 <本机构建产物> 占位下无法执行，故 runnable=false |
| UC-MIG-02 | P1 | 自动可跑 | `python scripts/gates/check-migration.py --bin <本机构建产物>` | — | T-M4-03 已实跑 11/11（换二进制后 data 保留、无迁移报错）；此处不重复执行（本机由 scripts/ci.py 的 migexport/migimport 两步覆盖同一条链路） |
| UC-MIG-03 | P1 | 部分自动化 | `—` | — | 反向搬迁由 CI 的 migration-mac-to-win 作业真做（macOS 导出 → Windows 启动）；「ACL 自动修正」仍未实现（R-12/§19.5），这条不能算关 |

## 4. 未自动化原因汇总（补测试的优先级依据）

- **需要真实凭据**（4 条）：UC-AUTH-05、UC-DIFF-01、UC-DIFF-02、UC-DIFF-03
- **需要目标平台真机**（7 条）：UC-DIFF-06、UC-MAC-02、UC-MAC-03、UC-MAC-04、UC-MAC-06、UC-OPS-03、UC-OPS-07
- **需要真实界面/浏览器**（2 条）：UC-UI-02、UC-UI-08


# CodeFree2API 跨平台版（Windows + macOS）— 需求追踪矩阵（IR / SR / AR / 测试用例 / 任务跟踪）

> 配套文档：《设计文档》`docs/design/design-and-implementation.md`（下称《设计文档》）；目录规划 `docs/design/workspace-layout.md`
> 文档版本：**v1.29.4**（2026-12-12）
> - **v1.29.4：首次 GitHub Actions 全绿（2026-12-12）**：提交 `b9a0144` 触发的 run `48986093610` 10 个 job 全部 success（仓库守卫、控制台契约、平台边界、三平台单测、两平台桌面包集成、UC 覆盖、发布打包），从 14:33:17Z 到 14:39:58Z 共 6 分 41 秒；产物 `release-b9a0144…`（20.0 MB）、`desktop-windows-latest`（16.2 MB）、`desktop-macos-latest`（20.4 MB）、`uc-coverage`（6.9 KB）。全绿的路径是四轮才走完的：run#2 五处环境假设错、run#3 一处真缺陷 + 一处检查假绿、run#4/5 同一真缺陷的剩余 4 个同类字段。**这不等于「产品已在 macOS 真机验证」**——真机菜单栏、DMG 外观、签名仍未验（R-12），Linux 侧的 UC 覆盖真跑也仍未验（UC job 在 windows-latest 上跑）。
> - **v1.29.3：第三轮 CI 复核——一条真缺陷 + 一处检查自身的假绿（2026-12-12）**：v1.29.2 推上去后 8 个 job 只剩 3 个红：UC 覆盖（npm 路径解析，已单独修）与 ubuntu/macOS 的 `数据迁移与覆盖升级`。后者查出来是**真缺陷**：`store` 在"留档库已就绪"日志里写了库文件的**绝对路径**，而 `gateway.log` 就在数据目录里——目录一搬，旧机器路径就跟着过去了，这正是 UC-MIG-01/03 要防的事。更值得记的是**为什么本机与 Windows runner 一直绿**：Windows 上进程把 `C:\...\Temp\cf-migrate-xxxx` 解析成 8.3 短名（`CONSTA~1\...\CF864F~1`），而检查按长路径做字节扫描，扫不到 ⇒ 同一处泄漏在 Linux/macOS 红、Windows 绿，纯属运气。两处都改：① 产品侧日志只记文件名（`file` 字段；绝对路径还会顺带泄露用户名，本不该进日志，位置由 `-data-dir` 决定）；② 检查侧把路径的**长名/短名/两种分隔符**都当针（`windows_short_path()` 走 `GetShortPathNameW`），扫不到短名就说明检查自己是瞎的。新增 `TestOpenLogsNoAbsolutePath` 钉住"日志不含数据目录绝对路径"；负向对照实测：造一个用短名写出的泄漏文件，新扫描能命中，干净文件不误报。本机 11 项迁移检查复跑全过，`gateway.log` 首行确认为 `{"msg":"留档库已就绪","file":"codefree2api.db",...}`。
> - **v1.29.2：第二轮 CI 复核，再拦 5 个"本机绿、runner 红"的缺陷（2026-12-12）**：v1.29.1 推上去后，包边界、控制台契约、仓库守卫三个 job 转绿，剩下的红逐个查完——**都不是产品功能坏了，而是"本机环境替我们把问题挡住了"**。① **就绪预算写死 15 s**：`scripts/build-matrix.py` 与 `scripts/check-migration.py` 都只等 15 s，本机够用，runner 上"刚链接的二进制 + 冷缓存 + macOS 首次运行检查"不够，于是 `四平台交叉编译…本机冒烟`（windows/macos）与 ubuntu 的 `数据迁移与覆盖升级` 稳定红，报出来的却是一条 `ready:false`/`服务未就绪`——读起来像产物起不来。改为默认 60 s、可用 `CODEFREE_WAIT_READY` 放宽，并在失败时打印子进程退出码与输出尾部（"崩了"与"只是慢"必须能分开）。② **自启两条路径只认了一条**：有权限时注册计划任务，被拒绝时退回"启动"文件夹脚本；冒烟只找 `Startup\codefree2api.cmd`，而 GitHub 的 Windows runner 上 schtasks 是**成功**的（脚本不存在），于是假红成"开启后没有产物"。改为脚本存在性 + `schtasks /Query` 两条一起判；落在计划任务时显式跳过"原样执行登录脚本"（不 `/Run`，避免与冒烟自己抢端口），并新增"关闭后计划任务已删除"断言。③ **macOS 自带 bash 3.2 把中文当变量名**：`build/macos/bundle.sh` 的 heredoc 里 `版本 $VERSION）`，在 macOS 上解析成 `VERSION）: unbound variable`（`set -u` 直接退出），而 Windows 的 Git Bash 上同样的行没事 ⇒ 本机绿、macOS 的"形态 B 打包"红。凡"变量紧跟中文标点"处一律 `${VERSION}`。④ **缺工具被记成用例失败**：`tests/setup/parity.py` 只探测 `powershell`，Linux runner 上只有 `pwsh`，于是直接 `SystemExit` 非零 ⇒ UC-SET-06 红。改为 `powershell → pwsh → powershell.exe` 依次探测，都缺时按仓库既有约定 **退出码 3 = 环境跑不了**，`scripts/uc-coverage.py` 同步把退出码 3 记成"环境跳过"而不是失败。⑤ **UC 覆盖 job 的宿主选错了**：这 128 条里有 86 批 go test + 15 个脚本检查，多数按本机 Windows 环境写成（sh/ps1 对等、计划任务、DACL），放 ubuntu 上既验不了 Windows 侧、又会把缺工具算成失败；改为 `runs-on: windows-latest`，Linux 侧的诚实信号交给三平台单测矩阵。**验证**：本机迁移检查 11 项、对等检查 31 项、结果矩阵四平台、桌面包冒烟 **54 项 0 失败**（含自动改用被占用以外的端口、收尾后端口已释放断言）全部通过；`.app` 用 `--no-sign` 重新组装后 `快速开始.txt` 里版本号正确渲染为 `dev`（无 `${...}` 字面量残留）。
> - **v1.29.1：仓库上云 + 首次 GitHub Actions 复核，拦下 4 个真缺陷（2026-12-12）**：推送前只验过本机（Windows、无 `-race`），一推到 GitHub 就红了 5 个 job——它们不是"环境噪音"，而是 4 个可复现的缺陷：① **分层违规**：`internal/auth` 直接 import `internal/platform`（v1.29 接线时引入），撞上仓库既有的 `platform-isolation` 门禁；改为 `internal/auth/perms.go` 的 `Hardener{File,Dir}` 钩子 + `cmd/server` 启动时 `auth.SetHardener(platform.HardenFile, platform.HardenDir)`，并把该门禁**补进本地 CI**（新增 `scripts/check-package-boundary.py`，默认门禁 16 → **17 步**），本地与 Actions 从此同一份实现；`run` 生命周期用例断言 `auth.HardenerInjected()`，防"忘了注入"变成静默降级。② **UI 契约脚本硬编码本机绝对路径**（`tests/ui/auth-flow.mjs` 里的 `C:/Users/constantine/...`），在 Linux/macOS runner 上直接 `ENOENT`；改为按 `import.meta.url` 相对解析。③ **四条生命周期用例写死 5 s 启动预算**，在 `go test -race` 的 CI 机器上必然超时（本机没开 race 所以一直绿）；改为 30 s 且可用 `CODEFREE_TEST_BOOT_TIMEOUT` 放宽，失败信息点明"可能是 race/冷缓存"。④ **ACL 负向对照的前提不成立**：原先假设"`t.TempDir()` 新建文件一定有继承 ACE"，而 GitHub Windows runner 的 `D:\a\_temp` 是受保护 DACL、新文件拿不到任何继承 ACE，于是判据返回空、用例假红；改为先用 `HardenDir` 造可继承父目录、再让子文件继承，并加"确实有继承 ACE"的前置自检。同轮把 `internal/auth` 的端到端 ACL 用例改成显式注入平台实现（测试文件 import 不算违规：门禁只跑非测试依赖），并补 `perms.go`/`perms_test.go`（默认实现、注入、恢复、只覆盖一部分）。**验证**：本机默认门禁 **17 步 16 通过 / 1 跳过 / 0 失败（126.1 s）**；负向对照实测——临时把 `internal/platform` 重新 import 回 `auth` → 门禁 exit 1，恢复后 exit 0。**上云结果**：`main` 14 个提交 / 219 个文件推至 `github.com/angelyouyou/codefree2api`（公开仓库），远端 `main` 与本地 `c31a532` 一致。
> - **v1.29：Windows 凭据权限真的落到 DACL + 配置告警进日志（2026-12-12）**：用户批准的「3 单独一轮」。① **根因**：`os.Chmod(0o600)` 在 Windows 上只翻转只读位，读写仍由继承来的 DACL 决定——所以 v1.28 之前「凭据文件 0600」在 Windows 上**是没兑现的**，`codefree-auth.json` 继承着 `Users` 一类 ACE，只是 `%APPDATA%` 恰好按用户隔离才没在单账号机器上暴露。② **实现**：新增 `internal/platform/securefile_windows.go`（纯 `syscall`，无第三方依赖）——`OpenCurrentProcessToken` 取当前用户 SID → SDDL `D:P(A;{OI}{CI};FA;;;SY)(…;BA)(…;<SID>)` → `ConvertStringSecurityDescriptorToSecurityDescriptorW` 解析 → `SetNamedSecurityInfoW(SE_FILE_OBJECT, DACL|PROTECTED_DACL)` 应用 → `LocalFree` 释放；POSIX 侧对应 `securefile_unix.go`（`chmod 0600`/`0700`）。③ **接线三处**（缺一处等于没做）：`platform.EnsureDir` 建目录后 `HardenDir`；`auth.SaveFile` 先收紧目录 → `CreateTemp` → 收紧临时文件 → 才写内容 → `Rename`；`cmd/server/run.go` 启动时对**已存在**的 auth 文件补一次 `HardenFile`（老版本留下的宽 DACL 不必等下一次令牌轮换）。④ **机器证据**：真实数据目录 `icacls` 从 `NT AUTHORITY\SYSTEM:(I)(F)` / `BUILTIN\Administrators:(I)(F)` / `CONSTANTINE\constantine:(I)(F)` 变为三条**无 `(I)`** 的 `(F)`，`gateway.log` 同步记「授权文件权限已收紧」；重启后 `/healthz` 仍 `authorized`、chat 200。⑤ **测试**：`internal/platform` 5 例（文件恰 3 条非继承 ACE / 重复收紧幂等 / 目录带 `(OI)(CI)` 且子文件自动继承同一套私有 ACE）+ **2 个负向对照**（`icacls /grant *S-1-1-0:(R)` 放开给 Everyone 必须报红；未收紧文件必须报「存在继承来的 ACE」），`internal/auth` 端到端 `TestSaveFileHardensACL`（走真实 `SaveFile` 再读回文件与目录）+ 失败路径用例。⑥ **同轮修掉的第二个真缺口**：配置告警原先**只**走 `printBanner`（stdout），而桌面形态 `-H windowsgui` 没有控制台——「数据目录回退」「`import_local_auth=true` 目前不生效」这类告警在托盘模式下等于不存在。现在 `run.go` 4.1 步把 `cfg.Warnings()` 逐条写进结构化日志（`lg.Warn("配置告警", …)`），新增 `TestRunLogsConfigWarnings` 断言日志里能搜到原始告警文本。**诚实边界**：只测了单机单账号（没做「第二个 OS 账号读不到」的真机验证）；FAT32/exFAT 无 ACL 支持，此时收紧会**明确报错**而不是假装成功；`Administrators`/root 永远能读——安全目标是「同机普通账号之间隔离」，不是「防管理员」；`codefree2api.db` 与 `gateway.log` 仍只靠目录 `0700` 的继承结果，未单独收紧。
> - **v1.28：macOS `.app` 图标接线 + `auto` 模式诚实化 + IR 状态列订正（2026-12-12）**：用户批准的「1+2+4」一轮。① **图标**：`build/macos/bundle.sh` 原来去 `build/macos/AppIcon.icns` 找图标（那里从来没有文件），且 Info.plist 里根本没写 `CFBundleIconFile`——两处叠加的效果是「包里没有图标、Finder 用通用图标」，而且因为是一句 `if [ -f ... ]` 静默跳过，任何门禁都不会红。现在改为：图标源固定 `build/icons/Icon.icns`（`build/macos/AppIcon.icns` 仅作兼容回退），**找不到就报错退出**（不再静默），复制为 `Contents/Resources/AppIcon.icns`，plist 写 `CFBundleIconFile=AppIcon`。② **任意平台可验**：新增 `--no-sign`（跳过 codesign 与 DMG，只组装目录），并把 LaunchAgent 模板生成改为「非 macOS 时临时编一个本机二进制来 `-print-autostart plist`」——因为不能执行包内那个 darwin Mach-O。于是 Windows 上也能产出**真实结构**的 `.app`：`bash build/macos/bundle.sh --no-sign --out dist/assemble/macos`（实测 exit 0）。③ **校验器**：新增 `scripts/check-macos-bundle.py`，7 项断言（骨架 / Info.plist 关键键 / ICNS 魔数+长度自洽+字节与源文件一致 / Mach-O 且 `GOOS=darwin`、`CGO_ENABLED=0` / LaunchAgent 模板字段 / launcher-stop 行为 / 快速开始诚实性）+ **3 个负向对照**（砍掉 `CFBundleIconFile`、把图标裁成 1 张、把二进制换成文本）。实测 7/7 通过、3/3 对照报红。CI 因此多两步（`.app` 离线组装、结构校验），平台边界表从「Windows ⛔ 跳过」改成「组装+结构 ✅ / 签名+DMG 仅 macOS」。④ **`auto` 不再假装**：`auth_mode=auto` 的语义是「先导入本机 codefree-o 登录态，失败再 oauth」，而本实现从来没有那一步（全仓只有配置位，没有读 `codefree.json` 的代码，R-04 未闭合），实际等价 `oauth`。现在启动横幅在「授权模式」下多一行「授权说明」，结构化日志在桌面（无控制台）形态下也有一条 `授权模式说明` 告警，`import_local_auth=true` 还会进 `Warnings()`——三处都指向同一个纯函数 `Config.AuthModeNote()`，避免文案漂移。用例：`TestAuthModeNoteOnlyForAuto`（auto 有说明 / oauth、environment 没有）、`TestValidateWarnsImportLocalAuthUnsupported`（显式打开必告警、默认不吵）、`TestBannerNotesAutoImportUnsupported`（三种模式各一遍横幅）。⑤ **IR 状态列订正**：IR-004/006/007/011/012/014/015/017/018 长期停在「待开发」，与代码事实相反（这一列自 v1.5 起没再动过）——本轮按「代码 + 可指认的证据」逐行重写，并把 IR-019 单列为**未达成**（只有 windows/amd64 实跑）。同轮订正 §19.5 里与 R-13 矛盾的「尚未实现 `user_version` 递增迁移」、A-12「PKCE 待开发」、A-34「待开发」。**诚实边界**：`.app` 的**观感**（Finder 里图标好不好看、双击能否启动、DMG 外观）仍需 macOS 真机；`--no-sign` 产物**未签名**，拷到 Mac 要先 `codesign --force --deep --sign -`；`auto` 的导入仍未实现，本轮只保证「不再沉默」。
> - **v1.27：控制台「浅色模式左侧菜单不变浅」修复（2026-12-12）**：用户贴图指出浅色模式下只有内容区变亮、左侧导航仍是深蓝。根因是 `--sidebar-bg/--sidebar/--sidebar-dim` 只在 `:root` 定义了**深色**值、`body.theme-dark` 再覆盖一遍更深的同色系——变量看着分主题，其实两套都是深色。改为浅色作默认（`--sidebar-bg:#fff`、`--sidebar:#24364e`），暗色块只做覆盖；同时把原先写死的白/半透明白常量收进主题（新增 `--sidebar-strong`、`--sidebar-hover`、`--sidebar-line`），并给侧边栏加 1px 右边框在浅色下与内容区分隔。**新增回归守卫** `src/web/console/theme_test.go`（`TestSidebarFollowsTheme`）：断言 `:root` 侧边栏底色亮度 > 0.7、暗色块 < 0.15、两种主题下 `--sidebar` 与 `--sidebar-dim` 对底色对比度均 ≥ 4.5:1、6 个 `--sidebar-*` 变量两块都定义齐；**负向对照**（把两个值改回深蓝）用例报 `--sidebar-bg=#101a2b 亮度 0.010 < 0.70` 失败。守卫当场逼出一处真问题：浅色分组标题 `#7b8ca3` 只有 3.47:1，已改 `#64748b`（5.0:1）。视觉证据四张截图：静态快照浅/暗各一 + **运行中实例**（`dist/win-package-amd64` 重打包后 PID 13020，服务端 `/console/app.css` 已是 `--sidebar-bg:#ffffff`）浅/暗各一；同一实例 chat **200**。**边界**：截图是 headless Edge 渲染，未覆盖真机 DPI 缩放、深色系统偏好下的首帧闪变（`prefers-color-scheme` 未接，主题只靠 cookie `console-theme`，首帧由 `:root` 决定）。
> - **v1.26：托盘「没有图标」的两层根因 + 任务栏重建自愈（2026-12-12）**：用户报"没有看到托盘图标"，实机排查分两层。**第一层是拿错二进制**：`dist/windows-amd64/codefree2api-server.exe` 是四平台矩阵的**形态 A** 产物，不带 `-tags desktop`，`newDesktop` 落到 `desktop_stub.go`，只起服务、永远无图标；带托盘的是 `make win-package` 的 `dist/win-package-amd64/codefree2api-server.exe`（`-tags desktop` + `-H windowsgui`，PE `Subsystem==2`）。换包后三处机器证据同时成立：日志 `{"msg":"桌面外壳已启动"}`、进程有窗口类 `CodeFree2APITray`、注册表 `HKCU\Control Panel\NotifyIconSettings` 的 `ExecutablePath` 指向该 exe 且 `IsPromoted=1`（提示文字 `CodeFree 2API dev（授权：authorized）`）。**第二层是真缺陷**：原实现没订阅 `RegisterWindowMessageW("TaskbarCreated")`——`explorer.exe` 重启后 Shell 侧图标登记全丢，只能重启程序才找回。修复三要点：注册消息编号运行期分配故只能用 `if` 比对（`case` 只吃编译期常量）；重加前先 `NIM_DELETE`（同 `hWnd+uID` 重复 `NIM_ADD` 会失败）；失败静默（不能让托盘线程崩）。新增两条 `-tags desktop` 单测 `TestResolveTaskbarCreatedMessage_UC_WIN_01`（编号非零、落在 `0xC000–0xFFFF`、重复调用不漂移）与 `TestReAddIcon_NoWindowIsNoop_UC_WIN_01`；**边界**：Explorer 真重启后的图标复活仍属人工项（§9.6）。同轮把"在用的实例"作为验收对象重跑七项：chat 非流式 **200**（`finish=stop`、`usage{42,133,175}`）/ 流式 **200**（22 分片）；Responses 非流式 **200**（`completed`、`usage{42,109,151}`）/ 流式 **200**（29 事件，尾部 `output_text.delta×3 → output_item.done → completed`）；Anthropic 非流式 **200**（`thinking(signature 44 字符)+text(21 字)`、`usage{42,123}`）/ 流式 **200**（54 事件，`signature_delta@45` 早于 `content_block_stop@46`）/ 工具 **200**（`get_weather{"city":"杭州"}`）/ `count_tokens` **200** `{"input_tokens":10}`；同一进程同一数据目录下 DSH 自身流量 14 条全 200（最大 114,960 B / 10.6 s）。门禁：`go test ./...` exit 0、`go vet -tags desktop ./...` exit 0、`go test -tags desktop ./cmd/server` 全过、`package.ps1` 重打包（5,330,407 B，PE 校验 + 8 条目）通过。另清掉 17 条历史自检留下的通知区域失效登记（现仅剩 3 条：DSH、本次托盘版、原版路径）。**诚实边界**：清理第一条命令按 `Test-Path` 过滤时误把 5 条以已知文件夹 GUID 开头的系统登记（`explorer.exe`、`Taskmgr.exe`、`SecurityHealthSystray.exe`、`MoNotificationUx.exe`、`OfficeClickToRun.exe`）一并删掉——它们的路径写法 PS 解析不了，工具判"文件不存在"；影响仅限于这些图标可能回到"溢出区默认"，Windows 会在对应程序下次登记图标时重建条目；后续两遍改用"只删 `%TEMP%` 下路径"的保守规则。
> - **v1.25：cf 链作废 → 重登 → 真账号七项全绿（2026-12-12 第三轮）**：上一轮把真实账号的 cf 链跑死（`400 invalid_client`），按《设计文档》§5.5.4 的结论请用户重新扫码授权，`/healthz` 立刻由 `expired` 回到 `authorized`（`user_id` 不变）——**"cf 链作废 ⇒ 重登 ⇒ 立即可用"这条唯一恢复路径是实测走通的**。随后把两条兼容面重跑一遍（预算给够，`max_tokens`/`max_output_tokens`=512）：chat 非流式 **200**（`finish_reason=stop`、`usage{42,80,122}`）/ 流式 **200**（36 分片）；`/v1/responses` 非流式 **200**（`status=completed`、`output=[message(output_text)]`、`usage{42,104,146}`）/ 流式 **200**（**42 事件**：`created → reasoning_text.delta×36 → output_item.added → output_text.delta×2 → output_item.done → completed`、`usage{42,155,197}`）；`/v1/messages` 非流式 **200**（`content=[thinking(28 字), text("收到")]`、`signature` **44 字符**、`usage{35,18}`）/ 流式 **200**（13 事件，`signature_delta` 在 `content_block_stop` 之前）/ 工具 **200**（`tool_use get_weather{"city":"杭州"}`）；`count_tokens` **200**（`{"input_tokens":1}`）。同轮钉死三条边界：① `previous_response_id` **只在 `store:true` 时可用**——父响应 `store:false` 时返回 **400** `invalid_request_error`（`previous_response_id "resp_…" 不存在`），`store:true` 下追问"我刚才让你说的是哪两个字"正确回答 `收到`；② `output_item.added/done` 只在**真有正文增量**时才发（v1.24 那轮 15 事件是"推理段吃满预算、没有正文"的特例），`UC-RSP-02` 旧表述已更正；③ `output_tokens_details.reasoning_tokens` **恒为 0**（上游 usage 无 reasoning 计数，不臆造；`reasoning_text` 增量本身真实发出）。文档：§5.5.4 补"恢复路径已验证"、§6.3/§6.4 补"重新登录后复验"、《文档审计》第十四批 18 行。同轮把 `/v1/models` 报的 **5 个模型**逐条打一遍 chat：DeepSeek / GLM-5.3 / Qwen3.8 / TeleXing 全部 **200 `stop`**，`Xing4.1-Preview` **200 `length`**（64 预算被 239 字推理吃满）；跨面抽测 Responses 走 GLM、messages 走 Qwen、count_tokens 走 Xing4.1 均 **200**；不存在的模型返回 **400 `model_not_found`**（`param=model`，不落 500）。各家 `usage` 形状不同（`prompt_tokens_details` 只有部分模型有），网关原样透传不补齐——见《设计文档》§5.1 的模型矩阵表。
> - **v1.24 补充②：Responses / Anthropic 两条兼容面用真实账号验收 + 登出补"上游撤销"的负结果（2026-12-12）**：① 用同一真实账号（373814，`authorized`）在真实二进制上把两条兼容面各跑一遍：`/v1/responses` 非流式 **200**（`status=incomplete`+`max_output_tokens`、`usage{35,64,99}`）、流式 **200**（3537 B / 15 事件 / `[DONE]`）、`store` 全链 **200→200→200→404**；`/v1/messages` 非流式 **200**、流式 **200**（事件序逐条核对）、`count_tokens` **200**、**工具往返 200**（`stop_reason=tool_use`、`get_weather {"city":"杭州"}`，流式发两片 `input_json_delta`）。同一轮补掉一个 schema 缺口：Claude 把 thinking 块的 `signature` 当必填，我们此前不产出 → 现在给 `sha256(thinking)` 的 base64 确定性占位并在流式 `content_block_stop` 前补 `signature_delta`（回归 `TestAnthropicStream`/`TestAnthropicToolUse`）。② 补齐"上游撤销"时**先证伪**：14 条候选 revoke/logout 路径全部 **501『接口未定义』**，换 token 端点对 `grant_type=revoke/logout/...` 一律 **400 Not Found**，原版二进制只含 `/oauth/access_token` 与 `/user` 两个上游端点、**没有任何 revoke URL** ⇒ 上游没有撤销接口，原版登出也只动本地。据此把 `Logout` 做成"本地硬保证 + 撤销尽力而为"：内存状态先作废（`epoch++`）、auth 文件**零覆盖后删除**（`secureRemove`）、仅在配置 `CODEFREE_REVOKE_URL` 时按 RFC 7009 发一次（5s 超时、失败只 `warn`）、environment 模式不删不撤销；并修掉一个真竞态——刷新在飞时点登出，刷新结果回来若照旧落盘等于把凭据写回，现由 `Manager.epoch` 判序丢弃（`ErrLoggedOut`）。真实二进制验证（用真实凭据**副本**做，避免销毁唯一凭据）：登出前 `authorized` → `POST /auth/codefree/logout` **200** → 后 `missing`、文件消失、chat 回 **502 `upstream_auth_required`**（与原版口径一致）；配不可达撤销端点再登出仍 **200** 且日志两条（安全擦除 + 撤销未成功带 `connection refused` 原文）。回归：`internal/auth/logout_test.go` **6 例**；文档新增《设计文档》§5.5.3（含 4 条证据 + 6 行验证表）。**诚实边界**：登出**不会**让上游旧令牌失效（上游没有该能力）；thinking 的 `signature` 是占位串，仅供 schema 形状，上游不认。
> - **v1.24：真实账号端到端跑通——「登录成功但对话永远失败」的根因是 cf 令牌用错了链（2026-12-12）**：用户要求"用真实账号在浏览器里点完一整遍"，本轮以"一次成功的 `/v1/chat/completions`"为唯一验收口径。用真实账号 373814 在 Edge 里完成授权（扫码/短信由用户完成），本地 MITM 代理（:8899）完整记录原版客户端的 6 个请求，逐字段对齐后发现上游有**两条独立令牌链**：标准 OAuth 链（`access_token` JWT 24h + `refresh_token` 10d，只用于身份接口）与 **CodeFree 会话链**（`x_cf_token` 1800s + `x_cf_refresh_token` 604800s，chat 的 `X-Cf-Token` **只认它**）。此前把登录响应里的 `id_token`（实测是空串）当 cf 令牌、再用 `access_token` 兜底，于是恒定拿到上游 `{"optResult":101,"msg":"xCfToken is invalid for cfToken hmac validation"}`——报错长得像签名问题，实际是令牌走错了链。正确的取得方式是换取成功后**立刻** `GET /api/usercenterbackend/user`（Bearer JWT）取响应尾部下发的 `x_cf_token`/`x_cf_refresh_token`；该接口只认刚签发的 JWT（同一 JWT 放几分钟再调固定 401 `Bad credentials`），之后只能靠 `grant_type=refresh_x_cf_token` + `x_cf_refresh_token` + **`client_secret`**（缺则 400 `incorrect_client_credentials`）续期，且两条链每次续期都**轮换**令牌。同时抓包证伪两处旧结论：chat 请求**不带** `Authorization`（只发 `X-Cf-Token`，我们已删除该头，避免 JWT 过期后拖垮本可续期的对话）、上游回调**不回传 `state`**（只带 `from`/`randomCode`/`code`，本地改用 `randomCode` 反查，粘贴路径仍校验 `state`）。落地：新增 `internal/auth/cf.go`（`DefaultUserInfoURL`/`fetchCfToken`/`refreshCfToken`/`DefaultClientSecret`）、`Credential` 扩 4 个 cf 字段（同样毫秒落盘）、`Manager.Refresh` 改为两条链各自判断互不阻塞、登录换取后立即取 cf 令牌（**取不到也不让登录失败**，因为授权码已消费）、`upstream/client.go` 去掉 `Authorization`。实测：真实浏览器整遍登录 → `authorized`/`user_id=373814`/auth 文件 6 个 cf 字段；非流式对话 **HTTP 200**（`finish_reason=length`、`usage.total_tokens=49`）；流式 **HTTP 200**（2801 B 分片）；把 `cf_token_expires_at` 改成过期后重启 → 首个请求前自动续期且两令牌都轮换、对话仍 200。回归：`internal/auth/cf_test.go` **7 例**（含"缺 cf 刷新令牌时标准链仍刷新成功"）、`TestDoChatHeaders` 改断言"chat 不发 Authorization"、全仓 `go test ./...` 全绿。文档同步：§5.2 表头 H-01/H-02、§5.3 步骤 4~6、§5.5 重写为双链并新增 §5.5.2（含 15 项复核表）、《文档审计》第十二批、UC-AUTH-02/04/07 与 UC-CHAT-06 状态更新。**诚实边界**：`cf_token` 与 `x_cf_token` 的语义差别未逐个撞（只验证 `x_cf_token` 可用）；上游撤销接口仍未实现（`Logout` 只删本地）；codefree-o 本地导入对真实 `codefree.json` 仍报 `refresh token has expired`（本机文件时间戳，非本轮引入）；Anthropic/Responses 两条兼容面**尚未**用真实账号验收。> - **v1.23：控制台「登录 CodeFree」修好（原来必然落到上游 404 页）**：用户截图暴露的问题不是前端而是**协议形状**——我们把 `redirect_uri` 写成本机地址、授权端点写成 `/oauth/authorize`，两者上游都不认，浏览器于是停在 `https://www.srdcloud.cn/404?client_id=…&code_ch…`，而前端 16 项契约断言全绿（桩不校验 URL 形状，属于"测试替身与真实上游脱节"）。证据来源是把本机原版 `codefree-o` 1.12.0 用空 `OPENCODE_TEST_HOME` 起一次登录，**逐字符**拿到权威 URL：端点 `/login/oauth/authorize`、`redirect_uri=https://www.srdcloud.cn/login/oauth-srdcloud-redirect`、`state` 是 **base64url** 编码的 `http://127.0.0.1:<port>/oauth2callback?from=codefree-o&randomCode=<hex>`；原版提示还明说"若页面只显示回调 URL，可直接粘贴完整 URL"。**404 的机理也复算了**：上游 SPA 服务端对任何路径都回 200 外壳，是否 404 由前端路由表决定；抓当前线上 `js/app.2e947c4e.js`（2,327,901 B）正则取路由共 29 条，含 oauth 的 10 条里有 `/login/oauth/authorize`，而**没有 `/oauth/authorize`**——所以旧地址必然落 404 分支。据此重写 `internal/auth`（`DefaultAuthorizeURL`/`DefaultRedirectURI`/`LocalCallbackPath`、state 编码、`validateLocalBase` 只认回环+带端口+不带路径）、新增 `GET /oauth2callback` 与 `POST /auth/codefree/complete`（粘贴回调 URL 或裸授权码；`ParseCallbackInput`；粘贴内容里的 state 与调用方不一致 → `ErrStateMismatch`，防诱导完成他人授权）、控制台授权面板加粘贴输入框与按钮（成功清空并刷新、失败显示服务端原文）。回归：`TestStartSessionMatchesVendorShape`（路径/`redirect_uri`/state 解码/换 token 重发同一 `redirect_uri`）、`TestParseCallbackInput` 7 例、`TestLoginFlowCompleteInput`、`TestAuthCompleteHandler*`、`TestAuthControllerCompleteInputPersists`、UI `auth-flow.mjs` **16 → 23 项全绿**。**顺带修掉三处自述不实**：`tests/ui/package.json` 与 README 把 `smoke.mjs` 写成同目录脚本（真实位置 `tests/console/smoke.mjs`，44/44 通过）、`ci.yml` 的断言数写 16、`document-audit`/`workspace-layout` 沿用旧数。**诚实边界**：上游页面本身仍可能因云端会话状态给 404（那是云端侧，不是本网关的 URL 构造）；本轮**未**在真实账号上点完整一遍浏览器跳转（无可用账号会话），证据来自原版客户端的权威 URL + 本地协议断言 + 真实上游换 token 端点的 400 回执。同轮把 CI 自述也校准到实测值：`scripts/ci.py` 默认 **15 步**（14 通过 + 1 跳过 = macOS 打包，约 136 s），加 `--with-coverage` 为 **16 步**（约 1200 s，其中 UC 覆盖独耗 980 s），`docs/assets/{ci-report,build-matrix,uc-coverage}.md` 三份生成物本轮全部重跑刷新；`platform_notes()` 里「macOS 菜单栏尚未实现、Windows exe 图标同样缺」这一段已经与事实不符（图标早在 v1.22 就进了 PE `.rsrc`），一并改成现状描述，并补上「签名/公证均未做」的明示。
> - **v1.21 自建签名链路打通真实云端 + 三处与原版的互操作缺陷（2026-12-10）**：上一轮「自建实现对真实云端签名未通过」的根因不是算法而是**密钥找错了**——从原版 `hmac.New` 调用点回溯实参来源，按 `len=0x2c` 精确取出 `.rdata 0x7a75e2` 的 44 字节 base64（解码 32 字节）作为 `upstream.DefaultSigningSecret`（`CODEFREE_SIGNING_SECRET` 仍可覆盖），**11 组真实抓包向量重算签名全中**；随后**不设任何环境变量、不经任何代理**直连真实云端：`/v1/models` 返回 5 个模型（E-03 真实响应，`GLM-5.3-TokenPlan` 184000/16000、`Xing4.1-Preview` 917504/131072 …）、非流式 `/v1/chat/completions` 200 且 `content="收到"`（usage 35/41/76）、流式 200 共 15 分片以 `data: [DONE]` 结束。同轮用二分实验定位两处**必需头**：缺 `projectId` → 406（明着报错）、缺 `Clientversion` → **HTTP 200 + `{"retCode":9}`**（暗着失败，表现为「回答是空的」），均已恒发并补 `TestDoAlwaysSendsClientVersion`/`TestDoDefaultsProjectID`；模型目录主端点改为 E-03（`clients/codefree-o/versions/1.9.0`），E-02 `providers` 实测恒为空数组、降为兜底（**R-02b 关闭**）。另修三处把我们的 exe 放进原版目录就会踩到的互操作缺陷：**R-16** 授权文件过期时间单位（原版是 Unix 毫秒，我们曾写 RFC3339 → 两边互相判「已过期」）、**R-17** 数据目录与配置定位（原版认 exe 同目录，我们只认用户目录 → 便携使用表现为「配置不生效、历史全空」）、**R-18** 原版留档库结构不兼容（覆盖安装即启动失败 → 改为识别后原文件不动、改用 `<base>-v2.db`）；各有回归用例（`store_interop_test.go` / `platform/datadir_test.go` / `store_test.go` 的留档库识别）。复盘原版 `-help`（2026-12-10 复验：11 个 flag、退出码 1、`-import-local-auth` 无 `(default true)`）后又改正一处**自述不实**：我们的 `DefaultImportLocalAuth` 写着 `true` 并注释「与原版一致」，实际原版默认 `false`；已按实测改为 `false` 并同步断言与设计文档 §4/§18.4-12/13。托盘菜单补「打开日志」与原版对齐（7 项 → 8 项，未配日志文件时置灰），`TestDispatchOpenActions_SendExactTargets` 逐字断言交出的三个 Shell 目标；自检的「动作都映射到命令 ID」改为**从菜单模型推导期望集合**（手抄的"四个动作"在加项后已经是假通过）。打包冒烟 **44 → 48 项**：新增包内四个文本文件逐条「无 BOM」断言。另把上一轮如实标注的**已知缺口**补掉：示例配置原先内嵌在 `package.ps1` 的 here-string 里（Go 测试读不到、键覆盖率只能人工核对），现挪成独立文件 `build/windows/config.yaml.example`，并由 `internal/config/example_test.go` 三个用例断言「14 个 yaml 键全部在示例中出现」「示例过 `KnownFields(true)` 严格解析」「示例的 `import_local_auth` 显式 false」。**同一轮又对拍出 `/v1/models` 的字段口径错位**：`maxTokens` 被直接当 `context_window` 输出（184000，原版是总窗口 200000），`max_input_tokens` 一直缺失，`capabilities.tools` 因「上游 protocols 不写 tools」被全判为 false。改法是按原版/上游真实语义拆开（`maxTotalTokens`→总窗口、`maxTokens`→输入上限），并以实测（5 个模型带 `tools` 参数全部 HTTP 200，其中 4 个直接回 `tool_calls`）与原版 payload 为依据把 `tools` 判为 true；改后 5 个模型的 5 项数值与原版逐项相等。另登记 `UC-DIFF-04` 的字段说明（§18.4-11 更正：此前写成「字段超集」不实，我们其实缺 `api_capabilities` 与 `*_modalities`）。**同轮补齐两处工程缺口**：① `scripts/ci.py` 提供一条命令跑完「静态检查→单测→四平台构建→本机打包→冒烟」，失败即停、跳过单列、结束写明平台边界（实测 windows 全量 11 步通过 1 步跳过、132 s）；② 打包改为**可复现**（zip/tar/gzip 时间戳钉死），连续两次打包 5 个归档与 `checksums.txt` 逐字节相同，同时修掉 `make-release.py` 里 `ZipInfo` 默认 `ZIP_STORED` 导致 windows 归档未压缩（12.3 MB → 5.2 MB）。**同轮又修三处文档事故**（用户问「Mac 下没有桌面版吗」时暴露）：① 新写的安装指南曾把 macOS 桌面说成「`-tags desktop` 下交叉编译通过」——实际 darwin 落回 `desktop_stub.go`，菜单栏按 R-12 **未实现**，已按事实改写；② 指南与两个 CLI 快速开始曾让 macOS/Windows-CLI 用户跑 `-apply-autostart on`——该命令在无桌面外壳构建里返回退出码 2，已改为「Windows 用桌面版或自建计划任务；macOS 用随包 `install-autostart.sh`」；③ 两个 macOS 归档现在随包 `install-autostart.sh`/`uninstall-autostart.sh`（0755，`bash -n` 通过），此前自启脚本只在仓库里，用户等于拿不到。
> - **v1.21 补二：端口占用者 PID + 两条「状态与事实不符」的 UC 收口（2026-12-11）**：启动失败时的提示原来只说「端口已被占用」，需求原文要求给 PID 指引却一直没做——现改为 Windows 走 `iphlpapi.GetExtendedTcpTable(TCP_TABLE_OWNER_PID_LISTENER)`、Unix 走 `lsof -t` 查出占用者，实测输出「占用者：PID 4184」（用一个真占端口的进程对拍，PID 精确匹配），`UC-OPS-04` 由**待开发**直接**关闭**（新增 5 例单测：`TestListenerPID_FindsSelf/WildcardAddr/NoListener/RejectsBadAddr`、`TestNTOHS`）。同时扫出两处**文档状态与代码事实相反**：`UC-OPS-04`/`UC-AUT-04` 在 RTM 里仍写「待开发」，而前者早有 `TestRunReportsPortInUse`、后者本就是 #4 定论的「控制台可选鉴权」——现补 `TestConsoleStaysOpenWithGatewayAuth` 把「`/v1` 要密钥、`/console` 与控制台 API 不要」焊死，并把「开了 `api_key` 也不等于能安全暴露 `/console`」写进《设计文档》§6.1 与《安装指南》§6；两条 UC 均转**关闭**。顺带纠正一处数量口误：`requireGatewayAuth` 覆盖的是 **7 个 `/v1` 处理器**（models、chat、messages、count_tokens、responses 的 POST/GET/DELETE），原文档写「9 个入口」。覆盖分布随之变为 自动 83 / 部分 30 / 凭据 4 / 真机 9 / 界面 2。
> - **v1.22：Windows exe 文件图标 + 按用户安装向导 + CI 扩到 14 步（2026-12-11）**：三件事一起做，因为它们是同一条证据链——① **exe 文件图标**（此前只有托盘图标，资源管理器里是白板）：本机没有 `windres`/`rc.exe`/mingw，于是按 COFF/PE 规范**纯 Go 手拼** `.syso`（`src/cmd/winres`）：`.ico` → `RT_ICON`+`RT_GROUP_ICON` 资源树 → `.rsrc` 段 → COFF 目标文件，amd64/arm64 两份（机器类型 `0x8664`/`0xAA64`、重定位 `ADDR32NB` 3/2）。两个「错了也不会报错」的点已写进《设计文档》§11.1.4：数据项的 `OffsetToData` 存的是最终映像 RVA，必须挂 `ADDR32NB` 重定位交给链接器补基址（少了下 `go build` 照样成功、图标却空白）；以及 `RT_GROUP_ICON` 才是资源管理器的「说明书」（只有一堆无主 `RT_ICON` 会显示空白）。图标按用户要求**底色改为品牌蓝 `#2563eb`**（与控制台 `--brand` 同值），`.ico` 含 16/24/32/48/64/128/256 七张。验证分三层：`cmd/winres` 6 例单测（资源树布局 / 重定位位置 / COFF 头 / `-check` 能抓「改了图没重生成」）、`scripts/check-exe-icon.py` **另写一份 PE 解析器**读链接后的 exe 逐张比对字节（58 项断言，两个架构 + 桌面版 exe 全过）、`scripts/check-winres.py` 把两件事串成 CI 一步。② **安装向导**：本机同样没有 Inno Setup/NSIS，写 `.iss`/`.nsi` 编译不了也验不了，于是用 PowerShell 做**按用户安装**（`build/windows/install.ps1` / `uninstall.ps1`，装到 `%LOCALAPPDATA%\Programs\codefree2api`，写开始菜单快捷方式与 HKCU 卸载项，无需管理员）；`scripts/check-installer.py` 用临时目录与临时注册表键**真装真卸**（20 项断言：文件落位、快捷方式目标、DisplayName/版本/UninstallString/体积/NoModify、卸载后三处清空、重复卸载幂等、默认不删数据）。踩到并记下一个真实坑：桌面版是 GUI 子系统（`-H windowsgui`），stdout 没挂控制台，`& exe -version` 拿不到输出 → 打包时额外落 `VERSION.txt` 作版本来源。桌面包因此 5 → 8 个条目（新增 `install.ps1`/`uninstall.ps1`/`VERSION.txt`），冒烟 48 → 51 项，并新增一条**相反的** BOM 断言：`*.ps1` 必须**带** BOM（PowerShell 5.1 会把无 BOM 脚本按 ANSI 解码，中文变乱码甚至语法报错），其余文本仍必须无 BOM。③ **产物与文档同步**：全部归档重打（exe 各增约 22 KB），`checksums.txt` 双向复核 + 篡改自检通过；连打两次 4 个 CLI 归档与 `checksums.txt` **逐字节相同**（`.syso` 的 `TimeDateStamp` 恒 0，不破坏可复现性）。新号码：windows-amd64 `5,226,990 B`/`f0c132e0f0f4`、windows-arm64 `4,721,731 B`/`ae318a6fb827`、darwin-amd64 `5,192,313 B`/`56282ac03d07`、darwin-arm64 `4,849,502 B`/`83cfd7e445e7`、桌面版 amd64 `5,297,652 B`/`f8e7143f84d8`、arm64 `4,787,636 B`/`20afa297b0b8`。**诚实边界**：图标的「Explorer 里好不好看」与 Alt+Tab/任务栏缩放表现只能人眼验收（已写进《设计文档》§9.6 第 9 项）；安装器的「在设置里点卸载按钮」未逐点击验（等价的命令行已验）。**未做**：图标未签 Authenticode（与 R-06/R-07 同一缺口）；macOS `.icns` 仍未接进 `bundle.sh`（等菜单栏一起做）。
> **同轮修掉三个「门禁跑不起来」的真缺陷（不是新功能，是让验证能在"本机正跑着自家产品"这种常态下说真话）**：① Windows 单实例互斥体名此前**不含数据目录**（`_ = dir` 丢弃），与《设计文档》§9.4「锁必须跟着数据目录走」直接矛盾——后果是任何 `run()` 立刻以「已有实例」退出 0（报错像"服务起不来"），CI/冒烟/生命周期用例全被这条锁挡住；改为 `Local\<name>-<sha256(目录)[:8]>`，并用 `TestSingletonDistinctDirsCoexist` 先复现旧行为再修（同时给 `cmd/server` 加 `newSingleton` 测试接缝，不再靠"跑测试前先关网关"的口头约定）。② `build/windows/package.ps1` 的暂存目录被正在运行的 exe 锁住时硬失败（Window 会锁住执行中的映像），改为退到带时间戳的备选暂存目录继续打包。③ 冒烟脚本用 `FindWindowW(class, None)` 取**第一个**同类窗口，本机跑着用户的网关时投递的 `WM_COMMAND` 会打到别的进程上——实测把常驻实例 quit 掉、并在 Startup 里留下 `codefree2api.cmd`（已清理），改为 `EnumWindows` + `GetWindowThreadProcessId` 按「类名 + 子进程 PID」匹配，冒烟恢复 51/51。修完后 `scripts/ci.py` 全量 16 步**可在网关运行中整跑**：15 通过 / 1 跳过（macOS 签名与 DMG）/ 0 失败。

> - **v1.21 补：macOS 自启从「不支持」变成「支持」（2026-12-11）**：原先 darwin 落回 `desktop_stub.go`，`-apply-autostart on` 报「当前构建不含桌面外壳」。新增 `src/internal/autostart`（无构建标签，纯文件+命令编排）与 `src/cmd/server/autostart_darwin.go`（darwin 接线），`-apply-autostart on|off` 在 macOS 上真正写 `~/Library/LaunchAgents/com.codefree2api.agent.plist` 并 `launchctl load -w`；无自启能力的构建（Windows 命令行版、Linux）移到 `autostart_unavailable.go`，行为不变。安装指南与 `快速开始.txt` 里「macOS 不能用 `-apply-autostart`」的说法同步失效并已改写；`deploy/macos/*.sh` 退化为薄包装（`exec` 那条命令），避免两份 plist 逻辑漂移。**未验项**：真机 `launchctl` 与登录触发（UC-MAC-05 停在「验收」）。
> - **决策（2026-12-11）：macOS 菜单栏延后到「有 Mac 时」做**。用户在同轮二选一里明确选了这条路，理由是 Windows 上写不出可验证的 AppKit 代码（R-12）。处置：UC-MAC-01/02/03/06/07 统一标为 `⏸ 等待 macOS 环境`（不是「待开发」，避免被当成排期问题），《设计文档》§9.3 补了可直接照做的实现清单（4 处文件改动、构建命令、6 个已知坑、验收命令、CI 增量、估时 1.5 天）。当前 macOS 可交付物 = 命令行版 + 自启 + `.app` 打包脚本。状态变化：`SR-001-02`、`SR-004-01`、`AR-001-02`、`AR-004-01`、`AR-006-01/02`、`AR-011-01`、`AR-018-01`、`A-01`、`A-03`、`A-10`、`A-15`、`UC-WIN-01`（补「打开日志」）、`UC-OPS-05` **关闭**；风险 `R-02b`/`R-16`/`R-17`/`R-18`/`R-19` 关闭。**诚实边界**：§2/§3/附录 A 另有多行状态比 §4（权威状态源）陈旧（如 `A-02`/`A-12`/`A-14` 仍写「待开发」），本轮只订正与本轮证据直接相关的行，通盘订正留待下一轮。
> - **v1.20 Windows 桌面外壳收尾：把「只能人看」的部分压到最小（2026-12-10）**：新增 `-desktop-selftest`（`cmd/server/desktop_selftest_{windows,stub}.go`），用 Win32 自己的查询接口把 9 项检查变成机器可判定——`Shell_NotifyIconGetRect` 拿到图标**真实屏幕坐标**（某一轮实测 `(3142,1736)-(3222,1832)`，坐标与句柄每轮不同）、`GetMenuItemCount/GetMenuStringW/GetMenuState` 把真 HMENU 读回来与 `BuildMenu` 逐项比对（7 项、文案/置灰/勾选/分隔符全一致）、`NIM_DELETE` 后同一接口必须查不到（负向对照）、`hIcon` 与系统默认图标句柄不同（证明用的是自带 `.ico`）；退出码 0/1/**3=环境不具备**，无头 CI 记跳过而不是红。新增 `scripts/gen-icons.py`（Pillow 确定性出图：`tray.ico` 四尺寸 / macOS 模板图 / 手写 `.icns` / 预览图），`internal/desktop/icons.go` 用 `go:embed` 打进二进制，`iconHandle()` 落盘后 `LoadImageW(LR_LOADFROMFILE)` 加载。冒烟脚本从 27 项扩到 **44 项**，新增「原样执行『启动』文件夹里的 `.cmd` 看服务是否真起来」「托盘自检」与「按窗口类名投递 `WM_COMMAND` 验证菜单动作真执行」（最后一条做过负向对照：摘掉 `initActions()` 后报 4 项失败）。**撞出并修掉真缺陷 R-14**：自启命令里写着 `exe -desktop`，而 `-desktop` 从未注册，`flag` 包直接报 `flag provided but not defined: -desktop` 退出——表现为「自启已开启、登录后什么都没有」，现有 `TestDesktopFlagAccepted` 守回归。同轮还修掉 **R-15**：命令表原先只在弹菜单时填充，外部送来的 `WM_COMMAND` 被静默丢弃（真实鼠标点击必然先弹菜单，所以人工点不出来，只有自动化会"假通过"）；现由 `initActions()` 在消息循环前备好命令表，自检加一项 `DeepEqual` 断言、单测 `TestInitActions_UC_WIN_01` 守契约。同时把"打开控制台/数据目录"的 Shell 出口做成可替换的 `openTarget`，`TestDispatch*` 逐字断言交出去的目标（含空格/中文），并用负向对照证明"授权状态"与未知 ID 一次都不调 Shell。状态变化：`IR-013`、`SR-013-02`、`AR-013-02`、`UC-WIN-01`、`T-M5-02/T-M5-03` → **验收**（剩余项仅 macOS 菜单栏与 §9.6 的「人眼/人手」四步）。
> - **v1.19 桌面外壳落地 + 两处判断更正（2026-12-10）**：`internal/desktop`（菜单模型 + launchd plist + `schtasks` 参数）、`cmd/server/desktop{,_stub,_windows}.go`（Win32 托盘，`-tags desktop`）、`build/windows/package.ps1`、`build/macos/bundle.sh`、`deploy/{windows,macos,linux}` 全部落地；新增 `-print-autostart plist|schtasks|status` 与 `-apply-autostart on|off` 单份自启实现。**实测**：托盘版编译/启动/`/healthz` 200、发布 zip 5 条目且 PE `Subsystem=2`、Windows 自启"计划任务被拒 → 启动文件夹脚本"开/关/查循环、macOS 打包 dry-run。状态变化：`UC-BLD-03`、`UC-WIN-01/02/03`、`UC-MAC-01/03`、`UC-OPS-08` → **联调**；`SR-013-02`、`SR-017-02`、`SR-018-03`、`A-31/A-40/A-43/A-45` 同步。**更正**：① R-13（"库结构无版本迁移函数"）**不成立**，迁移框架自始存在，本轮补前向/回滚两个用例后关闭；② §3 的 `SR-018-02` 状态"待开发"与 §4 的"✅ 关闭"矛盾，按 §4 事实订正。UC 覆盖重跑：可执行 **105/105 通过**、`blocked` 清零。
> - **v1.18 UC 覆盖报告（T-M4-05，2026-12-10）**：新增 `tests/coverage/uc-coverage.json`（128 条逐条归属）+ `scripts/uc-coverage.py`（闭合/引用/真跑三重校验）+ `docs/assets/uc-coverage.md`（报告）+ `make uc-coverage`，《设计文档》新增 §11.2.1。分布：**自动可跑 82 / 部分自动化 25 / 需真凭据 4 / 需真机 12 / 需界面 2 / 依赖未实现 3**；可执行 **100 条全部通过、0 失败**（windows/amd64 实跑）。引用校验会在测试改名后立刻变红，避免映射退化成空话。`UC-DIFF-06`/`SR-019-01/02`/`A-44` 转**联调**——单平台 100/100，macOS 侧与 `UC-DIFF-01~03` 仍未执行。CI 新增 `coverage` 作业（上传报告）。另：`.gitignore` 补 `__pycache__/`，清理三处脚本缓存目录。
> - **v1.17 发布打包与 checksums、CI 矩阵重写（2026-12-10）**：新增 `scripts/make-release.py`（`make release`）与《设计文档》§11.1.2。四平台归档 `codefree2api-<ver>-<os>-<arch>.{zip,tar.gz}` 附 `checksums.txt`（`sha256sum -c` 通用格式）与 `manifest.json`；脚本**打完再验**（重开归档解出二进制重算摘要）+ 独立解析复核 + **篡改自检**（追加一字节必须被验出）。实测四条目齐全、摘要一致；另用 PowerShell `Get-FileHash` 独立复核全 `OK`，并把 `windows-amd64` 归档解压到全新目录直接跑通（`-version` / `/healthz` 200 / `/v1/models` 4 条）。`UC-BLD-05`、`SR-017-01/03`、`A-39` 关闭；`UC-BLD-04`/`SR-017-02`/`A-40` 转联调——**`desktop_stub` 实际不存在**（形态 B 代码目录为空，新风险 R-12）。CI 重写为 6 作业（守卫 / 三平台单测+构建矩阵+迁移 / 发布 / 前端 / 边界 / 形态 B），删掉指向已删除 `tests/e2e` 的失效步骤，并补上 `check-traceability.py`、`build-matrix.py`、`check-migration.py`、两个前端测试。另新增风险 R-13（库结构无版本迁移函数）。`T-M4-04` 关闭。
> - **v1.16 数据迁移与覆盖升级实测（2026-12-10）**：新增 `scripts/check-migration.py`（`make migrate-test`）与《设计文档》§19。做法是**真的搬一次、真的换一次二进制**：写授权文件与别名 → 整目录拷到不同路径 → 按字节扫数据目录确认**不含旧绝对路径**（`/` 与 `\` 两种写法都扫）→ 把二进制拷到另一个目录后再启动 → 断言 `/healthz` 200、别名仍在、`/console/api/responses` 可查、`/v1/models` 可用、日志无迁移告警。实测 **11/11 通过**；守卫含反向自检（往临时目录写含路径的文件必须被扫出、干净目录必须为空）。`UC-MIG-02` 关闭；`UC-MIG-01`、`UC-MIG-03` 转联调——**未在 macOS 实机验证**，`UC-MIG-03` 的 ACL 自动修正也未逐项断言。`T-M4-03` 转联调、`SR-014-01/02` 转联调。另记两条开放项：跨 schema 版本迁移函数尚未实现、大库迁移未测（§19.5）。
> - **v1.15 构建矩阵落地与产物校验（2026-12-10）**：新增 `scripts/build-matrix.py` 与 `make matrix`，一次产出四平台（windows-amd64/arm64、darwin-amd64/arm64）产物并逐份校验：读 `go version -m` 断言内嵌 `GOOS/GOARCH` 与 `CGO_ENABLED=0`、按文件头魔数确认格式（Windows `MZ`、macOS Mach-O）、记录 sha256 与字节数，并对**本机可运行**的目标做真冒烟（`-version` → 起服务 → `/healthz` 200 → `/v1/models` 4 条 → 退出）。格式守卫含反向自检（windows 产物按 darwin 判必须 False，反之亦然），避免“检查器永远通过”。实测：四产物元数据/格式全 OK（12,243,456 / 11,337,728 / 12,183,168 / 11,530,194 B），宿主 windows/amd64 冒烟通过；证据表 `docs/assets/build-matrix.md`（脚本产物）。**未验证项**：Windows ARM64 与两个 macOS 产物的**运行时**行为（本机跑不了）、`go test -race`（本机无 gcc/clang，`UC-OPS-03` 仍 ⏸）、`make universal`（需 macOS `lipo`）与 `make app`/`make win-package`（打包脚本待 T-M5-01/T-M4-04）。`UC-BLD-01` 关闭、`UC-BLD-02` 转联调（构建侧闭合、运行时侧待目标平台）；`T-M4-02` 转联调、`SR-013-01` 转联调。顺带修正《设计文档》§11.1/§11.2 已删除的 `e2e`/`compat` 目标与过期产物路径。
> - **v1.14 与原版逐字段对拍（2026-12-10）**：新增 `tests/diff/`（`probe.py` 32 用例 + `compare.py` 白名单比较 + `run.py` 双进程编排）与 `make diff-test`，实测**未登录路径** 32 用例：**28 一致 / 4 已登记差异 / 0 非预期差异**。据此修正入站契约 12 处（缺 model 改 `model_required`、鉴权判断前置于 `messages` 校验、别名统一 `invalid_target`+`param=aliases`、`/healthz` 键常驻且 `auth_status` 对外用 `missing`、控制台别名信封 `{aliases,supported}`、末页 `next_cursor` 常驻、`GET /console/api/<拼错>` 回 SPA、方法不匹配一律 404、上游鉴权失败分流 `upstream_auth_required`/`upstream_auth_refresh_failed`），逐条见《设计文档》§18.5。`T-M4-01` 转**联调**（错误面已对拍，成功面/流式仍 ⏸）；`UC-DIFF-04`、`UC-DIFF-05` 关闭（形状），`UC-DIFF-01/02/03` 仍 ⏸ 等待黑盒（需真实凭据 + mitmproxy）。**编号校正**：RTM 原把“双平台全 UC 回归”写成 `UC-DIFF-05`（与 §15.7 控制台对拍撞号），改为 `UC-DIFF-06`；补挂漏引用的 `UC-RSP-12`。新增 `scripts/check-traceability.py` 守卫（UC 双向闭合 + 编号零填充 + §15.N 连续），复核全库 UC **128 条**（§15.1~15.11 94 + §15.12 34）。
> - **v1.13 `/setup.ps1` 落地与两脚本对拍（2026-12-10）**：`tests/setup/run.ps1`（80 断言，动作 1/2/3/4/5/9/0 + BOM/可解析性自检）与 `tests/setup/parity.py`（31 断言，双胞胎 HOME 归一化比较 TOML/JSON/env/清单/恢复）全绿，`tests/setup/run.sh` 增至 75 断言（新增"客户端缺席"回归组），Go 测试仍 305 条。修复安装器缺陷 9 处：sh 侧 2 处（`verify_codex_catalog` 裸 `return` 在 `set -e` 下静默中断、恢复不回滚 rc 占位 key）、ps1 侧 7 处（缺 `)` 导致 parse 失败、无 BOM 被按 GBK 解码、StrictMode 读可选字段、文档写了 `-Action` 但未实现、`UserInteractive` 判断交互、`Get-Content` 按 ANSI 读用户配置、`Add-Content` 写 BOM）。`IR-008`、`SR-008-05`、`UC-SET-06`、`A-38` 关闭；新增 provenance 说明 `docs/assets/baseline/README.md`。
> - **v1.12 `/setup.sh` 接入落地（2026-12-10）**：新增 `src/internal/setup`（`go:embed` 两份安装器 + `Render` 只改写 `DEFAULT_ORIGIN`）与 `src/internal/api/setup_http.go`（`GET /setup.sh`、`GET /setup.ps1`，回环/自身监听地址白名单，外来 Host → 403 `setup_host_rejected`），另加 `withRecover` 中间件兜底 panic。测试三层：Go 单测 12 条、端点 6 条、**脚本功能测试 `tests/setup/run.sh` 74 条断言（70 通过 / 0 失败 / 4 跳过）**；真实二进制 serve→fetch→run 串通（origin 改写为实际端口、`ACTION=5` 列出 4 个内置模型、`ACTION=1` 生成 `wire_api="responses"` 配置）。**总用例 293 → 305**。`IR-008` 转开发中（sh 侧闭合、ps1 待 T-M3-05），`SR-008-01~04`、`UC-SET-01~05`、`A-19/A-20/A-22` 关闭；`A-21/A-23` 保持联调（真实 daemon/真实 omo 未验）。顺带修正两处脚本缺陷（见《设计文档》§8.2/§8.3）：清单指针改普通文件、内联 python 去掉 Unix-only `os.fchmod` 直调。
> - **v1.11 模型目录与 `/v1/models`（2026-12-09）**：新增 `src/internal/model`（`catalog.go` + `builtin.go`）与 `src/internal/store/models.go`，`GET /v1/models` 上线并带网关鉴权（`api_key` → Bearer/x-api-key，constant-time 比较）。目录优先读库、空库回落**编译期兜底 4 条**（GLM-5.3 / DeepSeek-V4.1-Flash-1017 / Qwen3.8-27B / TeleXing4.0-29B-A4B，全部 `-TokenPlan` canonical 原样）；别名大小写不敏感、目标必须在目录内、落 `model_aliases` 表。**上下文窗口等数值在上游未同步前一律省略，不编造**（错误窗口会让客户端提前截断上下文）。**106 用例全绿**（store 16 + model 10 + api 27），覆盖率 model 93.6% / api 92.7% / store 83.5%。真实二进制：无凭据 `/v1/models` → **401** + `invalid_api_key` 信封；带 `Bearer` → **200** + 4 条 data，启动日志 `模型目录已加载 models=4 builtin=true aliases=0`。
> - **v1.10 留档库落地（2026-12-09）**：新增 `src/internal/store`（`schema.go` 迁移序列 + `store.go`），选 `modernc.org/sqlite v1.64.0` 纯 Go 驱动（CGO_ENABLED=0 四平台交叉编译通过，产物 11.0/10.4/10.9/10.9 MB）。能力：`Put/Get/Chain/Delete`（外键 `ON DELETE CASCADE` 保证删父即删子孙）、**keyset 游标分页**（避免 OFFSET 在并发写入下重复/漏项）、`RecordRequest/RequestHistory/ModelUsage`、`Cleanup`（1 小时定时 + 启动装配）、损坏库可读报错（`errors.Is(err, ErrCorrupt)`）。**87 用例全绿**（新增 store 12 + cmd 生命周期改造 1），覆盖率 store 83.4% / cmd 76.0% / api 90.6%。真实二进制：`/healthz` **200 + database ok**，数据目录生成 `codefree2api.db`(+`-wal`/`-shm`) 与 `gateway.log`；故意写坏库文件时退出码 2 且提示「可将其改名为 codefree2api.db.bak 后重启」。
> - **v1.9 M0 可观测性落地（2026-12-09）**：新增 `src/internal/logging`（JSON 行 + 大小轮转 + 敏感键脱敏）与 `src/internal/api/middleware.go`（请求日志 + `X-Request-Id` + `statusRecorder` 透传 `Flush`/`Unwrap`），装配进 `cmd/server`；配置新增 `log_level`（`--log-level` / `LOG_LEVEL` / `log_level`）并纳入校验。**75 用例全绿**（config 27 / api 20 / cmd 9 / logging 10 / platform 4 / console 4 / docaudit 2）。真实二进制实测：6 行日志逐行合法 JSON、`api-key` 原文未出现、404 记 warn、`/healthz` 降为 debug。`SR-012-01`、`A-29` 置为**关闭**。**推翻一处旧决策**：设计原写「`log/slog` + lumberjack 按日滚动」，实际改为自研按大小轮转（不引依赖），文档已同步更正。
> - **v1.8 M0 服务装配落地（2026-12-09）**：`src/cmd/server`（4 文件：入口/装配/横幅/测试）+ `src/internal/api`（4 文件：路由/健康/控制台/测试）落地，**58 用例全绿**（config 26 / api 13 / cmd 9 / platform 4 / console 4 / docaudit 2），覆盖率 cmd 82.8% / api 89.8% / config 85.6%；真实二进制冒烟：`/healthz` 503+字段集、`/console/` 四资产 200、`/` 与 `/console` 302、`POST /healthz` 405、`/console/nope.js` 404；五平台交叉编译 exit 0。`SR-018-01`、`A-41` 置为**关闭**（启动横幅已打印数据目录来源与回退告警）；`SR-012-01`、`A-29` 转**开发中**（`/healthz` 字段集与零敏感已实现，日志滚动待 T-M0-03）。**顺带修掉一处帮助漂移**：手写 `-h` 漏了 `-log-file`/`-api-key` 且环境变量名写错，已改为由 `newFlagSet`/`envSpecs` 生成并有回归用例守护。
> - **v1.7 注释规范与守护（2026-12-09）**：新增 `src/internal/docaudit/`（AST 守卫，R1 文件头 / R2 导出符号与结构体字段 / R3 常量组 / R4 测试函数），首轮报 **36 处违规**并全部修复；`Config` 17 个导出字段改为逐字段说明（单位/默认值/安全语义）；同时修复 `flags.go`、`config_test.go` 的 gofmt 未格式化（CI 静态检查必红）。用例总数 **33 → 35**（+docaudit 2，含 1 个反证守卫有效的负向用例）。守卫已接入 CI 与 `make lint`。详见《代码注释审计》。
> - **v1.6 M0 代码落地修订（2026-12-09）**：`src/internal/config` + `src/internal/platform` + `src/web/console/embed_test.go` 落地，**33 用例全绿**（config 25 / platform 4 / console 4）、`go vet` 干净、五平台交叉编译 exit 0；`SR-011-01`、`SR-015-01` 置为**关闭**，`SR-018-01` 转**开发中**（启动横幅待 `cmd/server`）；修正 `internal/config` 越界依赖 `internal/platform` 的分层违规（改为函数注入）。详见《设计文档》§4.5 与《文档审计》§7。
> - **v1.5 前端落地修订（2026-12-09）**：`src/web/console/` 五文件落地（四资产 + `embed.go`，90,575 B），`tests/console/` jsdom 契约冒烟 **44/44 通过**；`SR-007-01` / `SR-007-02` 状态改为"前端已就位、待 Go embed 联调"；`SR-008-01`（setup 脚本生成）仍待开发，`UC-UI-03~06` 因此保持未闭合。详见《设计文档》§16.9。
> - **v1.3 审计修订**：数量声明与实际编号对齐 —— IR **19**、SR **43**、AR **43**、任务 **30**、UC **116**（《设计文档》§15.1~15.11 共 87 + §15.12 共 29）；`T-M5-01,02` 简写展开为两个独立编号；A-42 的章节引用 §18 → §9.4；§5 由"用例定义"改为"追溯索引"（定义权威在《设计文档》§15.12），消除双份定义漂移。
> - **v1.4 协议定稿修订（2026-12-09）**：G1~G7 全部闭合（见《设计文档》§5.1.1/§5.2 与《文档审计》§4）；新增 `UC-CHAT-10/11/12` 覆盖上游非标准流语义（思维链三别名、空 `finish_reason`、独立 usage 分片），UC 总数 **116 → 119**（§15.1~15.11 由 87 增至 90），并回挂 SR-001-01。`SR-001-01` 的 UC 清单同步新增三条。
> - v1.2 变更：扩展为**双平台（Windows + macOS）**；新增 IR-017 跨平台构建、IR-018 平台集成层、IR-019 双平台一致性；新增 SR-008-05 / SR-017-* / SR-018-* / SR-019-*；新增 6 个任务、13 条 UC、8 个功能点。
> - v1.1 变更：三层表逐行补状态列；黑盒闭合动作纳入任务编号（T-PE-*）；SR-008-04 功能点分解补齐；新增附录 A 功能点覆盖对照。
> 用途：开发落地时的需求-实现-测试-任务四向追踪，防止功能遗漏与实现偏差。

---

## 0. 编号规范与状态定义

| 编号 | 格式 | 说明 |
|---|---|---|
| IR（产品需求） | `IR-001` ~ `IR-019`（三位零填充） | 产品级需求；来源：逆向实测 / 设计新增 |
| SR（系统需求） | `SR-<IR序号>-<两位序号>` | IR 的系统级分解与验收标准，前缀绑定父 IR |
| AR（分配需求） | `AR-<IR序号>-<两位序号>` | 到模块-函数的实现分配（《设计文档》§14.3） |
| 测试用例 | `UC-<模块>-<两位序号>` | 模块前缀：CHAT/RSP/ANT/MDL/AUTH/SEC/CFG/OPS/UI/DIFF/MAC/WIN/SET/STO/BLD/MIG |
| 任务 | `T-PE-<两位序号>`（预研）/ `T-<里程碑>-<两位序号>` | T-PE 为开工前黑盒闭合（§17.3），T-M0~M5 为开发任务 |

**状态机**（全表统一）：`待开始 → 待开发 → 开发中 → 联调 → 验收 → 关闭`；阻塞态 `⏸ 等待黑盒`（标注依赖编号 #n），延后态 `🔶 延后至 Mx；另有环境阻塞态 `⏸ 等待 macOS 环境`（仅 UC-MAC-01/02/03/06/07：需 macOS SDK 编译与真机验收，Windows 开发机不可替代）。

**双平台执行规则**：除标注 `[Win]` / `[mac]` 的用例外，**每条 UC 必须在 Windows 与 macOS 各执行一遍**；平台专属用例以 `UC-WIN-*` / `UC-MAC-*` 命名。

**追踪完整性规则**：每条 IR ≥1 条 SR；每条 SR ≥1 条 AR 且 ≥1 条 UC；每条 UC 挂唯一 SR；每条 AR 至少被 1 个任务承载。四张表均带状态列，主矩阵（§4）为唯一权威状态源。

---

## 1. IR 清单（产品需求，19 条）

| IR 编号 | 需求名称 | 描述 | 来源 | 状态 |
|---|---|---|---|---|
| IR-001 | OpenAI Chat 兼容 API | `/v1/chat/completions`（流式/非流式），与原版对拍一致 | 逆向实测 | ✅ 关闭（2026-12-12 真实账号 373814 经本网关**非流式与流式各 200**，见 §5.4.2/§5.5.2） |
| IR-002 | OpenAI Responses 兼容 API | `/v1/responses` 增/查/删，previous_response_id 链，store 留档 | 逆向实测 | ✅ 已实测（2026-12-12 真实账号：非流式 200 / 流式 15 事件 / store create→GET→DELETE→404 全通；`previous_response_id` 跨进程重启仍待验） |
| IR-003 | Anthropic Messages 兼容 API | `/v1/messages` + count_tokens，含流式事件机 | 逆向实测 | ✅ 已实测（2026-12-12 真实账号：非流式 200 / 流式事件序 200 / count_tokens 200 / 工具往返 200，thinking 块补 `signature` + 流式 `signature_delta`） |
| IR-004 | 模型目录与别名 | /v1/models、每小时发现、兜底内置表、别名管理 | 逆向实测 | ✅ 关闭（2026-12-11/12 真实账号：上游目录 **5 个模型**逐字段对齐原版，`/v1/models` 真实响应体用例 + 别名 CRUD 端点实测；别名→canonical 的上游实收 ID 由 §5.1 抓包佐证） |
| IR-005 | CodeFree 授权三模式 | oauth（PKCE 弹窗+轮询）/ auto（codefree-o 导入）/ environment | 逆向实测 | 🔶 部分关闭（oauth：真实账号浏览器整遍 + 回调粘贴两条路 200；environment：仅环境变量，用例覆盖；**auto 的导入未实现**——`import_local_auth`/`local_auth_file` 只有配置位，没有读 `codefree.json` 的代码，v1.28 起改为横幅/日志/告警三处明说「按 oauth 处理」，R-04 仍未闭合） |
| IR-006 | 凭据生命周期与安全存储 | 自动刷新（singleflight）、私有权限原子写入、脱敏 | 逆向实测 | ✅ 关闭（双链刷新 singleflight + `epoch` 判序丢弃注销后的回写；原子写 + **两平台私有权限都已闭合**：POSIX `chmod 0600`，Windows 写受保护 DACL 并由 `icacls` 实测断言，见 §5.5.5；日志/`/healthz` 零敏感内容由 grep 断言） |
| IR-007 | Web 控制台 | 七视图、原生 JS、go:embed、明暗主题 | 逆向实测 | ✅ 关闭（七视图 + `go:embed` 单二进制 + 明暗主题 cookie；控制台 smoke 44 项、授权流 23 项；v1.27 修「浅色模式侧边栏不变浅」并加 `theme_test.go` 回归守卫） |
| IR-008 | 一键接入 | `/setup.sh`（macOS/Linux）+ `/setup.ps1`（Windows）等价安装器 | 逆向实测 | ✅ 关闭（两脚本各自实测 + 对拍 31 断言；真实客户端联动见 SR-008-03/05 备注） |
| IR-009 | 网关可选鉴权 | gateway_auth_required（缺省无鉴权），Bearer 校验 | 逆向实测 | ✅ 关闭（`requireGatewayAuth` 覆盖 7 个 `/v1` 处理器；UC-AUT-01~04 用例） |
| IR-010 | 响应留档与统计 | SQLite 留档、cursor 分页、级联删除、168h 清理 | 逆向实测 | 联调（留档/游标/级联/清理 + 摘要记录 + 控制台三个查询端点已落地并实测，§16.10；长期清理与体积未验） |
| IR-011 | 配置体系 | flag > env > yaml > 默认，四级合并与校验 | 逆向实测 | ✅ 关闭（`internal/config`：四级合并 + 逐字段来源标记 + `Validate` 幂等告警；25 用例，含示例 yaml 键覆盖率三例） |
| IR-012 | 日志与可观测性 | JSON 滚动日志、/healthz、请求记录，零敏感内容 | 逆向实测 | ✅ 关闭（滚动 JSON 日志 + `/healthz` 字段集 13 例 + 请求留档；日志与响应均无 token 原文，由 grep 断言） |
| IR-013 | 桌面形态（双平台） | 形态 A（CLI，两平台）／形态 B（Windows 托盘 + 无控制台窗口；macOS 菜单栏 + bundle + DMG） | 设计新增 | 验收（Windows 托盘：`-desktop-selftest` 9/9 + 冒烟 48/48 已把「图标在不在、菜单对不对、自启载荷能不能跑」变成机器判定；剩余 §9.6 人工四步。macOS 菜单栏未实现，bundle/DMG 脚本就绪，R-12） |
| IR-014 | 升级与数据迁移 | 覆盖升级保 data；Windows ↔ macOS 双向数据迁移 | 设计新增 | 🔶 部分关闭（覆盖升级保数据：§19.3 实测；`check-migration.py` 11/11；**跨平台实机迁移未验**——只有 Windows 上「同机异路径」，见 §19.5） |
| IR-015 | 安全基线 | 回环默认、https 校验、私有权限、防火墙告警 | 逆向实测 | 🔶 部分关闭（回环默认 + 非回环无密钥告警 + `base_url` 强制 https + **私有权限两平台闭合**（POSIX `0600` / Windows DACL，§5.5.5）+ 日志零敏感；**未闭合的只剩 UC-SEC-04「防火墙/入站规则」**——那属于安装层动作，不在进程内） |
| IR-016 | 稳定性与运维 | 并发闸、优雅退出、panic 恢复、端口冲突、race-free | 逆向实测+设计新增 | 联调（并发闸/优雅退出/端口冲突/panic 恢复均已关闭；`-race` 未跑） |
| **IR-017** | **跨平台构建与产物** | 单代码库 `src/`；`build-all` 产出 windows/darwin × amd64/arm64；CGO 分层（A=0 可交叉，B=1 需本机） | 设计新增 | ✅ 关闭（`make build-all` 四平台矩阵 + `check-matrix.py` 元数据/格式/摘要 + 发布归档可复现两次逐字节相同；CGO 分层由 `desktop_stub.go` 兜底并有降级断言） |
| **IR-018** | **平台集成层** | 数据目录探测、文件私有权限、单实例锁、开机自启、通知、打开浏览器——统一接口 + 分平台实现 | 设计新增 | 🔶 部分关闭（数据目录三级探测 + 单实例锁 + 自启（Windows 计划任务/启动文件夹、macOS LaunchAgent）+ 打开浏览器/数据目录/日志全部落地并有断言；**通知未做**（设计上取消 Toast）、**macOS 菜单栏未实现**；Windows ACL 待下一轮） |
| **IR-019** | **双平台一致性验证** | 同一 UC 双平台执行；对拍归一化后逐字段一致；差异项零白名单 | 设计新增 | ❌ 未达成（只有 windows/amd64 实跑 128 条 UC；macOS 侧 `UC-DIFF-06` 从未执行，见 `docs/assets/uc-coverage.md`） |


> **状态列口径（v1.28 重写）**：这一列自 v1.5 起长期停在「待开发」，与代码事实相反（例如配置体系、日志、控制台、四平台构建早已落地并有门禁）。本版按「代码存在 + 可指认的证据」逐行重写，四档含义如下：
> - **✅ 关闭**：功能与验收都在仓库里可复跑（用例/脚本/实测记录）。
> - **🔶 部分关闭**：主要能力已落地，但明确写出**缺哪一块**（不写「基本完成」这种没法证伪的话）。
> - **❌ 未达成**：整体目标未达标（目前只有 IR-019，因为 macOS 侧没有真机执行）。
> - **⏸ 等待环境**：代码可以写但**没法验**（macOS 菜单栏与真机项），与「待开发」分开。

---

## 2. SR 分解（系统需求与验收标准，43 条）

| SR 编号 | 验收标准（可测） | 父 IR | 状态 |
|---|---|---|---|
| SR-001-01 | 非流式 200（choices/usage 完整）；流式逐 chunk SSE，终帧 `data: [DONE]` | IR-001 | ✅ 关闭（mock 对拍 + 2026-12-12 真实账号非流式/流式各 200） |
| SR-001-02 | 与原版对拍：上游头/体（除 nonce/签名/时间戳）逐字段一致 | IR-001 | ✅ 关闭（2026-12-10 对真实云端实测：`Userid`/`Projectid`/`Clienttype`/`Clientversion` + 签名齐全 → 200；缺 `Projectid` → 406、缺 `Clientversion` → `retCode 9`（§5.2 H-10/H-13/H-17）；请求体与原版抓包同为 OpenAI chat 形状；11 组抓包向量重算签名全中） |
| SR-002-01 | create 返回 id/status/output/usage；事件序 created→…→completed | IR-002 | ✅ 关闭（2026-12-12 真实账号：非流式 200 含 `output_text`/`usage{35,64,99}`，截断时 `status=incomplete` + `max_output_tokens`；流式 3537 B、15 事件、`sequence_number` 连续、`[DONE]` 收尾；`function_call` 增量另有实测） |
| SR-002-02 | store=true 可 GET/DELETE（级联）；previous_response_id 拼链 | IR-002 | 联调（GET/DELETE 200/404 已于 2026-12-12 真实账号复验：create 200 → GET 200 → DELETE 200 → 再 GET 404 `response_not_found`；链式回填与上游实收 2→4→6 条消息为 mock/桩实测，跨进程重启未测） |
| SR-003-01 | 非流式符合 Anthropic 规范；流式事件序 message_start→…→message_stop | IR-003 | ✅ 关闭（2026-12-12 真实账号：非流式 200 `content=[thinking,text]`/`stop_reason=end_turn`/`usage{35,3}`；流式 200 且 thinking 块在 `content_block_stop` 前补 `signature_delta`） |
| SR-003-02 | tools/tool_use/tool_result 往返；stop_reason 三映射 | IR-003 | ✅ 关闭（2026-12-12 真实账号工具往返 200：`stop_reason=tool_use`、`get_weather {"city":"杭州"}`；流式逐片发 `input_json_delta`；三个 stop_reason 方向另有单元用例） |
| SR-003-03 | count_tokens 返回 input_tokens，不调上游 | IR-003 | ✅ 关闭（估算器已落地，真实二进制返回 7、上游零调用） |
| SR-004-01 | /v1/models 与原版一致（含 api_capabilities）；每小时自动 + 手动刷新 | IR-004 | ✅ 关闭（2026-12-10：真实云端 E-03 `clients/codefree-o/versions/1.9.0` 返回 5 个模型，窗口/输出逐字段核对（§5.1.2）；E-02 `providers` 实测恒为空数组、已降为兜底；自动/手动刷新均已通；`TestParseClientModels*` 6 例用**真实响应体**守回归） |
| SR-004-02 | 别名读写立即生效；未知模型报错明确 | IR-004 | ✅ 关闭（`PUT/GET /console/api/aliases` 整体替换 + 5 类非法输入拒绝；真实二进制验证别名→canonical） |
| SR-005-01 | oauth：PKCE(S256)、state 校验、弹窗 + 2s 轮询 ≤180 次 | IR-005 | ✅ 关闭（2026-12-09：后端 4 端点 + 前端按钮/2s×180 轮询；2026-12-12 真实账号浏览器整遍通过） |
| SR-005-02 | auto：检测本机 codefree-o 后自动导入；无则降级 oauth | IR-005 | 🔶 延后 M1（#2 降级路径明确） |
| SR-005-03 | environment：env 凭据直连，缺参报配置错误 | IR-005 | ✅ 关闭（2026-12-09：`CODEFREE_*` 读取、状态 `environment`、只读不刷新；缺 token 即未授权） |
| SR-006-01 | 过期前 60s 自动刷新；并发 10 请求仅 1 次刷新 | IR-006 | 待开发（#1 已闭合） |
| SR-006-02 | AR-006-02 | UC-SEC-02 / UC-AUTH-04 / UC-OPS-06 | T-M1-04 | — | ✅ 关闭（原子写 + POSIX `0600`/`0700`；**Windows 侧改为写受保护 DACL（仅当前用户 + SYSTEM + 管理员）**，`icacls` 实测三条非继承 ACE，5 用例含 2 个负向对照，见 §5.5.5） |
| SR-007-01 | 七视图齐备、11 个控制台 API 契约一致、SSE/Markdown 手写实现 | IR-007 | 联调（前端 44/44 jsdom；后端 5 个端点已补齐并实测；真实浏览器待验） |
| SR-007-02 | 主题 cookie 持久化；Safari 16+ / Chrome / Edge 兼容 | IR-007 | 前端已就位（cookie + theme-dark 已验证）；Safari/Edge 实机待验 |
| SR-008-01 | setup.sh：健康检查（200 / 503）→ 鉴权判定 → 模型拉取 → 配置 → 验证 | IR-008 | ✅ 关闭（端点 + origin 改写 + 回环 Host 白名单；`tests/setup` 覆盖鉴权/模型/配置全链） |
| SR-008-02 | 备份清单机制：写前备份、动作 9 完整恢复安装前状态 | IR-008 | ✅ 关闭（恢复后逐字节一致、absent 文件被删、未涉及文件不动） |
| SR-008-03 | Codex daemon 重启（SIGTERM→0.5s→SIGKILL）+ `codex debug models` 校验 | IR-008 | 联调（目录比对用替身覆盖；真实 daemon 重启未在真机验证） |
| SR-008-04 | setup.sh 功能点：① claude-codefree 启动器（755，CLAUDE_BIN 覆盖点）；② env 文件（0600，含 DISABLE_TELEMETRY 等）；③ OmO 占位 key + rc marker 防重复；④ `omo auth check` + `omo --print "reply pong"` 双验证 | IR-008 | ✅ 关闭（①②③ 断言通过；④ 用替身覆盖调用契约，真实 omo 未验） |
| **SR-008-05** | **setup.ps1 与 setup.sh 动作集等价**：相同 `-Action {1..5,9,0}` 语义、相同备份清单格式、相同三客户端配置结果；PowerShell 5.1+ 无 python 依赖 | IR-008 | ✅ 关闭（`run.ps1` 80 断言 + `parity.py` 31 断言；ps1 侧无 python 依赖） |
| SR-009-01 | 无鉴权：gateway_auth_required 不输出，Bearer 任意值放行 | IR-009 | ✅ 关闭 |
| SR-009-02 | 开鉴权：字段输出 true，错误 key 401/403，正确 key 放行 | IR-009 | ✅ 关闭（UC-AUT-02/03 用例 + `/healthz` 字段断言） |
| SR-010-01 | cursor 分页（limit=50，next_cursor）；model_usage/request_history 聚合正确 | IR-010 | ✅ 关闭（真实二进制：用量 1 条、分布 12 桶末桶计 1） |
| SR-010-02 | retention（168h）到期清理；级联删除 | IR-010 | 联调（清理与级联单测通过；跨重启与长期运行未验） |
| SR-011-01 | 四级优先级正确；yaml 稀疏合并；非法配置启动失败并明示 | IR-011 | ✅ 关闭（`src/internal/config` 4 文件、25 用例全绿，UC-CFG-01~10 逐条对应测试，语句覆盖率 84.9%；`go vet` 干净，五平台交叉编译通过） |
| SR-012-01 | /healthz 实测字段集（§16.2）；日志/健康检查零 token、零提示词 | IR-012 | ✅ 关闭（`/healthz` 十项字段齐全、`gateway_auth_required` 按需出现、用户 ID 脱敏；`internal/logging` 提供 JSON 行 + 大小轮转 + 敏感键脱敏，真实二进制实测 6 行全合法 JSON 且 `api-key` 原文未出现） |
| SR-013-01 | 形态 A：**Windows amd64/arm64 + macOS arm64/amd64/universal**，干净系统免运行库可运行 | IR-013 | 联调（四平台 CGO=0 产物与元数据已实测，宿主冒烟通过；跨平台运行时与 universal 合并待目标平台） |
| SR-013-02 | 形态 B：**Windows 托盘+`-H windowsgui` 无控制台窗口**；**macOS 菜单栏（无 Dock）+深浅色图标+bundle+DMG** | IR-013 | 验收（Windows 侧：托盘图标已内嵌并由自检证明非默认句柄、菜单结构读回比对一致、`Subsystem=2`、自启载荷真执行；Toast 需求取消——`Shell_NotifyIcon` 气泡在 Win10+ 已成通知中心；**macOS 菜单栏未实现、`.app` 图标未接线**，见 R-12） |
| SR-014-01 | Windows `data/`（auth+sqlite）拷到 mac 后直接可用；反向亦可 | IR-014 | 联调（同机异路径搬移 + 无路径绑定已实测，§19；真实跨平台待 mac 机器） |
| SR-014-02 | 覆盖升级：替换二进制，data 保留，配置兼容 | IR-014 | ✅ 关闭（§19.3 第 4~11 项：换目录换二进制后数据原样可用；**R-18** 起覆盖原版目录也不再启动失败——识别到原版留档库就原文件不动、改用 `<base>-v2.db`，`store_test.go` 断言原文件哈希不变） |
| SR-015-01 | 回环默认；非回环告警；非 https 上游拒绝（回环例外） | IR-015 | ✅ 关闭（`validateBaseURL` 强制 https、回环放行；非回环 + 空 `api_key` 必发"无鉴权暴露"告警；UC-CFG-02/07/08 各有断言） |
| SR-016-01 | 并发 ≤ max_concurrent 排队不拒绝；断开不泄漏 goroutine | IR-016 | ✅ 关闭（§5.6.1；慢请求排队 9.12s/单并发实测、断开释放槽位用例） |
| SR-016-02 | SIGTERM/托盘退出 10s 内优雅关闭；panic 恢复不崩进程 | IR-016 | ✅ 关闭（优雅退出 + `withRecover`；已发头场景不改状态码，§5.6.2） |
| SR-016-03 | 二实例端口冲突：报错含占用指引 | IR-016 | ✅ 关闭（真实端口冲突用例） |
| **SR-017-01** | **`make build-all` 一次产出 4 个 CLI 产物（windows/darwin × amd64/arm64），均可在干净系统启动并通过 /healthz** | IR-017 | ✅ 关闭（四产物产出 + 元数据/格式/摘要校验；`windows-amd64` 归档解压到全新目录可启动且 `/healthz` 200，§11.1/§11.1.2） |
| **SR-017-02** | **CGO 分层正确**：A 形态 `CGO_ENABLED=0` 任意机交叉编译；B 形态仅在目标平台本机构建 GUI，且有 `desktop_stub.go` 兜底（缺 GUI 支持时降级为形态 A 而非构建失败）** | IR-017 | 联调（`desktop_stub.go` 已落地，构建约束 `!(desktop && windows)`：不加 `-tags desktop` 或非 Windows 即自动降级，`TestStubDesktopRunReturnsImmediately_UC_BLD_04` 断言 `Run` 立即返回；**订正**：Windows 托盘用 `syscall` 调 Win32，**不需要 CGO**，故该项对 Windows 不再有"必须在目标机构建"的约束） |
| **SR-017-03** | **产物矩阵与 checksums**：`dist/<os>-<arch>/` 命名规范；release 附 `checksums.txt`（sha256）三平台一致** | IR-017 | ✅ 关闭（四归档 + `checksums.txt` 四条 + 篡改自检，独立 `Get-FileHash` 复核一致，§11.1.2） |
| **SR-018-01** | **数据目录探测三级**：显式 `--data-dir`/env → 平台用户目录（`%APPDATA%`/`~/Library/Application Support`）→ exe 同目录 `data/` 回退，并在回退时打印提示；配置文件同步探测 `<exe>\config.yaml`** | IR-018 | ✅ 关闭（`src/internal/platform` 三级探测 + `EnsureDir` 0700 + 回退标记，4 用例；`src/cmd/server` 启动横幅打印数据目录**及其来源**，并原样输出 `Config.Warnings()`（含回退提示），用例 `TestBannerReportsSourcesAndWarnings` 断言） |
| **SR-018-02** | **单实例锁**：Windows 命名互斥体 / macOS flock，第二实例提示并激活已有实例后退出（0 退出码）** | IR-018 | ✅ 关闭（与 §4、A-42 一致；本节 v1.19 前误写"待开发"，实为 2026-12-09 已关闭：6 用例 + 真实双实例实测，macOS flock 仅交叉编译未运行） |
| **SR-018-03** | **开机自启统一接口**：`SetAutostart(bool) error` 两平台实现（Windows 计划任务 / macOS launchd），失败返回可读中文原因；通知与打开浏览器亦为统一接口** | IR-018 | 联调（`-apply-autostart on|off` + `-print-autostart plist|schtasks|status` 单份实现；Windows 实测成功，含"计划任务被拒 → 启动文件夹脚本"兜底；macOS launchd 模板由同一函数生成、`launchctl` 真加载未运行） |
| **SR-019-01** | **除 UC-WIN-*/UC-MAC-* 外的全部 UC 在 Windows 与 macOS 各执行一次，结果一致（响应字段、状态码、事件序）** | IR-019 | 联调（128 条全部登记归属，本机 windows/amd64 上 **107 条可执行检查全通过**、`blocked` 清零；macOS 侧未执行，§11.2.1） |
| **SR-019-02** | **对拍归一化规则固定**：`X-Cf-Nonce`/`X-Cf-Timestamp`/`X-Cf-Signature`/`created_at`/`id`/耗时字段归一后，两平台 diff 为空；差异项不得进白名单** | IR-019 | 联调（归一化规则与 4 条已登记差异见 §18.4；"两平台 diff 为空"需 macOS 侧同跑） |

---

## 3. AR 分配（模块-函数级，43 条）

| AR 编号 | 模块 | 实现锚点（§14.3/§3） | 黑盒依赖 | 状态 |
|---|---|---|---|---|
| AR-001-01 | internal/api | handleChatCompletions/streamChat/writeChatOnce/chunkReader（sse.go） | #1 | 联调（16+9 单元测试全绿） |
| AR-001-02 | internal/upstream | Client.Chat/setHeaders/Acquire | #1,#5（已闭合） | ✅ 关闭（`sign.go`/`client.go`/`discover.go`；签名密钥取自原版 `hmac.New` 实参、17 个请求头、E-03 目录、chat 全链路对真实云端实测） |
| AR-002-01 | internal/api | handleResponses/handleResponseByID/handleDeleteResponse/streamResponses | — | 联调 |
| AR-002-02 | internal/api+store | responsesToChat/responseInputToChat/persistResponse/Store.Chain | — | 联调 |
| AR-003-01 | internal/api | handleAnthropicMessages/streamAnthropic/anthropicStreamState | #7（实测通过） | 联调 |
| AR-003-02 | internal/api | anthropicToolsToChat/anthropicStopReason/anthropicMessageToChat | — | 联调 |
| AR-003-03 | internal/api | handleAnthropicCountTokens/approximateTokens | — | ✅ 关闭 |
| AR-004-01 | internal/model | Catalog.List/Sync/ParseCatalog/内置兜底表 + `upstream.ParseClientModels`/`FetchClientModels` | — | ✅ 关闭（E-03 主端点 + 真实响应体 6 例；内置兜底表仅在上游两个端点都拿不到时使用） |
| AR-004-02 | internal/model+store | Resolve/别名 CRUD 立即生效 | — | ✅ 已实现（大小写不敏感、目标必须存在、落库/删除；HTTP 端点待 M3） |
| AR-005-01 | internal/auth + internal/api | StartAuthorization/exchangeCode/clientID/Secret | #3（已定位） | ✅ 关闭（`pkce.go`/`login.go`/`api/auth.go`/`cmd/server/authflow.go`；21 用例） |
| AR-005-02 | internal/upstream | ImportLocalAuthorization/decryptLocalRefreshToken | #2（延后 M1） | 🔶 延后 |
| AR-005-03 | internal/auth | environmentAuthenticator/AuthenticatorForConfig | — | ✅ 关闭（`auth.NewManager` + `credentialFromEnv`；5 用例） |
| AR-006-01 | internal/upstream | refreshFlight(singleflight)/doRefresh | #1（已闭合） | ✅ 关闭（`refresh.go` 单飞 + `error_description` 优先，§4 SR-006-01） |
| AR-006-02 | internal/upstream+platform | writeOAuthCredential(原子)/HardenFile/HardenDir/maskUserID | — | ✅ 关闭（原子替换 + 0600；**R-16** 起过期时间写出与原版逐字节同形：Unix 毫秒，`store_interop_test.go` 双向量断言） |
| AR-007-01 | web/console+api | 四文件 go:embed/serveConsoleAsset/app.js（§16 全规格） | — | 待开发 |
| AR-007-02 | web/console | console-theme cookie/theme-dark | — | 待开发 |
| AR-008-01 | internal/api | handleSetupScript（动态生成/validSetupHost，按 UA/平台择 sh 或 ps1） | — | 待开发 |
| AR-008-02 | api(setup.sh) | 备份清单 backups/*.tsv + active-manifest + restore | — | 待开发 |
| AR-008-03 | api(setup.sh) | restart_codex_daemon/verify_codex_catalog | — | 待开发 |
| AR-008-04 | api(setup.sh) | claude-codefree 启动器/env 文件/OmO 占位+marker/omo 双验证 | — | 待开发 |
| **AR-008-05** | **api(setup.ps1)** | **handleSetupPSScript：与 sh 同动作集的 PowerShell 模板（备份/恢复/三客户端/计划任务重启）** | — | 待开发 |
| AR-009-01 | internal/api+config | gateway_auth_required 不输出/Bearer 放行 | — | 待开发 |
| AR-009-02 | internal/api+config | 字段输出/Bearer 401/403/--api-key | #4（已定论） | 待开发 |
| AR-010-01 | internal/store | RequestHistory/ModelUsage/ListResponses(keyset cursor) | — | ✅ 已实现（12 用例，覆盖率 83.4%） |
| AR-010-02 | internal/store | Cleanup(定时，1h 间隔)/Delete(外键级联) | — | ✅ 已实现（清理与级联均有独立用例） |
| AR-011-01 | internal/config | Load/loadFile/Validate | — | ✅ 关闭（25 用例、覆盖率 84.9%；**R-17** 起额外探测 `<exe>\config.yaml` 并在启动日志写明来源） |
| AR-012-01 | internal/api + internal/logging | handleHealth / 请求日志中间件 / JSON 行 + 大小轮转 + 脱敏 | — | ✅ 已实现（13 + 7 用例） |
| AR-013-01 | Makefile | build/build-all/universal/win-package 目标 | — | 待开发 |
| AR-013-02 | cmd/server+desktop | `internal/desktop/menu.go`（菜单/plist/schtasks）、`internal/desktop/icons.go`（`go:embed` 图标字节）、`cmd/server/desktop{,_stub,_windows}.go`、`cmd/server/desktop_selftest_{windows,stub}.go`、`scripts/gen-icons.py`、`build/{windows/package.ps1,macos/bundle.sh}`、`deploy/*` | — | 验收（Windows 侧落地并实测：9 项自检 + 兜底冒烟（本轮 53 项）+ 安装/卸载往返 20 项断言；macOS 菜单栏未实现，见 R-12） |
| AR-014-01 | internal/platform | datadir_*.go 探测 + Windows data 兼容 + 双向迁移 | — | 联调（数据目录三级 + 原版 `data/` 兼容 + 同机异路径迁移 11/11；真实跨平台待 mac 机器） |
| AR-014-02 | 发布流程 | DMG 拖拽替换 / zip 解压替换约定 | — | 待开发 |
| AR-015-01 | internal/config+platform | Validate（https/告警）+ HardenFile/HardenDir | — | 待开发 |
| AR-016-01 | internal/upstream+api | 信号量/ctx 取消传播 | — | 待开发 |
| AR-016-02 | cmd/server | server.Shutdown/App.recoverer | — | 待开发 |
| AR-016-03 | cmd/server | 端口 bind 失败错误包装 | — | 待开发 |
| **AR-017-01** | **Makefile+CI** | **build-all 四目标 + `.github/workflows/ci.yml` 平台矩阵** | — | 待开发 |
| **AR-017-02** | **src/cmd/server** | **desktop 构建标签三文件（`desktop.go` 无标签 / `desktop_windows.go` `desktop && windows` / `desktop_stub.go` `!(desktop && windows)`），保证任意平台可编译** | — | 联调（三文件落地，两种构建均 `go build`/`vet` 通过；macOS 走 stub） |
| **AR-017-03** | **build/windows + build/macos** | **versioninfo.json/app.manifest 图标注入；Info.plist/bundle.sh/checksums** | — | 待开发 |
| **AR-018-01** | **internal/platform** | **datadir_windows/darwin/unix.go + Resolve() 三级探测** | — | ✅ 关闭（显式 → 用户目录 → exe 同目录 `data/`；4 用例；**R-17** 把 exe 侧改为 `<exe>\data` 并补 `ErrNoDataDir`） |
| **AR-018-02** | **internal/platform** | **singleton_windows.go（CreateMutexW）/singleton_darwin.go（flock）** | — | ✅ 关闭（§9.7：6 用例 + 真实双实例实测；macOS flock 仅交叉编译） |
| **AR-018-03** | **src/internal/desktop + cmd/server + deploy** | **`AutostartSpec`/`LaunchdPlist`/`ScheduledTaskArgs` + `-apply-autostart`/`-print-autostart` + `deploy/{windows,macos,linux}`** | — | 联调（参数生成已单测；Windows 真开关实测；macOS 未运行） |
| **AR-019-01** | **tests/e2e** | **双平台 UC 执行脚本（run-windows.ps1 / run-macos.sh）+ 结果汇总** | — | 待开发 |
| **AR-019-02** | **tests/compat** | **compare.go 归一化器（nonce/ts/signature/created_at/id/latency）+ diff 报告** | — | 待开发 |

---

## 4. 主矩阵（SR ↔ AR ↔ UC ↔ 任务 ↔ 状态，权威状态源）

| SR | AR | 测试用例 | 任务 | 黑盒 | 状态 |
|---|---|---|---|---|---|
| — | — | §17.3 | **T-PE-01** 签名定稿（#1） | #1 | ✅ 关闭（2026-12-09：CLI Bun 载体 `c6` + 服务端 .rdata 交叉验证） |
| — | — | §17.3 | **T-PE-02** 常量提取（#3）+ 头全集（#5） | #3,#5 | ✅ 关闭（.rdata 三常量定位；头全集两端确认） |
| — | — | §17.3 | **T-PE-03** 在线验证（#6/#7）+ 鉴权定论（#4）+ AES（#2） | #2,#4,#6,#7 | ✅ 关闭（#6/#7 实测通过；#4 证据定论；#2 延后 M1） |
| SR-001-01 | AR-001-01 | UC-CHAT-01, UC-CHAT-02, UC-CHAT-03, UC-CHAT-04, UC-CHAT-05, UC-CHAT-07, UC-CHAT-08, UC-CHAT-09, UC-CHAT-10, UC-CHAT-11, UC-CHAT-12 | T-M2-01 | — | ✅ 关闭（12/12 已验证；**UC-CHAT-06 于 2026-12-12 真实账号**：`max_tokens=16` → 上游 `finish_reason=length`） |
| SR-001-02 | AR-001-02 | UC-DIFF-01, UC-DIFF-02, UC-DIFF-03 | T-M4-01 | — | ✅ 关闭（错误面 32 用例 + 成功面已对真实云端实测：非流式 `content="收到"` + usage、流式 15 分片 `[DONE]`；头/体对拍见 §5.2/§5.4.1。`UC-DIFF-01~03` 的**归一化 diff 双平台同跑**属 `SR-019-01`，故后者保持联调） |
| SR-002-01 | AR-002-01 | UC-RSP-01, UC-RSP-02, UC-RSP-07, UC-RSP-08, UC-RSP-09, UC-RSP-12 | T-M2-02 | — | 联调（created→output_item.added→output_text.delta→output_item.done→completed 实测通过；流式 `function_call` 增量 UC-RSP-12 已于 2026-12-09 补齐实测，§5.6.1） |
| SR-002-02 | AR-002-02 | UC-RSP-03, UC-RSP-04, UC-RSP-05, UC-RSP-06, UC-RSP-10, UC-RSP-11 | T-M2-02 | — | 联调（链式回填 + GET/DELETE 均已落地；级联删除待开放 HTTP 端点后验证） |
| SR-003-01 | AR-003-01 | UC-ANT-01, UC-ANT-02, UC-ANT-03, UC-ANT-04, UC-ANT-06, UC-ANT-10 | T-M2-03 | — | 开发中（已落地，待真实账号验收） |
| SR-003-02 | AR-003-02 | UC-ANT-05, UC-ANT-07, UC-ANT-09, UC-ANT-11 | T-M2-03 | — | 联调（tools/tool_use/tool_result/stop_reason 均有用例） |
| SR-003-03 | AR-003-03 | UC-ANT-08 | T-M2-03 | — | ✅ 关闭 |
| SR-004-01 | AR-004-01 | UC-MDL-01, UC-MDL-02, UC-MDL-05, UC-MDL-07 / UC-DIFF-04 | T-M0-01 | — | ✅ 关闭（真实云端 E-03 返回 5 个模型并逐字段核对；E-02 空数组降为兜底；`TestParseClientModels*` 6 例，§5.1.2） |
| SR-004-02 | AR-004-02 | UC-MDL-03, UC-MDL-04, UC-MDL-06, UC-MDL-08, UC-MDL-09 / UC-UI-07 | T-M3-01 | — | ✅ 关闭（§16.10） |
| SR-005-01 | AR-005-01 | UC-AUTH-01, UC-AUTH-02, UC-AUTH-03, UC-AUTH-04, UC-AUTH-12 | T-M1-01 | — | ✅ 关闭（控制台 `tests/ui/auth-flow.mjs` 23 项全通过；**2026-12-12 真实账号在 Edge 里点完一整遍**，auth 文件含 cf 令牌；UC-AUTH-12 登出**已实测**：上游无撤销接口 → 尽力而为 + 零覆盖删除 + 刷新竞态作废，见《设计文档》§5.5.3） |
| SR-005-02 | AR-005-02 | UC-AUTH-05, UC-AUTH-06, UC-AUTH-13 | T-M1-02 | #2 | 🔶 延后至 M1 |
| SR-005-03 | AR-005-03 | UC-AUTH-10, UC-AUTH-11 | T-M1-03 | — | ✅ 关闭（真实二进制实测 `auth_status=environment` 路径已由单测覆盖） |
| SR-006-01 | AR-006-01 | UC-AUTH-07, UC-AUTH-08, UC-AUTH-09 | T-M1-04 | — | ✅ 关闭（单飞刷新 + 错误可读；2026-12-12 实测 `cf_token` 过期后自动续期且两令牌轮换） |
| SR-006-02 | AR-006-02 | UC-SEC-02 / UC-AUTH-04 / UC-OPS-06 | T-M1-04 | — | ✅ 关闭（原子写 + POSIX `0600`/`0700`；**Windows 侧改为写受保护 DACL（仅当前用户 + SYSTEM + 管理员）**，`icacls` 实测三条非继承 ACE，5 用例含 2 个负向对照，见 §5.5.5） |
| SR-007-01 | AR-007-01 | UC-UI-01, UC-UI-02, UC-UI-03, UC-UI-07 / UC-DIFF-05 | T-M3-02 | — | 联调（前端 44/44；后端端点含 `/setup.sh` 均已就位；控制台 JSON 形状已与原版对拍，§18.3；真实浏览器未测） |
| SR-007-02 | AR-007-02 | UC-UI-01(Safari/Edge)/UC-UI-08 | T-M3-02 | — | 前端已就位（无 `structuredClone`/`EventSource` 依赖、ES2020 IIFE）；浏览器实机待联调 |
| SR-008-01 | AR-008-01 | UC-UI-03, UC-UI-04, UC-UI-05, UC-UI-06 | T-M3-03 | — | ✅ 关闭（§8.3 联调证据） |
| SR-008-02 | AR-008-02 | UC-SET-01 | T-M3-03 | — | ✅ 关闭（C 组 12 断言） |
| SR-008-03 | AR-008-03 | UC-SET-02 | T-M3-03 | — | 联调（真实 daemon 未验） |
| SR-008-04 | AR-008-04 | UC-SET-03, UC-SET-04, UC-SET-05 | T-M3-03 | — | ✅ 关闭（A/B 组断言；omo 双验证用替身） |
| **SR-008-05** | **AR-008-05** | **UC-SET-06** | **T-M3-05** | — | ✅ 关闭（`run.ps1` 80 + `parity` 31） |
| SR-009-01 | AR-009-01 | UC-AUT-01 | T-M3-04 | — | ✅ 关闭 |
| SR-009-02 | AR-009-02 | UC-AUT-02, UC-AUT-03, UC-AUT-04 | T-M3-04 | — | ✅ 关闭（UC-AUT-04 因原版未实现，按可选设计关闭） |
| SR-010-01 | AR-010-01 | UC-UI-02, UC-STO-01, UC-STO-03, UC-STO-06, UC-STO-07 | T-M2-04 | — | ✅ 关闭（§16.10 实测） |
| SR-010-02 | AR-010-02 | UC-RSP-11 / UC-STO-02, UC-STO-04, UC-STO-05 | T-M2-04 | — | 联调（清理/级联/失败记账/旁路容错均有单测；长期运行未验） |
| SR-011-01 | AR-011-01 | UC-CFG-01, UC-CFG-02, UC-CFG-03, UC-CFG-04, UC-CFG-05, UC-CFG-06, UC-CFG-07, UC-CFG-08, UC-CFG-09, UC-CFG-10 | T-M0-02 | — | ✅ 关闭（2026-12-09：25 用例全绿，覆盖率 84.9%） |
| SR-012-01 | AR-012-01 | UC-SEC-01, UC-SEC-03 / UC-OPS-02 | T-M0-03 | — | ✅ 关闭（2026-12-09：`/healthz` 字段集 + JSON 行日志 + 轮转 + 脱敏，7 个日志用例） |
| SR-013-01 | AR-013-01 | UC-OPS-01, UC-OPS-03 / UC-BLD-01, UC-BLD-02 | T-M4-02 | — | 联调（`UC-BLD-01` 关闭；`UC-BLD-02` 构建侧闭合、跨平台运行时待目标平台；`UC-OPS-03` ⏸ 无 C 编译器跑不了 `-race`；`UC-OPS-01` 已由 T-M0-04 关闭） |
| SR-013-02 | AR-013-02 | UC-MAC-01, UC-MAC-02, UC-MAC-03, UC-MAC-04, UC-MAC-05, UC-MAC-06, UC-MAC-07 / UC-WIN-01, UC-WIN-02 / UC-BLD-03 | T-M5-01, T-M5-02 | — | 验收（Windows：`-desktop-selftest` 9/9 + 冒烟 48/48，图标注册/菜单结构/派发表/自启载荷均为机器判定；「图标外观、菜单观感、点击效果、注销重登」待 §9.6；macOS 菜单栏未实现） |
| SR-014-01 | AR-014-01 | UC-MIG-01, UC-MIG-03 | T-M4-03 | — | 联调（§19：数据无绝对路径绑定，异路径搬移后授权/别名/历史均可用；跨平台与 ACL 待验） |
| SR-014-02 | AR-014-02 | UC-MIG-02 | T-M4-03 | — | ✅ 关闭（§19.3：二进制换目录后别名/历史/模型目录全部保持，日志无迁移告警） |
| SR-015-01 | AR-015-01 | UC-CFG-02, UC-CFG-07, UC-CFG-08 / UC-SEC-04 | T-M0-02 | — | ✅ 关闭（2026-12-09：https 强制 + 回环放行 + 无鉴权告警） |
| SR-016-01 | AR-016-01 | UC-CHAT-05, UC-CHAT-08, UC-CHAT-09 / UC-OPS-03 | T-M2-05 | — | ✅ 关闭（闸门+追踪+429 退避已实测，§5.6.1；OPS-03 仍需真实长流） |
| SR-016-02 | AR-016-02 | UC-OPS-01 / UC-MAC-04 / UC-WIN-02 | T-M0-04 | — | ✅ 关闭（§5.6.2） |
| SR-016-03 | AR-016-03 | UC-OPS-04 | T-M0-04 | — | ✅ 关闭（真实端口冲突实测） |
| **SR-017-01** | **AR-017-01** | **UC-BLD-02** | **T-M4-04** | — | ✅ 关闭（四平台产物 + 归档解压即用已实测；跨平台运行时由 CI 三 runner 覆盖，本机只跑 windows/amd64） |
| **SR-017-02** | **AR-017-02** | **UC-BLD-01, UC-BLD-04** | **T-M4-04** | — | 联调（`UC-BLD-01` 关闭；`UC-BLD-04` 的 `desktop_stub` 已落地并有断言，仍待 macOS 侧真机确认降级行为） |
| **SR-017-03** | **AR-017-03** | **UC-BLD-05** | **T-M4-04** | — | ✅ 关闭（§11.1.2 实测） |
| **SR-018-01** | **AR-018-01** | **UC-OPS-05** | **T-M0-05** | — | ✅ 关闭（2026-12-09：三级探测 + 横幅打印来源与回退告警） |
| **SR-018-02** | **AR-018-02** | **UC-OPS-07 / UC-WIN-02** | **T-M0-05** | — | ✅ 关闭（2026-12-09：Windows 命名互斥体 / macOS·Linux flock，重复启动提示并退出 0；6 用例 + 真实二进制双实例实测） |
| **SR-018-03** | **AR-018-03** | **UC-WIN-03 / UC-MAC-03 / UC-OPS-08** | **T-M5-03** | — | 联调（Windows 实测开/关/查全通；`UC-MAC-03` 的 plist 生成有单测，`launchctl` 未运行） |
| **SR-019-01** | **AR-019-01** | **UC-DIFF-06（全 UC 双平台回归）** | **T-M4-05** | — | 联调（覆盖报告 + 单平台 107/107 真跑完成；双平台仍需 macOS 机器） |
| **SR-019-02** | **AR-019-02** | **UC-DIFF-01, UC-DIFF-02, UC-DIFF-03, UC-DIFF-04, UC-DIFF-05, UC-DIFF-06（归一化对拍）** | **T-M4-05** | — | 联调（`UC-DIFF-04/05` 已对拍通过；`01~03` 需真实凭据） |

---

## 5. 测试用例索引（完整定义见《设计文档》§15.1~15.12，本节仅作追溯索引）

| 编号 | 优先级 | 用例 | 预期 | 状态 |
|---|---|---|---|---|
| UC-MDL-08 | P1 | `PUT /console/api/aliases` 整体替换 | 返回新全量；被移除别名立即失效；键小写 | ✅ 关闭（§16.10） |
| UC-MDL-09 | P1 | 非法别名：目标未知/同名/非 ASCII/空/超 200 | 全部 400 且目录不变 | ✅ 关闭 |
| **UC-CHAT-10** | **P0** | **上游 `reasoning_content` 透传；流式三别名（`reasoning_content`/`reasoning`/`reason_content`）去重** | **思维链只输出一次；`content` 为 null 时补 `""`；三协议各自映射正确** | ✅ 关闭（chat/anthropic/responses 各有用例） |
| **UC-CHAT-11** | **P0** | **上游中间分片 `finish_reason` 为空串 `""`** | **不误判结束；仅非空串才结束** | ✅ 关闭 |
| **UC-CHAT-12** | **P0** | **上游终帧 `choices: []` + `usage` 独立分片** | **usage 正确取值；不 panic；随后 `data: [DONE]`** | ✅ 关闭（真实二进制实测） |
| UC-UI-08 | P1 | Safari 16（macOS）/ Edge（Windows）控制台全功能回归 | 与 Chrome 行为一致 | 待开发 |
| UC-SET-01 | P0 | setup.sh 备份→配置→动作 9 恢复 | 恢复后逐字节一致；absent 文件被删 | ✅ 关闭（`tests/setup` C 组） |
| UC-SET-02 | P0 | Codex daemon 运行中配置 | daemon 重启，debug models 与目录一致 | 联调（目录比对已测；真实 daemon 未验） |
| UC-SET-03 | P0 | claude-codefree 启动器生成与执行 | 755 权限、CLAUDE_BIN 覆盖生效、env 导出完整 | ✅ 关闭（CLAUDE_BIN 覆盖实测；0755 待 POSIX 复核） |
| UC-SET-04 | P0 | OmO 占位 key 写入 shell rc | marker 防重复；重复运行 rc 只追加一次 | ✅ 关闭（B 组幂等断言） |
| UC-SET-05 | P1 | omo auth check + "reply pong" 双验证 | 均通过；失败给中文 warn | 联调（替身覆盖；真实 omo 未验） |
| **UC-SET-06** | **P0** | **setup.ps1 与 setup.sh 同动作集对拍：`-Action 1..5` 逐项结果一致；`-Action 9` 恢复一致** | **两脚本产出等价（配置内容归一化后相同）** | ✅ 关闭（`tests/setup/parity.py` 31 断言） |
| UC-AUT-01 | P0 | 未配置 api-key：任意 Bearer | 全放行；healthz 无 gateway_auth_required | ✅ 关闭 |
| UC-AUT-02 | P0 | 配置 api-key：错误 key | 401/403 | ✅ 关闭 |
| UC-AUT-03 | P0 | 配置 api-key：正确 key | 放行；healthz 输出 true | ✅ 关闭 |
| UC-AUT-04 | P1 | 开鉴权后 /console 行为 | 按设计（可选鉴权）；#4 已定论 | 关闭（`TestConsoleStaysOpenWithGatewayAuth` 固定：`/console/`、静态资源、`/console/api/*` 不鉴权，`/v1/models` 401，`/healthz` 不受网关密钥影响；**暴露到网络时控制台仍无鉴权**已写进用例注释与 §6.1） |
| UC-STO-01 | P1 | 120 条 responses cursor 翻页 | 3 页（50/50/20），next_cursor 链正确 | 联调（分页/游标单测 + 真实二进制 limit=2 翻页实测；120 条规模未压测） |
| UC-STO-02 | P0 | 父+子+孙三级 DELETE 父 | 级联全消失 | 联调（存储层单测通过；HTTP 侧删除后回查已验） |
| UC-STO-03 | P1 | 任意协议成功请求一次 | 落一条摘要：id=trace_id、api/model/status/耗时/token | ✅ 关闭（三协议各有用例 + 真实二进制用量 1 条） |
| UC-STO-04 | P1 | 上游失败（401/429/网络）一次 | 摘要带真实状态码与截断错误文案；客户端响应不变 | ✅ 关闭 |
| UC-STO-05 | P2 | 摘要写库失败（磁盘满） | 客户端仍 200，日志一条 Warn | ✅ 关闭 |
| UC-STO-06 | P1 | `GET /console/api/request-history` | 12 个 5 分钟桶、升序、空桶补 0、窗口外不计 | ✅ 关闭（真实二进制末桶 count=1） |
| UC-STO-07 | P1 | 留档库未启用时访问三个查询端点 | 统一 503 `storage_unavailable` | ✅ 关闭 |
| UC-BLD-01 | P0 | `make build` 本平台产物冒烟 | --help/启动/健康检查通过 | ✅ 关闭（`scripts/build-matrix.py` 以等价命令执行 recipe：`-version` 输出 `1.9.0 (windows/amd64, go1.26.12)`、`/healthz` 200 `status=ok`、`/v1/models` 4 条；本机无 `make`，见 §11.1） |
| **UC-BLD-02** | **P0** | **`make build-all` 四平台产物冒烟（Windows amd64/arm64、macOS amd64/arm64）** | **4 个产物均启动成功、/healthz 200、/v1/models 非空** | 联调（四产物构建 + `GOOS/GOARCH/CGO=0` 元数据 + 格式魔数全部实测通过；**仅 windows/amd64 在本机实际启动**验证 `/healthz` 200 与 4 条模型，其余三个产物“本机跑不了”，运行时行为待目标平台，见 `docs/assets/build-matrix.md`） |
| **UC-BLD-03** | **P0** | **`make win-package` 产物：zip 解压到新目录直接运行（无 VC 运行库、无 Go 环境）** | **启动成功；形态 B 无控制台窗口；图标正确** | 联调（`build/windows/package.ps1` 实测出包：PE `Subsystem=2`、zip 5 条目、5,247,975 B、附 `.sha256`；**图标资源未注入**，解压即跑未在干净机器复验） |
| **UC-BLD-04** | **P0** | **`CGO_ENABLED=0 go build` 在无 GUI/无 Xcode 环境编译两平台** | **构建成功，落到 desktop_stub 实现，功能等同形态 A** | 联调（`desktop_stub.go` 已落地且 `TestStubDesktopRunReturnsImmediately_UC_BLD_04` 断言降级行为；`CGO_ENABLED=0` 四平台构建元数据已断言；macOS 侧真机构建未执行） |
| **UC-BLD-05** | **P1** | **release 目录 checksums.txt 校验** | **sha256 与产物一致；三平台条目齐全** | ✅ 关闭（`make-release.py` 四条目齐全、脚本内重算 + 独立 `Get-FileHash` 双向一致、篡改自检通过，§11.1.2） |
| **UC-WIN-01** | **P0 [Win]** | **托盘菜单交互（打开控制台/打开数据目录/打开日志/授权状态/开机自启/退出）** | **各项可用；授权状态实时刷新；未配日志文件时「打开日志」置灰** | 验收（`-desktop-selftest` 9/9：图标被 Shell 注册且有真实屏幕坐标、真 HMENU 读回的 8 项文案/置灰/勾选/分隔符与 `BuildMenu` 全一致、全部 6 个动作 ID（含置灰只读项）都在派发表且期望集合由菜单模型推导、`NIM_DELETE` 后查不到（负向对照）、`hIcon` 非系统默认；另有 `TestBuildMenu_UC_WIN_01`/`TestConsoleURL_UC_WIN_01`。**再加一条端到端**：冒烟脚本向托盘窗口投递 `WM_COMMAND`——`toggle_autostart` 使磁盘状态真翻转并复原，`quit` 使进程自己退出、`exit=0`、端口释放、日志出现「从桌面菜单退出」（摘掉 `initActions` 后该检查报 4 项失败，负向对照已做）；另有两个 `-tags desktop` 单测把"命令表时序"与"打开控制台/数据目录/日志交出的目标字符串"钉住（日志项开的是**文件本身**，与原版同名项语义一致）。**仍需人工**：图标外观、鼠标从菜单点上那一下、浏览器/资源管理器是否被唤到前台、注销重登） |
| **UC-WIN-02** | **P0 [Win]** | **`-H windowsgui` 无控制台窗口 + 单实例互斥体** | **无双击黑框；二次启动提示并以 0 退出** | 联调（打包脚本回读 PE 断言 `Subsystem==2`；单实例互斥体已关闭（§9.7）；发行包双击未人工复验） |
| **UC-WIN-03** | **P0 [Win]** | **计划任务自启开关 + 卸载清理** | **勾选后重新登录自启；取消后无残留；卸载不删 data** | 联调（参数生成 `TestScheduledTaskArgs_UC_WIN_03`；真实开关实测：计划任务被系统拒绝 → 写"启动"文件夹脚本，`off` 后文件消失、`status` 报"未开启"；**受管机器上计划任务路径未走通**，注销重登未验） |
| **UC-OPS-05** | **P0** | **数据目录三级探测（显式 → 平台目录 → exe 同目录回退）** | **三级均正确落位；回退时打印提示；两平台路径符合规范** | ✅ 关闭（`src/internal/platform` 三级探测 + `EnsureDir` 0700 + 回退标记，4 用例；横幅打印目录**及其来源**；**R-17** 补「exe 同目录 `config.yaml` 探测」与 `ErrNoDataDir` 用例） |
| **UC-OPS-06** | **P1** | **凭据文件私有权限** | **macOS 0600；Windows ACL 仅当前用户可读写（icacls 校验）** | ✅ 已实现（`platform.HardenFile`/`HardenDir`：POSIX `chmod`；Windows `SetNamedSecurityInfoW` 写受保护 DACL = 当前用户 + SYSTEM + 管理员。`go test ./internal/platform -run '^Test(Harden|ACLChecker)'` 5 例、其中 2 例负向对照；真实数据目录 `icacls` 由 `(I)(F)` 变 `(F)`，见 §5.5.5） |
| **UC-OPS-07** | **P1** | **单实例锁（macOS flock）** | **二次启动提示并退出 0，不产生第二份日志写入** | ✅ 关闭（实测：退出 0 + 提示 + 不占端口 + 首实例仍 200；macOS 走 flock，仅静态编译验证） |
| **UC-OPS-08** | **P1** | **SetAutostart 失败路径（无权限/被策略禁止）** | **返回可读中文原因；不要静默失败** | 联调（`TestAutostartSpecValidation_UC_OPS_08` 覆盖规格校验；实测计划任务被拒时 stderr 打可读原因并自动改走启动脚本——**比"回滚勾选"更好的处理**，故验收口径已改；真失败（两路都失败）未构造） |
| UC-DIFF-04 | P1 | 双版本 `/v1/models` | 模型集合一致 | 联调（形状已对拍，§18.3）：原版目录不可用时 503、我们用内置兜底回 200（有意差异 §18.4-2）；集合因目录不同不逐项相同 |
| UC-DIFF-05 | P1 | 双版本控制台 API（aliases / responses / history） | 字段结构一致 | ✅ 关闭（§18.3：`{aliases,supported}`、`{object,data,next_cursor}`、`invalid_target`+`param=aliases` 均一致；`next_cursor` 取值为不透明串，§18.4-8） |
| **UC-DIFF-06** | **P0** | **双平台全 UC 回归 + 归一化对拍（§11.2-3）** | **除 UC-WIN-*/UC-MAC-* 外全部通过且结果一致** | 联调（单平台 **107/107** 可执行检查通过、128 条全登记、`blocked` 清零；双平台一致性待 macOS，§11.2.1） |
| UC-MIG-01 | P0 | Windows data/ 迁入 mac 启动 | 授权保留、历史可见、请求正常 | 联调（§19：数据内无绝对路径绑定、异路径搬移后授权/别名/历史可用；macOS 实机未验证） |
| UC-MIG-02 | P1 | 旧版二进制替换升级 | data 保留，无迁移报错 | ✅ 关闭（§19.3 第 4~11 项实测） |
| **UC-MIG-03** | **P1** | **macOS data/ 反向迁入 Windows** | **同 UC-MIG-01 反向成立；ACL 自动修正** | 联调（§19：数据可读、服务可起、无路径绑定；ACL 自动修正未逐项断言，§19.5） |
| UC-OPS-04 | P1 | 同端口第二实例 | 启动失败，报错含端口与 PID 指引 | 关闭（`TestRunReportsPortInUse` 断言「监听失败 + 端口已被占用 + 退出码 + 占用者 PID 等于真实占用进程」；PID 由 `GetExtendedTcpTable` 查出，`TestListenerPID_FindsSelf` 拿本进程监听实测） |


### 5.1 macOS 专属用例逐条状态（v1.19 补挂）

`UC-MAC-*` 此前只在 §4 的 SR 行里被引用，没有逐条状态——查"macOS 到底还差什么"要读三处。
本节补齐（定义见《设计文档》§15.12）：

| 用例 | 场景 | 状态 |
|---|---|---|
| UC-MAC-01 | 启动 app 后菜单栏出现图标、无 Dock 图标 | ⏸ 等待 macOS 环境（菜单模型 `TestMenuFor_UC_MAC_01` 已断言；**NSStatusItem 未实现**，R-12；清单见《设计文档》§9.3） |
| UC-MAC-02 | 菜单"打开控制台" | ⏸ 等待 macOS 环境（随菜单栏实现；`open` 调用逻辑在 Windows 侧已由 `ShellExecuteW` 同构验证） |
| UC-MAC-03 | 深/浅色模式切换（模板图标自适应） | ⏸ 等待 macOS 环境（方案已定：`setTemplate:YES` 由系统反相，不自绘两套；渲染未做） |
| UC-MAC-04 | 菜单"退出"优雅关闭 | 联调（服务端优雅退出已关闭；`.app` 的 `stop` 脚本用 SIGTERM 走同一路径，真机未验） |
| UC-MAC-05 | 勾选"开机自启"→ plist 生成并 `launchctl` 加载 | 验收（v1.21 已落地：`internal/autostart` 生成 + `launchctl unload/load -w` + 状态双重判定，8 例单测在 Windows 上跑通；**真机 `launchctl` 未运行**，故停在验收） |
| UC-MAC-06 | DMG 安装后 Gatekeeper 首次放行 | ⏸ 等待 macOS 环境（DMG 脚本就绪，需 macOS 出包与 ad-hoc 签名实测） |
| UC-MAC-07 | 断网启动仍监听、授权状态显示上游不可达 | ⏸ 等待 macOS 环境（离线降级逻辑在 Windows 已验，macOS 真机待跑） |

---

## 6. 覆盖审计（v1.14 机器复核）

- **IR→SR**：19 IR → **43 SR** ✅（IR-008 分解 5 条；IR-013/017/018/019 各 2~3 条）
- **SR→AR**：43 SR → **43 AR**，全部锚定 §14.3 接口或 §3 文件 ✅
- **AR→任务**：43 AR 全部由 T-PE-01~03 + T-M0~M5 共 **30 个任务**承载；30 个任务在 §4 主矩阵中均有至少一行承载 ✅
- **SR→UC**：43 SR → **128 条 UC**（《设计文档》§15 权威定义：§15.1~15.11 共 94 条 + §15.12 共 34 条；2026-12-10 用 `scripts/check-traceability.py` 实测复核，历史声明 119 条为旧计数，已更正）✅
- **UC↔SR 双向闭合**（v1.14 起由 `scripts/check-traceability.py` 机器校验，已接入 `make lint`）：RTM 引用的 **128** 个用例编号在《设计文档》中**全部有定义**；《设计文档》定义的 **128** 条用例全部被 RTM 引用（本轮补挂 `UC-RSP-12`、新增 `UC-DIFF-06`），无孤立用例 ✅
- **编号可机读性**：主矩阵与附录 A 已消除 `UC-XXX-01,02,04` 这类省略前缀的简写，一律写全 `UC-XXX-01, UC-XXX-02, UC-XXX-04` ✅
- **状态覆盖**：四张表（IR/SR/AR/UC）逐行带状态列 ✅
- **双平台覆盖**：平台专属用例 `UC-WIN-01~03`（Windows）、`UC-MAC-01~07`（macOS），其余 **全 UC 双平台执行**（SR-019-01 强制）；`UC-MAC-*` 的逐条状态见 §5.1（v1.19 补挂）✅
- **黑盒终局（2026-12-09）**：#1/#3/#5/#6/#7 闭合、#4 证据定论、#2 延后至 M1。**全部 ⏸ 阻塞已解除，M0~M5 可全量开工。**
- **与原版逐字段对拍（v1.14，2026-12-10）**：`tests/diff/` 起双进程跑同一份 32 用例矩阵，**28 一致 / 4 已登记差异 / 0 非预期差异**；据此修正 12 处入站契约（《设计文档》§18.5）。`UC-DIFF-04`、`UC-DIFF-05` 关闭，`UC-RSP-12` 补挂 `SR-002-01`；`UC-DIFF-01/02/03` 仍 ⏸（真实凭据 + mitmproxy）。编号校正：`UC-DIFF-06` 独立于控制台对拍。守卫 `scripts/check-traceability.py` 已接入 `make lint`。
- **UC 覆盖报告（v1.18 建立 / v1.19 重跑）**：`tests/coverage/uc-coverage.json` + `scripts/uc-coverage.py` + `docs/assets/uc-coverage.md`。§15 的 128 条逐条归属：自动可跑 82、部分自动化 30、需真凭据 4、需真机 10、需界面 2、依赖未实现 0；可执行 **105 条实跑 105 通过**（83 批 `go test` + 13 个脚本检查）。v1.19 重跑后 `blocked` 清零，代价是 `partial` 从 25 涨到 30——菜单模型/plist/`schtasks` 参数都能单测，但"图标真的出现、点击真的生效"单测证明不了，只能靠人工清单（《设计文档》§9.6）。把这些项写成 `auto` 才是真自欺。
- **桌面外壳与两处更正（v1.19，2026-12-10）**：`internal/desktop`（菜单/plist/计划任务参数）+ `cmd/server/desktop{,_stub,_windows}.go`（Win32 托盘，`-tags desktop`）+ `build/{windows/package.ps1,macos/bundle.sh}` + `deploy/*` 落地；自启只有一份实现（`-print-autostart` / `-apply-autostart`），脚本不再抄配置。实测：托盘版启动 + `/healthz` 200 + 日志出现"桌面外壳已启动"、发布 zip `Subsystem=2`/5 条目/附 sha256、Windows 自启"计划任务被拒 → 启动文件夹脚本"开/关/查全通、macOS 打包 dry-run 通过、`go test ./...` 全绿。**更正两处历史判断**：R-13（"无迁移函数"）不成立已撤销并补两个迁移用例；§3 的 `SR-018-02` 状态与 §4 矛盾已订正为关闭。**仍缺**：macOS 菜单栏（AppKit/CGO）、托盘图标资源、GUI 人工验收（R-12）。；**产物命名修正**：桌面 zip 改名为 `codefree2api-<ver>-windows-amd64-desktop.zip`——原方案与 `scripts/make-release.py` 的 CLI 归档同名，两个脚本都写 `dist/release`，会在双方都成功的情况下互相覆盖；**新增打包产物冒烟** `scripts/check-package-smoke.py`（27 项全通过：解压 zip→包内 exe `/healthz=200`→自启开/关真落盘→plist/Info.plist 可解析→`launcher.sh` 过 `bash -n`），已接入 CI Windows 桌面作业；同时修掉 `schtasks` 输出按 UTF-8 直接拼接导致的乱码（改用 `MultiByteToWideChar(CP_OEMCP)` 转码，把「错误: 拒绝访问」还给用户）
- **发布打包与 CI 矩阵（v1.17，2026-12-10）**：`scripts/make-release.py` 产出四平台归档 + `checksums.txt` + `manifest.json`，三重校验（重开归档重算、独立解析复核、篡改自检）；`windows-amd64` 归档解压到全新目录可跑通。CI 重写为 6 作业（守卫 / 三平台单测+构建矩阵+迁移 / 发布 / 前端 / 边界 / 形态 B），删掉失效的 `tests/e2e` 步骤。`UC-BLD-05`、`SR-017-01/03`、`A-39` 关闭；`UC-BLD-04` 转联调。**v1.17 盘点发现**：`internal/desktop`、`build/`、`deploy/` 三个目录都是空的，`desktop_stub.go`、`bundle.sh`、`package.ps1` 均不存在——形态 B 与部署脚本整体未落地（R-12），库结构也无版本迁移函数（R-13）。
- **数据迁移与覆盖升级（v1.16，2026-12-10）**：`scripts/check-migration.py` 在真进程上跑完"写授权+别名 → 整目录搬到另一路径 → 扫绝对路径泄漏 → 换二进制副本再启动" 全链路，**11/11 通过**（`/healthz` 200、别名保留、历史可查、模型目录可用、日志无迁移告警），扫描器另做反向自检。`UC-MIG-02` 关闭，`UC-MIG-01/03` 联调（macOS 实机与 ACL 待验）。**新增开放项**：跨 schema 版本迁移函数未实现、大库迁移未测（《设计文档》§19.5）。
- **构建矩阵与产物校验（v1.15，2026-12-10）**：`scripts/build-matrix.py` + `make matrix` 一次产出四平台产物，逐份校验内嵌 `GOOS/GOARCH/CGO_ENABLED=0`、文件头格式与 sha256，并对本机目标做真冒烟（`/healthz` 200、`/v1/models` 4 条）。四产物全部 OK（12.24/11.34/12.18/11.53 MB），证据见 `docs/assets/build-matrix.md`。`UC-BLD-01` 关闭、`UC-BLD-02` 转联调；**未验证**：Windows ARM64 / macOS 产物运行时、`-race`（无 C 编译器）、`universal`（需 macOS）、打包脚本（T-M4-04/T-M5-01）。
- **`/setup.ps1` 落地与对拍（v1.13，2026-12-10）**：`run.ps1` 80 断言覆盖 ps1 全动作集（含 `-Action 0`、备份→恢复逐字节、鉴权、BOM 与解析自检），`parity.py` 31 断言证明两脚本在 TOML/JSON/env/清单/恢复五个维度语义等价；`run.sh` 增至 75 断言（新增客户端缺席回归组）。修复 9 处安装器缺陷（sh 2 / ps1 7），逐条列在《设计文档》§8.3 与 `docs/assets/baseline/README.md`。`IR-008`、`SR-008-05`、`UC-SET-06`、`A-38` 关闭；`SR-008-03`（真实 daemon）、`SR-008-04④`、`UC-SET-02`、`UC-SET-05`（真实 omo）仍为未验证项，不随本轮关闭。
- **`/setup.sh` 接入落地（v1.12，2026-12-10）**：`src/internal/setup`（embed + `Render`）+ `/setup.sh`、`/setup.ps1` 端点（回环 Host 白名单）已实现，Go 测试 18 条 + 脚本功能测试 74 断言；真实二进制 serve→fetch→run 串通，`ACTION=5` 列出 4 个内置模型、`ACTION=1` 生成 `wire_api="responses"` 配置。`SR-008-01~04` / `UC-SET-01` / `UC-SET-03` / `UC-SET-04` / `A-19` / `A-20` / `A-22` 关闭；`SR-008-03`、`SR-008-05`、`UC-SET-02`、`UC-SET-05`、`UC-SET-06`、`A-21`、`A-23` 仍在联调或待开发（真实 daemon、真实 omo、`/setup.ps1` 未验）。总用例 **305**（293 + 12）。
- **前端落地（v1.5，2026-12-09）**：`src/web/console/` 落 5 文件（`index.html` 22,144 B / `app.css` 17,516 B / `app.js` 50,522 B / `favicon.svg` 393 B / `embed.go` 890 B），`tests/console/`（jsdom）**44/44 通过**；UC-UI-01/02/07 **前端侧闭合**，UC-UI-03~06 依赖 `/setup.sh` 服务端实现（SR-008-01，仍待开发）。三条用例的"闭合"含义与后端任务解耦，避免虚报完成。
- **M0 首批代码落地（v1.6，2026-12-09）**：`src/internal/config`（4 文件）+ `src/internal/platform`（5 文件，含 4 个平台实现）编译通过、`go vet` 干净、**33 个用例全绿**（config 25 + platform 4 + console 4），config 语句覆盖率 **84.9%**；`src/web/console` 新增 `embed_test.go`（4 用例）把"缺资产即失败"变成可执行守卫；五平台（win/amd64、win/arm64、darwin/arm64、darwin/amd64、linux/amd64）`CGO_ENABLED=0` 交叉编译全部 exit 0。SR-011-01、SR-015-01 **关闭**；SR-018-01 转**开发中**（探测与告警已实现，启动横幅待 `cmd/server`）。**分层修正**：config 原直接 import `internal/platform`，违反 §14.2 核心包边界，已改为 `DataDirFunc`/`EnsureDirFunc` 注入，CI 边界检查命令实测通过。
- **注释规范守卫（v1.7，2026-12-09）**：`src/internal/docaudit/docaudit_test.go` 用 AST 检查 R1~R4，首轮 36 处违规（R1 11、R2 导出字段 17、R3 3、R4 5）全部修复，现 **15 个 Go 文件 0 违规**；守卫自带负向用例（合成源码必须报出 4 处），防止"检查器永远通过"。已接入 CI 静态检查与 `make lint`；总用例 **35**（config 25 + docaudit 2 + platform 4 + console 4）。
- **无孤儿检查**：无 SR 缺 AR、无 SR 缺 UC、无 AR 缺任务、无 UC 缺 SR ✅
- **显式不追踪项**（防隐式遗漏）：① 上游协议未来变更（client_version 配置兜底）；② 研发云回调/风控策略变更（需回归 SR-005/008）；③ README/使用文档（发布物随包附带，不设 IR）；④ Linux 桌面（CLI 天然可用，不承诺验收）。

---

## 附录 A：功能点覆盖对照（防落地缺功能）

| # | 功能点（来源《设计文档》章节） | SR | UC | 状态 |
|---|---|---|---|---|
| A-01 | /v1/chat/completions 流式/非流式（§6.4） | SR-001-01 | UC-CHAT-01~06 | ✅ 关闭（真实云端实测：非流式 200 `content="收到"`、流式 15 分片 `[DONE]`，§5.4.1） |
| A-02 | Chat tools/tool_choice 透传（§6.4） | SR-001-01 | UC-CHAT-04 | 待开发 |
| A-03 | 上游对拍逐字段一致（§11.2-3） | SR-001-02 | UC-DIFF-01~03 | ✅ 关闭（错误面 32 用例 + 成功面真实云端实测；头全集 §5.2、密钥出处 §5.4） |
| A-04 | /v1/responses 全事件机（§6.4） | SR-002-01 | UC-RSP-01, UC-RSP-02 | ✅ 关闭（2026-12-12 真实账号实测非流式 + 流式 15 事件 + `[DONE]`） |
| A-05 | previous_response_id 链（§6.4） | SR-002-02 | UC-RSP-05, UC-RSP-06 | 待开发 |
| A-06 | store/GET/DELETE 级联（§6.4） | SR-002-02 | UC-RSP-03, UC-RSP-04 / UC-STO-02 | 开发中（存储层级联已实测；HTTP 端点待 M2） |
| A-07 | /v1/messages 流式事件机（§6.4） | SR-003-01 | UC-ANT-01, UC-ANT-02, UC-ANT-04 | ✅ 关闭（2026-12-12 真实账号实测非流式 + 流式事件序） |
| A-08 | Anthropic tools 往返 + stop_reason（§6.4） | SR-003-02 | UC-ANT-05, UC-ANT-07 | ✅ 关闭（2026-12-12 真实账号工具往返 200，含流式 `input_json_delta`） |
| A-09 | count_tokens 近似估算（§6.4） | SR-003-03 | UC-ANT-08 | ✅ 关闭 |
| A-10 | 模型目录发现/刷新/兜底（§7） | SR-004-01 | UC-MDL-01, UC-MDL-02, UC-MDL-05 | ✅ 关闭（E-03 真实目录 5 个模型 + 每小时同步 + 手动刷新 + 空响应回退内置表） |
| A-11 | 别名管理（§7） | SR-004-02 | UC-MDL-03, UC-MDL-04 / UC-UI-07 | 开发中（Catalog/Store 侧已就位，前端与 HTTP 端点待 M3） |
| A-12 | OAuth PKCE 弹窗+轮询（§16.3） | SR-005-01 | UC-AUTH-01~04 | ✅ 关闭（v1.23 起：`/login/oauth/authorize` 权威 URL + base64url `state` + `GET /oauth2callback` + 粘贴回调；2026-12-12 真实账号浏览器整遍走通，`authorized`/`user_id=373814`） |
| A-13 | codefree-o 自动导入（§5.5） | SR-005-02 | UC-AUTH-05,06 | 🔶 延后 M1 |
| A-14 | environment 凭据模式（§5.5） | SR-005-03 | UC-AUTH-10,11 | 待开发 |
| A-15 | token 单飞刷新（§5.5） | SR-006-01 | UC-AUTH-07~09 | ✅ 关闭（单飞 + `error_description` 优先；**R-16** 过期时间改为与原版同形的 Unix 毫秒） |
| A-16 | 凭据私有权限+原子+脱敏（§5.5/§4.3） | SR-006-02 | UC-SEC-02 / UC-OPS-06 | ✅ 关闭（原子替换 + 脱敏已实测；私有权限两平台闭合——POSIX `0600`/`0700`、Windows 受保护 DACL 经 `icacls` 断言，含 2 个负向对照，见 §5.5.5；原版格式互操作见 **R-16**） |
| A-17 | 控制台七视图+11 API（§16.1/16.2） | SR-007-01 | UC-UI-01~03,07 | 联调（前端 44/44 + 后端端点全部就位；真实浏览器未测） |
| A-18 | 主题 cookie/浏览器兼容（§16.1） | SR-007-02 | UC-UI-08 | 前端已就位，Safari/Edge 实机待验 |
| A-19 | setup.sh 主流程+鉴权判定（§8.2） | SR-008-01 | UC-UI-03~06 | ✅ 关闭（§8.3） |
| A-20 | 备份清单/恢复（§8.2） | SR-008-02 | UC-SET-01 | ✅ 关闭（逐字节回滚实测） |
| A-21 | Codex daemon 重启+目录校验（§8.2） | SR-008-03 | UC-SET-02 | 联调（目录校验已测；真实 daemon 未验） |
| A-22 | claude 启动器/env 文件（§8.2-5） | SR-008-04 | UC-SET-03 | ✅ 关闭（env 全字段 + 启动器注入实测） |
| A-23 | OmO 占位 key+marker+双验证（§8.2-6） | SR-008-04 | UC-SET-04, UC-SET-05 | 联调（marker 幂等已测；真实 omo 未验） |
| A-24 | 网关无鉴权模式（§6.1） | SR-009-01 | UC-AUT-01 | ✅ 关闭 |
| A-25 | 网关开鉴权模式（§6.1/§8.2） | SR-009-02 | UC-AUT-02, UC-AUT-03, UC-AUT-04 | ✅ 关闭 |
| A-26 | cursor 分页/聚合统计（§10/§16.2） | SR-010-01 | UC-STO-01, UC-STO-03, UC-STO-06, UC-STO-07 / UC-UI-02 | ✅ 关闭（§16.10） |
| A-27 | retention 清理/级联删除（§10） | SR-010-02 | UC-RSP-11 / UC-STO-02, UC-STO-04, UC-STO-05 | 联调（单测通过；长期运行未验） |
| A-28 | 四级配置+校验（§4） | SR-011-01 | UC-CFG-01~10 | ✅ 关闭（`src/internal/config`，25 用例） |
| A-29 | /healthz 字段集+零敏感（§16.2） | SR-012-01 | UC-SEC-01, UC-SEC-03 / UC-OPS-02 | ✅ 关闭（`internal/api/health.go` 13 用例 + `internal/logging` 10 用例 + 二进制实测） |
| A-30 | 形态 A 多平台交叉编译（§11.1） | SR-013-01 | UC-BLD-01,02 | 联调（`make matrix`：四产物元数据/格式/摘要已实测，宿主冒烟通过；跨平台运行时待验） |
| A-31 | 形态 B 桌面集成（§9） | SR-013-02 | UC-MAC-01~07 / UC-WIN-01~03 | 联调（Windows 托盘/打包实测；macOS 菜单栏未实现，R-12） |
| A-32 | Windows↔macOS 数据迁移（§4.3/§11.3） | SR-014-01 | UC-MIG-01,03 | 联调（`check-migration.py` 11/11；跨平台实机与 ACL 待验） |
| A-33 | 覆盖升级保数据（§11） | SR-014-02 | UC-MIG-02 | ✅ 关闭（§19.3：换目录换二进制后数据原样可用；**R-18** 起放进原版目录也能启动：留档库识别后原文件不动、改用 `<base>-v2.db`） |
| A-34 | 回环默认/https 校验/告警（§4.4） | SR-015-01 | UC-CFG-02,07,08 / UC-SEC-04 | ✅ 关闭（回环默认 + 非回环无密钥告警 + 非回环 `base_url` 强制 https，`internal/config` 用例覆盖；「防火墙/ACL 层面拦截」属 UC-SEC-04，仍开——不在本行口径内） |
| A-35 | 并发闸/goroutine 无泄漏（§14.5） | SR-016-01 | UC-CHAT-05,09 / UC-OPS-03 | 联调（名额归还与 `Close()` 已断言；`-race` 未跑） |
| A-36 | 优雅退出/panic 恢复（§14.5） | SR-016-02 | UC-OPS-01 / UC-MAC-04 / UC-WIN-02 | ✅ 关闭（真实端口冲突 + panic 单测） |
| A-37 | 端口冲突报错（新增） | SR-016-03 | UC-OPS-04 | ✅ 关闭（真实端口冲突实测） |
| **A-38** | **setup.ps1 与 setup.sh 动作等价（§8.2）** | **SR-008-05** | **UC-SET-06** | ✅ 关闭（`run.ps1` 80 + `parity` 31） |
| **A-39** | **`make build-all` 四平台产物矩阵（§11.1）** | **SR-017-01** | **UC-BLD-02** | ✅ 关闭（构建矩阵 + 归档 + checksums + 解压即用全部实测，§11.1/§11.1.2） |
| **A-40** | **CGO 分层与 stub 兜底、产物 checksums（§2/§11.1）** | **SR-017-02,03** | **UC-BLD-04,05** | 联调（checksums 侧关闭；`desktop_stub.go` 已落地并有降级断言；macOS 真机未验） |
| **A-41** | **数据目录三级探测（§4.3）** | **SR-018-01** | **UC-OPS-05** | ✅ 关闭（platform 4 用例 + 横幅打印来源/回退告警；**R-17** 补 exe 同目录 `config.yaml` 探测与 `ErrNoDataDir`） |
| **A-42** | **单实例锁（§9.1/§9.4）** | **SR-018-02** | **UC-OPS-07 / UC-WIN-02** | ✅ 关闭（§9.5 记录跨平台实现差异与 macOS 未运行时验证） |
| **A-43** | **开机自启统一接口（计划任务/launchd）（§9.4）** | **SR-018-03** | **UC-WIN-03 / UC-MAC-03 / UC-OPS-08** | 联调（Windows 开/关/查实测；macOS `launchctl` 未运行） |
| **A-44** | **双平台全 UC 回归 + 归一化对拍（§11.2）** | **SR-019-01,02** | **UC-DIFF-06 / UC-DIFF-01~06** | 联调（覆盖报告落地并真跑；双平台与真实凭据侧未完成） |
| **A-45** | **Windows zip 解压即用 + 无控制台窗口（§9.1/§11.1）** | **SR-013-02** | **UC-BLD-03 / UC-WIN-02** | 验收（打包脚本实测 + PE `Subsystem=2` 断言；**托盘图标已内嵌**并由自检证明拿到的是自带 `.ico` 句柄；仍缺 exe 文件图标（需 `.syso`）与干净机器复验） |

**附录 A 审计结论**：45 个功能点全部映射到 SR/UC，无遗漏、无重复实现归属；《设计文档》§4~§18 每个行为章节均被 ≥1 个功能点覆盖。

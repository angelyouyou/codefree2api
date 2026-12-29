# 安装、部署与使用指南（Windows / macOS）

> **体系定位**：L4 使用指南 · 上位 [设计文档](../design/design-and-implementation.md) §9/§11 · 读者：使用者、运维 · 索引：[docs/README.md](../README.md)

面向"拿到一个压缩包，想把它跑起来并接到自己的 AI 客户端"的人。开发、构建、测试流程见
[设计与实现文档](../design/design-and-implementation.md)，需求与验收状态见 [RTM](../requirements/rtm-ir-sr-ar.md)。

- 适用版本：`<version>`（版本号 SSOT 是仓库根 `VERSION`；`make` 与打包脚本直接读 `VERSION`，修改后执行 `make sync-version` 播种派生文件并重建 `.syso`；产品名/二进制名/安装目录/端口以 `packaging/product.json` 为准，修改后执行 `make sync-product`；以产物内 `VERSION.txt` 或 `-version` 输出为准）
- 网关默认监听：`http://127.0.0.1:7864`（仅本机回环，不对外）
- 控制台：`http://127.0.0.1:7864/console/`

---

## 1. 交付物在哪儿

全部制品在本仓库的 `dist/release/` 下（仓库私有，**没有上传到任何分发服务器**——安装包怎么发、
发给谁，目前还没有定渠道）：

| 文件 | 形态 | 平台 | 大小（以实际产物为准） | 状态 |
|---|---|---|---|---|
| `codefree2api_<version>_windows_amd64_desktop.zip` | 桌面版（托盘，双击即后台） | Windows amd64 | — | 打包脚本回读全部条目（硬校验必备 4 项并打印条目数）+ PE 头断言 GUI 子系统；托盘自检需 Windows 真机 |
| `codefree2api_<version>_windows_arm64_desktop.zip` | 桌面版（托盘，双击即后台） | Windows arm64 | — | 仅构建 + PE 元数据（本机跑不了；未在 ARM64 真机装/跑） |
| `codefree2api_<version>_windows_amd64_desktop_setup.exe` | 桌面版安装包（Inno Setup 7.1，双击安装） | Windows amd64 | 待 CI 产出 | 由 Windows CI 真编译 + 静默装/卸端到端（本机 macOS 没有 ISCC） |
| `codefree2api_<version>_windows_arm64_desktop_setup.exe` | 桌面版安装包（Inno Setup 7.1，双击安装） | Windows arm64 | 待 CI 产出 | 由 Windows ARM64 CI 真编译 + 静默装/卸端到端 |
| `codefree2api_<version>_windows_amd64_desktop.msi` | 桌面版 MSI 安装包（WiX 6） | Windows amd64 | 待 CI 产出 | 由 Windows CI 真编译 + 静默装/卸端到端 |
| `codefree2api_<version>_windows_arm64_desktop.msi` | 桌面版 MSI 安装包（WiX 6） | Windows arm64 | 待 CI 产出 | 由 Windows ARM64 CI 真编译 + 静默装/卸端到端 |
| `codefree2api_<version>_windows_amd64.zip` | 命令行版 | Windows amd64 | — | 仅构建 + 元数据（CLI 归档随包 README/快速开始） |
| `codefree2api_<version>_windows_arm64.zip` | 命令行版 | Windows arm64 | — | 仅构建 + 元数据 |
| `codefree2api_<version>_macos_amd64.tar.gz` | 命令行版 | macOS Intel | — | 仅构建 + 元数据（需真机复核） |
| `codefree2api_<version>_macos_arm64.tar.gz` | 命令行版 | macOS Apple Silicon | — | 仅构建 + 元数据 |
| `codefree2api_<version>_macos_arm64.dmg` | 桌面版（菜单栏，拖进 Applications） | macOS Apple Silicon | — | 布局回读通过（窗口/坐标/背景）；本地已装并冒烟 |
| `checksums.txt` / `manifest.json` | 摘要与清单 | 通用 | 以实际产物为准 | 打包脚本自校验 + 篡改反向自检 |

> **命名规则**：`codefree2api_<version>_<os>_<arch>[_<form>].<ext>`——下划线分隔，
> `<os>` 只用 `windows` / `macos`（不再出现 `darwin`），`<form>` 缺省 CLI、桌面写 `desktop`、
> Inno 安装包写 `desktop_setup`，MSI 写 `desktop`。`checksums.txt` 覆盖 `dist/release/` 下全部发布物
> （含 DMG、桌面包、setup.exe 与 MSI）。

> **Windows 桌面版有两个架构**：`amd64` 与 `arm64`（后者给骁龙 X 这类 ARM 机器）。两者都是
> `-tags desktop -H windowsgui` 制品，打包脚本会回读 PE 头断言「机器类型对、子系统是 GUI」；
> 区别只在本机（x64）只能实跑 amd64 那份，arm64 那份靠 PE 头证明没打错架构。
>
> **macOS 的 `.app`（含菜单栏）与 DMG 需在 Mac 上打包**（`diskutil`/`codesign`；菜单栏是 AppKit + CGO）。
> 在 macOS 上 `make app VERSION=<version>` 即可产出 `dist/staging/macos/CodeFree 2API.app` 与
> `dist/release/codefree2api_<version>_macos_<arch>.dmg`（文件名带架构；ad-hoc 签名、未公证；菜单栏 `NSStatusItem` 已实现，
> 并被 `-desktop-selftest` 8 项覆盖）。任意平台可先 `make app-assemble` 产结构样本、`make app DRY=1` 只看脚本逻辑。

归档内容（解压后是一个以版本命名的目录）：

| 归档 | 包内文件 |
|---|---|
| Windows 桌面版 zip | `codefree2api-server.exe`（绿色版，解压即用）、`快速开始.txt`、`使用说明.txt`、`更新说明.txt`、`config.yaml.example`、`install-autostart.cmd`、`uninstall-autostart.cmd`、`VERSION.txt`；**不含** PowerShell 安装脚本（安装用 `…_desktop_setup.exe` 或 `…_desktop.msi`，见 §2.1.0） |
| Windows 命令行版 zip | `codefree2api-server.exe`、`README.md`、`快速开始.txt`、`使用说明.txt`、`更新说明.txt` |
| macOS 命令行版 tar.gz | `codefree2api-server`、`README.md`、`快速开始.txt`、`使用说明.txt`、`更新说明.txt`、`install-autostart.sh`、`uninstall-autostart.sh` |

---

## 2. 三条最短路径

### 2.1 Windows 桌面版（推荐个人用户）

有三条路，装出来的东西一样，选一条即可：

- **Inno 安装包（推荐"下载完就想用"的人）**：双击 `codefree2api_<version>_windows_<arch>_desktop_setup.exe`
  （Intel/AMD 机器选 `amd64`，骁龙 X 这类 ARM 机器选 `arm64`），一路下一步。装到当前用户目录，
  开始菜单有入口，「设置 → 应用」里能卸载，**不需要管理员**。细节见 §2.1.0。
- **MSI 安装包**：双击或 `msiexec /i` 安装 `codefree2api_<version>_windows_<arch>_desktop.msi`，
  同样按当前用户安装、开始菜单入口、可在「设置 → 应用」卸载。适合组策略或批量部署。
- **绿色版**：解压 zip，直接双击 exe（下面 1–4 步）。

绿色版步骤：

1. 把 `codefree2api_<version>_windows_amd64_desktop.zip` 解压到任意目录（**不要**放 `C:\Program Files`，
   放系统目录只会让数据目录权限变麻烦）。
2. 双击 `codefree2api-server.exe`。**不弹黑窗口、不弹启动框**，任务栏通知区出现托盘图标。
3. 右键托盘 →「打开页面」，浏览器打开 `http://127.0.0.1:7864/console/`。
4. 首次使用点控制台「授权管理」页里的「打开授权登录页」（最省事），或按第 3 节打开 `import_local_auth` 让它导入本机
   codefree-o 的登录态（**注意**：导入会接管那份刷新令牌，codefree-o 之后需要重新登录）。

托盘菜单项：打开页面 / 打开数据目录 / 打开日志 / 系统设置… / 授权状态（只读）/ 版本（只读）/ 开机自动启动 / 退出。
「系统设置…」直达控制台「系统设置」页（端口自动/手动），「打开日志」在没有日志文件时置灰。

打完包自检：`codefree2api-server.exe -desktop-selftest`（退出码 0=通过，1=有失败，
3=当前会话没有通知区域，例如远程无桌面，不算失败）。

### 2.1.0 安装包（Inno Setup 7.1 / MSI）

Inno 安装包是 `codefree2api_<version>_windows_<arch>_desktop_setup.exe`，由 Windows CI 用
**Inno Setup 7.1.1** 编译（本机 macOS 没有 `ISCC.exe`，只能编 zip）。它替代了已废弃的
`install.ps1`（v1.31.4 起 zip 不再带安装脚本），不需要用户先解压、再开 PowerShell：

| 你看到的 | 实际落到哪儿 | 卸载时 |
| --- | --- | --- |
| 安装目录 | `%LOCALAPPDATA%\Programs\codefree2api` | 整个目录删除 |
| 开始菜单「CodeFree 2API」 | `…\Start Menu\Programs\CodeFree 2API.lnk` | 删除 |
| 「设置 → 应用」里的卸载项 | `HKCU\…\Uninstall\{4F0D7C9A-6B21-4A8E-9C33-5E1B7D2A8F64}_is1` | 删除 |
| 可选「桌面快捷方式」/「开机自动启动」 | 前者建 `.lnk`；后者由 Inno 写注册表 Run 键，并调程序 `-apply-autostart`（同值，幂等） | 卸载时删 Run 值并关自启 |

几个要提前知道的边界：

- **安装向导正文是英文**：Inno Setup 官方发行版只带英文消息，简体中文语言包要另取；本轮不引入
  第三方 `.isl`（少一个下载依赖、少一个校验点）。应用名、快捷方式、任务描述是中文。
- **没有代码签名**：首次运行 Windows 会弹 SmartScreen，点「更多信息 → 仍要运行」即可。校验
  摘要用同目录的 `.sha256`（`certutil -hashfile <文件> SHA256` 或 PowerShell 的 `Get-FileHash`）。
- **卸载会先结束正在运行的实例**：安装包用 `taskkill`（不带 `/F`）发 WM_CLOSE，程序走正常
  收尾退出后再删文件；不会留下"只剩一个 exe"的残目录。若进程卡死不退，卸载会等约 2 秒，
  仍不行就手动结束 `codefree2api-server.exe` 再卸。
- **卸载默认不删数据**：授权、留档、日志仍在 `%APPDATA%\codefree2api`；要连数据一起清，
  卸载后手动删这个目录。
- **旧版 `install.ps1` 已废弃**：曾用它装过的话，先在「设置 → 应用」里卸掉旧的（或按 §2.1.1
  用旧脚本卸），再装本安装包；同时存在会在「设置 → 应用」里出现两条卸载项。安装包在开始前会
  检测旧卸载项并提示（静默安装不弹框）。
- 静默安装（批量部署用）：
  `setup.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP-`。

MSI 安装包是 `codefree2api_<version>_windows_<arch>_desktop.msi`，由 Windows CI 用 **WiX Toolset
6.0.2** 编译。安装目录、开始菜单快捷方式和卸载项与 Inno 版一致；区别是它走 Windows Installer，
适合组策略、SCCM 或 `msiexec` 批量部署：

```powershell
msiexec /i codefree2api_<version>_windows_amd64_desktop.msi /qn /norestart
msiexec /x codefree2api_<version>_windows_amd64_desktop.msi /qn /norestart
```

MSI 同样**未签名**；Windows Installer 的 ProductVersion 只支持三段，`0.0.1.11` 这类版本在
「设置 → 应用」里会显示为 `0.0.1`，但文件名和 `VERSION.txt` 仍是完整版本。

自己编译安装包：装好 Inno Setup 7.1.x 与 WiX 6.0.x 后，产品名、二进制名、安装目录与开始菜单来自 `packaging/product.json` 生成的 `product.iss` / `product.wxi`；改了元数据先执行 `make sync-product`。

```powershell
./packaging/windows/package.ps1 -Version <version> -Arch amd64 -OutDir dist/release
./packaging/windows/build-installer.ps1 -Version <version> -Arch amd64 -OutDir dist/release
./packaging/windows/build-msi.ps1 -Version <version> -Arch amd64 -OutDir dist/release
python scripts/gates/check-inno-installer.py --exe dist/release/codefree2api_<version>_windows_amd64_desktop_setup.exe
./scripts/ci/test-msi.ps1 -Arch amd64 -Dir dist/release -Version <version>
```

没有 PowerShell 的机器（macOS/Linux）也能出**绿色版 zip**：托盘代码是纯 syscall、`-H windowsgui`
只是 PE 头的一个字段，交叉编译即可，`scripts/build/package-windows.py` 会复刻
`package.ps1` 的全部校验（PE 子系统、`.rsrc` 图标段、6 个条目、固定时间戳、sha256）：

```bash
make win-package-py VERSION=<version>     # 两个架构都打，产物与 pwsh 版同名
```

Inno 安装包（`setup.exe`）必须用 ISCC，MSI 必须用 WiX，两者都只能在 Windows 上完成真编译与安装验证。

`build-installer.ps1` 调 ISCC 编译（`installer.iss` 用 `#if Ver` 在编译期断言 ≥7.1；`ISCC.exe` 的
FileVersion 资源官方没填，读出来是 0.0.0.0，不能当判据）、回读 setup.exe 的 PE 头并写 `.sha256`；
`check-inno-installer.py` 在 Windows 上静默装到临时目录、查文件/开始菜单/卸载项，再静默卸载
并确认数据目录没被动过（非 Windows 只跑 `--script` 静态语义）。

已在 Windows 11 + Inno Setup 7.1.1 实机验证过：编译出 6.3 MB 的 setup.exe，静默装到临时目录后
四个文件、开始菜单快捷方式、卸载项（名称/位置/版本）全对，静默卸载后目录、快捷方式、注册表键
全消失而 `%APPDATA%\codefree2api` 原样保留。

### 2.1.1 从旧的 PowerShell 安装迁移（该路径已废弃）

v1.31.4 起 Windows 安装统一由 `…-desktop-setup.exe`（§2.1.0）承担，`install.ps1` /
`uninstall.ps1` 已从交付件移除；zip 现在是纯绿色版。手里还留着旧 zip 的老用户，可以先用旧脚本
把旧安装卸干净，再装新包：

```powershell
cd <旧解压目录>
powershell -ExecutionPolicy Bypass -File uninstall.ps1            # 关自启 → 停进程 → 删快捷方式/卸载项/安装目录
powershell -ExecutionPolicy Bypass -File uninstall.ps1 -PurgeData # 连 %APPDATA%\codefree2api 一起删
```

数据目录不用搬：新旧都读 `%APPDATA%\codefree2api`，授权与留档原地保留。新的安装包开始前会检测
旧卸载项并提示（静默安装不弹框）。

### 2.2 Windows 命令行版

```powershell
cd <解压目录>
.\codefree2api-server.exe                     # 默认 127.0.0.1:7864
.\codefree2api-server.exe -listen-addr 127.0.0.1:8080 -log-level debug
```

窗口是正常控制台，`Ctrl+C` 停止。其余与桌面版同源，只是没有托盘。

### 2.3 macOS：命令行版 / 桌面 .app（菜单栏）

```bash
tar -xzf codefree2api_<version>_macos_arm64.tar.gz   # Apple Silicon；Intel 用 _amd64
cd codefree2api_<version>_macos_arm64
./codefree2api-server
```

首次执行可能被 Gatekeeper 拦（二进制**未签名、未公证**）。浏览器下载的包带 quarantine 标记，
本机自用可先去掉：`xattr -d com.apple.quarantine ./codefree2api-server`，或到
「系统设置 → 隐私与安全性 → 仍要打开」点一次。用 `curl` 下载的包通常不带该标记。

然后 `open http://127.0.0.1:7864/console/`。

也可以直接用本仓库打成桌面 `.app`（带菜单栏，双击即后台；需在 macOS 上打包）：

```bash
make app VERSION=<version>
open "dist/staging/macos/CodeFree 2API.app"   # DMG 产在 dist/release/codefree2api_<version>_macos_<arch>.dmg（卷图标与 .app 一致）
```

- **菜单栏已实现**（AppKit `NSStatusItem`，无 Dock 图标、模板图标自适应深浅色）；用
  `CGO_ENABLED=1 -tags desktop` 编译，`-desktop-selftest` 8 项覆盖；**没开 CGO 时**仍回落
  `desktop_stub.go`（有意保留的合法降级路径）。
- 双击 / `open` 后：后台起服务 → 等 `/healthz` → 打开控制台，菜单栏出现图标（`LSUIElement=1`）。
- `.app`/`.dmg` 为 **ad-hoc 签名、未公证**：如被 Gatekeeper 拦，去掉隔离标记
  `xattr -d com.apple.quarantine "dist/staging/macos/CodeFree 2API.app"`，或到「系统设置 → 隐私与安全性 → 仍要打开」。
- **开机自启**：`-apply-autostart on|off`（写 `~/Library/LaunchAgents` + `launchctl load -w`，见第 5 节）。
- **系统设置**：菜单「系统设置…」→ 控制台「系统设置」页，选自动/手动并保存到数据目录 `desktop.json`，保存后在线热切换端口并自动跳转到新地址；
  以 `--listen-addr` 启动时以参数为准。

---

## 3. 首次授权（两个平台一样）

网关本身不存密码，它复用 CodeFree（`www.srdcloud.cn`）的登录态。两条路：

1. **自动导入（需要显式打开）**：本机装过 `codefree-o` 且已登录、并且配置里写了
   `import_local_auth: true`（或加 `-import-local-auth`）时，`auth_mode=auto`（默认）会在启动时读取
   `~/.codefree-o/.local/share/codefree.json`、解密并换一套自己的令牌，控制台显示「已授权」，通常几秒内完成。
   **默认是关的**，原因见下：上游每次续期都会轮换刷新令牌，导入成功后 `codefree-o` 手里那份就作废了，
   它下次续期会要求重新登录。本来就已经授权过的网关不会再导入（避免了"白白把 codefree-o 顶下线"）。
   也可以在配置里用 `local_auth_file` 指定登录态文件位置（例如用便携版或改过 `HOME`）。
2. **网页授权**：控制台「授权管理」页点「打开授权登录页」，在打开的网页里登录。授权页会把浏览器送回本机的
   `/oauth2callback`，网关收到后立刻换成自己的授权文件。**如果页面没自动跳回来**（只显示了一串回调
   地址，或你换了浏览器/端口），把那串地址整个复制下来，粘到授权面板下方的输入框里点「提交授权」——直接粘授权码也可以，效果相同。

数据目录（授权、配置、留档库、日志都在这里，**备份它就等于备份全部状态**）：

| 平台 | 默认数据目录 | 授权文件 | 数据库 | 日志 |
|---|---|---|---|---|
| Windows | `%APPDATA%\codefree2api\` | `codefree-auth.json` | `codefree2api.db` | `gateway.log` |
| macOS | `~/Library/Application Support/codefree2api/` | `codefree-auth.json` | `codefree2api.db` | `gateway.log` |

回退规则：如果 exe 同目录已经存在原版的 `data\`（或 `data/`），程序会**沿用那份目录**，避免"升级后
授权和历史记录看起来丢了"。显式指定用 `-data-dir` 或 `CODEFREE2API_DATA_DIR`。

**权限（v1.29 起两平台都真的收紧）**：数据目录一律由程序自己改成"仅当前用户可访问"——macOS 是
`chmod 0700`，Windows 是写一份**受保护的 DACL**（断开继承，只保留当前用户 + `SYSTEM` +
`Administrators`）。凭据文件 `codefree-auth.json` 更严：`0600` / 同样的三条 ACE。

自己核对（Windows）：

```powershell
icacls "$env:APPDATA\codefree2api\codefree-auth.json"
# 正常输出三行，都不带 (I)：
#   NT AUTHORITY\SYSTEM:(F)
#   BUILTIN\Administrators:(F)
#   <你的账号>:(F)
```

看到 `(I)` 说明文件被父目录的权限覆盖着（例如刚从别的机器/别的盘拷过来），重启一次程序会让它
自动修正；`gateway.log` 里应出现「授权文件权限已收紧」。

> **数据目录不要放在 FAT32/exFAT 的 U 盘上**：这两种文件系统没有 ACL，程序无法把权限收紧到
> "仅当前用户"，此时会**明确报错**（而不是假装成功）。便携场景请用 NTFS 格式化的盘，或接受
> "靠物理保管"这一唯一保护。

> **不要把同一份授权同时喂给原版和本程序。** 刷新令牌是一次性的，两边轮流刷新会互相把对方挤下线，
> 表现为随机 502 / 授权失效。要并行对比，就复制一份授权文件给其中一边，并接受它会先过期。

---

## 4. 接入 AI 客户端

控制台「接入管理」页会按客户端生成可复制的配置/一键命令。手工填的话只有两项：

| 客户端协议 | base_url | 说明 |
|---|---|---|
| OpenAI 兼容（Codex、Cursor、Cherry Studio、各类 SDK） | `http://127.0.0.1:7864/v1` | `model` 填 `/v1/models` 里的 ID |
| Anthropic 兼容（Claude Code 等） | `http://127.0.0.1:7864` | 走 `/v1/messages` |
| Responses API | `http://127.0.0.1:7864/v1` | `/v1/responses` |

可用模型（`GET /v1/models` 实时给出，含窗口与最大输出）：

| 模型 ID | 总窗口 | 最大输出 |
|---|---|---|
| `GLM-4.7` | 200,000 | 16,000 |
| `DeepSeek-V3.2` | 200,000 | 16,000 |
| `Qwen3.5-Plus` | 200,000 | 16,000 |
| `TeleXing` | 256,000 | 24,000 |
| `Xing4.1-Preview` | 1,048,576 | 131,072 |

一键安装脚本（网关自己提供，只接受本机回环访问）：

```bash
curl -fsS http://127.0.0.1:7864/setup.sh | sh      # macOS
```

```powershell
curl.exe -fsS http://127.0.0.1:7864/setup.ps1 -o setup.ps1; .\setup.ps1
```

如果设置了 `api_key`（见第 6 节），客户端里填同一个值即可。

---

## 5. 开机自启

| 形态 | 怎么开 | 落地形式 | 状态 |
|---|---|---|---|
| Windows 桌面版 | 托盘勾选「开机自动启动」，或 `codefree2api-server.exe -apply-autostart on`，或包内 `install-autostart.cmd` | 先写 `HKCU\...\CurrentVersion\Run` 值 `CodeFree2API`；被策略拒则退计划任务 `codefree2api`（登录触发），再被拒则写「启动」文件夹 `codefree2api.cmd` | 三层逻辑已实现；注册表层真机未验（CI 只做交叉编译） |
| Windows 命令行版 | `-apply-autostart` **不可用**（无桌面端，退出码 2） | 自己建登录计划任务，见下 | 不支持 |
| macOS 命令行版 | `./codefree2api-server -apply-autostart on`（或包内 `bash install-autostart.sh`，等价） | `~/Library/LaunchAgents/com.codefree2api.agent.plist` + `launchctl load -w` | 逻辑已单测（8 例，含幂等/失败保留/状态判定）；**launchctl 真机未验** |
| macOS `.app` | `bash install-autostart.sh /Applications/CodeFree\ 2API.app` | 同上 | 同上（`.app` 本身也需 Mac 才能产出） |

> **macOS 上 `-apply-autostart on` 是真能用的**（v1.21 起）：程序自己写 plist 再 `launchctl load -w`，
> 关掉时先 `unload` 再删文件、再兜底 `launchctl remove`。这段逻辑在 `internal/autostart` 里
> （无构建标签），因此能在开发机（Windows）上把 8 个分支跑完；真机只剩"launchctl 认不认这份 plist"。
> 随包的 `install-autostart.sh` 现在只是这条命令的包装，不再自己拼 XML（避免两份配置漂移）。
>
> **Windows 命令行版仍然不支持**：它没有桌面端，也没有 launchd 那样的"配置即生效"机制，
> `-apply-autostart` 会明确报错并以退出码 2 结束。

Windows 命令行版想要自启，就自己建一条登录任务（**注意引号**）：

```powershell
schtasks /Create /TN codefree2api /SC ONLOGON /RL LIMITED /F `
  /TR "`"<解压目录>\codefree2api-server.exe`" -listen-addr 127.0.0.1:7864"
schtasks /Delete /TN codefree2api /F        # 取消
```

只看配置、不落盘：`./codefree2api-server -print-autostart plist`（任何形态都支持，纯生成）。

---

## 6. 端口、鉴权与"只在本机"

- 程序**只允许回环监听**：默认 `127.0.0.1:7864`，也接受 `localhost` 与 `[::1]`。
- `-listen-addr 0.0.0.0:7864`、`[::]:7864`、空主机名、局域网 IP 与普通域名都会在 `Validate`
  阶段被拒绝，进程直接报错退出——不会出现"已经暴露、只是打印了一条告警"的状态。
- **不提供任何客户端鉴权**——这是本机自用的前提；仍需远程使用时，请在本机前面放反向代理
  （代理回源到 `127.0.0.1:7864`）或走 SSH 隧道，不要改监听地址。
- 上游签名密钥（`CODEFREE_SIGNING_SECRET`）是客户端级全局密钥：发布安装包由 CI 构建时注入，
  通常无需用户配置；本地开发可把 `.env` 放在数据目录或可执行文件同目录，程序启动时自动加载，
  环境变量优先。CI 下跳过 `.env`，只认环境变量/CI Secret；发布流水线缺少该 Secret 会拒绝出包。
- **`-api-key` 保护的是 `/v1/*`**；`/healthz`、`/console/` 与控制台 API `/console/api/*`、授权入口 `/auth/codefree/*` 仍免鉴权（与原版一致，见《设计文档》§6.1）。即使有回环限制，也不要让反向代理把 `/console` 无条件暴露到公网。
- 端口被占用会启动失败，并打印**占用者的 PID**；换端口用 `-listen-addr 127.0.0.1:<端口>`。

---

## 7. 升级、迁移、卸载

**升级**：用新 exe 覆盖同名文件即可，数据目录里的授权、配置、留档库都保留（这就是"平铺在数据目录"的好处）。
从原版迁移过来时，程序优先沿用原版 exe 同目录的 `data\` 与 `config.yaml`。

**迁移**：拷贝数据目录到新机器 → 装新包 → 首次启动前设 `CODEFREE2API_DATA_DIR` 指过去。
权限不用手工修：拷过来的文件会带着源机器的 DACL/权限位，而本程序启动时会对数据目录和
`codefree-auth.json` 各做一次收紧（Windows 重写 DACL、macOS 重设 `0700`/`0600`），
`gateway.log` 里能看到「授权文件权限已收紧」。**但令牌本身不跨用户有效**：上游把刷新令牌
与设备/会话绑定，换人使用仍应重新登录一次。

**卸载**（用安装包装的）：设置 → 应用 → 已安装的应用 → 「CodeFree 2API」→ 卸载。
卸载器会先关自启、停进程，再删安装目录、开始菜单快捷方式与卸载项；**默认不删数据**
（授权、留档、日志仍在 `%APPDATA%\codefree2api`），要连数据一起清就卸载后手动删它。

绿色版（解压即用的 zip）手工三步：

```powershell
.\codefree2api-server.exe -apply-autostart off     # 1) 先关自启
# 2) 退出进程（托盘「退出」或 Ctrl+C）
# 3) 删 exe 目录；确认不再需要历史记录后删 %APPDATA%\codefree2api
```

macOS 同理：`-apply-autostart off` → 退出 → 删目录与
`~/Library/Application Support/codefree2api`。

---

## 8. 排障

按顺序问三件事：进程在不在、监听通不通、授权好不好。

```powershell
.\codefree2api-server.exe -version                                  # 跑的是哪个二进制
curl.exe -s http://127.0.0.1:7864/healthz                           # 进程/数据库/授权状态
type %APPDATA%\codefree2api\gateway.log                             # JSON 行日志
```

```bash
./codefree2api-server -version
curl -s http://127.0.0.1:7864/healthz
tail -f ~/Library/Application\ Support/codefree2api/gateway.log
```

| 现象 | 多半是什么 | 怎么办 |
|---|---|---|
| 双击 exe 没反应，也没有托盘图标 | 桌面版被 SmartScreen/杀软拦了，或该会话没有通知区域 | 右键属性解除锁定；用 `-desktop-selftest` 看退出码（3=无通知区域） |
| 控制台打不开 | 进程没起来，或端口被占 | 看控制台窗口/日志；换 `-listen-addr 127.0.0.1:8080` |
| 启动即退出，提示「端口已被占用」 | 同端口已有别的进程（多半是本程序的旧实例） | 提示里直接给出占用者 PID：Windows `taskkill /PID <PID> /F`，macOS `kill <PID>`；确认那是旧实例再结束，别误杀别的服务 |
| 启动即退出，提示「当前操作系统不在交付范围内」 | 在 Linux 或其他非交付平台上运行 | 本项目只交付 Windows 与 macOS（ADR-0005）；Linux 上没有任何受支持的产品形态，不要用它做迁移或部署 |
| 控制台显示「未授权」，请求 502 | 上游登录态缺失或过期 | 点「打开授权登录页」重新授权；确认没有和原版共用同一份授权 |
| 点「打开授权登录页」后弹窗停在 `www.srdcloud.cn/404…` | 上游页面按自己的会话判断后给了 404（v1.23 已修正我们发出的授权地址形状；若仍出现，是云端会话/权限问题） | 确认浏览器已登录 `www.srdcloud.cn`；若页面显示了回调地址，直接粘到底部输入框完成登录；否则重新点一次登录 |
| 授权页登录完没有跳回本机 | 授权页只展示了回调地址（或浏览器拦了本机跳转） | 复制整串回调地址（含 `code=…`）粘到授权面板输入框，点「提交授权」 |
| 聊天请求 200 但 `retCode:9` | 缺少 `Clientversion`（客户端场景） | 用控制台「接入管理」生成的配置，别手写裸请求 |
| 上游 406 | 签名头不全（缺 `Userid`/`Projectid`） | 同上，用生成的配置 |
| macOS 首次运行被拦 | 未签名/未公证 | `xattr -d com.apple.quarantine ./codefree2api-server` |
| macOS 提示「无法验证开发者」后无后续 | 同上，或架构不对（Intel 机器跑了 arm64） | 按 `uname -m` 选 `-amd64` / `-arm64` |

日志默认 `info` 级、JSON 行、超过 10 MiB 轮转为 `gateway.log.1 … .5`；要看上游往返用 `-log-level debug`。

---

## 9. 平台边界（如实清单）

> **Linux 不在交付范围**（ADR-0005）：没有构建目标、没有安装包、没有 systemd 单元、没有 CI 作业，
> CI 也不在 Linux 上跑。代码在 Linux 上仍可编译，但 `platform.DataDir` 会直接拒绝启动——
> 这是刻意的失败方式，不是待修的缺陷。

| 项 | Windows | macOS |
|---|---|---|
| 命令行形态（构建/单测/`/healthz`） | 已实跑 | 已实跑：本机 :7864 `/healthz`、`go test ./...`、`-race`、TC 覆盖 104 通过 / 0 失败 / 3 跳过（2026-12-15） |
| 桌面形态（托盘/菜单栏） | Windows：已实跑 + 自检 9 项 | macOS：真机 `-desktop-selftest` 8/0；**双击 .app 生产路径也已出菜单栏图标**（2026-12-13 修：入口 `runtime.LockOSThread()` 把 main goroutine 钉在主线程，否则 AppKit 在非主线程会静默降级、而双击 .app 时 stderr 被 LaunchServices 丢弃）；`CGO_ENABLED=1 -tags desktop`，没开 CGO 时回落 `desktop_stub.go` |
| 开机自启 | 注册表 Run 优先，逐层降级到计划任务/启动文件夹；三层逻辑已实现（注册表层真机未验） | 写 plist + `launchctl load -w` 已实现并有单测；真机 `-apply-autostart on/off` 开/关/查/清理全通过（2026-12-13：plist 落盘、`launchctl list` 出现标签、off 后移除）；仅「注销重登是否真拉起」待人工 |
| 安装包 | `_desktop.zip`（绿色版）+ `_desktop_setup.exe`（Inno Setup 7.1）+ `_desktop.msi`（WiX 6），均按用户安装、无需管理员；安装包由 Windows/ARM64 CI 真编译并静默装/卸验证，**未代码签名** | `make app` 产出 `.app`（在 `dist/staging/macos/`）+ `codefree2api_<version>_macos_<arch>.dmg`（在 `dist/release/`，ad-hoc 签名、未公证）；**DMG 内含 `Applications` 快捷方式、背景图（中间箭头 + 「拖到右侧应用程序文件夹」中英文提示）与 Finder 布局（`.DS_Store`：app `{150,200}` / Applications `{450,200}`，关于窗口中点 x=300 左右对称、垂直居中）**；需 macOS 的 `codesign`/`diskutil`（旧系统用 `hdiutil`） |
| 图标/外观 | 托盘图标已嵌（`go:embed`）；exe 文件图标已进 PE `.rsrc`（纯 Go 拼 `.syso`，58 项断言）；`.app` 图标已接线（`Icon.icns` → `Contents/Resources/AppIcon.icns` + `CFBundleIconFile`，7 项结构断言） | Finder 里 `.icns` 的实际观感、DMG 窗口外观（需 macOS 真机） |
| 代码签名 | 未签名（SmartScreen 会提示） | ad-hoc `codesign --sign -`（第 20 步真跑）；**正式签名/公证未做**，需 Apple Developer 账号，Gatekeeper 首次可能拦 |

---

## 10. 校验与重打包

```powershell
certutil -hashfile codefree2api_<version>_windows_amd64.zip SHA256   # 与 checksums.txt 比对
```

```bash
shasum -a 256 -c checksums.txt
```

打包是**可复现**的：同一份源码与 Go 版本，连打两次，5 个归档与 `checksums.txt` 逐字节相同
（zip/tar/gzip 时间戳已钉死）。自己重打：

```bash
python3 scripts/release/make-release.py --version <version> --out dist/release
python3 scripts/ci.py --with-release          # 一条命令跑完全套并重打归档
```

`make-release.py` 打完会做三件事：重新打开每个归档、解出二进制重算 sha256 与构建制品比对；
独立解析 `checksums.txt` 逐条复核；篡改一个字节必须被验出。

---

## 附录 A：修订记录

本指南只保留**当前有效**的安装路径；逐版本做了什么、哪些是当时的历史路径，见
[需求追踪矩阵 附录 B](../requirements/rtm-ir-sr-ar.md)。

| 日期 | 变更 |
|---|---|
| 2026-12-09 | 初版：Windows 绿色版 zip + macOS CLI/.app、授权、客户端接入、自启、排障 |
| 2026-12-13 | 增补 Inno Setup 7.1 安装包与「从旧 PowerShell 安装迁移」；删除已废弃的 `install.ps1` 相关步骤 |
| 2026-12-13 | 同步到 1.34.x：版本号、校验/重打包示例、数据目录权限收紧（v1.29 起）、目录权威说明指向工作区规划 |
| 2026-12-13 | 校准事实：版本与归档命名统一为 `<version>`（默认 `dev`）与下划线格式，删除过时字节数；Windows 桌面 zip 的打包校验写明「硬校验必备 4 项 + 打印实际条目数」；自启首选注册表 Run、再降级计划任务/启动文件夹；补 `-api-key` 对 `/healthz`、`/console/*`、`/console/api/*`、`/auth/codefree/*` 免鉴权的完整口径 |
| 2026-12-15 | 把 TC 覆盖证据的日期从 2026-12-13 更新为最近一次 2026-12-15 报告（104 通过 / 0 失败 / 3 环境跳过），数字本身未变 |
| 2026-12-15 | 修正版本来源：版本号 SSOT 是根 `VERSION`，`make` 优先 `git describe`、无 tag 回退 `VERSION`，打包脚本直接读 `VERSION`；删除“打包脚本缺省 `dev`”的过期说法 |
| 2026-12-16 | `make` 改为直接读 `VERSION`；新增 `make sync-version` 播种 winres/manifest/Inno/前端并重建 `.syso`，本地与 CI 门禁同时校验派生文件 |
| 2026-12-16 | 补充产品元数据 SSOT：`packaging/product.json` + `make sync-product` 驱动 Go/前端/Inno/WiX/macOS 名称与端口；安装包名字段来源与开始菜单名同步校准 |

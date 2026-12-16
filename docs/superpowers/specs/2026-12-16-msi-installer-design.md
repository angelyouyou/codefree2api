# Windows MSI 安装包接入设计

## 背景

当前 Windows 发布物只有桌面 zip 和 Inno Setup `setup.exe`。仓库里已有
`packaging/windows/build-msi.ps1` 与 `packaging/windows/installer.wxs`，但没有任何
CI、发布脚本或文档引用它们，因此 MSI 不会出现在构建 artifact 和 GitHub Release 中。

## 目标

- 为 Windows amd64 与 arm64 都产出 MSI。
- MSI 与现有 zip、Inno setup.exe 使用同一版本号、同一暂存目录和同一发布目录。
- 在原生架构 runner 上真装真卸 MSI，失败时阻断发布会。
- 让 MSI 自动进入 `checksums.txt` 与 `manifest.json`。

## 产物

命名沿用现有桌面制品：

```text
codefree2api_<version>_windows_amd64_desktop.msi
codefree2api_<version>_windows_arm64_desktop.msi
```

同时补齐 arm64 的桌面 zip 与 Inno setup.exe，使两种架构的三种安装形态一致：

```text
codefree2api_<version>_windows_<arch>_desktop.zip
codefree2api_<version>_windows_<arch>_desktop_setup.exe
codefree2api_<version>_windows_<arch>_desktop.msi
```

## 构建链

1. `scripts/ci/install-wix.ps1` 在 Windows runner 上安装 WiX 6.0.2，并注册
   `WixToolset.UI.wixext`、`WixToolset.Util.wixext`。选 6.0.2 而不是 7.x：v7 需要在 CI
   额外接受 OSMF EULA，v6 已支持当前 v4 schema，构建输出无额外警告。
2. `scripts/ci/package-windows.ps1` 对 `amd64`、`arm64` 循环执行：
   - `packaging/windows/package.ps1` 生成桌面 zip 与暂存目录；
   - `packaging/windows/build-installer.ps1` 生成 Inno setup.exe；
   - `packaging/windows/build-msi.ps1` 生成 MSI。
3. MSI 沿用 `installer.wxs` 的 per-user 安装、开始菜单快捷方式、可选桌面快捷方式、
   MajorUpgrade 与卸载清理逻辑。CI 不做代码签名，与当前 Inno 安装包一致。
4. 所有版本号来自根目录 `VERSION`；`make sync-version` 负责播种 `winres`、manifest、
   Inno 与前端版本文件，并重建 `.syso`。本地 `make lint` 与 CI guard 同时校验，
   防止本地和 CI 使用不同的派生版本。

## 安装验证

新增 `scripts/ci/test-msi.ps1`，按架构在对应 runner 上执行：

- amd64：`windows-latest`
- arm64：`windows-11-arm`

验证步骤：

1. 从构建 artifact 取得对应 MSI。
2. 用 `msiexec /i ... /qn /norestart` 静默安装。
3. 检查安装目录中的 `codefree2api-server.exe`、`快速开始.txt`、`config.yaml.example`、
   `VERSION.txt`。
4. 读取 exe 的 PE Machine 字段，确认与目标架构一致。
5. 用 `msiexec /x ... /qn /norestart` 卸载。
6. 确认主程序与安装目录已清理。

失败时保留 msiexec 日志并让 job 失败。

## 发布

`scripts/ci/release.sh` 必须找到两套桌面 zip、两套 Inno setup.exe、两套 MSI 和 macOS DMG，
否则直接失败。`scripts/release/make-release.py` 已支持 `.msi` 作为额外发布物，会自动写入
`checksums.txt` 与 `manifest.json`。

## 文档

更新：

- `README.md` 发布物表格与下载建议；
- `docs/guides/install-and-deploy.md` 的 MSI 安装、静默安装/卸载与构建说明；
- `packaging/windows/package.ps1` 随包快速开始文本；
- `scripts/README.md` 的脚本清单。

## 静态门禁

新增 `scripts/gates/check-msi-pipeline.py`，断言：

- `package-windows.ps1` 同时构建 amd64/arm64 并调用 `build-msi.ps1`；
- `release.sh` 收集 `_desktop.msi`；
- Windows workflow 使用 `windows-11-arm` 验证 arm64 MSI；
- `installer.wxs` 保留 per-user、MajorUpgrade 和 MediaTemplate。

门禁接入 `make lint` / CI guard。

## 验收

- `make lint` 通过。
- Windows CI 生成 2 个 MSI，并在 x64/ARM64 runner 上各自完成安装与卸载。
- `release-<sha>` artifact 和标签 Release 包含 2 个 MSI、2 个 setup.exe、2 个桌面 zip、1 个 DMG。
- `checksums.txt` 能校验全部 MSI，`manifest.json` 记录 MSI 摘要。
- 版本号升到 `0.0.1.11`，推送 `v0.0.1.11` 标签后由标签流水线自动发布。

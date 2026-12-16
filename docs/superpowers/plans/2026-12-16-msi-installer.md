# Windows MSI 安装包 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 Windows amd64/arm64 构建、安装验证并发布 MSI，随 `v0.0.1.11` 标签自动发布。

**Architecture:** Windows 构建 job 用 WiX 6.0.2 生成两种架构的 MSI；独立矩阵 job 在 `windows-latest` 与 `windows-11-arm` 上真装真卸；发布脚本把两套 zip/setup/MSI 一起收入 checksums 与 manifest。

**Tech Stack:** PowerShell 7、WiX Toolset 6.0.2、Inno Setup 7.1.1、GitHub Actions、Python 门禁。

## Global Constraints

- MSI 命名必须是 `codefree2api_<version>_windows_<arch>_desktop.msi`。
- 只支持 `amd64`、`arm64` 两种架构。
- CI 不做代码签名；MSI 与 Inno 安装包保持未签名。
- 所有新脚本使用 LF；含非 ASCII 的 PowerShell 脚本必须带 UTF-8 BOM，并使用 `Set-StrictMode -Version Latest`。
- 不修改现有 `codefree2api_<version>_windows_<arch>.zip` CLI 归档命名。
- 标签发布必须满足根目录 `VERSION` 与 `v0.0.1.11` 一致。

---

### Task 1: 安装 WiX 与 MSI 构建工具链

**Files:**
- Create: `scripts/ci/install-wix.ps1`
- Modify: `packaging/windows/build-msi.ps1`（把 v7 文案改成 v6）

**Interfaces:**
- Produces: `install-wix.ps1` 把 `wix.exe` 加入当前进程 `PATH`，安装并注册 UI/Util 扩展。

- [ ] **Step 1: 写 `scripts/ci/install-wix.ps1`**

```powershell
# 安装 WiX 6.0.2 并注册 MSI 所需扩展；v7 需要额外接受 OSMF EULA，这里避开。
$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

$Version = "6.0.2"
$ToolDir = Join-Path $env:RUNNER_TEMP "wix-$Version"
$WixExe = Join-Path $ToolDir "wix.exe"
if (-not (Test-Path $WixExe)) {
    New-Item -ItemType Directory -Path $ToolDir -Force | Out-Null
    & dotnet tool install --tool-path $ToolDir wix --version $Version
    if ($LASTEXITCODE -ne 0) { throw "WiX $Version 安装失败（退出码 $LASTEXITCODE）" }
}
$env:PATH = "$ToolDir;$env:PATH"
Write-Host "WiX：$(& $WixExe --version)"
foreach ($ext in @("WixToolset.UI.wixext", "WixToolset.Util.wixext")) {
    & $WixExe extension add -g "$ext/$Version"
    if ($LASTEXITCODE -ne 0) { throw "WiX 扩展安装失败：$ext（退出码 $LASTEXITCODE）" }
}
```

- [ ] **Step 2: 更新 `build-msi.ps1` 的版本说明**

把注释与错误提示里的 `WiX Toolset v7` 改为 `WiX Toolset v6`，不改构建参数。

- [ ] **Step 3: 静态校验**

Run: `python3 -m py_compile scripts/gates/check-encoding.sh` 不适用；改用：
`bash scripts/gates/check-encoding.sh`
Expected: 通过。

---

### Task 2: MSI 安装/卸载验证脚本

**Files:**
- Create: `scripts/ci/test-msi.ps1`

**Interfaces:**
- Consumes: `-Arch amd64|arm64`、`-Dir <artifact release dir>`、可选 `-MsiPath`、`-Version`。
- Produces: 0 表示安装、文件、PE 架构、快捷方式、卸载全部通过；非 0 带日志失败。

- [ ] **Step 1: 写 `scripts/ci/test-msi.ps1`**

```powershell
param(
    [Parameter(Mandatory = $true)]
    [ValidateSet("amd64", "arm64")]
    [string]$Arch,
    [string]$Dir = "dist/staging/desktop-win/release",
    [string]$MsiPath = "",
    [string]$Version = ""
)
$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

function Fail([string]$Message, [string[]]$Logs = @()) {
    Write-Host "FAIL: $Message" -ForegroundColor Red
    foreach ($log in $Logs) {
        if ($log -and (Test-Path $log)) {
            Write-Host "--- $log (tail) ---"
            Get-Content $log -Tail 80
        }
    }
    exit 1
}

if (-not $MsiPath) {
    $found = @(Get-ChildItem -Path $Dir -Filter "*_windows_${Arch}_desktop.msi")
    if ($found.Count -ne 1) { Fail "期望 1 个 $Arch MSI，实际 $($found.Count) 个（$Dir）" }
    $MsiPath = $found[0].FullName
}
if (-not (Test-Path $MsiPath)) { Fail "MSI 不存在：$MsiPath" }

$installDir = Join-Path $env:LOCALAPPDATA "Programs\codefree2api"
$installLog = Join-Path $env:RUNNER_TEMP "msi-install-$Arch.log"
$uninstallLog = Join-Path $env:RUNNER_TEMP "msi-uninstall-$Arch.log"
if (Test-Path $installDir) { Fail "安装目录已存在，runner 不干净：$installDir" }

$p = Start-Process msiexec.exe -ArgumentList @("/i", "`"$MsiPath`"", "/qn", "/norestart", "/L*v", "`"$installLog`"") -Wait -PassThru
if ($p.ExitCode -notin @(0, 3010)) { Fail "MSI 安装失败（退出码 $($p.ExitCode)）" @($installLog) }

$required = @("codefree2api-server.exe", "快速开始.txt", "config.yaml.example", "VERSION.txt")
foreach ($name in $required) {
    $path = Join-Path $installDir $name
    if (-not (Test-Path $path)) { Fail "安装后缺少 $name" @($installLog) }
}
if ($Version) {
    $got = (Get-Content (Join-Path $installDir "VERSION.txt") -Raw -Encoding UTF8).Trim()
    if ($got -ne $Version) { Fail "VERSION.txt 期望 $Version，实际 $got" }
}

$exe = Join-Path $installDir "codefree2api-server.exe"
$bytes = [System.IO.File]::ReadAllBytes($exe)
$pe = [BitConverter]::ToInt32($bytes, 0x3C)
$machine = [BitConverter]::ToUInt16($bytes, $pe + 4)
$want = if ($Arch -eq "arm64") { 0xAA64 } else { 0x8664 }
if ($machine -ne $want) { Fail ("PE 架构不符：期望 0x{0:X4}，实际 0x{1:X4}" -f $want, $machine) }

$startMenu = Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs\CodeFree 2API.lnk"
if (-not (Test-Path $startMenu)) { Fail "开始菜单快捷方式不存在：$startMenu" }

$p = Start-Process msiexec.exe -ArgumentList @("/x", "`"$MsiPath`"", "/qn", "/norestart", "/L*v", "`"$uninstallLog`"") -Wait -PassThru
if ($p.ExitCode -notin @(0, 3010)) { Fail "MSI 卸载失败（退出码 $($p.ExitCode)）" @($uninstallLog) }
Start-Sleep -Seconds 2
if (Test-Path $exe) { Fail "卸载后主程序仍存在：$exe" @($uninstallLog) }
if (Test-Path $installDir) { Fail "卸载后安装目录仍存在：$installDir" @($uninstallLog) }

Write-Host "MSI $Arch 安装/卸载验证通过：$MsiPath" -ForegroundColor Green
```

- [ ] **Step 2: 本地只做编码检查**

Run: `bash scripts/gates/check-encoding.sh`
Expected: 通过（实际安装验证只能在 Windows CI 跑）。

---

### Task 3: 构建链产出两套 MSI

**Files:**
- Modify: `scripts/ci/package-windows.ps1`
- Modify: `scripts/ci/release.sh`

**Interfaces:**
- `package-windows.ps1 -Version <ver>` 产出 `dist/release/*_windows_{amd64,arm64}_desktop.{zip,msi}` 和 `*_desktop_setup.exe`。
- `release.sh` 要求 2 zip + 2 setup + 2 MSI + 1 DMG。

- [ ] **Step 1: 重写 `package-windows.ps1` 主体**

```powershell
param([Parameter(Mandatory = $true)][string]$Version)
$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)

& (Join-Path $PSScriptRoot "install-inno.ps1")
& (Join-Path $PSScriptRoot "install-wix.ps1")
foreach ($arch in @("amd64", "arm64")) {
    & (Join-Path $Root "packaging\windows\package.ps1") -Version $Version -Arch $arch -OutDir dist/release
    & (Join-Path $Root "packaging\windows\build-installer.ps1") -Version $Version -Arch $arch -OutDir dist/release -InnoSetupDir "$env:RUNNER_TEMP\InnoSetup7"
    & (Join-Path $Root "packaging\windows\build-msi.ps1") -Version $Version -Arch $arch -OutDir dist/release
}
$setupAmd64 = Join-Path $Root "dist/release/codefree2api_${Version}_windows_amd64_desktop_setup.exe"
python scripts/gates/check-inno-installer.py --exe $setupAmd64 --version $Version
python scripts/gates/check-package-smoke.py
```

- [ ] **Step 2: 更新 `release.sh`**

增加 `desktop_win_msi=(dist/staging/desktop-win/release/*_desktop.msi)`，要求 zip/setup/msi 各至少 2 个，并加入复制循环。

- [ ] **Step 3: 本地语法/编码检查**

Run: `bash scripts/gates/check-encoding.sh && python3 -m py_compile scripts/gates/check-msi-pipeline.py`
Expected: 通过。

---

### Task 4: CI 安装验证矩阵

**Files:**
- Modify: `.github/workflows/reusable-windows.yml`

- [ ] **Step 1: 在 `desktop` job 后新增矩阵 job**

```yaml
  msi-install:
    name: MSI 安装验证 ${{ matrix.arch }}
    needs: desktop
    strategy:
      fail-fast: false
      matrix:
        include:
          - runner: windows-latest
            arch: amd64
          - runner: windows-11-arm
            arch: arm64
    runs-on: ${{ matrix.runner }}
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v4
      - uses: actions/download-artifact@v4
        with:
          name: desktop-windows-latest
          path: dist/staging/desktop-win
      - name: 安装并卸载 MSI
        shell: pwsh
        run: |
          $ver = (& bash scripts/ci/release-version.sh).Trim()
          ./scripts/ci/test-msi.ps1 -Arch ${{ matrix.arch }} -Dir dist/staging/desktop-win/release -Version $ver
```

- [ ] **Step 2: YAML 解析**

Run: `python3 -c "import yaml; yaml.safe_load(open('.github/workflows/reusable-windows.yml'))"`
Expected: 无输出、退出码 0。

---

### Task 5: 静态门禁

**Files:**
- Create: `scripts/gates/check-msi-pipeline.py`
- Modify: `Makefile`

- [ ] **Step 1: 写门禁**

检查 `package-windows.ps1` 含 `build-msi.ps1`、`amd64`、`arm64`；`release.sh` 含
`desktop_win_msi` 与 `_desktop.msi`；workflow 含 `windows-11-arm`、`test-msi.ps1`；
`installer.wxs` 含 `Scope="perUser"`、`MajorUpgrade`、`MediaTemplate`。

- [ ] **Step 2: 接入 `make lint`**

在 `check-audit-regressions.py` 之后加入：

```make
@python3 scripts/gates/check-msi-pipeline.py
```

- [ ] **Step 3: 运行门禁**

Run: `make lint`
Expected: 全部通过，无 MSI 链路漏接。

---

### Task 6: 文档、版本与标签发布

**Files:**
- Modify: `README.md`
- Modify: `docs/guides/install-and-deploy.md`
- Modify: `packaging/windows/package.ps1`
- Modify: `scripts/README.md`
- Modify: `VERSION`
- Create: `scripts/build/sync-version.py`
- Modify: `Makefile`

- [ ] **Step 1: 更新文档**

README 发布物表增加 MSI；安装指南增加 MSI 下载、静默安装/卸载、WiX 构建；
随包快速开始文本提到 MSI；脚本清单增加 `install-wix.ps1`、`test-msi.ps1`。

- [ ] **Step 2: 升版本**

`VERSION` 改为 `0.0.1.11`，然后执行 `make sync-version`，同步 `winres`、manifest、Inno、
前端版本文件并重建 `.syso`。

- [ ] **Step 3: 本地验证**

Run: `make sync-version && make lint && python3 scripts/gates/check-version-ssot.py`
Expected: 通过。

- [ ] **Step 4: 提交并推送**

提交全部改动到 `main`，确认 CI 全绿。

- [ ] **Step 5: 打标签发布**

```bash
git tag v0.0.1.11
git push origin v0.0.1.11
```

标签 CI 通过后创建 GitHub Release，确认包含 2 个 MSI、2 个 setup.exe、2 个桌面 zip、1 个 DMG，
并且 `checksums.txt` 覆盖全部 MSI。

## 验收

- `make lint` 通过。
- Windows CI 的 amd64 与 arm64 MSI 都完成安装/卸载。
- `v0.0.1.11` Release 资产齐全，checksums 能校验 MSI。

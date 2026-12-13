# install.ps1 —— 按当前用户安装（不需要管理员），把网关装进 %LOCALAPPDATA%\Programs\codefree2api。
#
# 为什么用 PowerShell 而不是 Inno Setup / NSIS：本机没有这两个工具链，写了 .iss/.nsi 也编译
# 不出来、更没法验证，只能算"看起来有安装包"。这个脚本只用 PowerShell + COM + 注册表，
# 能在这台机器上真跑真验（scripts/check-installer.py 会装一次、查一遍、再卸干净）。
#
# 做的事情（每步都可回滚，卸载脚本逐项撤销）：
#   1) 复制 exe 与说明/配置示例/自启开关脚本到安装目录；
#   2) 在开始菜单建快捷方式（指向安装目录里的 exe，图标取 exe 内的 .rsrc）；
#   3) 写 HKCU 的"应用和功能"卸载项（DisplayName/版本/卸载命令/大小）；
#   4) 可选 -Autostart：调用程序自身的 -apply-autostart on（逻辑只有一份）。
#
# 用法：
#   powershell -ExecutionPolicy Bypass -File install.ps1
#   powershell -ExecutionPolicy Bypass -File install.ps1 -Autostart
#   powershell -ExecutionPolicy Bypass -File install.ps1 -InstallDir D:\tools\codefree2api
#
# 参数：
#   -SourceDir    解压目录（默认本脚本所在目录）
#   -InstallDir   安装目录（默认 %LOCALAPPDATA%\Programs\codefree2api）
#   -ShortcutDir  开始菜单目录（默认 %APPDATA%\Microsoft\Windows\Start Menu\Programs）
#   -RegistryKey  卸载项注册表路径（测试时指向临时键，避免污染真实"应用和功能"）
#   -Version      写入卸载项的版本号（默认问 exe 的 -version）
#   -Autostart    安装完顺手打开开机自启
#   -Quiet        少打印
[CmdletBinding()]
param(
    [string]$SourceDir = "",
    [string]$InstallDir = "",
    [string]$ShortcutDir = "",
    [string]$RegistryKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\codefree2api",
    [string]$Version = "",
    [switch]$Autostart,
    [switch]$Quiet
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

$ExeName = "codefree2api-server.exe"
$DisplayName = "CodeFree2API 网关"

function Say([string]$Message) {
    if (-not $Quiet) { Write-Host $Message }
}

if (-not $SourceDir) { $SourceDir = $PSScriptRoot }
$SourceDir = [System.IO.Path]::GetFullPath($SourceDir)
$sourceExe = Join-Path $SourceDir $ExeName
if (-not (Test-Path -LiteralPath $sourceExe)) {
    throw "找不到 $ExeName（期望在 $SourceDir）。请把 install.ps1 放在解压目录里与 exe 同级。"
}

if (-not $InstallDir) { $InstallDir = Join-Path $env:LOCALAPPDATA "Programs\codefree2api" }
$InstallDir = [System.IO.Path]::GetFullPath($InstallDir)
if (-not $ShortcutDir) { $ShortcutDir = Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs" }
$ShortcutDir = [System.IO.Path]::GetFullPath($ShortcutDir)

Say "==> 安装到 $InstallDir"
New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
New-Item -ItemType Directory -Path $ShortcutDir -Force | Out-Null

# 复制清单：缺失的条目不算错（命令行版压缩包里没有自启脚本与配置文件示例）。
$payload = @(
    $ExeName,
    "快速开始.txt",
    "README.md",
    "config.yaml.example",
    "install-autostart.cmd",
    "uninstall-autostart.cmd",
    "install.ps1",
    "uninstall.ps1",
    "VERSION.txt"
)
$copied = 0
foreach ($name in $payload) {
    $from = Join-Path $SourceDir $name
    if (-not (Test-Path -LiteralPath $from)) { continue }
    if ([System.IO.Path]::GetFullPath($from) -eq [System.IO.Path]::GetFullPath((Join-Path $InstallDir $name))) { continue }
    Copy-Item -LiteralPath $from -Destination (Join-Path $InstallDir $name) -Force
    $copied++
}
Say "    已复制 $copied 个文件"

$installedExe = Join-Path $InstallDir $ExeName

# 版本号来源，按可靠性从高到低：
#   1) -Version 参数；
#   2) 解压目录里的 VERSION.txt —— 桌面版 exe 是 GUI 子系统（-H windowsgui），stdout 没挂到
#      控制台，`& exe -version` 什么也拿不到，所以打包脚本会写这个文件；
#   3) 问 exe 自己（命令行版能用）；
#   4) 兜底 "dev"。
if (-not $Version) {
    $versionFile = Join-Path $InstallDir "VERSION.txt"
    if (-not (Test-Path -LiteralPath $versionFile)) { $versionFile = Join-Path $SourceDir "VERSION.txt" }
    if (Test-Path -LiteralPath $versionFile) {
        $Version = ([System.IO.File]::ReadAllText($versionFile)).Trim()
    }
}
if (-not $Version) {
    try {
        $line = (& $installedExe -version 2>$null) -join " "
        $parts = $line.Trim() -split "\s+"
        if ($parts.Count -ge 2) { $Version = $parts[1] }
    }
    catch { $Version = "" }
    if (-not $Version) { $Version = "dev" }
}
Say "    版本 $Version"

# 开始菜单快捷方式（COM，不依赖 WebView/第三方模块）。
$shortcutPath = Join-Path $ShortcutDir "$DisplayName.lnk"
$shell = New-Object -ComObject WScript.Shell
$shortcut = $shell.CreateShortcut($shortcutPath)
$shortcut.TargetPath = $installedExe
$shortcut.WorkingDirectory = $InstallDir
$shortcut.IconLocation = "$installedExe,0"
$shortcut.Description = "$DisplayName（托盘）"
$shortcut.Save()
Say "    快捷方式 $shortcutPath"

# "应用和功能"里的卸载项（HKCU，不需要管理员）。
if (-not (Test-Path -LiteralPath $RegistryKey)) { New-Item -Path $RegistryKey -Force | Out-Null }
$sizeKb = [int](((Get-ChildItem -LiteralPath $InstallDir -File | Measure-Object -Property Length -Sum).Sum) / 1KB)
$uninstallString = "powershell.exe -NoProfile -ExecutionPolicy Bypass -File `"$InstallDir\uninstall.ps1`""
$quietUninstallString = "$uninstallString -Quiet"
$props = @{
    DisplayName          = $DisplayName
    DisplayVersion       = $Version
    Publisher            = "codefree2api"
    InstallLocation      = $InstallDir
    DisplayIcon          = "$installedExe,0"
    UninstallString      = $uninstallString
    QuietUninstallString = $quietUninstallString
    EstimatedSize        = $sizeKb
}
foreach ($key in $props.Keys) {
    $type = if ($props[$key] -is [int]) { "DWord" } else { "String" }
    New-ItemProperty -Path $RegistryKey -Name $key -Value $props[$key] -PropertyType $type -Force | Out-Null
}
# 这两项让"应用和功能"不显示"修改/修复"按钮（我们没有对应的界面）。
New-ItemProperty -Path $RegistryKey -Name NoModify -Value 1 -PropertyType DWord -Force | Out-Null
New-ItemProperty -Path $RegistryKey -Name NoRepair -Value 1 -PropertyType DWord -Force | Out-Null
Say "    已登记卸载项 $RegistryKey"

if ($Autostart) {
    Say "==> 打开开机自启"
    & $installedExe -apply-autostart on
    if ($LASTEXITCODE -ne 0) {
        Write-Warning "开机自启设置失败（退出码 $LASTEXITCODE）；可以稍后从托盘菜单里再勾一次。"
    }
}

Say ""
Say "安装完成。"
Say "  启动：开始菜单搜索「$DisplayName」，或直接运行 $installedExe"
Say "  卸载：设置 → 应用 → 已安装的应用 → $DisplayName，或运行 $InstallDir\uninstall.ps1"
Say "  数据：授权/留档/日志在 %APPDATA%\codefree2api（卸载默认保留，加 -PurgeData 才删）"

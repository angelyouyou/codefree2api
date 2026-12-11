# uninstall.ps1 —— 撤销 install.ps1 做的四件事，并尽量把进程停下来。
#
# 设计取向：**默认不动数据**。授权文件、留档库、日志都在 %APPDATA%\codefree2api，卸载
# 一个程序不该顺手删掉用户的对话留档；要连数据一起清必须显式 -PurgeData。
#
# 用法：
#   powershell -ExecutionPolicy Bypass -File uninstall.ps1
#   powershell -ExecutionPolicy Bypass -File uninstall.ps1 -PurgeData
#
# 参数：
#   -InstallDir   安装目录（默认本脚本所在目录，因为卸载脚本就装在安装目录里）
#   -ShortcutDir  开始菜单目录
#   -RegistryKey  卸载项注册表路径（与安装时一致）
#   -PurgeData    连数据目录一起删（默认保留）
#   -Quiet        少打印
[CmdletBinding()]
param(
    [string]$InstallDir = "",
    [string]$ShortcutDir = "",
    [string]$RegistryKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\codefree2api",
    [switch]$PurgeData,
    [switch]$Quiet
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

$ExeName = "codefree2api-server.exe"
$DisplayName = "CodeFree2API 网关"

function Say([string]$Message) {
    if (-not $Quiet) { Write-Host $Message }
}

if (-not $InstallDir) { $InstallDir = $PSScriptRoot }
$InstallDir = [System.IO.Path]::GetFullPath($InstallDir)
if (-not $ShortcutDir) { $ShortcutDir = Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs" }
$ShortcutDir = [System.IO.Path]::GetFullPath($ShortcutDir)
$installedExe = Join-Path $InstallDir $ExeName

# 1) 停掉正在运行的实例：只停"路径等于安装目录里那个 exe"的进程，
#    避免把用户放在别处的另一份实例（或同名的其他程序）一起杀掉。
$running = @()
try {
    $running = @(Get-Process -Name "codefree2api-server" -ErrorAction SilentlyContinue | Where-Object {
        try { $_.Path -eq $installedExe } catch { $false }
    })
}
catch { $running = @() }
foreach ($proc in $running) {
    Say "==> 结束进程 PID $($proc.Id)"
    try { Stop-Process -Id $proc.Id -Force -ErrorAction Stop }
    catch { if (-not $Quiet) { Write-Warning "结束 PID $($proc.Id) 失败：$($_.Exception.Message)" } }
}
if ($running.Count -gt 0) { Start-Sleep -Milliseconds 500 }

# 2) 先关自启（用程序自己的机制，别留下调度任务或启动文件夹里的 .cmd）。
if (Test-Path -LiteralPath $installedExe) {
    try {
        & $installedExe -apply-autostart off 2>$null | Out-Null
    }
    catch { if (-not $Quiet) { Write-Warning "关闭开机自启失败：$($_.Exception.Message)" } }
}

# 3) 删快捷方式。
$shortcutPath = Join-Path $ShortcutDir "$DisplayName.lnk"
if (Test-Path -LiteralPath $shortcutPath) {
    Remove-Item -LiteralPath $shortcutPath -Force
    Say "==> 已删除快捷方式"
}

# 4) 删"应用和功能"里的卸载项。
if (Test-Path -LiteralPath $RegistryKey) {
    Remove-Item -Path $RegistryKey -Recurse -Force
    Say "==> 已删除卸载项"
}

# 5) 删安装目录。进程刚退出时可能还有句柄没释放，重试几次而不是直接失败。
if (Test-Path -LiteralPath $InstallDir) {
    $removed = $false
    for ($i = 0; $i -lt 10; $i++) {
        try {
            Remove-Item -LiteralPath $InstallDir -Recurse -Force -ErrorAction Stop
            $removed = $true
            break
        }
        catch {
            Start-Sleep -Milliseconds 300
        }
    }
    if (-not $removed) {
        throw "无法删除 $InstallDir（可能仍被占用）。请手动删除，或重启后再试。"
    }
    Say "==> 已删除安装目录"
}

# 6) 数据目录：默认保留。
$dataDir = Join-Path $env:APPDATA "codefree2api"
if ($PurgeData -and (Test-Path -LiteralPath $dataDir)) {
    Remove-Item -LiteralPath $dataDir -Recurse -Force
    Say "==> 已删除数据目录 $dataDir"
}
else {
    Say "数据目录保留在 $dataDir（含授权/留档/日志；要一起删请加 -PurgeData）"
}

Say ""
Say "卸载完成。"

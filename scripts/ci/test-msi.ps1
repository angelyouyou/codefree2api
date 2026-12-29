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

$Root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$ProductMeta = Get-Content (Join-Path $Root "packaging\product.json") -Raw -Encoding UTF8 | ConvertFrom-Json
$BinaryName = "$($ProductMeta.binary_name).exe"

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
    if ($found.Count -ne 1) {
        Fail "期望 1 个 $Arch MSI，实际 $($found.Count) 个（$Dir）"
    }
    $MsiPath = $found[0].FullName
}
if (-not (Test-Path $MsiPath)) {
    Fail "MSI 不存在：$MsiPath"
}
if (-not (Get-Command msiexec.exe -ErrorAction SilentlyContinue)) {
    Fail "找不到 msiexec.exe"
}

$installDir = Join-Path (Join-Path $env:LOCALAPPDATA "Programs") $ProductMeta.install_dir_name
$installLog = Join-Path $env:RUNNER_TEMP "msi-install-$Arch.log"
$uninstallLog = Join-Path $env:RUNNER_TEMP "msi-uninstall-$Arch.log"
if (Test-Path $installDir) {
    Fail "安装目录已存在，runner 不干净：$installDir"
}

Write-Host "安装 $Arch MSI：$MsiPath"
$p = Start-Process msiexec.exe -ArgumentList "/i `"$MsiPath`" /qn /norestart /L*v `"$installLog`"" -Wait -PassThru
if ($p.ExitCode -notin @(0, 3010)) {
    Fail "MSI 安装失败（退出码 $($p.ExitCode)）" @($installLog)
}

$required = @($BinaryName, "快速开始.txt", "使用说明.txt", "更新说明.txt", "config.yaml.example", "VERSION.txt")
foreach ($name in $required) {
    $path = Join-Path $installDir $name
    if (-not (Test-Path $path)) {
        Fail "安装后缺少 $name" @($installLog)
    }
}
if ($Version) {
    $got = (Get-Content (Join-Path $installDir "VERSION.txt") -Raw -Encoding UTF8).Trim()
    if ($got -ne $Version) {
        Fail "VERSION.txt 期望 $Version，实际 $got" @($installLog)
    }
}

$exe = Join-Path $installDir $BinaryName
$bytes = [System.IO.File]::ReadAllBytes($exe)
if ($bytes.Length -lt 0x40 -or $bytes[0] -ne 0x4D -or $bytes[1] -ne 0x5A) {
    Fail "安装后的 exe 不是有效 PE 文件" @($installLog)
}
$pe = [BitConverter]::ToInt32($bytes, 0x3C)
$machine = [BitConverter]::ToUInt16($bytes, $pe + 4)
$want = if ($Arch -eq "arm64") { 0xAA64 } else { 0x8664 }
if ($machine -ne $want) {
    Fail ("PE 架构不符：期望 0x{0:X4}，实际 0x{1:X4}" -f $want, $machine) @($installLog)
}

$startMenu = Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs\$($ProductMeta.start_menu_name).lnk"
if (-not (Test-Path $startMenu)) {
    Fail "开始菜单快捷方式不存在：$startMenu" @($installLog)
}

Write-Host "卸载 $Arch MSI"
$p = Start-Process msiexec.exe -ArgumentList "/x `"$MsiPath`" /qn /norestart /L*v `"$uninstallLog`"" -Wait -PassThru
if ($p.ExitCode -notin @(0, 3010)) {
    Fail "MSI 卸载失败（退出码 $($p.ExitCode)）" @($uninstallLog)
}
Start-Sleep -Seconds 2
if (Test-Path $exe) {
    Fail "卸载后主程序仍存在：$exe" @($uninstallLog)
}
if (Test-Path $installDir) {
    Fail "卸载后安装目录仍存在：$installDir" @($uninstallLog)
}

Write-Host "MSI $Arch 安装/卸载验证通过：$MsiPath" -ForegroundColor Green

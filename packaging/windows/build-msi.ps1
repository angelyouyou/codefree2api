# build-msi.ps1 -- 使用 WiX Toolset (wix.exe) 构建 Windows 原生 .msi 安装包。
[CmdletBinding()]
param(
    [string]$Version = "",
    [ValidateSet("amd64", "arm64")]
    [string]$Arch = "amd64",
    [string]$OutDir = "dist/release",
    [string]$SourceDir = "",
    [string]$WixExe = "",
    [string]$SignCertPath = "",
    [string]$SignCertPassword = "",
    [string]$SignCertThumbprint = "",
    [string]$SignTimestampUrl = "",
    [string]$SignToolPath = ""
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

. (Join-Path $PSScriptRoot "sign.ps1")

function Write-Step([string]$Message) {
    Write-Host "==> $Message" -ForegroundColor Cyan
}

function Resolve-MsiVersion([string]$Ver) {
    if ($Ver -match '^v?(\d+)\.(\d+)\.(\d+)') {
        return "$($Matches[1]).$($Matches[2]).$($Matches[3])"
    }
    if ($Ver -match '(\d+)') {
        return "0.0.$($Matches[1])"
    }
    return "0.0.0"
}

function Find-WixExe([string]$Hint) {
    if ($Hint -and (Test-Path $Hint)) { return $Hint }
    $cmd = Get-Command wix -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    foreach ($base in @($env:ProgramFiles, ${env:ProgramFiles(x86)}, $env:LOCALAPPDATA)) {
        if (-not $base) { continue }
        $found = Get-ChildItem -Path $base -Filter "wix.exe" -Recurse -Depth 3 -ErrorAction SilentlyContinue |
            Select-Object -First 1
        if ($found) { return $found.FullName }
    }
    throw "找不到 wix.exe（WiX Toolset v6）。请先安装 WiX Toolset CLI。"
}

$Root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
if (-not $Version) {
    $Version = (Get-Content (Join-Path $Root "VERSION") -Raw -Encoding UTF8).Trim()
}
$OutPath = if ([System.IO.Path]::IsPathRooted($OutDir)) { $OutDir } else { Join-Path $Root $OutDir }
if (-not $SourceDir) {
    $SourceDir = Join-Path $Root "dist\staging\win-package-$Arch"
}
$WxsPath = Join-Path $Root "packaging\windows\installer.wxs"
$IconPath = Join-Path $Root "packaging\icons\app.ico"
$ProductMeta = Get-Content (Join-Path $Root "packaging\product.json") -Raw -Encoding UTF8 | ConvertFrom-Json
$BinaryName = "$($ProductMeta.binary_name).exe"
$MsiName = "$($ProductMeta.artifact_prefix)_${Version}_windows_${Arch}_desktop.msi"
$MsiPath = Join-Path $OutPath $MsiName

if (-not (Test-Path $SourceDir)) {
    throw "源码目录不存在：$SourceDir（先运行 packaging/windows/package.ps1 -Version $Version -Arch $Arch）"
}
$required = @($BinaryName, "快速开始.txt", "使用说明.txt", "更新说明.txt", "config.yaml.example", "VERSION.txt")
$missing = @($required | Where-Object { -not (Test-Path (Join-Path $SourceDir $_)) })
if ($missing.Count -gt 0) {
    throw "源码目录缺少：$($missing -join ', ')（$SourceDir）"
}

$wix = Find-WixExe $WixExe
$msiVersion = Resolve-MsiVersion $Version
$wixArch = if ($Arch -eq "arm64") { "arm64" } else { "x64" }

New-Item -ItemType Directory -Path $OutPath -Force | Out-Null
if (Test-Path $MsiPath) { Remove-Item $MsiPath -Force }

Write-Step "编译 MSI 安装包（WiX $wixArch，MsiVersion=$msiVersion）"
& $wix build $WxsPath `
    -ext WixToolset.UI.wixext `
    -ext WixToolset.Util.wixext `
    -culture zh-CN `
    -arch $wixArch `
    -d "MsiVersion=$msiVersion" `
    -d "SourceDir=$SourceDir" `
    -d "IconPath=$IconPath" `
    -o $MsiPath

if ($LASTEXITCODE -ne 0) {
    throw "wix build 失败（退出码 $LASTEXITCODE）"
}
if (-not (Test-Path $MsiPath)) {
    throw "wix build 返回成功但产物不存在：$MsiPath"
}

if (Invoke-CodeSign -FilePath $MsiPath -CertPath $SignCertPath -CertPassword $SignCertPassword `
        -CertThumbprint $SignCertThumbprint -TimestampUrl $SignTimestampUrl -SignToolPath $SignToolPath) {
    Write-Step "MSI 代码签名完成"
}

$sha = (Get-FileHash -Path $MsiPath -Algorithm SHA256).Hash.ToLowerInvariant()
$size = (Get-Item $MsiPath).Length
"$sha  $MsiName" | Set-Content -Path "$MsiPath.sha256" -Encoding ASCII

Write-Host ""
Write-Host ("{0,-56} {1,12}  {2}" -f "产物", "字节", "SHA256")
Write-Host ("{0,-56} {1,12}  {2}" -f $MsiName, $size, ($sha.Substring(0, 16) + "…"))
Write-Step "完成：$MsiPath"

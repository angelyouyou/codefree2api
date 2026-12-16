# build-installer.ps1 —— 用 Inno Setup 7.1 把已打好的桌面版装成 setup.exe。
#
# 为什么单独一个脚本、而不是塞进 package.ps1：
#   1) zip 与安装包是两种交付物，各有各的失败原因；合在一起后，zip 成功、installer 失败
#      时很难看出到底哪个产物没出来。
#   2) ISCC 只在装了 Inno Setup 7.1 的 Windows 上存在。把"找不到编译器"的报错放在这里，
#      绿色版 zip 的构建不受影响（开发机 macOS/Linux 也能继续打 zip）。
#
# 它做的事（每一步都回读，不信任"命令没报错"）：
#   1) 找 ISCC.exe（版本由 installer.iss 的 `#if Ver` 在编译期断言 7.1+；ISCC.exe 的
#      FileVersion 资源官方没填，读出是 0.0.0.0，不能作为判据）；
#   2) 确认源码目录里确有安装包要带的文件；
#   3) 调 ISCC 编译 packaging/windows/installer.iss（版本/架构/源目录/输出目录全部由 /D 传入）；
#   4) 回读 setup.exe：存在、MZ 头、文件版本信息里有产品名、算 sha256 写 .sha256。
#
# 用法：
#   powershell -ExecutionPolicy Bypass -File packaging/windows/build-installer.ps1 -Version <version>
#   powershell -ExecutionPolicy Bypass -File packaging/windows/build-installer.ps1 -Version <version> `
#       -InnoSetupDir "C:\Program Files\Inno Setup 7"
#
# 编译产物：dist/release/codefree2api-<ver>-windows-<arch>-desktop-setup.exe
[CmdletBinding()]
param(
    [string]$Version = "",
    [ValidateSet("amd64", "arm64")]
    [string]$Arch = "amd64",
    [string]$OutDir = "dist/release",
    [string]$SourceDir = "",
    [string]$InnoSetupDir = "",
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

# 仓库根：本脚本位于 packaging/windows/ 下，向上两级。
$Root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
if (-not $Version) {
    $Version = (Get-Content (Join-Path $Root "VERSION") -Raw -Encoding UTF8).Trim()
}
$OutPath = if ([System.IO.Path]::IsPathRooted($OutDir)) { $OutDir } else { Join-Path $Root $OutDir }
if (-not $SourceDir) {
    $SourceDir = Join-Path $Root "dist\staging\win-package-$Arch"
}
$IssPath = Join-Path $Root "packaging\windows\installer.iss"
$ProductMeta = Get-Content (Join-Path $Root "packaging\product.json") -Raw -Encoding UTF8 | ConvertFrom-Json
$BinaryName = "$($ProductMeta.binary_name).exe"
$SetupName = "$($ProductMeta.artifact_prefix)_${Version}_windows_${Arch}_desktop_setup.exe"
$SetupPath = Join-Path $OutPath $SetupName

# 1) 找 ISCC：参数 > 环境变量 > 三个默认安装位置 > PATH。
function Find-ISCC([string]$Hint) {
    $candidates = New-Object System.Collections.Generic.List[string]
    if ($Hint) { $candidates.Add((Join-Path $Hint "ISCC.exe")) }
    $envHint = [Environment]::GetEnvironmentVariable("INNO_SETUP_DIR")
    if ($envHint) { $candidates.Add((Join-Path $envHint "ISCC.exe")) }
    foreach ($base in @($env:ProgramFiles, [Environment]::GetEnvironmentVariable("ProgramFiles(x86)"), $env:LOCALAPPDATA)) {
        if ($base) { $candidates.Add((Join-Path $base "Inno Setup 7\ISCC.exe")) }
        if ($base) { $candidates.Add((Join-Path $base "Programs\Inno Setup 7\ISCC.exe")) }
    }
    $cmd = Get-Command iscc -ErrorAction SilentlyContinue
    if ($cmd) { $candidates.Add($cmd.Source) }
    foreach ($candidate in $candidates) {
        if (Test-Path $candidate) { return $candidate }
    }
    # 退出码 3 = 环境不具备（没装 Inno Setup），调用方（scripts/ci.py）记"跳过"而不是失败；
    # 但 CI 的打包作业会先装好 7.1.1，所以这条路径上不会走到这里。
    Write-Host ("找不到 ISCC.exe（Inno Setup 7.1.1）。请先安装：https://jrsoftware.org/isdl.php" +
        "，或用 -InnoSetupDir 指定安装目录（例如 `"C:\Program Files\Inno Setup 7`"）。") -ForegroundColor Yellow
    exit 3
}

$iscc = Find-ISCC $InnoSetupDir
# ISCC.exe 的 FileVersion 资源官方没填（实测 7.1.1 读出来是 0.0.0.0），版本只能交给
# installer.iss 里的 `#if Ver < EncodeVer(7, 1, 0)` 在编译期断言；这里只把它打出来留痕。
$isccVersion = (Get-Item $iscc).VersionInfo.FileVersion
Write-Host "ISCC：$iscc（FileVersion=$isccVersion，以 installer.iss 的 #if Ver 为准）"

# 2) 源码目录：package.ps1 的暂存目录。少一个文件就说明打包链路没跑对，别让 ISCC 报一句
#    "无法读取文件"了事。
if (-not (Test-Path $SourceDir)) {
    throw "源码目录不存在：$SourceDir（先运行 packaging/windows/package.ps1 -Version $Version -Arch $Arch）"
}
$required = @($BinaryName, "快速开始.txt", "config.yaml.example", "VERSION.txt")
$missing = @($required | Where-Object { -not (Test-Path (Join-Path $SourceDir $_)) })
if ($missing.Count -gt 0) {
    throw "源码目录缺少：$($missing -join ', ')（$SourceDir）"
}
Write-Step "源码目录：$SourceDir"

# 3) 编译。/Qp 打印进度但不弹交互；参数用数组传，避免路径带空格时被拆开。
New-Item -ItemType Directory -Path $OutPath -Force | Out-Null
if (Test-Path $SetupPath) { Remove-Item $SetupPath -Force }
Write-Step "编译安装包（Inno Setup 7.1+，版本由 #if Ver 断言）"
$isccArgs = @(
    "/Qp",
    "/DAppVersion=$Version",
    "/DArch=$Arch",
    "/DSourceDir=$SourceDir",
    "/DOutputDir=$OutPath"
)
$signCfg = Resolve-SignConfig -CertPath $SignCertPath -CertPassword $SignCertPassword `
    -CertThumbprint $SignCertThumbprint -TimestampUrl $SignTimestampUrl -SignToolPath $SignToolPath
$innoSignCmd = Get-InnoSignToolCommand -Config $signCfg
if ($innoSignCmd) {
    Write-Step "启用 Inno Setup 代码签名（signtool.exe + SignedUninstaller）"
    $isccArgs += "/DSignTool=1"
    $isccArgs += "/Ssigntool=$innoSignCmd"
}
$isccArgs += $IssPath
& $iscc @isccArgs
if ($LASTEXITCODE -ne 0) {
    throw "ISCC 编译失败（退出码 $LASTEXITCODE）；脚本：$IssPath"
}

# 4) 回读：编译成功也可能没产出（ISCC 曾在"输出目录不可写"时只打印警告就退出 0）。
if (-not (Test-Path $SetupPath)) {
    throw "ISCC 报告成功，但产物不存在：$SetupPath"
}
if ($signCfg.Enabled -and -not $innoSignCmd) {
    Write-Step "使用 PowerShell Set-AuthenticodeSignature 签名安装包"
    Invoke-CodeSign -FilePath $SetupPath -CertPath $SignCertPath -CertPassword $SignCertPassword `
        -CertThumbprint $SignCertThumbprint -TimestampUrl $SignTimestampUrl -SignToolPath $SignToolPath | Out-Null
}
$bytes = [System.IO.File]::ReadAllBytes($SetupPath)
if ($bytes.Length -lt 0x40 -or $bytes[0] -ne 0x4D -or $bytes[1] -ne 0x5A) {
    throw "安装包不是有效的 PE 文件（缺 MZ 头）：$SetupPath"
}
$info = (Get-Item $SetupPath).VersionInfo
# Inno Setup 把 VersionInfo 字符串写入定长缓冲区并以空格补齐，FileVersionInfo 读出的
# ProductName 尾部会带几十个空格；比较前两侧都必须 Trim，否则严格相等永远不成立。
$actualProductName = "$($info.ProductName)".Trim()
$expectedProductName = "$($ProductMeta.display_name)".Trim()
if ($actualProductName -ne $expectedProductName) {
    throw "安装包版本信息里的产品名与 product.json 不一致（期望 '$expectedProductName'，实际 '$actualProductName'）：$SetupPath"
}
$sha = (Get-FileHash -Path $SetupPath -Algorithm SHA256).Hash.ToLowerInvariant()
$size = (Get-Item $SetupPath).Length
"$sha  $SetupName" | Set-Content -Path "$SetupPath.sha256" -Encoding ASCII

Write-Host ""
Write-Host ("{0,-56} {1,12}  {2}" -f "产物", "字节", "SHA256")
$shortSha = $sha.Substring(0, 16) + "…"
Write-Host ("{0,-56} {1,12}  {2}" -f $SetupName, $size, $shortSha)
Write-Step "完成：$SetupPath"

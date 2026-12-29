# 打包 Windows 两种架构的桌面 zip、Inno 安装包与 MSI，并执行安装/冒烟校验。
param(
    [Parameter(Mandatory = $true)]
    [string]$Version
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$ProductMeta = Get-Content (Join-Path $Root "packaging\product.json") -Raw -Encoding UTF8 | ConvertFrom-Json

& (Join-Path $PSScriptRoot "install-inno.ps1")
& (Join-Path $PSScriptRoot "install-wix.ps1")

foreach ($arch in @("amd64", "arm64")) {
    Write-Host "==> 打包 Windows $arch 桌面制品" -ForegroundColor Cyan
    & (Join-Path $Root "packaging\windows\package.ps1") -Version $Version -Arch $arch -OutDir dist/release
    & (Join-Path $Root "packaging\windows\build-installer.ps1") -Version $Version -Arch $arch -OutDir dist/release -InnoSetupDir "$env:RUNNER_TEMP\InnoSetup7"
    & (Join-Path $Root "packaging\windows\build-msi.ps1") -Version $Version -Arch $arch -OutDir dist/release
}

# 端到端静默安装只能在本机架构上跑：x64 runner 无法安装 arm64 安装包
# （ArchitecturesAllowed 会拒绝，静默安装退出码 1）。另一个架构的安装包仍会构建并随发布上传，
# 由对应架构的安装验证任务覆盖；本机架构失败必须让当前步骤失败，不能被 PowerShell 吞掉。
$hostArch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
foreach ($arch in @("amd64", "arm64")) {
    $setup = Join-Path $Root "dist/release/$($ProductMeta.artifact_prefix)_${Version}_windows_${arch}_desktop_setup.exe"
    if ($arch -ne $hostArch) {
        Write-Host "==> 跳过 Windows $arch 安装包端到端：当前主机架构为 $hostArch" -ForegroundColor Yellow
        continue
    }
    python scripts/gates/check-inno-installer.py --exe $setup --version $Version
    if ($LASTEXITCODE -ne 0) {
        throw "Windows $arch 安装包端到端校验失败（退出码 $LASTEXITCODE）"
    }
}
python scripts/gates/check-package-smoke.py
if ($LASTEXITCODE -ne 0) {
    throw "Windows 桌面包冒烟校验失败（退出码 $LASTEXITCODE）"
}

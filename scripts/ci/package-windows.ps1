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

foreach ($arch in @("amd64", "arm64")) {
    $setup = Join-Path $Root "dist/release/$($ProductMeta.artifact_prefix)_${Version}_windows_${arch}_desktop_setup.exe"
    python scripts/gates/check-inno-installer.py --exe $setup --version $Version
}
python scripts/gates/check-package-smoke.py

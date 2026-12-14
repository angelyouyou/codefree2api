# 打包 Windows 桌面 zip 与 Inno 安装包，并执行端到端静默安装/卸载与冒烟校验。
param(
    [Parameter(Mandatory = $true)]
    [string]$Version
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)

& (Join-Path $Root "packaging\windows\package.ps1") -Version $Version -OutDir dist/release
& (Join-Path $PSScriptRoot "install-inno.ps1")
& (Join-Path $Root "packaging\windows\build-installer.ps1") -Version $Version -OutDir dist/release -InnoSetupDir "$env:RUNNER_TEMP\InnoSetup7"
python scripts/gates/check-inno-installer.py --version $Version
python scripts/gates/check-package-smoke.py

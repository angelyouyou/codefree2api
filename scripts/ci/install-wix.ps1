# 安装 WiX 6.0.2 并注册 MSI 所需扩展。
# 选 v6 而不是 v7：v7 需要在 CI 接受 OSMF EULA，v6 已支持当前 v4 schema。
$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

$version = "6.0.2"
$temp = if ($env:RUNNER_TEMP) { $env:RUNNER_TEMP } else { $env:TEMP }
$toolDir = Join-Path $temp "wix-$version"
$wixExe = Join-Path $toolDir "wix.exe"

if (-not (Test-Path $wixExe)) {
    New-Item -ItemType Directory -Path $toolDir -Force | Out-Null
    & dotnet tool install --tool-path $toolDir wix --version $version
    if ($LASTEXITCODE -ne 0) {
        throw "WiX $version 安装失败（退出码 $LASTEXITCODE）"
    }
}

$env:PATH = "$toolDir;$env:PATH"
Write-Host "WiX：$(& $wixExe --version)"
foreach ($ext in @("WixToolset.UI.wixext", "WixToolset.Util.wixext")) {
    & $wixExe extension add -g "$ext/$version"
    if ($LASTEXITCODE -ne 0) {
        throw "WiX 扩展安装失败：$ext（退出码 $LASTEXITCODE）"
    }
}
Write-Host "WiX 已就位：$wixExe"

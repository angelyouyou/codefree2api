# 安装 Inno Setup 7.1.1 到 RUNNER_TEMP，并校验官方安装包 SHA-256。
$ErrorActionPreference = "Stop"
$version = "7.1.1"
$sha = "8a5a6711c3766a6e5fb74f280ba0e3551e719ce94538d901fdbd1f8f9920b3f0"
$url = "https://github.com/jrsoftware/issrc/releases/download/is-7_1_1/innosetup-$version-x64.exe"
$exe = Join-Path $env:RUNNER_TEMP "innosetup-$version-x64.exe"

Invoke-WebRequest -Uri $url -OutFile $exe -UseBasicParsing
$actual = (Get-FileHash -Path $exe -Algorithm SHA256).Hash.ToLowerInvariant()
if ($actual -ne $sha) {
    throw "Inno Setup 安装器摘要不符：期望 $sha，实际 $actual"
}

$dir = Join-Path $env:RUNNER_TEMP "InnoSetup7"
Start-Process -FilePath $exe -ArgumentList "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/SP-", "/NOICONS", "/DIR=$dir" -Wait
$iscc = Join-Path $dir "ISCC.exe"
if (-not (Test-Path $iscc)) {
    throw "安装后找不到 $iscc"
}

$ver = (Get-Item $iscc).VersionInfo.FileVersion
Write-Host "ISCC 已就位：$iscc（FileVersion=$ver；版本以编译期 #if Ver 为准）"

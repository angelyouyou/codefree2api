# 本机热启动（Windows）：编译到 dist 并前台运行，自动打开控制台
param([string]$Listen = "")
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$ProductMeta = Get-Content (Join-Path $root "packaging\product.json") -Raw -Encoding UTF8 | ConvertFrom-Json
$BinaryName = "$($ProductMeta.binary_name).exe"
if (-not $Listen) { $Listen = "127.0.0.1:$($ProductMeta.default_port)" }
$out = Join-Path $root "dist\bin\windows-amd64"
New-Item -ItemType Directory -Force -Path $out | Out-Null
Push-Location (Join-Path $root "src")
try {
    go build -trimpath -ldflags "-s -w" -o (Join-Path $out $BinaryName) .\cmd\server
} finally { Pop-Location }
$exe = Join-Path $out $BinaryName
Start-Job -ScriptBlock { Start-Sleep -Seconds 2; Start-Process "http://$using:Listen/console" } | Out-Null
& $exe --listen-addr $Listen

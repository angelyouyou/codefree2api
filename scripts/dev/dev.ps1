# 本机热启动（Windows）：编译到 dist 并前台运行，自动打开控制台
param([string]$Listen = "127.0.0.1:7864")
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$out = Join-Path $root "dist\windows-amd64"
New-Item -ItemType Directory -Force -Path $out | Out-Null
Push-Location (Join-Path $root "src")
try {
    go build -trimpath -ldflags "-s -w" -o (Join-Path $out "codefree2api-server.exe") .\cmd\server
} finally { Pop-Location }
$exe = Join-Path $out "codefree2api-server.exe"
Start-Job -ScriptBlock { Start-Sleep -Seconds 2; Start-Process "http://$using:Listen/console" } | Out-Null
& $exe --listen-addr $Listen

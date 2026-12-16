# install-autostart.ps1 —— 在 Windows 上开启/关闭/查询开机自启。
#
# 实际逻辑在程序里（-apply-autostart / -print-autostart status）：计划任务能建就建，
# 被系统拒绝时自动退到当前用户"启动"文件夹的脚本。本脚本只是给运维一个统一入口，
# 不再重复一遍判断，避免与托盘菜单行为不一致。
#
# 用法：
#   powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\install-autostart.ps1 -Status
#   powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\install-autostart.ps1
#   powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\install-autostart.ps1 -Disable
[CmdletBinding()]
param(
    [string]$Exe = "",
    [switch]$Disable,
    [switch]$Status
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$ProductMeta = Get-Content (Join-Path $Root "packaging\product.json") -Raw -Encoding UTF8 | ConvertFrom-Json
$BinaryName = "$($ProductMeta.binary_name).exe"

if (-not $Exe) {
    # 默认认为脚本与 exe 同目录（发布包解压后的形态），其次找 PATH。
    $candidate = Join-Path $PSScriptRoot $BinaryName
    if (Test-Path $candidate) {
        $Exe = $candidate
    }
    else {
        $cmd = Get-Command $BinaryName -ErrorAction SilentlyContinue
        if (-not $cmd) {
            throw "找不到 $BinaryName：请用 -Exe 指定路径。"
        }
        $Exe = $cmd.Source
    }
}

if (-not (Test-Path $Exe)) {
    throw "可执行文件不存在：$Exe"
}

if ($Status) {
    & $Exe -print-autostart status
    exit $LASTEXITCODE
}

if ($Disable) {
    & $Exe -apply-autostart off
}
else {
    & $Exe -apply-autostart on
}
exit $LASTEXITCODE

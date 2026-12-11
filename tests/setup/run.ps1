# setup.ps1 功能测试：隔离 HOME + mock 网关 + 断言。
#
# 与 tests/setup/run.sh 一一对应（同一批分组 A~F），验证 PowerShell 版安装器在
# 真实 Windows 上的行为：写哪些文件、写什么内容、重复执行是否幂等、动作 9 能否
# 逐字节回滚、错误分支是否给中文提示。
#
# 用法：
#   powershell.exe -NoProfile -ExecutionPolicy Bypass -File tests/setup/run.ps1
#   ... -File tests/setup/run.ps1 -Keep        # 保留临时目录
#   $env:PYTHON = 'C:\path\python.exe'         # python3 不在 PATH 时指定
#
# 退出码 0 = 全部断言通过；1 = 有失败。

param(
    [switch]$Keep
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$script = Join-Path $root "docs\assets\baseline\setup.ps1"
$mock = Join-Path $PSScriptRoot "mock_gateway.py"
$python = if ($env:PYTHON) { $env:PYTHON } else { "python" }

$script:passed = 0
$script:failed = 0

function Ok([string]$Message) {
    $script:passed++
    Write-Host "  ok    $Message" -ForegroundColor Green
}

function Bad([string]$Message) {
    $script:failed++
    Write-Host "  FAIL  $Message" -ForegroundColor Red
}

function Section([string]$Title) {
    Write-Host ""
    Write-Host "== $Title" -ForegroundColor Cyan
}

function Expect-True([bool]$Condition, [string]$Message) {
    if ($Condition) { Ok $Message } else { Bad $Message }
}

function Expect-Equal($Actual, $Expected, [string]$Message) {
    if ("$Actual" -ceq "$Expected") {
        Ok $Message
    } else {
        Bad "$Message（期望 [$Expected]，实际 [$Actual]）"
    }
}

function Expect-File([string]$Path, [string]$Message) {
    Expect-True (Test-Path -LiteralPath $Path) "$Message：$([IO.Path]::GetFileName($Path)) 存在"
}

function Expect-Absent([string]$Path, [string]$Message) {
    Expect-True (-not (Test-Path -LiteralPath $Path)) "$Message：$([IO.Path]::GetFileName($Path)) 不存在"
}

function Expect-Contains([string]$Path, [string]$Needle, [string]$Message) {
    if (-not (Test-Path -LiteralPath $Path)) { Bad "$Message（文件不存在）"; return }
    $text = [IO.File]::ReadAllText($Path)
    if ($text.Contains($Needle)) { Ok $Message } else { Bad "$Message（未找到 [$Needle]）" }
}

function Expect-NotContains([string]$Path, [string]$Needle, [string]$Message) {
    if (-not (Test-Path -LiteralPath $Path)) { Bad "$Message（文件不存在）"; return }
    $text = [IO.File]::ReadAllText($Path)
    if (-not $text.Contains($Needle)) { Ok $Message } else { Bad "$Message（不该出现 [$Needle]）" }
}

function Expect-Count([string]$Path, [string]$Pattern, [int]$Expected, [string]$Message) {
    if (-not (Test-Path -LiteralPath $Path)) { Bad "$Message（文件不存在）"; return }
    $count = @(Select-String -LiteralPath $Path -Pattern $Pattern -AllMatches).Count
    Expect-Equal $count $Expected $Message
}

function Expect-LineCount([string]$Path, [int]$Expected, [string]$Message) {
    if (-not (Test-Path -LiteralPath $Path)) { Bad "$Message（文件不存在）"; return }
    $count = @(Get-Content -LiteralPath $Path | Where-Object { $_ -ne "" }).Count
    Expect-Equal $count $Expected $Message
}

$work = Join-Path ([IO.Path]::GetTempPath()) ("cf2api-ps1-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $work -Force | Out-Null

$gateway = $null
$portFile = Join-Path $work "gateway.port"

function Start-Gateway([string]$ApiKey = "") {
    if (Test-Path -LiteralPath $portFile) { Remove-Item -LiteralPath $portFile -Force }
    $arguments = @($mock, "--port-file", $portFile)
    if ($ApiKey) { $arguments += @("--auth-required", "--api-key", $ApiKey) }
    $script:gateway = Start-Process -FilePath $python -ArgumentList $arguments -PassThru
    for ($i = 0; $i -lt 200 -and -not (Test-Path -LiteralPath $portFile); $i++) { Start-Sleep -Milliseconds 50 }
    if (-not (Test-Path -LiteralPath $portFile)) { throw "mock 网关未能启动" }
    return "http://127.0.0.1:" + ((Get-Content -LiteralPath $portFile -Raw).Trim())
}

function Stop-Gateway {
    if ($script:gateway -and -not $script:gateway.HasExited) {
        Stop-Process -Id $script:gateway.Id -Force -ErrorAction SilentlyContinue
    }
    $script:gateway = $null
}

# 每组用例一个全新的 HOME：安装器会写 ~/.codex、~/.codefree2api、~/.local/bin、~/.omo，
# 不隔离就会改掉开发机真实配置。
function New-Home([string]$Name) {
    # 注意：$home 是 PowerShell 的只读自动变量（用户主目录），不能用作局部变量名。
    $userHome = Join-Path $work $Name
    New-Item -ItemType Directory -Path $userHome -Force | Out-Null
    return $userHome
}

function Reset-Environment {
    foreach ($name in @(
        "CODEFREE2API_ACTION", "CODEFREE2API_URL", "CODEFREE2API_API_KEY", "GATEWAY_API_KEY",
        "CODEFREE2API_MODEL", "CODEFREE2API_STATE_DIR", "CODEFREE2API_PLACEHOLDER_KEY",
        "CODEFREE2API_PROFILE", "CODEX_HOME", "OMO_HOME", "OPENAI_API_KEY", "CLAUDE_BIN", "HOME", "USERPROFILE"
    )) {
        [Environment]::SetEnvironmentVariable($name, $null, "Process")
    }
}

# 以子进程执行安装器：父进程环境与退出码都干净，-Action 参数也一并传给脚本。
function Invoke-Setup([string]$UserHome, [hashtable]$Env, [string]$Action = "4") {
    $map = @{
        USERPROFILE = $UserHome
        HOME = $UserHome
        CODEFREE2API_STATE_DIR = (Join-Path $UserHome ".codefree2api")
        CODEFREE2API_PROFILE = (Join-Path $UserHome "profile.ps1")
        CODEFREE2API_ACTION = $Action
    }
    foreach ($key in $Env.Keys) { $map[$key] = $Env[$key] }

    $saved = @{}
    foreach ($key in $map.Keys) { $saved[$key] = [Environment]::GetEnvironmentVariable($key, "Process") }
    $output = ""
    $code = 0
    try {
        foreach ($key in $map.Keys) {
            if ($null -eq $map[$key]) {
                [Environment]::SetEnvironmentVariable($key, $null, "Process")
            } else {
                [Environment]::SetEnvironmentVariable($key, [string]$map[$key], "Process")
            }
        }
        # 用 Start-Process 重定向而不是 `2>&1`：脚本的失败信息走 stderr，
        # 在 $ErrorActionPreference="Stop" 下会被当成 NativeCommandError 直接中断。
        $outFile = Join-Path $work ("stdout-" + [guid]::NewGuid().ToString("N") + ".log")
        $errFile = Join-Path $work ("stderr-" + [guid]::NewGuid().ToString("N") + ".log")
        $process = Start-Process -FilePath "powershell.exe" `
            -ArgumentList @("-NoProfile", "-ExecutionPolicy", "Bypass", "-File", $script, "-Action", $Action) `
            -Wait -PassThru -NoNewWindow -RedirectStandardOutput $outFile -RedirectStandardError $errFile
        $output = [IO.File]::ReadAllText($outFile) + [IO.File]::ReadAllText($errFile)
        Remove-Item -LiteralPath $outFile, $errFile -Force -ErrorAction SilentlyContinue
        $code = $process.ExitCode
    } finally {
        foreach ($key in $saved.Keys) {
            [Environment]::SetEnvironmentVariable($key, $saved[$key], "Process")
        }
    }
    return [pscustomobject]@{ Output = $output; Code = $code }
}

try {
    $origin = Start-Gateway
    Write-Host "mock 网关：$origin"
    Write-Host "临时目录：$work"

    Section "A 全新安装（ACTION=4）"
    $homeA = New-Home "a"
    $result = Invoke-Setup $homeA @{ CODEFREE2API_URL = $origin; CODEFREE2API_MODEL = "GLM-5.3-TokenPlan" }
    Expect-Equal $result.Code 0 "A1 退出码 0"
    $configPath = Join-Path $homeA ".codex\config.toml"
    $catalogPath = Join-Path $homeA ".codex\codefree2api-models.json"
    $envPath = Join-Path $homeA ".codefree2api\claude-code.env.ps1"
    $launcherPath = Join-Path $homeA ".local\bin\claude-codefree.ps1"
    $cmdPath = Join-Path $homeA ".local\bin\claude-codefree.cmd"
    $omoPath = Join-Path $homeA ".omo\agent\models.json"
    $profilePath = Join-Path $homeA "profile.ps1"
    Expect-File $configPath "A2 Codex 配置"
    Expect-Contains $configPath "model = `"GLM-5.3-TokenPlan`"" "A3 选中模型写入 model"
    Expect-Contains $configPath "model_provider = `"codefree2api`"" "A4 provider 指向 codefree2api"
    Expect-Contains $configPath "$origin/v1" "A5 base_url 指向网关"
    Expect-Contains $configPath "wire_api = `"responses`"" "A6 wire_api=responses"
    Expect-Contains $configPath "experimental_bearer_token = `"not-required`"" "A7 无鉴权时占位 token"
    Expect-Count $configPath '\[model_providers\.codefree2api\]' 1 "A8 provider 段只写一次"
    Expect-File $catalogPath "A9 模型目录"
    $catalog = Get-Content -LiteralPath $catalogPath -Raw | ConvertFrom-Json
    Expect-Equal $catalog.models.Count 2 "A10 目录含 2 个模型"
    Expect-Equal $catalog.models[0].slug "GLM-5.3-TokenPlan" "A11 选中模型排第一"
    Expect-Equal $catalog.models[0].priority 1 "A12 priority 从 1 开始"
    Expect-Equal $catalog.models[1].priority 2 "A13 priority 递增"
    Expect-Equal $catalog.models[0].context_window 131072 "A14 上下文窗口取上游值"
    Expect-Equal (@($catalog.models[0].input_modalities) -contains "image") $true "A15 支持图像的模型带 image"
    Expect-Equal (@($catalog.models[1].input_modalities) -contains "image") $false "A16 不支持图像的模型不带 image"
    Expect-Contains $envPath "ANTHROPIC_BASE_URL = '$origin'" "A17 Claude env 指向网关"
    Expect-Contains $envPath "ANTHROPIC_MODEL = 'GLM-5.3-TokenPlan'" "A18 Claude 主模型"
    Expect-Contains $envPath "DISABLE_TELEMETRY = '1'" "A19 关闭遥测"
    Expect-Contains $envPath "CLAUDE_CODE_MAX_CONTEXT_TOKENS = '131072'" "A20 上下文上限透传"
    Expect-File $launcherPath "A21 Claude 启动器"
    Expect-Contains $launcherPath "CLAUDE_BIN" "A22 启动器支持 CLAUDE_BIN 覆盖"
    Expect-File $cmdPath "A23 cmd 包装器"
    Expect-File $omoPath "A24 OmO 模型配置"
    $omo = Get-Content -LiteralPath $omoPath -Raw | ConvertFrom-Json
    Expect-Equal $omo.providers.openai.baseUrl "$origin/v1" "A25 OmO baseUrl"
    Expect-Equal $omo.providers.openai.api "openai-completions" "A26 OmO api 协议"
    Expect-Equal @($omo.providers.openai.whitelist).Count 2 "A27 OmO 白名单含 2 个模型"
    Expect-Equal @($omo.providers.openai.models).Count 2 "A28 OmO 模型条目 2 条"
    Expect-Contains $profilePath "codefree2api-omo" "A29 profile 写入占位 key"
    Expect-Contains $profilePath "OPENAI_API_KEY" "A30 占位 key 变量名正确"
    $pointer = Join-Path $homeA ".codefree2api\active-manifest.txt"
    Expect-File $pointer "A31 备份清单指针"
    $manifestPath = (Get-Content -LiteralPath $pointer -Raw).Trim()
    Expect-File $manifestPath "A32 清单文件存在"
    Expect-LineCount $manifestPath 6 "A33 清单 6 条（codex 2 + claude 3 + omo 1）"
    Expect-Count $manifestPath 'absent' 6 "A34 全新安装全部记 absent"
    Expect-Equal $result.Output.Contains("Codex 已配置") $true "A35 输出中文提示"

    Section "B 重复执行幂等"
    $before = [IO.File]::ReadAllText($manifestPath)
    $pointerBefore = [IO.File]::ReadAllText($pointer)
    $result = Invoke-Setup $homeA @{ CODEFREE2API_URL = $origin; CODEFREE2API_MODEL = "GLM-5.3-TokenPlan" }
    Expect-Equal $result.Code 0 "B1 退出码 0"
    Expect-Count $profilePath "codefree2api-omo: placeholder" 1 "B2 profile 占位 key 不重复"
    Expect-Count $configPath '\[model_providers\.codefree2api\]' 1 "B3 provider 段不重复"
    Expect-LineCount $manifestPath 6 "B4 清单不新增行"
    Expect-Equal ([IO.File]::ReadAllText($pointer)).Trim() $pointerBefore.Trim() "B5 清单指针不换目标"
    $catalog = Get-Content -LiteralPath $catalogPath -Raw | ConvertFrom-Json
    Expect-Equal $catalog.models.Count 2 "B6 目录不重复累积"

    Section "C ACTION=1 → 9 备份与恢复"
    $homeC = New-Home "c"
    New-Item -ItemType Directory -Path (Join-Path $homeC ".codex") -Force | Out-Null
    $seedConfig = @"
# 用户自己的配置，安装器必须保留
model = "gpt-4o"
approval_policy = "on-request"

[profiles.work]
model = "gpt-5-codex"
"@
    $configC = Join-Path $homeC ".codex\config.toml"
    [IO.File]::WriteAllText($configC, $seedConfig + "`n", (New-Object Text.UTF8Encoding($false)))
    $seedBytes = [IO.File]::ReadAllBytes($configC)
    $seedHash = (Get-FileHash -LiteralPath $configC -Algorithm SHA256).Hash

    $result = Invoke-Setup $homeC @{ CODEFREE2API_URL = $origin; CODEFREE2API_MODEL = "GLM-5.3-TokenPlan" } "1"
    Expect-Equal $result.Code 0 "C1 ACTION=1 退出码 0"
    Expect-Contains $configC "[profiles.work]" "C2 用户自定义表被保留"
    Expect-Contains $configC "approval_policy" "C3 用户根键被保留"
    Expect-NotContains $configC 'model = "gpt-4o"' "C4 旧 model 被替换"
    Expect-Contains $configC 'model = "GLM-5.3-TokenPlan"' "C5 新 model 写入"
    $manifestC = (Get-Content -LiteralPath (Join-Path $homeC ".codefree2api\active-manifest.txt") -Raw).Trim()
    Expect-Count $manifestC "existed" 1 "C6 既有文件记为 existed"
    $backup = ((Get-Content -LiteralPath $manifestC | Where-Object { $_ -match "existed" }) -split "`t")[2]
    Expect-File $backup "C7 备份副本存在"
    Expect-Equal (Get-FileHash -LiteralPath $backup -Algorithm SHA256).Hash $seedHash "C8 备份与原始逐字节一致"
    Expect-Absent (Join-Path $homeC ".omo\agent\models.json") "C9 ACTION=1 不写 OmO"

    $result = Invoke-Setup $homeC @{ CODEFREE2API_URL = $origin } "9"
    Expect-Equal $result.Code 0 "C10 ACTION=9 退出码 0"
    Expect-Equal (Get-FileHash -LiteralPath $configC -Algorithm SHA256).Hash $seedHash "C11 恢复后逐字节一致"
    Expect-Absent (Join-Path $homeC ".codex\codefree2api-models.json") "C12 安装新增的文件被删除"
    Expect-Absent (Join-Path $homeC ".codefree2api\active-manifest.txt") "C13 指针被清除"
    Expect-File $manifestC "C14 清单本体保留（便于排障）"

    Section "D 错误分支"
    $homeD = New-Home "d"
    $result = Invoke-Setup $homeD @{ CODEFREE2API_URL = $origin; CODEFREE2API_MODEL = "no-such-model" }
    Expect-True ($result.Code -ne 0) "D1 未知模型退出码非 0"
    Expect-True ($result.Output.Contains("模型不在网关目录中")) "D2 未知模型给中文提示"
    Expect-Absent (Join-Path $homeD ".codex\config.toml") "D3 失败不落半成品配置"

    $result = Invoke-Setup $homeD @{ CODEFREE2API_URL = "http://127.0.0.1:1"; CODEFREE2API_MODEL = "GLM-5.3-TokenPlan" }
    Expect-True ($result.Code -ne 0) "D4 网关不可达退出码非 0"
    Expect-True ($result.Output.Contains("无法连接网关")) "D5 网关不可达给中文提示"

    $result = Invoke-Setup $homeD @{ CODEFREE2API_URL = $origin } "7"
    Expect-True ($result.Code -ne 0) "D6 无效动作退出码非 0"
    Expect-True ($result.Output.Contains("无效操作")) "D7 无效动作给中文提示"

    $result = Invoke-Setup $homeD @{ CODEFREE2API_URL = $origin } "0"
    Expect-Equal $result.Code 0 "D8 ACTION=0 退出码 0"
    Expect-Absent (Join-Path $homeD ".codex\config.toml") "D9 ACTION=0 不写任何文件"

    Section "E ACTION=5 信息展示"
    $homeE = New-Home "e"
    $result = Invoke-Setup $homeE @{ CODEFREE2API_URL = $origin } "5"
    Expect-Equal $result.Code 0 "E1 退出码 0"
    Expect-True ($result.Output.Contains("网关：$origin")) "E2 打印网关地址"
    Expect-True ($result.Output.Contains("鉴权：未启用")) "E3 打印鉴权状态"
    Expect-True ($result.Output.Contains("GLM-5.3-TokenPlan")) "E4 打印模型列表"
    Expect-Absent (Join-Path $homeE ".codex\config.toml") "E5 只读动作不写配置文件"

    Section "F 网关启用鉴权"
    Stop-Gateway
    $origin = Start-Gateway "secret-key"
    $homeF = New-Home "f"
    $result = Invoke-Setup $homeF @{ CODEFREE2API_URL = $origin; CODEFREE2API_MODEL = "GLM-5.3-TokenPlan" }
    Expect-True ($result.Code -ne 0) "F1 未给 key 时退出码非 0"
    Expect-True ($result.Output.Contains("CODEFREE2API_API_KEY") -or $result.Output.Contains("鉴权")) "F2 提示如何提供 key"

    $result = Invoke-Setup $homeF @{ CODEFREE2API_URL = $origin; CODEFREE2API_MODEL = "GLM-5.3-TokenPlan"; CODEFREE2API_API_KEY = "secret-key" }
    Expect-Equal $result.Code 0 "F3 正确 key 退出码 0"
    Expect-Contains (Join-Path $homeF ".codex\config.toml") 'experimental_bearer_token = "secret-key"' "F4 key 写入 Codex 配置"
    Expect-Contains (Join-Path $homeF ".codefree2api\claude-code.env.ps1") "ANTHROPIC_AUTH_TOKEN = 'secret-key'" "F5 key 写入 Claude env"

    $result = Invoke-Setup $homeF @{ CODEFREE2API_URL = $origin; CODEFREE2API_MODEL = "GLM-5.3-TokenPlan"; CODEFREE2API_API_KEY = "wrong-key" }
    Expect-True ($result.Code -ne 0) "F6 错误 key 退出码非 0"
    Expect-True ($result.Output.Contains("/v1/models 请求失败") -or $result.Output.Contains("401")) "F7 错误 key 提示请求失败"

    Section "G 临时目录清理与脚本自检"
    $leftover = @(Get-ChildItem -Path ([IO.Path]::GetTempPath()) -Directory -Filter "codefree2api-setup-*" -ErrorAction SilentlyContinue)
    Expect-Equal $leftover.Count 0 "G1 安装器不残留临时目录"
    $bytes = [IO.File]::ReadAllBytes($script)
    Expect-Equal ($bytes[0] -eq 0xEF -and $bytes[1] -eq 0xBB -and $bytes[2] -eq 0xBF) $true "G2 脚本带 UTF-8 BOM（否则 PS 5.1 按 ANSI 解码）"
    $text = [IO.File]::ReadAllText($script)
    Expect-True ($text.Contains('[string]$Action')) "G3 支持 -Action 参数"
    $errors = $null
    $tokens = $null
    [void][System.Management.Automation.Language.Parser]::ParseFile($script, [ref]$tokens, [ref]$errors)
    Expect-Equal $errors.Count 0 "G4 脚本可被 PS 5.1 解析"
} finally {
    Stop-Gateway
    if ($Keep) {
        Write-Host "保留临时目录：$work"
    } else {
        Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
    }
}

Write-Host ""
Write-Host "通过 $script:passed 项，失败 $script:failed 项"
if ($script:failed -gt 0) { exit 1 }
exit 0

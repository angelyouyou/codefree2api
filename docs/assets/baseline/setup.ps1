param(
    [string]$Action = ""
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

# 参数优先于环境变量：`setup.ps1 -Action 5` 与 `CODEFREE2API_ACTION=5` 等价，
# 前者给"下载后直接执行"的场景用，后者给管道执行（irm ... | iex）用。
if ($Action) { $env:CODEFREE2API_ACTION = $Action }

$defaultOrigin = 'http://127.0.0.1:7864'
$origin = if ($env:CODEFREE2API_URL) { $env:CODEFREE2API_URL } else { $defaultOrigin }
$origin = $origin.TrimEnd("/")
try {
    $originUri = [Uri]$origin
    if ($originUri.Scheme -in @("http", "https") -and $originUri.Host -ieq "localhost") {
        $builder = New-Object UriBuilder($originUri)
        $builder.Host = "127.0.0.1"
        $origin = $builder.Uri.AbsoluteUri.TrimEnd("/")
    }
} catch {
    # The requests below will provide a focused error for malformed URLs.
}
$apiKey = if ($env:CODEFREE2API_API_KEY) { $env:CODEFREE2API_API_KEY } elseif ($env:GATEWAY_API_KEY) { $env:GATEWAY_API_KEY } else { "" }
$stateDir = if ($env:CODEFREE2API_STATE_DIR) { $env:CODEFREE2API_STATE_DIR } else { Join-Path $HOME ".codefree2api" }
$claudeEnvFile = Join-Path $stateDir "claude-code.env.ps1"
$claudeLauncher = Join-Path $HOME ".local\bin\claude-codefree.ps1"
$claudeCmdLauncher = Join-Path $HOME ".local\bin\claude-codefree.cmd"
$omoDir = if ($env:OMO_HOME) { $env:OMO_HOME } else { Join-Path $HOME ".omo" }
$omoAgentDir = Join-Path $omoDir "agent"
$omoModelsJson = Join-Path $omoAgentDir "models.json"
$omoPlaceholderKey = if ($env:CODEFREE2API_PLACEHOLDER_KEY) { $env:CODEFREE2API_PLACEHOLDER_KEY } else { "codefree2api-local-no-auth" }
$tmpDir = Join-Path ([IO.Path]::GetTempPath()) ("codefree2api-setup-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmpDir -Force | Out-Null

function Test-Interactive {
    # 只看"有没有交互终端"：CI / 管道执行时 stdin 被重定向，不能弹 Read-Host。
    if ([Console]::IsInputRedirected) { return $false }
    return [Environment]::UserInteractive
}

function Write-Say([string]$Message) {
    Write-Host $Message
}

function Throw-Error([string]$Message) {
    throw "错误：$Message"
}

function Get-PropertyValue($Object, [string]$Name, $Default = $null) {
    # 上游字段是"可选"的：开了 Set-StrictMode 后直接写 $model.context_window，
    # 字段缺失会抛 PropertyNotFoundStrict 把整个安装中断。所有可选字段一律走这里。
    if ($null -eq $Object) { return $Default }
    $property = $Object.PSObject.Properties[$Name]
    if ($null -eq $property -or $null -eq $property.Value) { return $Default }
    return $property.Value
}

function Set-PrivateFile([string]$Path) {
    if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) {
        return
    }
    try {
        $acl = New-Object System.Security.AccessControl.FileSecurity
        $identity = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
        $rule = New-Object System.Security.AccessControl.FileSystemAccessRule(
            $identity,
            [System.Security.AccessControl.FileSystemRights]"FullControl",
            [System.Security.AccessControl.AccessControlType]"Allow"
        )
        $acl.SetAccessRuleProtection($true, $false)
        $acl.AddAccessRule($rule) | Out-Null
        Set-Acl -LiteralPath $Path -AclObject $acl
    } catch {
        Write-Warning "无法收紧 $Path 的 ACL，请手动确认当前用户之外的访问权限。"
    }
}

function Write-AtomicText([string]$Path, [string]$Content) {
    $directory = Split-Path -Parent $Path
    if (-not (Test-Path -LiteralPath $directory)) {
        New-Item -ItemType Directory -Path $directory -Force | Out-Null
    }
    $temporary = Join-Path $directory ("." + [IO.Path]::GetFileName($Path) + "." + [guid]::NewGuid().ToString("N") + ".tmp")
    try {
        [IO.File]::WriteAllText($temporary, $Content, (New-Object Text.UTF8Encoding($false)))
        Move-Item -LiteralPath $temporary -Destination $Path -Force
        Set-PrivateFile $Path
    } finally {
        if (Test-Path -LiteralPath $temporary) {
            Remove-Item -LiteralPath $temporary -Force
        }
    }
}

function Read-TextFile([string]$Path) {
    # 一律按 UTF-8 读：Codex/OmO 的配置都是无 BOM 的 UTF-8，PS 5.1 的
    # Get-Content 默认按 ANSI 解码，中文会变乱码，甚至把换行吞掉导致按行匹配失效。
    if (-not (Test-Path -LiteralPath $Path)) { return "" }
    return [IO.File]::ReadAllText($Path)
}

function Append-Text([string]$Path, [string]$Text) {
    # PS 5.1 的 Add-Content -Encoding UTF8 会写 BOM；追加到已有文件会在中间插入 BOM。
    $directory = Split-Path -Parent $Path
    if (-not (Test-Path -LiteralPath $directory)) {
        New-Item -ItemType Directory -Path $directory -Force | Out-Null
    }
    [IO.File]::AppendAllText($Path, $Text, (New-Object Text.UTF8Encoding($false)))
}

function Get-ManifestPath {
    $pointer = Join-Path $stateDir "active-manifest.txt"
    if (-not (Test-Path -LiteralPath $pointer)) {
        return $null
    }
    $path = (Read-TextFile $pointer).Trim()
    if ($path -and (Test-Path -LiteralPath $path)) {
        return $path
    }
    return $null
}

function Initialize-Manifest {
    New-Item -ItemType Directory -Path (Join-Path $stateDir "backups") -Force | Out-Null
    $current = Get-ManifestPath
    if ($current) {
        return $current
    }
    $stamp = Get-Date -Format "yyyyMMdd-HHmmss"
    $path = Join-Path $stateDir ("backups\install-" + $stamp + "-" + $PID + ".tsv")
    [IO.File]::WriteAllText($path, "", (New-Object Text.UTF8Encoding($false)))
    Set-PrivateFile $path
    Write-AtomicText (Join-Path $stateDir "active-manifest.txt") $path
    return $path
}

function Register-Original([string]$Target) {
    $manifest = Initialize-Manifest
    $escaped = [regex]::Escape($Target)
    if ((Read-TextFile $manifest) -split "`r?`n" | Where-Object { $_ -match "^$escaped`t" }) {
        return
    }
    if (Test-Path -LiteralPath $Target) {
        $backup = Join-Path $stateDir ("backups\" + (Get-Date -Format "yyyyMMdd-HHmmss") + "-" + [guid]::NewGuid().ToString("N") + ".bak")
        Copy-Item -LiteralPath $Target -Destination $backup -Force
        Set-PrivateFile $backup
        Append-Text $manifest ("{0}`texisted`t{1}`n" -f $Target, $backup)
    } else {
        Append-Text $manifest ("{0}`tabsent`t-`n" -f $Target)
    }
}

function Test-AuthRequired($Health) {
    if ($null -eq $Health) { return $true }
    $property = $Health.PSObject.Properties["gateway_auth_required"]
    return $null -ne $property -and [bool]$property.Value
}

function Get-ErrorRecordMessage($ErrorRecord) {
    if ($null -eq $ErrorRecord) { return "请求失败" }
    $exceptionProperty = $ErrorRecord.PSObject.Properties["Exception"]
    if ($null -eq $exceptionProperty -or $null -eq $exceptionProperty.Value) {
        return "请求失败"
    }
    $messageProperty = $exceptionProperty.Value.PSObject.Properties["Message"]
    if ($null -eq $messageProperty -or -not $messageProperty.Value) {
        return "请求失败"
    }
    return [string]$messageProperty.Value
}

function Get-HealthFromError($ErrorRecord) {
    if ($null -eq $ErrorRecord) { return $null }
    $exceptionProperty = $ErrorRecord.PSObject.Properties["Exception"]
    $exception = if ($null -ne $exceptionProperty) { $exceptionProperty.Value } else { $null }

    $response = $null
    if ($null -ne $exception) {
        $responseProperty = $exception.PSObject.Properties["Response"]
        if ($null -ne $responseProperty) {
            $response = $responseProperty.Value
        }
    }

    $statusCode = 0
    if ($null -ne $response) {
        $statusProperty = $response.PSObject.Properties["StatusCode"]
        if ($null -ne $statusProperty) {
            try { $statusCode = [int]$statusProperty.Value } catch { $statusCode = 0 }
        }
    }

    $body = $null
    $detailsProperty = $ErrorRecord.PSObject.Properties["ErrorDetails"]
    if ($null -ne $detailsProperty -and $null -ne $detailsProperty.Value) {
        $messageProperty = $detailsProperty.Value.PSObject.Properties["Message"]
        if ($null -ne $messageProperty -and $messageProperty.Value) {
            $body = [string]$messageProperty.Value
        }
    }

    if (-not $body -and $null -ne $response) {
        try {
            $contentProperty = $response.PSObject.Properties["Content"]
            if ($null -ne $contentProperty -and $response.Content -is [System.Net.Http.HttpContent]) {
                $body = $response.Content.ReadAsStringAsync().GetAwaiter().GetResult()
            } else {
                $streamMethod = $response.PSObject.Methods["GetResponseStream"]
                if ($null -ne $streamMethod) {
                    $stream = $streamMethod.Invoke()
                    if ($null -ne $stream) {
                        $reader = New-Object IO.StreamReader($stream)
                        try { $body = $reader.ReadToEnd() } finally { $reader.Dispose() }
                    }
                }
            }
        } catch {
            $body = $null
        }
    }

    if (-not $body) { return $null }
    try {
        $payload = $body | ConvertFrom-Json -ErrorAction Stop
    } catch {
        return $null
    }
    if ($null -eq $payload) { return $null }

    $databaseProperty = $payload.PSObject.Properties["database"]
    $statusProperty = $payload.PSObject.Properties["status"]
    if ($statusCode -eq 503 -or $null -ne $databaseProperty -or $null -ne $statusProperty) {
        return $payload
    }
    return $null
}

function Load-Gateway {
    $health = $null
    try {
        $health = Invoke-RestMethod -Uri "$origin/healthz" -Method Get -TimeoutSec 20
    } catch {
        $health = Get-HealthFromError $_
        if ($null -eq $health) {
            Throw-Error "无法连接网关 $origin：$(Get-ErrorRecordMessage $_)"
        }
    }
    $script:authRequired = Test-AuthRequired $health
    if ($script:authRequired -and -not $apiKey) {
        if (Test-Interactive) {
            $secure = Read-Host "请输入网关 API key" -AsSecureString
            $bstr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
            try {
                $script:apiKey = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($bstr)
            } finally {
                [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($bstr)
            }
        } else {
            Throw-Error "网关启用了鉴权。请设置 CODEFREE2API_API_KEY 或 GATEWAY_API_KEY。"
        }
    }
    if (-not $script:apiKey) {
        $script:apiKey = "not-required"
    }
    $headers = @{ Authorization = "Bearer $script:apiKey" }
    try {
        $script:modelsResponse = Invoke-RestMethod -Uri "$origin/v1/models" -Method Get -Headers $headers -TimeoutSec 30
    } catch {
        Throw-Error "/v1/models 请求失败，请检查网关授权和 API key：$($_.Exception.Message)"
    }
    $script:modelIDs = @($script:modelsResponse.data | ForEach-Object { [string](Get-PropertyValue $_ "id" "") } | Where-Object { $_ })
    if ($script:modelIDs.Count -eq 0) {
        Throw-Error "网关没有返回可用模型。"
    }
}

function Select-Model {
    if ($env:CODEFREE2API_MODEL) {
        if ($script:modelIDs -notcontains $env:CODEFREE2API_MODEL) {
            Throw-Error "模型不在网关目录中：$($env:CODEFREE2API_MODEL)"
        }
        return $env:CODEFREE2API_MODEL
    }
    if (Test-Interactive) {
        Write-Host "可用模型："
        for ($i = 0; $i -lt $script:modelIDs.Count; $i++) {
            Write-Host ("  {0}) {1}" -f ($i + 1), $script:modelIDs[$i])
        }
        $raw = Read-Host "选择主模型编号 [1]"
        if (-not $raw) { $raw = "1" }
        $index = 0
        if (-not [int]::TryParse($raw, [ref]$index) -or $index -lt 1 -or $index -gt $script:modelIDs.Count) {
            Throw-Error "模型编号无效。"
        }
        return $script:modelIDs[$index - 1]
    }
    return $script:modelIDs[0]
}

function Write-ModelsCatalog([string]$Path, [string]$Selected) {
    $entries = @()
    $position = 0
    $seenSlugs = @{}
    foreach ($model in @($script:modelsResponse.data)) {
        $modelID = [string](Get-PropertyValue $model "id" "")
        if (-not $modelID -or $seenSlugs.ContainsKey($modelID.ToLowerInvariant())) {
            continue
        }
        $seenSlugs[$modelID.ToLowerInvariant()] = $true
        $position++
        $capabilities = Get-PropertyValue $model "capabilities"
        $image = [bool](Get-PropertyValue $capabilities "image" $false)
        $tools = [bool](Get-PropertyValue $capabilities "tools" $false)
        $declaredContext = Get-PropertyValue $model "context_window"
        $declaredMaxOutput = Get-PropertyValue $model "max_output_tokens"
        $ownedBy = [string](Get-PropertyValue $model "owned_by" "")
        $context = if ($declaredContext) { [int]$declaredContext } else { 128000 }
        $maxOutput = if ($declaredMaxOutput) { [int]$declaredMaxOutput } else { [Math]::Min($context, 8192) }
        $entries += [ordered]@{
            slug = $modelID
            display_name = $modelID
            description = "$ownedBy model available through CodeFree2API."
            context_window = $context
            max_context_window = $context
            input_modalities = @("text") + $(if ($image) { @("image") } else { @() })
            supports_image_detail_original = $image
            default_reasoning_level = "medium"
            supported_reasoning_levels = @(
                [ordered]@{ effort = "low"; description = "Fast responses with lighter reasoning" },
                [ordered]@{ effort = "medium"; description = "Balanced reasoning depth" },
                [ordered]@{ effort = "high"; description = "Greater reasoning depth for complex problems" }
            )
            shell_type = "shell_command"
            supports_parallel_tool_calls = $tools
            supported_in_api = $true
            visibility = "list"
            minimal_client_version = "0.144.0"
            priority = $position
            availability_nux = $null
            upgrade = $null
            support_verbosity = $false
            default_verbosity = $null
            apply_patch_tool_type = $null
            experimental_supported_tools = @()
            model_messages = [ordered]@{
                instructions_template = "You are a coding agent. Work directly in the user's workspace, verify your changes, and report concrete results."
            }
            truncation_policy = [ordered]@{ mode = "tokens"; limit = [Math]::Min($maxOutput, 10000) }
            include_skills_usage_instructions = $false
            include_plugin_usage_instructions = $false
            include_apps_usage_instructions = $false
            supports_reasoning_summary_parameter = $false
            default_reasoning_summary = "none"
            reasoning_summary_format = "experimental"
            supports_search_tool = $false
            web_search_tool_type = "text"
            default_service_tier = $null
            service_tiers = @()
            additional_speed_tiers = @()
            auto_compact_token_limit = $null
            comp_hash = "3000"
            prefer_websockets = $false
            tool_mode = $null
            multi_agent_version = "v2"
            use_responses_lite = $false
            auto_review_model_override = $null
            effective_context_window_percent = 95
        }
    }
    $entries = @($entries | Sort-Object @{ Expression = { $_.slug -ne $Selected } }, @{ Expression = { $_.priority } })
    for ($i = 0; $i -lt $entries.Count; $i++) {
        $entries[$i].priority = $i + 1
    }
    $json = [ordered]@{ models = $entries } | ConvertTo-Json -Depth 12
    Write-AtomicText $Path ($json + "`n")
}

function ConvertTo-TomlString([string]$Value) {
    return (ConvertTo-Json -InputObject $Value -Compress)
}

function ConvertTo-TomlPath([string]$Value) {
    if ($Value.Contains("'")) {
        return (ConvertTo-TomlString $Value)
    }
    return "'" + $Value + "'"
}

function Configure-Codex([string]$Selected) {
    $codexHome = if ($env:CODEX_HOME) { $env:CODEX_HOME } else { Join-Path $HOME ".codex" }
    $configPath = Join-Path $codexHome "config.toml"
    $catalogPath = Join-Path $codexHome "codefree2api-models.json"
    New-Item -ItemType Directory -Path $codexHome -Force | Out-Null
    Register-Original $configPath
    Register-Original $catalogPath
    Write-ModelsCatalog $catalogPath $Selected

    $source = (Read-TextFile $configPath) -split "`r?`n"
    $retained = New-Object System.Collections.Generic.List[string]
    $beforeTables = $true
    $skipProvider = $false
    foreach ($line in $source) {
        if ($line -match '^\s*\[') {
            $beforeTables = $false
            $skipProvider = $line -match '^\s*\[\s*model_providers\.codefree2api(?:\.|\s*\])'
            if ($skipProvider) { continue }
        }
        if ($skipProvider) { continue }
        if ($beforeTables -and $line -match '^\s*(model|model_provider|model_catalog_json)\s*=') {
            continue
        }
        $retained.Add($line)
    }
    $root = @(
        ("model = " + (ConvertTo-TomlString $Selected)),
        ("model_provider = " + (ConvertTo-TomlString "codefree2api")),
        ("model_catalog_json = " + (ConvertTo-TomlPath $catalogPath))
    ) -join "`n"
    $provider = @(
        "[model_providers.codefree2api]",
        ("name = " + (ConvertTo-TomlString "CodeFree2API")),
        ("base_url = " + (ConvertTo-TomlString "$origin/v1")),
        ("wire_api = " + (ConvertTo-TomlString "responses")),
        ("experimental_bearer_token = " + (ConvertTo-TomlString $script:apiKey))
    ) -join "`n"
    $parts = @($root)
    if ($retained.Count -gt 0) { $parts += ($retained -join "`n") }
    $parts += $provider
    $merged = ($parts -join "`n`n").TrimEnd() + "`n"
    if ($merged -notmatch '\[model_providers\.codefree2api\]' -or $merged -notmatch 'wire_api = "responses"') {
        Throw-Error "生成的 Codex 配置结构无效。"
    }
    Write-AtomicText $configPath $merged
    Write-Say "Codex 已配置：$configPath"
    Write-Say "Codex 模型目录：$catalogPath"
    Restart-CodexDaemon
}

function Restart-CodexDaemon {
    $codexHome = if ($env:CODEX_HOME) { $env:CODEX_HOME } else { Join-Path $HOME ".codex" }
    $daemonDir = Join-Path $codexHome "app-server-daemon"
    $pidFiles = @(
        (Join-Path $daemonDir "app-server.pid"),
        (Join-Path $daemonDir "app-server-updater.pid")
    )
    $killed = 0
    foreach ($pf in $pidFiles) {
        if (-not (Test-Path -LiteralPath $pf)) { continue }
        try {
            $obj = Get-Content -LiteralPath $pf -Raw | ConvertFrom-Json
            $procId = [int]$obj.pid
        } catch { continue }
        if (-not $procId) { continue }
        $proc = Get-Process -Id $procId -ErrorAction SilentlyContinue
        if ($null -ne $proc) {
            try { Stop-Process -Id $procId -Force -ErrorAction SilentlyContinue } catch { }
            $killed++
        }
    }
    if ($killed -eq 0) {
        Get-Process -ErrorAction SilentlyContinue |
            Where-Object { $_.ProcessName -eq "codex" -and $_.Path -like "*codex*app-server*" } |
            ForEach-Object { try { Stop-Process -Id $_.Id -Force -ErrorAction SilentlyContinue } catch { } }
    }
    if ($killed -gt 0) {
        Write-Say "已重启 Codex app-server 守护进程（旧进程在内存中持有过期的模型目录，必须重启才能加载新配置）。"
    }
}

function Test-CodexPicker {
    $codexCommand = Get-Command codex -ErrorAction SilentlyContinue
    if ($null -eq $codexCommand) { return }
    try {
        $raw = (& $codexCommand.Source debug models 2>$null | Out-String)
        if ($LASTEXITCODE -ne 0 -or -not $raw.Trim()) {
            throw "codex debug models 未返回模型目录"
        }
        $catalog = $raw | ConvertFrom-Json
        $actual = @((Get-PropertyValue $catalog "models" @()) | ForEach-Object { [string](Get-PropertyValue $_ "slug" "") } | Where-Object { $_ })
        $missing = @($script:modelIDs | Where-Object { $actual -notcontains $_ })
        Write-Say ("Codex 模型选择器已加载：" + ($actual -join ", "))
        if ($missing.Count -gt 0) {
            $codexHome = if ($env:CODEX_HOME) { $env:CODEX_HOME } else { Join-Path $HOME ".codex" }
            Write-Warning ("Codex CLI 未加载以下网关模型：{0}。请退出当前 Codex 会话后重新启动，并确认桌面版使用 {1}。" -f ($missing -join ", "), (Join-Path $codexHome "config.toml"))
        }
    } catch {
        Write-Warning "无法通过 codex debug models 校验模型选择器：$($_.Exception.Message)"
    }
}

function ConvertTo-PsQuoted([string]$Value) {
    return "'" + $Value.Replace("'", "''") + "'"
}

function Configure-Claude([string]$Selected) {
    $selectedModel = @($script:modelsResponse.data | Where-Object { (Get-PropertyValue $_ "id" "") -eq $Selected } | Select-Object -First 1)
    $declaredWindow = if ($selectedModel.Count -gt 0) { Get-PropertyValue $selectedModel[0] "context_window" } else { $null }
    $contextWindow = if ($declaredWindow) { [string]$declaredWindow } else { "200000" }
    Register-Original $claudeEnvFile
    Register-Original $claudeLauncher
    Register-Original $claudeCmdLauncher
    New-Item -ItemType Directory -Path $stateDir -Force | Out-Null
    New-Item -ItemType Directory -Path (Split-Path -Parent $claudeLauncher) -Force | Out-Null
    $envText = @(
        "# Generated by CodeFree2API. Contains a gateway secret; keep private.",
        "Remove-Item Env:ANTHROPIC_API_KEY -ErrorAction SilentlyContinue",
        ('$env:ANTHROPIC_BASE_URL = ' + (ConvertTo-PsQuoted $origin)),
        ('$env:ANTHROPIC_AUTH_TOKEN = ' + (ConvertTo-PsQuoted $script:apiKey)),
        ('$env:ANTHROPIC_MODEL = ' + (ConvertTo-PsQuoted $Selected)),
        ('$env:ANTHROPIC_DEFAULT_OPUS_MODEL = ' + (ConvertTo-PsQuoted $Selected)),
        ('$env:ANTHROPIC_DEFAULT_SONNET_MODEL = ' + (ConvertTo-PsQuoted $Selected)),
        ('$env:ANTHROPIC_DEFAULT_HAIKU_MODEL = ' + (ConvertTo-PsQuoted $Selected)),
        ('$env:ANTHROPIC_SMALL_FAST_MODEL = ' + (ConvertTo-PsQuoted $Selected)),
        ('$env:CLAUDE_CODE_SUBAGENT_MODEL = ' + (ConvertTo-PsQuoted $Selected)),
        ('$env:CLAUDE_CODE_MAX_CONTEXT_TOKENS = ' + (ConvertTo-PsQuoted $contextWindow)),
        ('$env:CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT = ' + (ConvertTo-PsQuoted "1")),
        ('$env:CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC = ' + (ConvertTo-PsQuoted "1")),
        ('$env:DISABLE_TELEMETRY = ' + (ConvertTo-PsQuoted "1")),
        ('$env:DISABLE_ERROR_REPORTING = ' + (ConvertTo-PsQuoted "1"))
    ) -join "`n"
    Write-AtomicText $claudeEnvFile ($envText + "`n")

    $launcherText = @'
$ErrorActionPreference = "Stop"
$stateDir = if ($env:CODEFREE2API_STATE_DIR) { $env:CODEFREE2API_STATE_DIR } else { Join-Path $HOME ".codefree2api" }
$envFile = if ($env:CODEFREE2API_CLAUDE_ENV) { $env:CODEFREE2API_CLAUDE_ENV } else { Join-Path $stateDir "claude-code.env.ps1" }
if (-not (Test-Path -LiteralPath $envFile)) {
    throw "Claude Code 环境文件不存在：$envFile"
}
. $envFile
$claude = if ($env:CLAUDE_BIN) { $env:CLAUDE_BIN } else { "claude" }
& $claude @args
exit $LASTEXITCODE
'@
    Write-AtomicText $claudeLauncher ($launcherText.TrimStart() + "`n")
    $cmdText = @'
@echo off
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%USERPROFILE%\.local\bin\claude-codefree.ps1" %*
'@
    Write-AtomicText $claudeCmdLauncher ($cmdText.TrimStart() + "`n")
    Write-Say "Claude Code 启动器：$claudeLauncher"
    Write-Say "运行：claude-codefree"
}

function Configure-Omo([string]$Selected) {
    New-Item -ItemType Directory -Path $omoAgentDir -Force | Out-Null
    Register-Original $omoModelsJson

    $entries = [System.Collections.Generic.List[object]]::new()
    $whitelist = [System.Collections.Generic.List[string]]::new()
    $seen = @{}
    foreach ($model in @($script:modelsResponse.data)) {
        $modelID = [string](Get-PropertyValue $model "id" "")
        if (-not $modelID -or $seen.ContainsKey($modelID)) { continue }
        $seen[$modelID] = $true
        $capabilities = Get-PropertyValue $model "capabilities"
        $image = [bool](Get-PropertyValue $capabilities "image" $false)
        $reasoning = [bool](Get-PropertyValue $capabilities "reasoning" $false)
        $context = if ($model.context_window) { [int]$model.context_window } else { 128000 }
        $maxOutput = if ($model.max_output_tokens) { [int]$model.max_output_tokens } else { [Math]::Min($context, 8192) }
        $inputModalities = [System.Collections.Generic.List[string]]::new()
        $inputModalities.Add("text")
        if ($image) { $inputModalities.Add("image") }
        $whitelist.Add($modelID)
        $entries.Add([ordered]@{
            id = $modelID
            name = $modelID
            reasoning = $reasoning
            input = $inputModalities
            contextWindow = $context
            maxTokens = $maxOutput
            cost = [ordered]@{ input = 0; output = 0; cacheRead = 0; cacheWrite = 0 }
        })
    }

    if ($entries.Count -eq 0) {
        Throw-Error "网关没有返回可用模型。"
    }
    $config = [ordered]@{
        providers = [ordered]@{
            openai = [ordered]@{
                baseUrl = "$origin/v1"
                api = "openai-completions"
                whitelist = $whitelist
                models = $entries
            }
        }
    }

    $json = $config | ConvertTo-Json -Depth 12
    Write-AtomicText $omoModelsJson ($json + "`n")
    Write-Say "OmO 已配置：$omoModelsJson"
    Ensure-OmoEnvKey
}

function Ensure-OmoEnvKey {
    if ($env:OPENAI_API_KEY) {
        Write-Say "检测到 OPENAI_API_KEY 已设置，跳过环境变量配置。"
        return
    }

    # 允许用 CODEFREE2API_PROFILE 指定 rc 文件：Windows PowerShell 5.1 的 $PROFILE
    # 落在"文档\WindowsPowerShell"，与 pwsh 的落点不同，测试也需要隔离。
    $profileFile = if ($env:CODEFREE2API_PROFILE) { $env:CODEFREE2API_PROFILE } else { $PROFILE.CurrentUserAllHosts }
    $marker = "# codefree2api-omo: placeholder OPENAI_API_KEY (gateway requires no auth)"
    if (Test-Path -LiteralPath $profileFile) {
        $existing = Read-TextFile $profileFile
        if ($existing -and $existing.Contains($marker)) {
            Write-Say "已在 $profileFile 中找到占位 OPENAI_API_KEY，跳过。"
            return
        }
    }

    $dir = Split-Path -Parent $profileFile
    if (-not (Test-Path -LiteralPath $dir)) {
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
    }

    $line = "`n$marker`n`$env:OPENAI_API_KEY = `"$omoPlaceholderKey`"`n"
    if (Test-Path -LiteralPath $profileFile) {
        Append-Text $profileFile $line
    } else {
        [IO.File]::WriteAllText($profileFile, $line.TrimStart(), (New-Object Text.UTF8Encoding($false)))
        Set-PrivateFile $profileFile
    }
    Write-Say "已在 $profileFile 追加占位 OPENAI_API_KEY（重新打开终端或执行 `$PROFILE 后生效）。"
}

function Show-Info {
    Write-Say "网关：$origin"
    Write-Say ("鉴权：" + $(if ($script:apiKey -eq "not-required") { "未启用" } else { "已配置" }))
    Write-Say "模型："
    foreach ($id in $script:modelIDs) { Write-Say "  - $id" }
    Write-Say ("Codex CLI：" + $(if (Get-Command codex -ErrorAction SilentlyContinue) { "已检测" } else { "未安装" }))
    Write-Say ("Claude Code：" + $(if (Get-Command claude -ErrorAction SilentlyContinue) { "已检测" } else { "未安装" }))
    Write-Say ("OmO：" + $(if (Get-Command omo -ErrorAction SilentlyContinue) { "已检测" } else { "未安装" }))
    Test-CodexPicker
    $manifest = Get-ManifestPath
    if ($manifest) { Write-Say "安装备份清单：$manifest" }
}

function Remove-OmoEnvKey {
    # 恢复安装前状态时把占位 OPENAI_API_KEY 一起撤掉：留着会盖掉用户真正的 key。
    # 只删自己写的两行（标记行 + 紧随其后的 $env:OPENAI_API_KEY），其余原样保留。
    $profileFile = if ($env:CODEFREE2API_PROFILE) { $env:CODEFREE2API_PROFILE } else { $PROFILE.CurrentUserAllHosts }
    if (-not (Test-Path -LiteralPath $profileFile)) { return }
    $marker = "# codefree2api-omo: placeholder OPENAI_API_KEY (gateway requires no auth)"
    $text = Read-TextFile $profileFile
    if (-not $text -or -not $text.Contains($marker)) { return }

    $kept = New-Object System.Collections.Generic.List[string]
    $dropNext = $false
    foreach ($line in ($text -split "`r?`n")) {
        if ($line.Trim() -eq $marker) {
            $dropNext = $true
            # 标记前是安装器插入的空行，一起删掉，才能逐字节回到安装前。
            while ($kept.Count -gt 0 -and $kept[$kept.Count - 1].Trim() -eq "") {
                $kept.RemoveAt($kept.Count - 1)
            }
            continue
        }
        if ($dropNext -and $line.Contains("OPENAI_API_KEY")) {
            $dropNext = $false
            continue
        }
        $dropNext = $false
        $kept.Add($line)
    }
    $joined = $kept -join "`n"
    if (-not $joined.EndsWith("`n")) { $joined += "`n" }
    [IO.File]::WriteAllText($profileFile, $joined, (New-Object Text.UTF8Encoding($false)))
    Write-Say "已移除 $profileFile 中的占位 OPENAI_API_KEY。"
}

function Restore-Installation {
    $manifest = Get-ManifestPath
    if (-not $manifest) { Throw-Error "没有找到 CodeFree2API 安装备份清单。" }
    foreach ($line in ((Read-TextFile $manifest) -split "`r?`n")) {
        if (-not $line) { continue }
        $parts = $line -split "`t", 3
        if ($parts.Count -ne 3) { Throw-Error "备份清单格式无效：$manifest" }
        $target, $state, $backup = $parts
        if ($state -eq "existed") {
            if (-not (Test-Path -LiteralPath $backup)) { Throw-Error "备份缺失：$backup" }
            $directory = Split-Path -Parent $target
            New-Item -ItemType Directory -Path $directory -Force | Out-Null
            Copy-Item -LiteralPath $backup -Destination $target -Force
            Write-Say "已恢复：$target"
        } elseif ($state -eq "absent") {
            if (Test-Path -LiteralPath $target) {
                Remove-Item -LiteralPath $target -Force
            }
            Write-Say "已删除安装时新增的文件：$target"
        } else {
            Throw-Error "备份清单格式无效：$manifest"
        }
    }
    Remove-OmoEnvKey
    Remove-Item -LiteralPath (Join-Path $stateDir "active-manifest.txt") -Force -ErrorAction SilentlyContinue
    Write-Say "恢复完成。备份仍保留在 $stateDir\backups。"
}

try {
    Load-Gateway
    $action = $env:CODEFREE2API_ACTION
    if (-not $action) {
        $codexState = if (Get-Command codex -ErrorAction SilentlyContinue) { "已检测" } else { "未检测" }
        $claudeState = if (Get-Command claude -ErrorAction SilentlyContinue) { "已检测" } else { "未检测" }
        Write-Say "CodeFree2API 一键配置"
        Write-Say "网关：$origin"
        Write-Say "Codex CLI：$codexState"
        Write-Say "Claude Code：$claudeState"
        Write-Say ""
        Write-Say "  1) 配置 Codex"
        Write-Say "  2) 配置 Claude Code"
        Write-Say "  3) 配置 OmO"
        Write-Say "  4) 同时配置三者"
        Write-Say "  5) 显示当前接入信息"
        Write-Say "  9) 恢复安装前配置"
        Write-Say "  0) 退出"
        $action = Read-Host "选择操作 [4]"
        if (-not $action) { $action = "4" }
    }
    switch ($action) {
        "1" {
            Configure-Codex (Select-Model)
            Test-CodexPicker
        }
        "2" { Configure-Claude (Select-Model) }
        "3" { Configure-Omo (Select-Model) }
        "4" {
            $selected = Select-Model
            Configure-Codex $selected
            Test-CodexPicker
            Configure-Claude $selected
            Configure-Omo $selected
        }
        "5" { Show-Info }
        "9" { Restore-Installation }
        "0" { }
        default { Throw-Error "无效操作：$action" }
    }
} finally {
    if (Test-Path -LiteralPath $tmpDir) {
        Remove-Item -LiteralPath $tmpDir -Recurse -Force
    }
}

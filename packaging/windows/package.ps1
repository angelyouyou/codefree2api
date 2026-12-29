# package.ps1 —— Windows 发布包（zip）构建脚本。
#
# 目标：一条命令产出"用户解压即用"的发布包，并且在打包时就验证关键属性，而不是等用户
# 双击发现弹黑框：
#   1) 用 -tags desktop 构建（带托盘）；2) 用 -H windowsgui 去掉控制台窗口；
#   3) 打包后回读 zip 校验条目与 PE 子系统位。
#
# 用法：
#   pwsh -NoProfile -File packaging/windows/package.ps1 -Version 1.2.3
#   pwsh -NoProfile -File packaging/windows/package.ps1 -Version 1.2.3 -SkipBuild
#
# 参数：
#   -Version   版本号，注入 main.version 并进入文件名
#   -OutDir    输出目录（默认 dist/release）
#   -Go        go 可执行文件路径（默认取 PATH 里的 go）
#   -Arch      目标架构 amd64|arm64（默认 amd64）；arm64 产物只能交叉编译，本机无法运行
#   -SkipBuild 复用已构建的 dist 产物（调试打包流程时用）
[CmdletBinding()]
param(
    [string]$Version = "",
    [string]$OutDir = "dist/release",
    [string]$Go = "",
    [ValidateSet("amd64", "arm64")]
    [string]$Arch = "amd64",
    [switch]$SkipBuild,
    [string]$SignCertPath = "",
    [string]$SignCertPassword = "",
    [string]$SignCertThumbprint = "",
    [string]$SignTimestampUrl = ""
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

. (Join-Path $PSScriptRoot "sign.ps1")

function Write-Step([string]$Message) {
    Write-Host "==> $Message" -ForegroundColor Cyan
}

# 仓库根：本脚本位于 packaging/windows/ 下，向上两级。
$Root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
if (-not $Version) {
    $Version = (Get-Content (Join-Path $Root "VERSION") -Raw -Encoding UTF8).Trim()
}
$SrcDir = Join-Path $Root "src"
$DistDir = Join-Path $Root "dist"
# 安装/卸载脚本与配置样例属于"在用户机器上执行的东西"，住在 deploy/windows/；
# 本脚本只负责打包，不再把这些文件放在 build/ 下（见 docs/design/workspace-layout.md §2）。
$DeployDir = Join-Path $Root "deploy\windows"
$OutPath = if ([System.IO.Path]::IsPathRooted($OutDir)) { $OutDir } else { Join-Path $Root $OutDir }
$StageDir = Join-Path (Join-Path $DistDir "staging") "win-package-$Arch"
$ProductMeta = Get-Content (Join-Path $Root "packaging\product.json") -Raw -Encoding UTF8 | ConvertFrom-Json
$ExeName = "$($ProductMeta.binary_name).exe"
# 名字里必须带 desktop：scripts/release/make-release.py 已经占用了
# codefree2api_<ver>_windows_<arch>.zip 这个名字（CLI 归档）。两个脚本都往 dist/release 写，
# 同名就会互相覆盖——而且是在"都成功"的情况下悄悄覆盖，最难查。
$PackageName = "$($ProductMeta.artifact_prefix)_${Version}_windows_${Arch}_desktop"
$ZipPath = Join-Path $OutPath "$PackageName.zip"

# 1) 找 go：优先参数，其次 PATH。找不到就明确报错，不让后面出现"凭空失败"。
# -SkipBuild 时完全不需要 go（无 go 的机器上复用已交叉编译的产物），所以这段只在构建时执行。
if (-not $SkipBuild) {
    if (-not $Go) {
        $cmd = Get-Command go -ErrorAction SilentlyContinue
        if (-not $cmd) {
            throw "找不到 go：请把 Go 加入 PATH，或用 -Go 指定路径。"
        }
        $Go = $cmd.Source
    }
    Write-Step "go: $Go"
    & $Go version | Write-Host
}

if (-not $SkipBuild) {
    Write-Step "构建桌面版（-tags desktop -H windowsgui）"
    # 这里最常撞的坑：本机正跑着上一次打出来的 exe，而它就在 $StageDir 里——
    # Windows 会锁住正在执行的映像，Remove-Item 直接 Access denied。
    # 原样抛出去只会看到一句 PowerShell 堆栈，看不出"要先退出网关"，所以显式转成可操作的提示。
    if (Test-Path $StageDir) {
        try {
            Remove-Item $StageDir -Recurse -Force -ErrorAction Stop
        }
        catch {
            # 本机正跑着上一次打出来的 exe（桌面版的常态，CI 也一样）：Windows 锁住正在执行的
            # 映像，暂存目录删不掉。硬失败会让"跑 CI 前先关掉自家产品"变成隐性前提，
            # 所以退一步——换一个带时间戳的暂存目录继续打包，产物内容完全一致。
            $locked = Join-Path $StageDir $ExeName
            if (Test-Path $locked) {
                $fallback = "$StageDir-" + (Get-Date -Format "HHmmss")
                Write-Warning ("暂存目录被占用（多半是正在运行的网关锁住了 " + $locked + "），改用 " + $fallback)
                $StageDir = $fallback
            }
            else {
                throw
            }
        }
    }
    New-Item -ItemType Directory -Path $StageDir -Force | Out-Null
    $ConsoleSrc = Join-Path $Root "src\web\console-src"
    if (-not $env:CI) {
        $npmCmd = Get-Command npm -ErrorAction SilentlyContinue
        if ($npmCmd -and (Test-Path $ConsoleSrc)) {
            Write-Step "构建前端控制台（src/web/console-src -> src/web/console/dist）"
            if (-not (Test-Path (Join-Path $ConsoleSrc "node_modules"))) {
                & $npmCmd.Source --prefix $ConsoleSrc ci
                if ($LASTEXITCODE -ne 0) { throw "npm ci 失败，退出码 $LASTEXITCODE" }
            }
            & $npmCmd.Source --prefix $ConsoleSrc run build
            if ($LASTEXITCODE -ne 0) { throw "前端构建失败，退出码 $LASTEXITCODE" }
        }
    }
    # -H windowsgui 必须写在 -ldflags 里面（go build 本身没有 -H 参数），
    # 它把 PE 子系统标记成 GUI，双击时才不会弹出一个空控制台窗口。
    $ldflags = "-s -w -X main.version=$Version -H windowsgui"
    if (-not [string]::IsNullOrWhiteSpace($env:CODEFREE_SIGNING_SECRET)) {
        $signingSecret = $env:CODEFREE_SIGNING_SECRET.Trim()
        $ldflags += " -X codefree2api/internal/upstream.CompiledSigningSecret=$signingSecret"
    }
    Push-Location $SrcDir
    try {
        # 显式钉住目标：不设的话"在哪台机器上打包"会决定产物架构，
        # 而 arm64 桌面包必须在 amd64 机器上交叉编译出来（本机就是）。
        $env:GOOS = "windows"
        $env:GOARCH = $Arch
        $env:CGO_ENABLED = "0"
        & $Go build -tags desktop -trimpath -ldflags $ldflags `
            -o (Join-Path $StageDir $ExeName) ./cmd/server
        if ($LASTEXITCODE -ne 0) { throw "go build 失败（退出码 $LASTEXITCODE）" }
    }
    finally {
        Pop-Location
    }
}

$ExePath = Join-Path $StageDir $ExeName
if (-not (Test-Path $ExePath)) {
    throw "找不到构建产物：$ExePath（去掉 -SkipBuild 先构建）"
}

# 2) 校验 PE 头与子系统：Subsystem = 2(WINDOWS_GUI) 是"-H windowsgui 生效"的硬证据，
#    比"我记得加了参数"可靠；用户双击时弹不弹黑框由它决定。
$bytes = [System.IO.File]::ReadAllBytes($ExePath)
if ($bytes.Length -lt 0x40 -or $bytes[0] -ne 0x4D -or $bytes[1] -ne 0x5A) {
    throw "不是有效的 PE 文件（缺 MZ 头）：$ExePath"
}
$peOffset = [BitConverter]::ToInt32($bytes, 0x3C)
if ([BitConverter]::ToUInt32($bytes, $peOffset) -ne 0x00004550) {
    throw "PE 签名不符（期望 'PE\0\0'）"
}
$subsystem = [BitConverter]::ToUInt16($bytes, $peOffset + 24 + 68)
if ($subsystem -ne 2) {
    throw "PE 子系统应为 2（WINDOWS_GUI），实际 $subsystem；检查是否漏了 -H windowsgui"
}
# 机器类型是"产物架构对不对"的硬证据——arm64 包在本机根本跑不起来，
# 只能靠 PE 头证明它确实是 ARM64 而不是 x64 改名。
$machine = [BitConverter]::ToUInt16($bytes, $peOffset + 4)
$wantMachine = if ($Arch -eq "arm64") { 0xAA64 } else { 0x8664 }
if ($machine -ne $wantMachine) {
    throw ("PE 机器类型应为 0x{0:X4}（{1}），实际 0x{2:X4}" -f $wantMachine, $Arch, $machine)
}
Write-Step ("PE 校验通过：Machine=0x{0:X4}（{1}）、Subsystem=2（无控制台窗口）" -f $machine, $Arch)

# 3) 图标资源：Go 默认不产出 .rsrc 节；有 .rsrc 就说明 rsrc 生成的 .syso 真的被链接进去了。
#    检查节名而不是解析资源树，失败时更容易看懂；图标内容由 check-package-smoke.py 在
#    Windows 上再验一遍 RT_GROUP_ICON。
$lfanew = [BitConverter]::ToInt32($bytes, 0x3c)
$nsecIcon = [BitConverter]::ToUInt16($bytes, $lfanew + 6)
$optBaseIcon = $lfanew + 24
$secBaseIcon = $optBaseIcon + [BitConverter]::ToUInt16($bytes, $lfanew + 20)
$secNames = @()
for ($i = 0; $i -lt $nsecIcon; $i++) {
    $secNames += [System.Text.Encoding]::ASCII.GetString($bytes, $secBaseIcon + $i * 40, 8).TrimEnd([char]0)
}
if ($secNames -notcontains ".rsrc") {
    throw ("exe 没有 .rsrc 节：图标没嵌进去（开始菜单与「设置 → 应用」里会显示空白）。当前节：" + ($secNames -join "," ))
}
Write-Step "图标校验通过：exe 含 .rsrc 节（app.ico 已由 rsrc 嵌入）"

if (Invoke-CodeSign -FilePath $ExePath -CertPath $SignCertPath -CertPassword $SignCertPassword `
        -CertThumbprint $SignCertThumbprint -TimestampUrl $SignTimestampUrl) {
    Write-Step "代码签名完成：$ExeName"
}

# 3) 组装发布包内容：exe + 安装/卸载脚本 + 自启开关脚本 + 快速开始 + 配置示例 + VERSION.txt。
# 统一按"无 BOM 的 UTF-8"落盘：PowerShell 5.1 的 -Encoding UTF8 会写 BOM，
# 用户用记事本/编辑器打开会看到多余字节，也与仓库的编码守卫策略不一致。
$utf8NoBom = New-Object System.Text.UTF8Encoding($false)
function Write-TextFile {
    param([string]$Path, [string]$Text, [switch]$Ascii)
    if ($Ascii) {
        [System.IO.File]::WriteAllText($Path, $Text, [System.Text.Encoding]::ASCII)
        return
    }
    [System.IO.File]::WriteAllText($Path, $Text, $utf8NoBom)
}
$archNote = if ($Arch -eq "arm64") {
    "注意：本包是 ARM64 架构，只能在 ARM 版 Windows（如骁龙 X 机型）上运行；`n" +
    "      在 x64 机器上双击会提示""不是有效的 Win32 应用程序""，请改下 amd64 包。`n`n"
} else {
    ""
}
$readme = @"
$($ProductMeta.display_name) 网关（Windows $Arch，版本 $Version）
================================================

$($archNote)0. 安装（可选，推荐）
   运行发布包里的 $($ProductMeta.artifact_prefix)_${Version}_windows_${Arch}_desktop_setup.exe（Inno Setup）
   或 $($ProductMeta.artifact_prefix)_${Version}_windows_${Arch}_desktop.msi（MSI）：
   按当前用户装到 %LOCALAPPDATA%\Programs\$($ProductMeta.install_dir_name)，开始菜单出现"$($ProductMeta.display_name)"，
   "设置 → 应用"里能卸载（卸载不删数据）。不需要管理员。
   不想安装也可以直接双击 exe（绿色版，行为完全一样）。

1. 启动（后台托盘）
   双击 $ExeName 即可：不弹命令行窗口、不弹启动弹窗，托盘图标出现在任务栏通知区。
   Windows 11 默认把新出现的图标收进任务栏右下角的 ^ 溢出区：点开 ^ 就能看到，
   把它拖到任务栏上即可常显（这是系统策略，不是程序没起来）。
   默认监听 http://127.0.0.1:$($ProductMeta.default_port) （本机回环，仅自己可访问）。

2. 托盘操作
   右键托盘图标：
   - 打开页面：浏览器打开网关控制台
   - 打开数据目录：资源管理器打开数据目录（配置、授权、留档库、日志都在这里）
   - 打开日志：直接打开 gateway.log（没配置日志文件时置灰）
   - 授权状态：只显示，不可点（已授权/未授权）
   - 开机自动启动：勾选即生效（写注册表 Run 键；写不了自动退计划任务，再退"启动"文件夹脚本）
   - 退出：停止网关并退出

3. 登录 CodeFree
   打开 http://127.0.0.1:$($ProductMeta.default_port)/console/ 。
   - 若本机 codefree-o 已登录，网关会自动导入授权，稍等即可；
   - 否则在控制台点击"登录 CodeFree"完成网页授权。
   授权文件、留档库、日志都在数据目录里（默认 %APPDATA%\$($ProductMeta.data_dir_name)）。
   若本程序被放在原版目录里（同目录已有 data\），会沿用那份 data\，
   原版的授权与历史记录不会丢。

4. 日志
   实时写入数据目录下的 gateway.log（JSON，按天滚动）。GUI 模式下没有控制台窗口，
   所以日志必须看文件；托盘"打开日志"直接打开它（"打开数据目录"也能定位到它）。
   路径优先取环境变量 LOG_FILE 或 -log-file，其次 <数据目录>\gateway.log。

5. 网络安全
   网关只监听回环地址（127.0.0.1 / localhost / [::1]），且**不提供客户端鉴权**。
   非回环地址会被配置校验直接拒绝；需要远程使用时，请在同机放反向代理
   （回源 127.0.0.1）或走 SSH 隧道，并自行在代理层加认证。

6. 常用环境变量（PowerShell 中 $env:NAME="值"）
   LISTEN_ADDR              监听地址（默认 127.0.0.1:$($ProductMeta.default_port)）
   CODEFREE_AUTH_MODE       auto / oauth / environment
   CODEFREE2API_DATA_DIR    数据目录
   SQLITE_PATH              留档数据库路径
   LOG_FILE / LOG_LEVEL     日志路径 / 级别（debug|info|warn|error）
   SRDCLOUD_BASE_URL        上游基址（默认 https://www.srdcloud.cn）
   CODEFREE2API_API_KEY     网关访问密钥（留空=不鉴权）
   MAX_CONCURRENT           上游并发上限
   CODEFREE_SIGNING_SECRET  上游签名密钥（可写入 .env，程序启动时自动加载）
   CODEFREE_CONFIG_FILE     配置文件路径（先于配置文件加载生效）

   推荐在安装目录或数据目录放 .env：
     CODEFREE_SIGNING_SECRET=你的签名密钥
   启动时自动加载；真实环境变量优先，无需每次 set/export。

7. 接入 Codex / Claude Code / 其他 OpenAI 兼容客户端
   打开控制台"接入管理"页，按提示复制一键命令即可。要点：
   - OpenAI 兼容：base_url = http://127.0.0.1:$($ProductMeta.default_port)/v1
   - Anthropic 兼容：base_url = http://127.0.0.1:$($ProductMeta.default_port)
   - 若设了 api_key，客户端里填同一个值即可。

8. 命令行参数
   完整列表用 "$ExeName -h" 查看。常用：
   -listen-addr host:port     监听地址（也可写 --listen-addr）
   -data-dir 路径             数据目录
   -config 路径               配置文件路径（默认 <数据目录>\config.yaml，回退 exe 同目录）
   -auth-mode auto|oauth|environment
   -api-key 密钥              网关访问密钥
   -log-level debug|info|warn|error
   -max-concurrent N          上游并发上限
   -response-retention 168h   留档保留时长
   -version                   打印版本后退出
   优先级：命令行 > 环境变量 > 配置文件 > 默认值。

9. 配置文件
   默认读取 <数据目录>\config.yaml；数据目录里没有时，回退到 exe 同目录的 config.yaml
   （与原版一致，方便直接替换 exe 升级）。示例见同目录 config.yaml.example ——
   改名为 config.yaml 放到 exe 同目录或数据目录即可生效。

10. 自检与退出码
    $ExeName -desktop-selftest
    向系统查询托盘图标是否真在通知区域、把右键菜单读回来逐项比对；全部通过退出码 0，
    有失败退出码 1，退出码 3 表示当前会话没有通知区域（例如远程无桌面），不算失败。

11. 升级
    用新的 $ExeName 覆盖同名文件即可；数据目录里的授权与留档会保留。
    从原版升级时，本程序会优先沿用原版 exe 同目录的 data\ 与 config.yaml。
"@
Write-TextFile -Path (Join-Path $StageDir "快速开始.txt") -Text $readme


$autostartOn = @"
@echo off
rem 开启开机自启（调用程序自身的 -apply-autostart，逻辑只有一份）
"%~dp0$ExeName" -apply-autostart on
if errorlevel 1 pause
"@
$autostartOff = @"
@echo off
rem 关闭开机自启
"%~dp0$ExeName" -apply-autostart off
if errorlevel 1 pause
"@
Write-TextFile -Path (Join-Path $StageDir "install-autostart.cmd") -Text $autostartOn -Ascii
Write-TextFile -Path (Join-Path $StageDir "uninstall-autostart.cmd") -Text $autostartOff -Ascii

# 配置文件示例是独立文件（deploy/windows/config.yaml.example），不再内嵌 here-string：
# 内嵌时 Go 测试读不到它，键覆盖率只能靠人肉核对（v1.21 的诚实边界，现已自动化）。
$configExamplePath = Join-Path $DeployDir "config.yaml.example"
if (-not (Test-Path $configExamplePath)) { throw "缺少 config.yaml.example：$configExamplePath" }
$configExample = Get-Content -Path $configExamplePath -Raw -Encoding UTF8
if ([string]::IsNullOrWhiteSpace($configExample)) { throw "config.yaml.example 是空的：$configExamplePath" }
Write-TextFile -Path (Join-Path $StageDir "config.yaml.example") -Text $configExample

# 随包离线文档：正文由 scripts/build/sync-user-docs.py 从 docs/ 与 CHANGELOG 派生，
# 这里只做存在性校验与复制，避免打包脚本自己再抄一遍说明。
$packageDocsDir = Join-Path $Root "packaging\docs"
foreach ($docName in @("使用说明.txt", "更新说明.txt")) {
    $docPath = Join-Path $packageDocsDir $docName
    if (-not (Test-Path $docPath)) { throw "缺少随包文档：$docPath（先运行 make sync-docs）" }
    if ([string]::IsNullOrWhiteSpace((Get-Content -Path $docPath -Raw -Encoding UTF8))) {
        throw "随包文档是空的：$docPath"
    }
    Copy-Item -Path $docPath -Destination (Join-Path $StageDir $docName) -Force
}

# 安装/卸载脚本不再随 zip 交付：Windows 安装已由 Inno Setup 安装包
# （packaging/windows/installer.iss + build-installer.ps1）承担，旧的 PowerShell 安装
# （deploy/windows/install.ps1）已废弃。zip 保留"绿色版"语义：解压双击即可用。

# VERSION.txt：桌面版 exe 是 GUI 子系统（-H windowsgui），从控制台调 `-version` 拿不到 stdout，
# 安装器就没有可靠的版本来源可以写进"应用和功能"。于是打包时把版本落成一个文件。
Write-TextFile -Path (Join-Path $StageDir "VERSION.txt") -Text "$Version`n"


# 4) 打 zip：**逐条写入并固定时间戳**，让同一份源码打两次得到同一个 sha256。
# 之前用 CreateFromDirectory，条目时间取文件 mtime，于是"同样的构建"每次 sha 都不一样，
# checksums.txt 也就失去了意义（重复打包无法自证）。固定成 2000-01-01 后字节稳定。
New-Item -ItemType Directory -Path $OutPath -Force | Out-Null
if (Test-Path $ZipPath) { Remove-Item $ZipPath -Force }
Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem
$fixedTime = [System.DateTimeOffset]::new(2000, 1, 1, 0, 0, 0, [System.TimeSpan]::Zero)
$zipOut = [System.IO.Compression.ZipFile]::Open($ZipPath, [System.IO.Compression.ZipArchiveMode]::Create)
try {
    # 条目顺序 = StageDir 下的固定清单顺序，避免枚举顺序影响字节。
    $stageFiles = Get-ChildItem -Path $StageDir -File | Sort-Object Name
    foreach ($file in $stageFiles) {
        $entry = $zipOut.CreateEntry($file.Name, [System.IO.Compression.CompressionLevel]::Optimal)
        $entry.LastWriteTime = $fixedTime
        $inStream = [System.IO.File]::OpenRead($file.FullName)
        try {
            $outStream = $entry.Open()
            try { $inStream.CopyTo($outStream) } finally { $outStream.Dispose() }
        }
        finally { $inStream.Dispose() }
    }
}
finally {
    $zipOut.Dispose()
}
Write-Step "已生成 $(Split-Path -Leaf $ZipPath)"

# 5) 回读校验：条目数与 exe 是否在包里。打包脚本最容易出的错就是"打出来是空的"。
$zip = [System.IO.Compression.ZipFile]::OpenRead($ZipPath)
try {
    $entries = $zip.Entries | ForEach-Object { $_.FullName }
}
finally {
    $zip.Dispose()
}
# 逐个确认必备条目：只查 exe 会漏掉"安装脚本没打进去"这类错（用户在解压目录里找不到 install.ps1）。
$required = @($ExeName, "VERSION.txt", "快速开始.txt", "使用说明.txt", "更新说明.txt", "config.yaml.example")
$missing = @($required | Where-Object { -not ($entries -contains $_) })
if ($missing.Count -gt 0) {
    throw "zip 里缺少：$($missing -join ', ')；实际条目：$($entries -join ', ')"
}
Write-Step "zip 校验通过：$($entries.Count) 个条目"

$sha = (Get-FileHash -Path $ZipPath -Algorithm SHA256).Hash.ToLowerInvariant()
$size = (Get-Item $ZipPath).Length
"$sha  $PackageName.zip" | Set-Content -Path "$ZipPath.sha256" -Encoding ASCII

Write-Host ""
Write-Host ("{0,-52} {1,12}  {2}" -f "产物", "字节", "SHA256")
# 注意：-f 的优先级高于 +，拼接必须在括号里完成，否则会被当成只传了一个参数。
$fileName = "$PackageName.zip"
$shortSha = $sha.Substring(0, 16) + "…"
Write-Host ("{0,-52} {1,12}  {2}" -f $fileName, $size, $shortSha)
Write-Step "完成：$ZipPath"

<#
.SYNOPSIS
    Encoding and line-ending guard (Windows). Mirrors scripts/gates/check-encoding.sh.

.DESCRIPTION
    Catches two classes of invisible problems that make the toolchain fail with
    confusing errors:

      1. UTF-8 BOM on go.work / Makefile / package.json ->
         "unexpected input character '\ufeff'", make "missing separator",
         JSON parse errors.
      2. CRLF in *.sh / *.go -> shebang becomes "bash\r" and cannot execute.

    Exception: *.ps1 files are exempt from the BOM rule on purpose.
    Windows PowerShell 5.1 reads BOM-less scripts as ANSI, which garbles
    non-ASCII text, so PowerShell scripts are allowed (and expected) to carry BOM.

.EXAMPLE
    powershell -NoProfile -File scripts/gates/check-encoding.ps1
    Exit code 0 means pass.
#>
[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)  # 仓库根，与 check-encoding.sh 的 ../../ 对齐
Push-Location $root
try {
    $includePatterns = @('*.go', '*.mod', '*.sum', '*.work', '*.yml', '*.yaml', '*.json', '*.ps1', '*.iss', '*.sh', '*.md', 'Makefile')
    $skipDirs = @('.git', 'dist', 'node_modules', 'vendor', 'data', '.idea', '.vscode')

    $files = Get-ChildItem -Path $root -Recurse -File -Force -Include $includePatterns -ErrorAction SilentlyContinue |
        Where-Object {
            $relative = $_.FullName.Substring($root.Length)
            if ($relative -like '*\docs\assets\*') { return $false }
            $segments = $relative.Split([IO.Path]::DirectorySeparatorChar)
            foreach ($seg in $segments) {
                if ($skipDirs -contains $seg) { return $false }
            }
            return $true
        }

    $problems = New-Object System.Collections.Generic.List[string]

    foreach ($f in $files) {
        $rel = $f.FullName.Substring($root.Length + 1)
        $bytes = [IO.File]::ReadAllBytes($f.FullName)

        $hasBom = ($bytes.Length -ge 3 -and $bytes[0] -eq 0xEF -and $bytes[1] -eq 0xBB -and $bytes[2] -eq 0xBF)
        if ($hasBom -and $f.Extension -ne '.ps1') {
            $problems.Add("BOM : $rel")
        }

        $isSource = ($f.Extension -eq '.sh' -or $f.Extension -eq '.go')
        if ($isSource) {
            for ($i = 0; $i -lt $bytes.Length - 1; $i++) {
                if ($bytes[$i] -eq 0x0D -and $bytes[$i + 1] -eq 0x0A) {
                    $problems.Add("CRLF: $rel")
                    break
                }
            }
        }
    }

    if ($problems.Count -gt 0) {
        Write-Host 'Encoding guard FAILED:' -ForegroundColor Red
        $problems | ForEach-Object { Write-Host "  $_" -ForegroundColor Red }
        Write-Host ''
        Write-Host 'Fix:'
        Write-Host '  BOM : save as UTF-8 without BOM, or run'
        Write-Host '        [IO.File]::WriteAllText($p, (Get-Content -Raw $p), (New-Object Text.UTF8Encoding($false)))'
        Write-Host '  CRLF: dos2unix FILE, or set "git config core.autocrlf false" and re-checkout'
        exit 1
    }

    Write-Host "Encoding guard passed: $($files.Count) files checked, no BOM, shell/Go sources use LF." -ForegroundColor Green
    exit 0
}
finally {
    Pop-Location
}

# sign.ps1 -- Authenticode code-signing helper for Windows release artifacts.
#
# Supports two signing backends:
#   1) signtool.exe (Windows SDK) -- preferred when installed, supports Inno Setup SignedUninstaller.
#   2) Set-AuthenticodeSignature (built-in PowerShell) -- zero-dependency fallback on Windows.
#
# Configuration via parameters or environment variables:
#   SIGN_CERT_PFX        Path to .pfx/.p12 code-signing certificate
#   SIGN_CERT_PASSWORD   Password for the .pfx/.p12 file
#   SIGN_CERT_THUMBPRINT SHA-1 thumbprint in Cert:\CurrentUser\My or Cert:\LocalMachine\My
#   SIGN_TIMESTAMP_URL   RFC 3161 timestamp server (default: http://timestamp.digicert.com)
#   SIGNTOOL_PATH        Explicit path to signtool.exe

function Resolve-SignConfig {
    param(
        [string]$CertPath = "",
        [string]$CertPassword = "",
        [string]$CertThumbprint = "",
        [string]$TimestampUrl = "",
        [string]$SignToolPath = ""
    )

    if (-not $CertPath) { $CertPath = [Environment]::GetEnvironmentVariable("SIGN_CERT_PFX") }
    if (-not $CertPassword) { $CertPassword = [Environment]::GetEnvironmentVariable("SIGN_CERT_PASSWORD") }
    if (-not $CertThumbprint) { $CertThumbprint = [Environment]::GetEnvironmentVariable("SIGN_CERT_THUMBPRINT") }
    if (-not $TimestampUrl) { $TimestampUrl = [Environment]::GetEnvironmentVariable("SIGN_TIMESTAMP_URL") }
    if (-not $SignToolPath) { $SignToolPath = [Environment]::GetEnvironmentVariable("SIGNTOOL_PATH") }
    if (-not $TimestampUrl) { $TimestampUrl = "http://timestamp.digicert.com" }

    return [pscustomobject]@{
        Enabled        = [bool]($CertPath -or $CertThumbprint)
        CertPath       = $CertPath
        CertPassword   = $CertPassword
        CertThumbprint = $CertThumbprint
        TimestampUrl   = $TimestampUrl
        SignToolPath   = $SignToolPath
    }
}

function Find-SignToolExe {
    param([string]$Hint = "")

    if ($Hint -and (Test-Path $Hint)) { return $Hint }
    $cmd = Get-Command signtool.exe -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }

    $kitsRoot = Join-Path ${env:ProgramFiles(x86)} "Windows Kits\10\bin"
    if (Test-Path $kitsRoot) {
        $found = Get-ChildItem -Path $kitsRoot -Filter "signtool.exe" -Recurse -ErrorAction SilentlyContinue |
            Sort-Object FullName -Descending |
            Select-Object -First 1
        if ($found) { return $found.FullName }
    }
    return $null
}

function Get-InnoSignToolCommand {
    param($Config)

    if (-not $Config.Enabled) { return $null }
    $signTool = Find-SignToolExe -Hint $Config.SignToolPath
    if (-not $signTool) { return $null }

    $parts = New-Object System.Collections.Generic.List[string]
    $parts.Add("`"$signTool`" sign /fd sha256 /tr $($Config.TimestampUrl) /td sha256")
    if ($Config.CertPath) {
        $parts.Add("/f `"$($Config.CertPath)`"")
        if ($Config.CertPassword) {
            $parts.Add("/p `"$($Config.CertPassword)`"")
        }
    }
    elseif ($Config.CertThumbprint) {
        $parts.Add("/sha1 $($Config.CertThumbprint)")
    }
    $parts.Add('$f')
    return ($parts -join " ")
}

function Invoke-CodeSign {
    param(
        [Parameter(Mandatory = $true)][string]$FilePath,
        [string]$CertPath = "",
        [string]$CertPassword = "",
        [string]$CertThumbprint = "",
        [string]$TimestampUrl = "",
        [string]$SignToolPath = ""
    )

    $cfg = Resolve-SignConfig -CertPath $CertPath -CertPassword $CertPassword `
        -CertThumbprint $CertThumbprint -TimestampUrl $TimestampUrl -SignToolPath $SignToolPath

    if (-not $cfg.Enabled) {
        return $false
    }
    if (-not (Test-Path $FilePath)) {
        throw "Cannot sign missing file: $FilePath"
    }

    $signTool = Find-SignToolExe -Hint $cfg.SignToolPath
    if ($signTool) {
        $args = @("sign", "/fd", "sha256", "/tr", $cfg.TimestampUrl, "/td", "sha256")
        if ($cfg.CertPath) {
            if (-not (Test-Path $cfg.CertPath)) { throw "Certificate file not found: $($cfg.CertPath)" }
            $args += @("/f", $cfg.CertPath)
            if ($cfg.CertPassword) { $args += @("/p", $cfg.CertPassword) }
        }
        elseif ($cfg.CertThumbprint) {
            $args += @("/sha1", $cfg.CertThumbprint)
        }
        $args += $FilePath

        & $signTool @args
        if ($LASTEXITCODE -ne 0) {
            throw "signtool.exe failed (exit code $LASTEXITCODE) for: $FilePath"
        }
    }
    else {
        $cert = $null
        if ($cfg.CertPath) {
            if (-not (Test-Path $cfg.CertPath)) { throw "Certificate file not found: $($cfg.CertPath)" }
            $flags = [System.Security.Cryptography.X509Certificates.X509KeyStorageFlags]::Exportable
            $cert = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2(
                $cfg.CertPath, $cfg.CertPassword, $flags
            )
        }
        elseif ($cfg.CertThumbprint) {
            $thumb = $cfg.CertThumbprint -replace "\s+", ""
            $cert = Get-ChildItem "Cert:\CurrentUser\My\$thumb", "Cert:\LocalMachine\My\$thumb" -ErrorAction SilentlyContinue |
                Select-Object -First 1
            if (-not $cert) {
                throw "Code-signing certificate not found in CurrentUser\My or LocalMachine\My: $thumb"
            }
        }

        $res = Set-AuthenticodeSignature -FilePath $FilePath -Certificate $cert `
            -HashAlgorithm SHA256 -TimestampServer $cfg.TimestampUrl
        if ($res.Status -eq "NotSigned" -or $res.Status -eq "HashMismatch") {
            throw "Set-AuthenticodeSignature failed ($($res.Status): $($res.StatusMessage)) for: $FilePath"
        }
    }

    $verify = Get-AuthenticodeSignature -FilePath $FilePath
    if ($verify.Status -eq "NotSigned" -or $verify.Status -eq "HashMismatch") {
        throw "Signature verification failed ($($verify.Status)) for: $FilePath"
    }
    Write-Host "    Authenticode signed ($($verify.Status)): $(Split-Path -Leaf $FilePath) [Thumbprint=$($verify.SignerCertificate.Thumbprint)]"
    return $true
}

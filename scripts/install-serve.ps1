<#
.SYNOPSIS
  One-click installer and background task setup for `cove serve` on Windows.

.DESCRIPTION
  Downloads the verified Windows release archive of Cove from GitHub Releases,
  checks its SHA-256 digest against SHA256SUMS.txt, installs Cove.exe into
  %LocalAppData%\Programs\Cove (or -InstallDir), adds it to the user PATH, and
  registers a per-user Windows Scheduled Task ("CoveServe") so `cove serve`
  runs automatically at logon with no administrator privileges required.

  Compatible with both Windows PowerShell 5.1 and PowerShell 7+ (pwsh).

.EXAMPLE
  irm https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.ps1 | iex

.EXAMPLE
  & ([scriptblock]::Create((irm https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.ps1))) -Addr 0.0.0.0:8420 -Repo C:\code\my-project

.EXAMPLE
  & ([scriptblock]::Create((irm https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.ps1))) -Uninstall
#>
[CmdletBinding()]
param(
    [string]$Version = $env:COVE_VERSION,
    [string]$InstallDir = $env:COVE_INSTALL_DIR,
    [string]$DataDir = $env:COVE_DATA_DIR,
    [string]$Addr = "0.0.0.0:8420",
    [string]$HostName = "",
    [string]$PublicHost = "",
    [string]$HookPort = "",
    [string[]]$Repo = @(),
    [switch]$NoTailscale,
    [switch]$NoService,
    [switch]$NoStart,
    [switch]$NoPath,
    [switch]$Reconfigure,
    [switch]$Uninstall,
    [switch]$Help
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

# Ensure TLS 1.2 is enabled on Windows PowerShell 5.1 before contacting GitHub.
try {
    [System.Net.ServicePointManager]::SecurityProtocol = [System.Net.ServicePointManager]::SecurityProtocol -bor [System.Net.SecurityProtocolType]::Tls12
} catch {
    # Ignore on runtimes where ServicePointManager is managed automatically.
}

function Write-Info {
    param([Parameter(Mandatory = $true)][string]$Message)
    Write-Host "==> $Message" -ForegroundColor Cyan
}

function Write-Ok {
    param([Parameter(Mandatory = $true)][string]$Message)
    Write-Host "  [ok] $Message" -ForegroundColor Green
}

function Write-Warn {
    param([Parameter(Mandatory = $true)][string]$Message)
    Write-Warning $Message
}

function Show-Usage {
    @'
Cove Serve One-Click Installer (Windows)

Usage:
  install-serve.ps1 [options]

Options:
  -Version <tag>        Install a specific release version (e.g. v0.18.0; default: latest)
  -InstallDir <dir>     Directory for Cove.exe (default: %LocalAppData%\Programs\Cove)
  -DataDir <dir>        Directory for launcher script and logs (default: %LocalAppData%\Cove)
  -Addr <host:port>     Listen address for `cove serve` (default: 0.0.0.0:8420)
  -HostName <name>      Display name shown in Cove Mobile
  -PublicHost <host>    Explicit host or URL advertised to mobile clients
  -HookPort <port>      Loopback HookServer port
  -Repo <path[]>        Register one or more local Git repository paths
  -NoTailscale          Do not auto-advertise Tailscale in the pairing QR (LAN only)
  -NoService            Install Cove.exe only; skip Scheduled Task setup
  -NoStart              Write the launcher and task config without starting it
  -NoPath               Do not modify the user PATH environment variable
  -Reconfigure          Overwrite an existing launcher configuration on upgrade
  -Uninstall            Stop and remove the CoveServe task, launcher, and Cove.exe
  -Help                 Show this help message

Environment overrides:
  COVE_VERSION          Same as -Version
  COVE_INSTALL_DIR      Same as -InstallDir
  COVE_DATA_DIR         Same as -DataDir
  COVE_REPO             GitHub repository (default: murongg/cove)
  COVE_RELEASE_BASE_URL Override release download base URL (mirrors / testing)
  COVE_API_URL          Override GitHub API base URL (fallback version lookup)

Examples:
  irm https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.ps1 | iex
  & ([scriptblock]::Create((irm https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.ps1))) -Addr 0.0.0.0:8420 -Repo C:\code\app
  & ([scriptblock]::Create((irm https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.ps1))) -Uninstall
'@ | Write-Host
}

if ($Help) {
    Show-Usage
    return
}

$RepoSlug = if (-not [string]::IsNullOrWhiteSpace($env:COVE_REPO)) { $env:COVE_REPO.Trim() } else { "murongg/cove" }
$ReleaseBaseUrl = if (-not [string]::IsNullOrWhiteSpace($env:COVE_RELEASE_BASE_URL)) { $env:COVE_RELEASE_BASE_URL.TrimEnd("/") } else { "https://github.com/$RepoSlug/releases" }
$ApiBaseUrl = if (-not [string]::IsNullOrWhiteSpace($env:COVE_API_URL)) { $env:COVE_API_URL.TrimEnd("/") } else { "https://api.github.com" }
$TaskName = "CoveServe"

if ([string]::IsNullOrWhiteSpace($InstallDir)) {
    $baseLocal = if (-not [string]::IsNullOrWhiteSpace($env:LOCALAPPDATA)) { $env:LOCALAPPDATA } else { Join-Path $HOME "AppData\Local" }
    $InstallDir = Join-Path (Join-Path $baseLocal "Programs") "Cove"
}
if ([string]::IsNullOrWhiteSpace($DataDir)) {
    $baseLocal = if (-not [string]::IsNullOrWhiteSpace($env:LOCALAPPDATA)) { $env:LOCALAPPDATA } else { Join-Path $HOME "AppData\Local" }
    $DataDir = Join-Path $baseLocal "Cove"
}

function ConvertTo-PsSingleQuoted {
    param([Parameter(Mandatory = $true)][string]$Value)
    return "'" + ($Value -replace "'", "''") + "'"
}

# Quote an argument per Windows CommandLineToArgvW rules because PowerShell's
# Start-Process -ArgumentList joins string arrays with spaces without quoting.
function ConvertTo-Win32Arg {
    param([Parameter(Mandatory = $true)][AllowEmptyString()][string]$Value)
    if ($Value.Length -gt 0 -and $Value -notmatch '[\s"]') {
        return $Value
    }
    $sb = New-Object System.Text.StringBuilder
    [void]$sb.Append('"')
    $backslashes = 0
    for ($i = 0; $i -lt $Value.Length; $i++) {
        $ch = $Value[$i]
        if ($ch -eq '\') {
            $backslashes++
        } elseif ($ch -eq '"') {
            [void]$sb.Append('\', ($backslashes * 2) + 1)
            [void]$sb.Append('"')
            $backslashes = 0
        } else {
            if ($backslashes -gt 0) {
                [void]$sb.Append('\', $backslashes)
                $backslashes = 0
            }
            [void]$sb.Append($ch)
        }
    }
    if ($backslashes -gt 0) {
        [void]$sb.Append('\', $backslashes * 2)
    }
    [void]$sb.Append('"')
    return $sb.ToString()
}

function Resolve-TargetArch {
    $override = $env:COVE_ARCH
    if (-not [string]::IsNullOrWhiteSpace($override)) {
        switch ($override.ToLowerInvariant()) {
            "amd64" { return "amd64" }
            "x64" { return "amd64" }
            "x86_64" { return "amd64" }
            "arm64" { return "arm64" }
            "aarch64" { return "arm64" }
            default { throw "Unsupported Windows architecture: $override" }
        }
    }
    $arch = $env:PROCESSOR_ARCHITECTURE
    if ($arch -eq "ARM64") {
        return "arm64"
    }
    if ($arch -and $arch -ne "AMD64" -and $env:PROCESSOR_ARCHITEW6432 -ne "AMD64") {
        throw "Unsupported Windows architecture: $arch (64-bit Windows is required)"
    }
    return "amd64"
}

function Invoke-DownloadFile {
    param(
        [Parameter(Mandatory = $true)][string]$Url,
        [Parameter(Mandatory = $true)][string]$OutFile
    )
    $prevProgress = $ProgressPreference
    $ProgressPreference = "SilentlyContinue"
    try {
        Invoke-WebRequest -Uri $Url -OutFile $OutFile -UseBasicParsing
    } finally {
        $ProgressPreference = $prevProgress
    }
}

function Resolve-LatestVersion {
    param(
        [Parameter(Mandatory = $true)][string]$ReleaseBase,
        [Parameter(Mandatory = $true)][string]$ApiBase,
        [Parameter(Mandatory = $true)][string]$Slug
    )
    $resolved = ""

    # Prefer following /releases/latest redirect to avoid GitHub's 60 req/hr unauthenticated API limit.
    try {
        $req = [System.Net.HttpWebRequest]::Create("$ReleaseBase/latest")
        $req.Method = "GET"
        $req.AllowAutoRedirect = $true
        $req.UserAgent = "cove-serve-installer"
        $req.Timeout = 20000
        $resp = $req.GetResponse()
        try {
            $finalUrl = $resp.ResponseUri.AbsoluteUri
            if ($finalUrl -match '/tag/([^/?#]+)') {
                $resolved = $Matches[1]
            }
        } finally {
            $resp.Close()
        }
    } catch {
        $resolved = ""
    }

    if ([string]::IsNullOrWhiteSpace($resolved)) {
        try {
            $prevProgress = $ProgressPreference
            $ProgressPreference = "SilentlyContinue"
            try {
                $headers = @{
                    "Accept"     = "application/vnd.github+json"
                    "User-Agent" = "cove-serve-installer"
                }
                $rel = Invoke-RestMethod -Uri "$ApiBase/repos/$Slug/releases/latest" -Headers $headers -UseBasicParsing
                if ($rel -and $rel.tag_name) {
                    $resolved = [string]$rel.tag_name
                }
            } finally {
                $ProgressPreference = $prevProgress
            }
        } catch {
            $resolved = ""
        }
    }

    if ([string]::IsNullOrWhiteSpace($resolved)) {
        throw "Could not resolve the latest Cove release version. Pass -Version vX.Y.Z explicitly."
    }
    return $resolved
}

function Assert-ValidVersion {
    param([Parameter(Mandatory = $true)][string]$Raw)
    $v = $Raw.Trim()
    if (-not $v.StartsWith("v")) {
        $v = "v$v"
    }
    if ($v -notmatch '^v[0-9A-Za-z._-]+$' -or $v.Contains("..") -or $v.Contains("/") -or $v.Contains("\")) {
        throw "Invalid version tag: $v"
    }
    return $v
}

function Get-FileSha256Hex {
    param([Parameter(Mandatory = $true)][string]$FilePath)
    # Use .NET SHA256 directly instead of Get-FileHash so checksum verification
    # works on Windows PowerShell 5.1 even when PSModulePath is inherited from pwsh 7.
    $sha = [System.Security.Cryptography.SHA256]::Create()
    try {
        $stream = [System.IO.File]::OpenRead($FilePath)
        try {
            $hashBytes = $sha.ComputeHash($stream)
            return ([System.BitConverter]::ToString($hashBytes) -replace "-", "").ToLowerInvariant()
        } finally {
            $stream.Dispose()
        }
    } finally {
        $sha.Dispose()
    }
}

function Find-ExpectedSha256 {
    param(
        [Parameter(Mandatory = $true)][string]$AssetName,
        [Parameter(Mandatory = $true)][string]$SumsPath
    )
    foreach ($line in (Get-Content -LiteralPath $SumsPath)) {
        $trimmed = $line.Trim()
        if ([string]::IsNullOrWhiteSpace($trimmed) -or $trimmed.StartsWith("#")) {
            continue
        }
        $parts = $trimmed -split '\s+', 2
        if ($parts.Count -lt 2) {
            continue
        }
        $sum = $parts[0].ToLowerInvariant()
        $name = $parts[1].TrimStart("*")
        $name = [System.IO.Path]::GetFileName($name)
        if ($name -eq $AssetName) {
            return $sum
        }
    }
    return ""
}

function Assert-Sha256Match {
    param(
        [Parameter(Mandatory = $true)][string]$ArchivePath,
        [Parameter(Mandatory = $true)][string]$AssetName,
        [Parameter(Mandatory = $true)][string]$SumsPath
    )
    $expected = Find-ExpectedSha256 -AssetName $AssetName -SumsPath $SumsPath

    if ([string]::IsNullOrWhiteSpace($expected) -or $expected -notmatch '^[0-9a-f]{64}$') {
        throw "SHA-256 checksum entry for $AssetName not found in SHA256SUMS.txt."
    }

    $actual = Get-FileSha256Hex -FilePath $ArchivePath
    if ($actual -ne $expected) {
        throw "SHA-256 checksum mismatch for $AssetName (expected $expected, got $actual)."
    }
    Write-Ok "Verified SHA-256 checksum ($AssetName)"
}

function Ensure-UserPathEntry {
    param([Parameter(Mandatory = $true)][string]$Dir)
    $norm = $Dir.TrimEnd("\")
    $currentUserPath = [System.Environment]::GetEnvironmentVariable("Path", "User")
    $entries = @()
    if (-not [string]::IsNullOrWhiteSpace($currentUserPath)) {
        $entries = @($currentUserPath -split ";" | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
    }
    $alreadyPresent = $false
    foreach ($entry in $entries) {
        if ($entry.TrimEnd("\").Equals($norm, [System.StringComparison]::OrdinalIgnoreCase)) {
            $alreadyPresent = $true
            break
        }
    }
    if (-not $alreadyPresent) {
        $newPath = if ($entries.Count -gt 0) { ($entries + $norm) -join ";" } else { $norm }
        [System.Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        Write-Ok "Added $norm to user PATH"
    }
    $sessionEntries = @($env:Path -split ";" | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
    $inSession = $false
    foreach ($entry in $sessionEntries) {
        if ($entry.TrimEnd("\").Equals($norm, [System.StringComparison]::OrdinalIgnoreCase)) {
            $inSession = $true
            break
        }
    }
    if (-not $inSession) {
        $env:Path = "$norm;$env:Path"
    }
}

function Remove-UserPathEntry {
    param([Parameter(Mandatory = $true)][string]$Dir)
    $norm = $Dir.TrimEnd("\")
    $currentUserPath = [System.Environment]::GetEnvironmentVariable("Path", "User")
    if ([string]::IsNullOrWhiteSpace($currentUserPath)) {
        return
    }
    $kept = @(
        $currentUserPath -split ";" | Where-Object {
            (-not [string]::IsNullOrWhiteSpace($_)) -and
            (-not $_.TrimEnd("\").Equals($norm, [System.StringComparison]::OrdinalIgnoreCase))
        }
    )
    $newPath = $kept -join ";"
    if ($newPath -ne $currentUserPath) {
        [System.Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        Write-Ok "Removed $norm from user PATH"
    }
}

function Stop-CoveServeTaskAndProcess {
    param([Parameter(Mandatory = $true)][string]$ExePath)
    if (Get-Command Get-ScheduledTask -ErrorAction SilentlyContinue) {
        $existing = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
        if ($existing) {
            try {
                Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
            } catch {}
        }
    }
    # Stop any matching processes launched from our target install path so the binary can be replaced cleanly.
    $normExe = [System.IO.Path]::GetFullPath($ExePath)
    $procName = [System.IO.Path]::GetFileNameWithoutExtension($ExePath)
    try {
        $procs = @(Get-Process -Name $procName -ErrorAction SilentlyContinue)
        foreach ($p in $procs) {
            $procPath = $null
            try { $procPath = $p.Path } catch {}
            if ($procPath -and [System.IO.Path]::GetFullPath($procPath).Equals($normExe, [System.StringComparison]::OrdinalIgnoreCase)) {
                Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
            }
        }
    } catch {}
}

function Write-ServeLauncher {
    param(
        [Parameter(Mandatory = $true)][string]$LauncherPath,
        [Parameter(Mandatory = $true)][string]$ExePath,
        [Parameter(Mandatory = $true)][string]$OutLog,
        [Parameter(Mandatory = $true)][string]$ErrLog,
        [Parameter(Mandatory = $true)][string[]]$ServeArgs
    )
    $parent = Split-Path -Parent $LauncherPath
    $logDir = Split-Path -Parent $OutLog
    New-Item -ItemType Directory -Path $parent -Force | Out-Null
    New-Item -ItemType Directory -Path $logDir -Force | Out-Null

    $win32ArgLine = (@($ServeArgs | ForEach-Object { ConvertTo-Win32Arg $_ })) -join " "

    # Redirect stdout/stderr to files so the -H=windowsgui binary still flushes its
    # startup pairing code and logs cleanly when launched headless via Task Scheduler.
    $scriptBody = @"
# Auto-generated by Cove install-serve.ps1
`$ErrorActionPreference = 'Stop'
`$exePath = $(ConvertTo-PsSingleQuoted $ExePath)
`$outLog = $(ConvertTo-PsSingleQuoted $OutLog)
`$errLog = $(ConvertTo-PsSingleQuoted $ErrLog)
`$argLine = $(ConvertTo-PsSingleQuoted $win32ArgLine)

New-Item -ItemType Directory -Path (Split-Path -Parent `$outLog) -Force | Out-Null
`$proc = Start-Process -FilePath `$exePath -ArgumentList `$argLine -WindowStyle Hidden -RedirectStandardOutput `$outLog -RedirectStandardError `$errLog -PassThru
`$proc.WaitForExit()
exit `$proc.ExitCode
"@
    [System.IO.File]::WriteAllText($LauncherPath, $scriptBody, [System.Text.UTF8Encoding]::new($false))
    Write-Ok "Wrote Windows launcher script to $LauncherPath"
}

function Register-CoveServeTask {
    param([Parameter(Mandatory = $true)][string]$LauncherPath)
    if (-not (Get-Command Register-ScheduledTask -ErrorAction SilentlyContinue)) {
        Write-Warn "ScheduledTasks cmdlets are unavailable; skipping task registration. Start manually with: cove serve"
        return $false
    }

    $psExe = Join-Path $env:SystemRoot "System32\WindowsPowerShell\v1.0\powershell.exe"
    if (-not (Test-Path -LiteralPath $psExe)) {
        $cmd = Get-Command powershell -ErrorAction SilentlyContinue
        if (-not $cmd) { $cmd = Get-Command pwsh -ErrorAction SilentlyContinue }
        $psExe = if ($cmd) { $cmd.Source } else { "powershell.exe" }
    }

    $taskArgs = '-NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $LauncherPath + '"'
    $action = New-ScheduledTaskAction -Execute $psExe -Argument $taskArgs
    $currentUser = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
    $trigger = New-ScheduledTaskTrigger -AtLogOn -User $currentUser
    $settings = New-ScheduledTaskSettingsSet `
        -AllowStartIfOnBatteries `
        -DontStopIfGoingOnBatteries `
        -StartWhenAvailable `
        -MultipleInstances IgnoreNew `
        -ExecutionTimeLimit ([TimeSpan]::Zero) `
        -RestartCount 3 `
        -RestartInterval (New-TimeSpan -Minutes 1)

    Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Settings $settings -Description "Cove Headless Daemon (cove serve)" -Force | Out-Null
    Write-Ok "Registered Windows Scheduled Task: $TaskName"
    return $true
}

function Start-CoveServeTaskAndShowPairing {
    param([Parameter(Mandatory = $true)][string]$OutLog)
    if (Test-Path -LiteralPath $OutLog) {
        Remove-Item -LiteralPath $OutLog -Force -ErrorAction SilentlyContinue
    }
    Start-ScheduledTask -TaskName $TaskName
    Write-Ok "Started Scheduled Task: $TaskName"

    for ($i = 0; $i -lt 10; $i++) {
        if (Test-Path -LiteralPath $OutLog) {
            try {
                $content = Get-Content -LiteralPath $OutLog -Raw -ErrorAction SilentlyContinue
                if ($content -and $content.Contains("Pairing URI:")) {
                    Write-Host ""
                    Write-Host $content.TrimEnd()
                    return
                }
            } catch {}
        }
        Start-Sleep -Seconds 1
    }
}

function Invoke-Uninstall {
    param(
        [Parameter(Mandatory = $true)][string]$TargetInstallDir,
        [Parameter(Mandatory = $true)][string]$TargetDataDir
    )
    Write-Info "Uninstalling cove serve (windows)"
    $headlessExe = Join-Path $TargetInstallDir "cove-serve.exe"
    $legacyExe = Join-Path $TargetInstallDir "Cove.exe"
    Stop-CoveServeTaskAndProcess -ExePath $headlessExe
    Stop-CoveServeTaskAndProcess -ExePath $legacyExe

    if (Get-Command Unregister-ScheduledTask -ErrorAction SilentlyContinue) {
        $existing = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
        if ($existing) {
            Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
            Write-Ok "Removed Scheduled Task: $TaskName"
        }
    }

    $launcherPath = Join-Path $TargetDataDir "run-cove-serve.ps1"
    $launcherUsedLegacy = $false
    if (Test-Path -LiteralPath $launcherPath) {
        try {
            $launcherBody = Get-Content -LiteralPath $launcherPath -Raw -ErrorAction SilentlyContinue
            if ($launcherBody -and $launcherBody.Contains("Cove.exe")) {
                $launcherUsedLegacy = $true
            }
        } catch {}
        Remove-Item -LiteralPath $launcherPath -Force
        Write-Ok "Removed $launcherPath"
    }

    $removedHeadless = $false
    foreach ($fileName in @("cove-serve.exe", "cove-serve.exe.old")) {
        $p = Join-Path $TargetInstallDir $fileName
        if (Test-Path -LiteralPath $p) {
            Remove-Item -LiteralPath $p -Force
            Write-Ok "Removed $p"
            $removedHeadless = $true
        }
    }

    # Only remove Cove.exe if this host used the legacy fallback install (never delete
    # a coexisting desktop Cove.exe when uninstalling headless cove-serve.exe).
    if ($launcherUsedLegacy -or (-not $removedHeadless)) {
        foreach ($fileName in @("Cove.exe", "Cove.exe.old", "LICENSE")) {
            $p = Join-Path $TargetInstallDir $fileName
            if (Test-Path -LiteralPath $p) {
                Remove-Item -LiteralPath $p -Force
                Write-Ok "Removed $p"
            }
        }
    }

    if ((Test-Path -LiteralPath $TargetInstallDir) -and (@(Get-ChildItem -LiteralPath $TargetInstallDir -Force).Count -eq 0)) {
        Remove-Item -LiteralPath $TargetInstallDir -Force
        if (-not $NoPath) {
            Remove-UserPathEntry -Dir $TargetInstallDir
        }
    } elseif ((-not (Test-Path -LiteralPath $legacyExe)) -and (-not $NoPath)) {
        Remove-UserPathEntry -Dir $TargetInstallDir
    }

    $configDir = if (-not [string]::IsNullOrWhiteSpace($env:APPDATA)) { Join-Path $env:APPDATA "cove" } else { "%AppData%\cove" }
    Write-Info "Uninstall complete. User preferences and paired devices were preserved at: $configDir"
}

function Show-EnvironmentHints {
    param(
        [Parameter(Mandatory = $true)][string]$ExePath,
        [Parameter(Mandatory = $true)][string]$OutLog,
        [Parameter(Mandatory = $true)][bool]$ServiceConfigured,
        [Parameter(Mandatory = $true)][bool]$UseServeSubcommand
    )
    if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
        Write-Warn "'git' was not found on PATH. Install Git for Windows so Cove can manage worktrees and diffs."
    }

    $foundAgents = @()
    foreach ($cli in @("claude", "codex", "agy", "opencode", "hermes", "zcode", "pi", "grok")) {
        if (Get-Command $cli -ErrorAction SilentlyContinue) {
            $foundAgents += $cli
        }
    }
    if ($foundAgents.Count -gt 0) {
        Write-Ok ("Detected local coding agent CLIs: " + ($foundAgents -join ", "))
    } else {
        Write-Warn "No supported coding agent CLI detected on PATH (claude, codex, agy, opencode, hermes, zcode, pi, grok)."
    }

    Write-Host ""
    if ($ServiceConfigured) {
        Write-Host "Useful commands:"
        Write-Host "  Status:   Get-ScheduledTask -TaskName $TaskName"
        Write-Host "  Logs:     Get-Content -LiteralPath '$OutLog' -Wait"
        Write-Host "  Restart:  Stop-ScheduledTask -TaskName $TaskName; Start-ScheduledTask -TaskName $TaskName   # generates a fresh pairing code"
    } else {
        Write-Host "Start Cove headless daemon:"
        if ($UseServeSubcommand) {
            Write-Host "  `"$ExePath`" serve --addr $Addr"
        } else {
            Write-Host "  `"$ExePath`" --addr $Addr"
        }
    }
}

# --- Main flow ---

$InstallDir = [System.IO.Path]::GetFullPath($InstallDir)
$DataDir = [System.IO.Path]::GetFullPath($DataDir)

if ($Uninstall) {
    Invoke-Uninstall -TargetInstallDir $InstallDir -TargetDataDir $DataDir
    return
}

$hasServeFlags = $PSBoundParameters.ContainsKey("Addr") -or
    $PSBoundParameters.ContainsKey("HostName") -or
    $PSBoundParameters.ContainsKey("PublicHost") -or
    $PSBoundParameters.ContainsKey("HookPort") -or
    $PSBoundParameters.ContainsKey("Repo") -or
    $NoTailscale.IsPresent

$resolvedRepos = @()
foreach ($r in $Repo) {
    if ([string]::IsNullOrWhiteSpace($r)) { continue }
    if (-not (Test-Path -LiteralPath $r -PathType Container)) {
        throw "Repository directory does not exist: $r"
    }
    $resolvedRepos += (Resolve-Path -LiteralPath $r).Path
}

$Arch = Resolve-TargetArch

if ([string]::IsNullOrWhiteSpace($Version) -or $Version.Trim().Equals("latest", [System.StringComparison]::OrdinalIgnoreCase)) {
    Write-Info "Resolving latest Cove release from $RepoSlug"
    $Version = Resolve-LatestVersion -ReleaseBase $ReleaseBaseUrl -ApiBase $ApiBaseUrl -Slug $RepoSlug
}
$Version = Assert-ValidVersion -Raw $Version

$SumsUrl = "$ReleaseBaseUrl/download/$Version/SHA256SUMS.txt"

$TempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("cove-serve-install-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $TempDir -Force | Out-Null

try {
    $SumsPath = Join-Path $TempDir "SHA256SUMS.txt"
    $ExtractDir = Join-Path $TempDir "extract"

    Invoke-DownloadFile -Url $SumsUrl -OutFile $SumsPath

    $HeadlessAsset = "cove-serve-$Version-windows-$Arch.zip"
    $FallbackAsset = "Cove-$Version-windows-amd64.zip"

    # Prefer the lightweight headless cove-serve package when published in this release;
    # fall back to the full desktop archive on older releases (e.g. <= v0.18.0).
    $UseHeadless = -not [string]::IsNullOrWhiteSpace((Find-ExpectedSha256 -AssetName $HeadlessAsset -SumsPath $SumsPath))
    if ($UseHeadless) {
        $AssetName = $HeadlessAsset
        $ExeName = "cove-serve.exe"
        $UseServeSubcommand = $false
    } else {
        $AssetName = $FallbackAsset
        $ExeName = "Cove.exe"
        $UseServeSubcommand = $true
        Write-Info "Headless cove-serve package not in $Version; falling back to full $AssetName"
    }

    $ArchiveUrl = "$ReleaseBaseUrl/download/$Version/$AssetName"
    $ArchivePath = Join-Path $TempDir $AssetName

    Write-Info "Downloading $AssetName (windows/$Arch)"
    Invoke-DownloadFile -Url $ArchiveUrl -OutFile $ArchivePath

    Assert-Sha256Match -ArchivePath $ArchivePath -AssetName $AssetName -SumsPath $SumsPath

    Write-Info "Installing Cove Serve $Version"
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [System.IO.Compression.ZipFile]::ExtractToDirectory($ArchivePath, $ExtractDir)

    $ExtractedExe = Join-Path $ExtractDir $ExeName
    if (-not (Test-Path -LiteralPath $ExtractedExe)) {
        throw "Release archive did not contain the expected '$ExeName' binary."
    }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $TargetExe = Join-Path $InstallDir $ExeName
    $BackupExe = Join-Path $InstallDir ($ExeName + ".old")

    if (-not $NoStart) {
        Stop-CoveServeTaskAndProcess -ExePath $TargetExe
    }

    if (Test-Path -LiteralPath $BackupExe) {
        Remove-Item -LiteralPath $BackupExe -Force -ErrorAction SilentlyContinue
    }
    if (Test-Path -LiteralPath $TargetExe) {
        # Windows allows renaming a running executable even when direct overwrite would fail.
        Move-Item -LiteralPath $TargetExe -Destination $BackupExe -Force
    }
    try {
        Copy-Item -LiteralPath $ExtractedExe -Destination $TargetExe -Force
    } catch {
        if ((Test-Path -LiteralPath $BackupExe) -and (-not (Test-Path -LiteralPath $TargetExe))) {
            Move-Item -LiteralPath $BackupExe -Destination $TargetExe -Force -ErrorAction SilentlyContinue
        }
        throw
    }
    if (Test-Path -LiteralPath $BackupExe) {
        Remove-Item -LiteralPath $BackupExe -Force -ErrorAction SilentlyContinue
    }

    $ExtractedLicense = Join-Path $ExtractDir "LICENSE"
    if (Test-Path -LiteralPath $ExtractedLicense) {
        Copy-Item -LiteralPath $ExtractedLicense -Destination (Join-Path $InstallDir "LICENSE") -Force
    }
    Write-Ok "Installed $ExeName to $TargetExe"

    if (-not $NoPath) {
        Ensure-UserPathEntry -Dir $InstallDir
    }

    try {
        $verOut = (& $TargetExe --version 2>&1 | Out-String).Trim()
        if (-not [string]::IsNullOrWhiteSpace($verOut)) {
            Write-Ok "Verified executable: $verOut"
        }
    } catch {
        # Ignore verification failure on synthetic/non-native test environments.
    }

    $LogDir = Join-Path $DataDir "logs"
    $OutLog = Join-Path $LogDir "cove-serve.out.log"
    $ErrLog = Join-Path $LogDir "cove-serve.err.log"
    $LauncherPath = Join-Path $DataDir "run-cove-serve.ps1"

    $ServiceConfigured = $false
    if (-not $NoService) {
        $serveArgs = @()
        if ($UseServeSubcommand) {
            $serveArgs += "serve"
        }
        $serveArgs += @("--addr", $Addr)
        if (-not [string]::IsNullOrWhiteSpace($HostName)) {
            $serveArgs += @("--host-name", $HostName)
        }
        if (-not [string]::IsNullOrWhiteSpace($PublicHost)) {
            $serveArgs += @("--public-host", $PublicHost)
        }
        if (-not [string]::IsNullOrWhiteSpace($HookPort)) {
            $serveArgs += @("--hook-port", $HookPort)
        }
        if ($NoTailscale) {
            $serveArgs += "--no-tailscale"
        }
        foreach ($r in $resolvedRepos) {
            $serveArgs += @("--repo", $r)
        }

        $preserveExisting = $false
        if ((Test-Path -LiteralPath $LauncherPath) -and (-not $hasServeFlags) -and (-not $Reconfigure)) {
            try {
                $existingBody = Get-Content -LiteralPath $LauncherPath -Raw -ErrorAction SilentlyContinue
                if ($existingBody -and $existingBody.Contains($TargetExe)) {
                    $preserveExisting = $true
                }
            } catch {}
        }

        if ($preserveExisting) {
            Write-Ok "Preserved existing launcher at $LauncherPath (pass -Reconfigure to overwrite)"
        } else {
            Write-ServeLauncher -LauncherPath $LauncherPath -ExePath $TargetExe -OutLog $OutLog -ErrLog $ErrLog -ServeArgs $serveArgs
        }

        if ($NoStart) {
            Write-Ok "Skipped Scheduled Task registration and start (-NoStart)"
            $ServiceConfigured = $true
        } else {
            if (Register-CoveServeTask -LauncherPath $LauncherPath) {
                Start-CoveServeTaskAndShowPairing -OutLog $OutLog
                $ServiceConfigured = $true
            }
        }
    }

    Show-EnvironmentHints -ExePath $TargetExe -OutLog $OutLog -ServiceConfigured $ServiceConfigured -UseServeSubcommand $UseServeSubcommand
} finally {
    if (Test-Path -LiteralPath $TempDir) {
        Remove-Item -LiteralPath $TempDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}

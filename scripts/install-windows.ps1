$ErrorActionPreference = 'Stop'

function Resolve-DesktopReleaseTag {
    param(
        [Parameter(Mandatory = $true)]
        [AllowEmptyString()]
        [string]$FeedXml
    )

    $stableTag = ''
    $legacyTag = ''
    $pattern = '<id>tag:github\.com,2008:Repository/[0-9]+/([^<]+)</id>'
    foreach ($match in [regex]::Matches($FeedXml, $pattern)) {
        $tag = $match.Groups[1].Value
        if (-not $stableTag -and $tag.StartsWith('desktop/v')) {
            $suffix = $tag.Substring(9)
            if ($suffix.IndexOf('-') -lt 0) {
                $stableTag = $tag
            }
        } elseif (-not $legacyTag -and $tag.StartsWith('desktop-')) {
            $legacyTag = $tag
        }
    }

    if ($stableTag) {
        return $stableTag
    }
    if ($legacyTag) {
        return $legacyTag
    }
    return ''
}

function Get-AerialWindowsPlatform {
    return [pscustomobject]@{
        Platform = [System.Environment]::OSVersion.Platform.ToString()
        Major    = [System.Environment]::OSVersion.Version.Major
        Build    = [System.Environment]::OSVersion.Version.Build
    }
}

function Get-AerialHostArchitecture {
    $rawArch = ''
    try {
        $rawArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
    } catch {
        $rawArch = ''
    }
    if (-not $rawArch) {
        if ($env:PROCESSOR_ARCHITEW6432) {
            $rawArch = $env:PROCESSOR_ARCHITEW6432
        } elseif ($env:PROCESSOR_ARCHITECTURE) {
            $rawArch = $env:PROCESSOR_ARCHITECTURE
        }
    }
    return $rawArch
}

function Test-AerialWSL2 {
    try {
        $null = & wsl.exe --version 2>&1
        return ($LASTEXITCODE -eq 0)
    } catch {
        return $false
    }
}

function Test-AerialWebView2 {
    $regPaths = @(
        'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}',
        'HKLM:\SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}',
        'HKCU:\Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
    )
    foreach ($path in $regPaths) {
        try {
            if (Test-Path -Path $path) {
                $item = Get-ItemProperty -Path $path -ErrorAction SilentlyContinue
                if ($null -ne $item -and $item.pv) {
                    return $true
                }
            }
        } catch {
            continue
        }
    }
    return $false
}

function Invoke-AerialWebRequest {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Uri,
        [hashtable]$Headers = @{},
        [string]$OutFile = ''
    )

    $ProgressPreference = 'SilentlyContinue'
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    $params = @{
        Uri             = $Uri
        UseBasicParsing = $true
    }
    if ($Headers.Count -gt 0) {
        $params['Headers'] = $Headers
    }
    if ($OutFile) {
        $params['OutFile'] = $OutFile
        Invoke-WebRequest @params | Out-Null
        return $null
    }
    $content = (Invoke-WebRequest @params).Content
    if ($content -is [byte[]]) {
        return [System.Text.Encoding]::UTF8.GetString($content)
    }
    return [string]$content
}

function Stop-AerialProcess {
    Stop-Process -Name Aerial -Force -ErrorAction SilentlyContinue
    Wait-Process -Name Aerial -Timeout 10 -ErrorAction SilentlyContinue
}

function New-AerialStartMenuShortcut {
    param(
        [Parameter(Mandatory = $true)]
        [string]$InstallDir
    )

    $programsDir = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs'
    if (-not (Test-Path -Path $programsDir)) {
        New-Item -ItemType Directory -Path $programsDir -Force | Out-Null
    }
    $shortcutPath = Join-Path $programsDir 'Aerial.lnk'
    $exePath = Join-Path $InstallDir 'Aerial.exe'
    $shell = New-Object -ComObject WScript.Shell
    $shortcut = $shell.CreateShortcut($shortcutPath)
    $shortcut.TargetPath = $exePath
    $shortcut.WorkingDirectory = $InstallDir
    $shortcut.Save()
}

function Start-AerialApp {
    param(
        [Parameter(Mandatory = $true)]
        [string]$ExePath
    )

    Start-Process -FilePath $ExePath | Out-Null
}

function Install-AerialWindows {
    param(
        [string]$Version = $(if ($env:AERIAL_VERSION) { $env:AERIAL_VERSION } else { 'latest' })
    )

    $platform = Get-AerialWindowsPlatform
    if ($platform.Platform -ne 'Win32NT') {
        throw 'Aerial Desktop Windows installer requires Windows'
    }
    if ($platform.Major -lt 10 -or ($platform.Major -eq 10 -and $platform.Build -lt 19041)) {
        throw "Windows 10 Build 19041 or newer (or Windows 11) is required (found $($platform.Major).0.$($platform.Build))"
    }

    $rawArch = Get-AerialHostArchitecture
    $arch = switch ($rawArch.ToLowerInvariant()) {
        'x64'   { 'amd64' }
        'amd64' { 'amd64' }
        'arm64' { throw 'Aerial Desktop requires Windows x64 (amd64); Windows ARM64 is not supported.' }
        default { throw "unsupported Windows architecture: $rawArch (Windows x64 / amd64 is required)" }
    }

    if (-not (Test-AerialWSL2)) {
        throw "Store WSL2 is required (wsl.exe --version failed). Run 'wsl --install --no-distribution' (or 'wsl --update'), reboot, and re-run this installer."
    }

    if ($platform.Major -eq 10 -and $platform.Build -lt 22000) {
        if (-not (Test-AerialWebView2)) {
            Write-Warning 'Microsoft Edge WebView2 Runtime was not detected. Install it from https://developer.microsoft.com/en-us/microsoft-edge/webview2/ if Aerial fails to open.'
        }
    }

    $baseUrl = $env:AERIAL_RELEASE_URL
    if (-not $baseUrl) {
        if ($Version -eq 'latest') {
            $feedUrl = if ($env:AERIAL_RELEASES_FEED_URL) {
                $env:AERIAL_RELEASES_FEED_URL
            } else {
                'https://github.com/azylman/aerial/releases.atom'
            }
            $feedXml = Invoke-AerialWebRequest -Uri $feedUrl -Headers @{ Accept = 'application/atom+xml' }
            $resolvedVersion = Resolve-DesktopReleaseTag -FeedXml $feedXml
            if (-not $resolvedVersion) {
                throw "no published desktop release found at $feedUrl"
            }
            $baseUrl = "https://github.com/azylman/aerial/releases/download/$resolvedVersion"
        } else {
            $baseUrl = "https://github.com/azylman/aerial/releases/download/$Version"
        }
    }

    $archive = "Aerial-windows-$arch.zip"
    $workDir = Join-Path ([System.IO.Path]::GetTempPath()) ("aerial-install-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $workDir -Force | Out-Null

    try {
        $archivePath = Join-Path $workDir $archive
        $sumsPath = Join-Path $workDir 'SHA256SUMS'

        Invoke-AerialWebRequest -Uri "$baseUrl/$archive" -OutFile $archivePath
        Invoke-AerialWebRequest -Uri "$baseUrl/SHA256SUMS" -OutFile $sumsPath

        $expected = ''
        foreach ($line in (Get-Content -Path $sumsPath)) {
            $trimmed = $line.Trim()
            if (-not $trimmed) { continue }
            $parts = $trimmed -split '\s+', 2
            if ($parts.Length -eq 2) {
                $fileName = $parts[1].TrimStart('*')
                if ($fileName -eq $archive) {
                    $expected = $parts[0].ToLowerInvariant()
                    break
                }
            }
        }
        if (-not $expected) {
            throw "checksum entry missing for $archive"
        }

        $actual = (Get-FileHash -Path $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($actual -ne $expected) {
            throw "checksum mismatch for ${archive}: expected $expected, got $actual"
        }

        $installDir = if ($env:AERIAL_INSTALL_DIR) {
            $env:AERIAL_INSTALL_DIR
        } else {
            Join-Path $env:LOCALAPPDATA 'Programs\Aerial'
        }
        if ([string]::IsNullOrWhiteSpace($installDir)) {
            throw 'install directory cannot be empty'
        }
        $resolvedInstallDir = [System.IO.Path]::GetFullPath($installDir)
        $trimmedInstallDir = $resolvedInstallDir.TrimEnd('\', '/')
        $trimmedRoot = [System.IO.Path]::GetPathRoot($resolvedInstallDir).TrimEnd('\', '/')
        if (-not $trimmedInstallDir -or $trimmedInstallDir -eq $trimmedRoot) {
            throw "refusing to install into root directory: $installDir"
        }

        $stageDir = Join-Path $workDir 'stage'
        New-Item -ItemType Directory -Path $stageDir -Force | Out-Null
        Expand-Archive -Path $archivePath -DestinationPath $stageDir -Force

        Stop-AerialProcess

        $backupDir = ''
        if (Test-Path -Path $installDir) {
            $backupDir = "$trimmedInstallDir.bak." + [Guid]::NewGuid().ToString('N')
            Move-Item -Path $installDir -Destination $backupDir -Force
        }

        try {
            New-Item -ItemType Directory -Path $installDir -Force | Out-Null
            Copy-Item -Path (Join-Path $stageDir '*') -Destination $installDir -Recurse -Force
        } catch {
            if (Test-Path -Path $installDir) {
                Remove-Item -Path $installDir -Recurse -Force -ErrorAction SilentlyContinue
            }
            if ($backupDir -and (Test-Path -Path $backupDir)) {
                Move-Item -Path $backupDir -Destination $installDir -Force -ErrorAction SilentlyContinue
            }
            throw
        }

        if ($backupDir -and (Test-Path -Path $backupDir)) {
            Remove-Item -Path $backupDir -Recurse -Force -ErrorAction SilentlyContinue
        }

        if ($env:AERIAL_SKIP_SHORTCUT -ne '1') {
            New-AerialStartMenuShortcut -InstallDir $installDir
        }

        if ($env:AERIAL_SKIP_OPEN -ne '1') {
            Start-AerialApp -ExePath (Join-Path $installDir 'Aerial.exe')
        }

        Write-Output "Installed Aerial to $installDir"
        Write-Output 'Next steps:'
        Write-Output '  1. Click Start in Aerial to boot the local cluster.'
        Write-Output '  2. Setup Wizard: http://127.0.0.1:30090/setup'
        Write-Output '  3. Console: http://127.0.0.1:30080/console/'
    } finally {
        if (Test-Path -Path $workDir) {
            Remove-Item -Path $workDir -Recurse -Force -ErrorAction SilentlyContinue
        }
    }
}

if ($env:AERIAL_INSTALLER_LIBRARY -ne '1') {
    Install-AerialWindows
}

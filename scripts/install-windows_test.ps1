$ErrorActionPreference = 'Stop'

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$installerPath = Join-Path $scriptDir 'install-windows.ps1'

$tmpRoot = Join-Path ([System.IO.Path]::GetTempPath()) ("aerial-win-test-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmpRoot -Force | Out-Null

function Assert-True {
    param(
        [bool]$Condition,
        [string]$Message
    )
    if (-not $Condition) {
        throw "ASSERTION FAILED: $Message"
    }
}

function New-TestFixture {
    param(
        [string]$Name,
        [string]$Arch = 'amd64'
    )
    $dir = Join-Path $tmpRoot $Name
    $srcDir = Join-Path $dir 'src'
    $releasesDir = Join-Path $dir 'releases'
    $installDir = Join-Path $dir 'install'
    New-Item -ItemType Directory -Path $srcDir, $releasesDir -Force | Out-Null

    Set-Content -Path (Join-Path $srcDir 'Aerial.exe') -Value 'stub-aerial-binary' -NoNewline
    $archiveName = "Aerial-windows-$Arch.zip"
    $archivePath = Join-Path $releasesDir $archiveName
    Compress-Archive -Path (Join-Path $srcDir '*') -DestinationPath $archivePath -Force

    $hash = (Get-FileHash -Path $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    Set-Content -Path (Join-Path $releasesDir 'SHA256SUMS') -Value "$hash  $archiveName"

    return [pscustomobject]@{
        Dir         = $dir
        ReleasesDir = $releasesDir
        InstallDir  = $installDir
        ArchiveName = $archiveName
        FeedPath    = (Join-Path $dir 'releases.atom')
    }
}

function Reset-InstallerEnv {
    foreach ($var in @(
        'AERIAL_VERSION',
        'AERIAL_RELEASE_URL',
        'AERIAL_RELEASES_FEED_URL',
        'AERIAL_INSTALL_DIR',
        'AERIAL_SKIP_SHORTCUT',
        'AERIAL_SKIP_OPEN'
    )) {
        Remove-Item -Path "Env:$var" -ErrorAction SilentlyContinue
    }
}

try {
    $env:AERIAL_INSTALLER_LIBRARY = '1'
    . $installerPath

    $script:MockPlatform = [pscustomobject]@{ Platform = 'Win32NT'; Major = 10; Build = 22631 }
    $script:MockArch = 'X64'
    $script:MockWSL2 = $true
    $script:MockWebView2 = $true
    $script:ActiveFixture = $null
    $script:RequestedUrls = [System.Collections.Generic.List[string]]::new()
    $script:Calls = [System.Collections.Generic.List[string]]::new()

    function Get-AerialWindowsPlatform { return $script:MockPlatform }
    function Get-AerialHostArchitecture { return $script:MockArch }
    function Test-AerialWSL2 { return $script:MockWSL2 }
    function Test-AerialWebView2 { return $script:MockWebView2 }
    function Stop-AerialProcess { $script:Calls.Add('stop') }
    function New-AerialStartMenuShortcut { param([string]$InstallDir) $script:Calls.Add("shortcut:$InstallDir") }
    function Start-AerialApp { param([string]$ExePath) $script:Calls.Add("open:$ExePath") }
    function Invoke-AerialWebRequest {
        param([string]$Uri, [hashtable]$Headers = @{}, [string]$OutFile = '')
        $script:RequestedUrls.Add($Uri)
        if ($env:AERIAL_RELEASES_FEED_URL -and $Uri -eq $env:AERIAL_RELEASES_FEED_URL) {
            return (Get-Content -Path $script:ActiveFixture.FeedPath -Raw)
        }
        $fileName = Split-Path -Leaf $Uri
        $srcFile = Join-Path $script:ActiveFixture.ReleasesDir $fileName
        Copy-Item -Path $srcFile -Destination $OutFile -Force
        return $null
    }

    # 1. Happy path on amd64.
    Reset-InstallerEnv
    $script:ActiveFixture = New-TestFixture -Name 't1' -Arch 'amd64'
    $script:MockPlatform = [pscustomobject]@{ Platform = 'Win32NT'; Major = 10; Build = 22631 }
    $script:MockArch = 'X64'
    $script:MockWSL2 = $true
    $script:RequestedUrls.Clear(); $script:Calls.Clear()
    $env:AERIAL_RELEASE_URL = 'https://example.test'
    $env:AERIAL_INSTALL_DIR = $script:ActiveFixture.InstallDir

    $out = (Install-AerialWindows) -join "`n"
    Assert-True (Test-Path (Join-Path $script:ActiveFixture.InstallDir 'Aerial.exe')) 'Aerial.exe should be extracted'
    Assert-True ($script:Calls -contains 'stop') 'Stop-AerialProcess should be called'
    Assert-True ($script:Calls -contains "shortcut:$($script:ActiveFixture.InstallDir)") 'Shortcut should be created'
    Assert-True ($script:Calls -contains "open:$(Join-Path $script:ActiveFixture.InstallDir 'Aerial.exe')") 'Aerial.exe should be launched'
    Assert-True ($out -match 'http://127\.0\.0\.1:30090/setup') 'Output should include setup URL'
    Assert-True ($out -match 'http://127\.0\.0\.1:30080/console/') 'Output should include console URL'

    # 2. Reject old Windows build (< 19041) without side effects.
    Reset-InstallerEnv
    $script:ActiveFixture = New-TestFixture -Name 't2'
    $script:MockPlatform = [pscustomobject]@{ Platform = 'Win32NT'; Major = 10; Build = 18363 }
    $script:MockArch = 'X64'
    $script:MockWSL2 = $true
    $script:RequestedUrls.Clear(); $script:Calls.Clear()
    $env:AERIAL_RELEASE_URL = 'https://example.test'
    $env:AERIAL_INSTALL_DIR = $script:ActiveFixture.InstallDir

    $threw = $false
    try { Install-AerialWindows | Out-Null } catch { $threw = ($_.Exception.Message -match '19041') }
    Assert-True $threw 'Old Windows build should be rejected'
    Assert-True ($script:Calls.Count -eq 0 -and -not (Test-Path $script:ActiveFixture.InstallDir)) 'No side effects on old Windows build'

    # 3. Reject missing Store WSL2 without side effects.
    Reset-InstallerEnv
    $script:ActiveFixture = New-TestFixture -Name 't3'
    $script:MockPlatform = [pscustomobject]@{ Platform = 'Win32NT'; Major = 10; Build = 19045 }
    $script:MockArch = 'X64'
    $script:MockWSL2 = $false
    $script:RequestedUrls.Clear(); $script:Calls.Clear()
    $env:AERIAL_RELEASE_URL = 'https://example.test'
    $env:AERIAL_INSTALL_DIR = $script:ActiveFixture.InstallDir

    $threw = $false
    try { Install-AerialWindows | Out-Null } catch { $threw = ($_.Exception.Message -match 'wsl --install --no-distribution') }
    Assert-True $threw 'Missing WSL2 should be rejected with guidance'
    Assert-True ($script:Calls.Count -eq 0 -and -not (Test-Path $script:ActiveFixture.InstallDir)) 'No side effects when WSL2 missing'

    # 4. Reject unsupported architecture without side effects.
    Reset-InstallerEnv
    $script:ActiveFixture = New-TestFixture -Name 't4'
    $script:MockPlatform = [pscustomobject]@{ Platform = 'Win32NT'; Major = 10; Build = 22631 }
    $script:MockArch = 'X86'
    $script:MockWSL2 = $true
    $script:RequestedUrls.Clear(); $script:Calls.Clear()
    $env:AERIAL_RELEASE_URL = 'https://example.test'
    $env:AERIAL_INSTALL_DIR = $script:ActiveFixture.InstallDir

    $threw = $false
    try { Install-AerialWindows | Out-Null } catch { $threw = ($_.Exception.Message -match 'unsupported Windows architecture: X86') }
    Assert-True $threw 'Unsupported arch should be rejected'
    Assert-True ($script:Calls.Count -eq 0 -and -not (Test-Path $script:ActiveFixture.InstallDir)) 'No side effects on unsupported arch'

    # 5. Reject SHA-256 mismatch.
    Reset-InstallerEnv
    $script:ActiveFixture = New-TestFixture -Name 't5'
    Set-Content -Path (Join-Path $script:ActiveFixture.ReleasesDir 'SHA256SUMS') -Value ('0' * 64 + '  Aerial-windows-amd64.zip')
    $script:MockPlatform = [pscustomobject]@{ Platform = 'Win32NT'; Major = 10; Build = 22631 }
    $script:MockArch = 'X64'
    $script:MockWSL2 = $true
    $script:RequestedUrls.Clear(); $script:Calls.Clear()
    $env:AERIAL_RELEASE_URL = 'https://example.test'
    $env:AERIAL_INSTALL_DIR = $script:ActiveFixture.InstallDir

    $threw = $false
    try { Install-AerialWindows | Out-Null } catch { $threw = ($_.Exception.Message -match 'checksum mismatch') }
    Assert-True $threw 'SHA-256 mismatch should be rejected'
    Assert-True (-not (Test-Path $script:ActiveFixture.InstallDir)) 'Install dir should not be created on checksum mismatch'

    # 6. Atom feed selects desktop/v0.1.0 while skipping vm/v0.1.0 and prereleases.
    Reset-InstallerEnv
    $script:ActiveFixture = New-TestFixture -Name 't6' -Arch 'arm64'
    Set-Content -Path $script:ActiveFixture.FeedPath -Value '<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.1.0</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.2.0-rc.1</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.1.0</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop-20261209-191529</id></entry></feed>'
    $script:MockPlatform = [pscustomobject]@{ Platform = 'Win32NT'; Major = 10; Build = 22631 }
    $script:MockArch = 'Arm64'
    $script:MockWSL2 = $true
    $script:RequestedUrls.Clear(); $script:Calls.Clear()
    $env:AERIAL_RELEASES_FEED_URL = 'https://github.example.test/releases.atom'
    $env:AERIAL_INSTALL_DIR = $script:ActiveFixture.InstallDir
    $env:AERIAL_SKIP_SHORTCUT = '1'
    $env:AERIAL_SKIP_OPEN = '1'

    Install-AerialWindows | Out-Null
    Assert-True ($script:RequestedUrls -contains 'https://github.example.test/releases.atom') 'Should fetch Atom feed'
    Assert-True ($script:RequestedUrls -contains 'https://github.com/azylman/aerial/releases/download/desktop/v0.1.0/Aerial-windows-arm64.zip') 'Should download desktop/v0.1.0 arm64 zip'
    Assert-True ($script:RequestedUrls -contains 'https://github.com/azylman/aerial/releases/download/desktop/v0.1.0/SHA256SUMS') 'Should download desktop/v0.1.0 SHA256SUMS'
    Assert-True (-not ($script:Calls -like 'shortcut:*')) 'Shortcut should be skipped when AERIAL_SKIP_SHORTCUT=1'
    Assert-True (-not ($script:Calls -like 'open:*')) 'Launch should be skipped when AERIAL_SKIP_OPEN=1'

    # 7. Atom feed falls back to legacy desktop-* when no desktop/v* exists.
    Reset-InstallerEnv
    $script:ActiveFixture = New-TestFixture -Name 't7'
    Set-Content -Path $script:ActiveFixture.FeedPath -Value '<feed><entry><id>tag:github.com,2008:Repository/1348066760/vm-20261209-234509</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop-20261209-191529</id></entry></feed>'
    $script:MockPlatform = [pscustomobject]@{ Platform = 'Win32NT'; Major = 10; Build = 22631 }
    $script:MockArch = 'X64'
    $script:MockWSL2 = $true
    $script:RequestedUrls.Clear(); $script:Calls.Clear()
    $env:AERIAL_RELEASES_FEED_URL = 'https://github.example.test/releases.atom'
    $env:AERIAL_INSTALL_DIR = $script:ActiveFixture.InstallDir
    $env:AERIAL_SKIP_SHORTCUT = '1'
    $env:AERIAL_SKIP_OPEN = '1'

    Install-AerialWindows | Out-Null
    Assert-True ($script:RequestedUrls -contains 'https://github.com/azylman/aerial/releases/download/desktop-20261209-191529/Aerial-windows-amd64.zip') 'Should fall back to legacy desktop-* tag'

    # 8. Explicit AERIAL_VERSION bypasses Atom feed.
    Reset-InstallerEnv
    $script:ActiveFixture = New-TestFixture -Name 't8'
    Set-Content -Path $script:ActiveFixture.FeedPath -Value '<feed/>'
    $script:MockPlatform = [pscustomobject]@{ Platform = 'Win32NT'; Major = 10; Build = 22631 }
    $script:MockArch = 'X64'
    $script:MockWSL2 = $true
    $script:RequestedUrls.Clear(); $script:Calls.Clear()
    $env:AERIAL_RELEASES_FEED_URL = 'https://github.example.test/releases.atom'
    $env:AERIAL_VERSION = 'desktop/v0.1.0'
    $env:AERIAL_INSTALL_DIR = $script:ActiveFixture.InstallDir
    $env:AERIAL_SKIP_SHORTCUT = '1'
    $env:AERIAL_SKIP_OPEN = '1'

    Install-AerialWindows | Out-Null
    Assert-True (-not ($script:RequestedUrls -contains 'https://github.example.test/releases.atom')) 'Explicit version should bypass Atom feed'
    Assert-True ($script:RequestedUrls -contains 'https://github.com/azylman/aerial/releases/download/desktop/v0.1.0/Aerial-windows-amd64.zip') 'Explicit version should download exact tag'

    # 9. Fail cleanly when no matching desktop release is present.
    Reset-InstallerEnv
    $script:ActiveFixture = New-TestFixture -Name 't9'
    Set-Content -Path $script:ActiveFixture.FeedPath -Value '<feed><entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.1.0</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.1.0-rc.1</id></entry></feed>'
    $script:MockPlatform = [pscustomobject]@{ Platform = 'Win32NT'; Major = 10; Build = 22631 }
    $script:MockArch = 'X64'
    $script:MockWSL2 = $true
    $script:RequestedUrls.Clear(); $script:Calls.Clear()
    $env:AERIAL_RELEASES_FEED_URL = 'https://github.example.test/releases.atom'
    $env:AERIAL_INSTALL_DIR = $script:ActiveFixture.InstallDir

    $threw = $false
    try { Install-AerialWindows | Out-Null } catch { $threw = ($_.Exception.Message -match 'no published desktop release found') }
    Assert-True $threw 'Missing desktop release should fail cleanly'
    Assert-True ($script:Calls.Count -eq 0 -and -not (Test-Path $script:ActiveFixture.InstallDir)) 'No side effects when no release found'

    Write-Output 'PASS: install-windows_test.ps1'
} finally {
    Reset-InstallerEnv
    Remove-Item -Path 'Env:AERIAL_INSTALLER_LIBRARY' -ErrorAction SilentlyContinue
    if (Test-Path -Path $tmpRoot) {
        Remove-Item -Path $tmpRoot -Recurse -Force -ErrorAction SilentlyContinue
    }
}

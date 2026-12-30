param(
    [string]$Arch = 'amd64',
    [string]$OutDir = 'apps/desktop/dist'
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

if ($Arch -ne 'amd64') {
    throw "unsupported architecture: $Arch (only amd64 is supported)"
}

$version = if ([string]::IsNullOrWhiteSpace($env:AERIAL_VERSION)) { '0.1.0' } else { $env:AERIAL_VERSION }

$rootDir = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$desktopDir = Join-Path $rootDir 'apps/desktop'

$absOut = if ([System.IO.Path]::IsPathRooted($OutDir)) { $OutDir } else { Join-Path $rootDir $OutDir }
New-Item -ItemType Directory -Path $absOut -Force | Out-Null

$workDir = Join-Path ([System.IO.Path]::GetTempPath()) ("aerial-bundle-win-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $workDir -Force | Out-Null

try {
    $pnpmExe = Get-Command pnpm -ErrorAction SilentlyContinue
    Push-Location $rootDir
    try {
        if ($null -ne $pnpmExe) {
            & pnpm install --frozen-lockfile --filter aerial-desktop-ui...
            if ($LASTEXITCODE -ne 0) { throw "pnpm install failed with exit code $LASTEXITCODE" }
            & pnpm --filter aerial-desktop-ui build
            if ($LASTEXITCODE -ne 0) { throw "pnpm build failed with exit code $LASTEXITCODE" }
        } else {
            & npx --yes pnpm@latest-10 install --frozen-lockfile --filter aerial-desktop-ui...
            if ($LASTEXITCODE -ne 0) { throw "npx pnpm install failed with exit code $LASTEXITCODE" }
            & npx --yes pnpm@latest-10 --filter aerial-desktop-ui build
            if ($LASTEXITCODE -ne 0) { throw "npx pnpm build failed with exit code $LASTEXITCODE" }
        }
    } finally {
        Pop-Location
    }

    $stagingDir = Join-Path $workDir 'staging'
    New-Item -ItemType Directory -Path $stagingDir -Force | Out-Null
    $exePath = Join-Path $stagingDir 'Aerial.exe'

    $prevGOOS = $env:GOOS
    $prevGOARCH = $env:GOARCH
    $prevCGO = $env:CGO_ENABLED
    Push-Location $desktopDir
    try {
        $env:GOOS = 'windows'
        $env:GOARCH = $Arch
        $env:CGO_ENABLED = '0'
        & go build -tags production -ldflags "-s -w -H windowsgui -X main.releaseVersion=$version" -o $exePath .
        if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }
    } finally {
        $env:GOOS = $prevGOOS
        $env:GOARCH = $prevGOARCH
        $env:CGO_ENABLED = $prevCGO
        Pop-Location
    }

    $archiveName = "Aerial-windows-$Arch.zip"
    $archivePath = Join-Path $absOut $archiveName
    if (Test-Path $archivePath) {
        Remove-Item -Path $archivePath -Force
    }
    Compress-Archive -Path (Join-Path $stagingDir 'Aerial.exe') -DestinationPath $archivePath -Force

    $hash = (Get-FileHash -Path $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    $sumsPath = Join-Path $absOut 'SHA256SUMS'
    Add-Content -Path $sumsPath -Value "$hash  $archiveName"
} finally {
    if (Test-Path $workDir) {
        Remove-Item -Path $workDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}

<#
.SYNOPSIS
    Generates and validates the Windows Package Manager (winget-pkgs) manifest files for Patchwork.
.DESCRIPTION
    Downloads the latest (or specified) release assets from GitHub (pw.exe and pw-arm64.exe),
    computes their SHA256 hashes, writes the multi-file Winget v1.12.0 manifests under
    winget/manifests/k/KaranBanwasi/Patchwork/<version>/, and runs `winget validate`.
.PARAMETER Version
    Optional version string (e.g. "0.0.22" or "v0.0.22"). If omitted, queries the latest GitHub release.
#>
param(
    [string]$Version = ""
)

$ErrorActionPreference = "Stop"

try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]'Tls12, Tls13'
} catch {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
}

$repo = "karan-banwasi/Patchwork"
$pkgId = "KaranBanwasi.Patchwork"

$token = if ($env:GH_TOKEN) { $env:GH_TOKEN } elseif ($env:GITHUB_TOKEN) { $env:GITHUB_TOKEN } else { "" }
$headers = @{ "User-Agent" = "Patchwork-Manifest-Generator" }
if ($token) {
    $headers["Authorization"] = "Bearer $token"
}

if (-not $Version) {
    Write-Host "Fetching latest release from GitHub ($repo)..." -ForegroundColor Cyan
    $rel = Invoke-RestMethod -Uri "https://api.github.com/repos/$repo/releases/latest" -Headers $headers -UseBasicParsing
    $Version = $rel.tag_name
}

$tag = if ($Version.StartsWith("v")) { $Version } else { "v$Version" }
$verClean = $Version.TrimStart("v")

$urlX64 = "https://github.com/$repo/releases/download/$tag/pw.exe"
$urlArm64 = "https://github.com/$repo/releases/download/$tag/pw-arm64.exe"
$urlSums = "https://github.com/$repo/releases/download/$tag/SHA256SUMS"

$tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) "patchwork-winget-$verClean-$([Guid]::NewGuid().ToString('N').Substring(0,8))"
New-Item -ItemType Directory -Force -Path $tmpDir | Out-Null

$x64File = Join-Path $tmpDir "pw.exe"
$arm64File = Join-Path $tmpDir "pw-arm64.exe"
$sumsFile = Join-Path $tmpDir "SHA256SUMS"

try {
    Write-Host "Downloading $tag assets and SHA256SUMS..." -ForegroundColor Cyan
    Invoke-WebRequest -Uri $urlX64 -OutFile $x64File -Headers $headers -UseBasicParsing
    Invoke-WebRequest -Uri $urlArm64 -OutFile $arm64File -Headers $headers -UseBasicParsing
    Invoke-WebRequest -Uri $urlSums -OutFile $sumsFile -Headers $headers -UseBasicParsing

    $sumsContent = Get-Content -Path $sumsFile -Raw
    $matchX64 = [regex]::Match($sumsContent, '(?m)^([A-Fa-f0-9]{64})\s+\*?(?:\.[\/\\])?pw\.exe\s*$')
    $matchArm64 = [regex]::Match($sumsContent, '(?m)^([A-Fa-f0-9]{64})\s+\*?(?:\.[\/\\])?pw-arm64\.exe\s*$')
    if (-not $matchX64.Success -or -not $matchArm64.Success) {
        throw "Could not find expected pw.exe and pw-arm64.exe checksums in SHA256SUMS."
    }
    $expectedX64 = $matchX64.Groups[1].Value.ToUpper()
    $expectedArm64 = $matchArm64.Groups[1].Value.ToUpper()

    $shaX64 = (Get-FileHash -Path $x64File -Algorithm SHA256).Hash.ToUpper()
    $shaArm64 = (Get-FileHash -Path $arm64File -Algorithm SHA256).Hash.ToUpper()

    if ($shaX64 -ne $expectedX64) {
        throw "SHA256 verification failed for pw.exe (expected $expectedX64, got $shaX64)."
    }
    if ($shaArm64 -ne $expectedArm64) {
        throw "SHA256 verification failed for pw-arm64.exe (expected $expectedArm64, got $shaArm64)."
    }
} finally {
    Remove-Item -Path $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
}

Write-Host "  x64 SHA256:   $shaX64" -ForegroundColor Green
Write-Host "  arm64 SHA256: $shaArm64" -ForegroundColor Green

$manifestDir = Join-Path $PSScriptRoot "manifests\k\KaranBanwasi\Patchwork\$verClean"
New-Item -ItemType Directory -Force -Path $manifestDir | Out-Null

$versionYaml = @"
# yaml-language-server: `$schema=https://aka.ms/winget-manifest.version.1.12.0.schema.json

PackageIdentifier: $pkgId
PackageVersion: $verClean
DefaultLocale: en-US
ManifestType: version
ManifestVersion: 1.12.0
"@

$localeYaml = @"
# yaml-language-server: `$schema=https://aka.ms/winget-manifest.defaultLocale.1.12.0.schema.json

PackageIdentifier: $pkgId
PackageVersion: $verClean
PackageLocale: en-US
Publisher: Karan Banwasi
PublisherUrl: https://github.com/karan-banwasi
PublisherSupportUrl: https://github.com/karan-banwasi/Patchwork/issues
PrivacyUrl: https://github.com/karan-banwasi/Patchwork/blob/main/PRIVACY.md
Author: Karan Banwasi
PackageName: Patchwork
PackageUrl: https://github.com/karan-banwasi/Patchwork
License: MIT
LicenseUrl: https://github.com/karan-banwasi/Patchwork/blob/main/LICENSE
Copyright: Copyright (c) Karan Banwasi
ShortDescription: A fast cross-platform CLI utility to check, pin, and upgrade packages across 24 package managers.
Description: Patchwork (pw) is a cross-platform CLI utility for Windows, macOS, and Linux that concurrently checks, pins, exports, rolls back, and interactively upgrades packages across 24 supported package managers (including Winget, Scoop, Chocolatey, PSResource, Homebrew, Mac App Store, APT, DNF, Pacman, Zypper, Flatpak, Snap, npm, pnpm, Bun, .NET tools, uv, pipx, Cargo, rustup, RubyGems, mise, asdf, and VS Code extensions).
Moniker: patchwork
Tags:
  - cli
  - package-manager
  - updater
  - winget
  - scoop
  - chocolatey
  - patchwork
ReleaseNotesUrl: https://github.com/karan-banwasi/Patchwork/releases/tag/$tag
ManifestType: defaultLocale
ManifestVersion: 1.12.0
"@

$installerYaml = @"
# yaml-language-server: `$schema=https://aka.ms/winget-manifest.installer.1.12.0.schema.json

PackageIdentifier: $pkgId
PackageVersion: $verClean
InstallerType: portable
Commands:
  - pw
Installers:
  - Architecture: x64
    InstallerUrl: $urlX64
    InstallerSha256: $shaX64
  - Architecture: arm64
    InstallerUrl: $urlArm64
    InstallerSha256: $shaArm64
ManifestType: installer
ManifestVersion: 1.12.0
"@

$utf8NoBom = [System.Text.UTF8Encoding]::new($false)
[System.IO.File]::WriteAllText((Join-Path $manifestDir "$pkgId.yaml"), ($versionYaml -replace "`r`n", "`n") + "`n", $utf8NoBom)
[System.IO.File]::WriteAllText((Join-Path $manifestDir "$pkgId.locale.en-US.yaml"), ($localeYaml -replace "`r`n", "`n") + "`n", $utf8NoBom)
[System.IO.File]::WriteAllText((Join-Path $manifestDir "$pkgId.installer.yaml"), ($installerYaml -replace "`r`n", "`n") + "`n", $utf8NoBom)

# Also update template manifests in winget/ root
[System.IO.File]::WriteAllText((Join-Path $PSScriptRoot "$pkgId.yaml"), ($versionYaml -replace "`r`n", "`n") + "`n", $utf8NoBom)
[System.IO.File]::WriteAllText((Join-Path $PSScriptRoot "$pkgId.locale.en-US.yaml"), ($localeYaml -replace "`r`n", "`n") + "`n", $utf8NoBom)
[System.IO.File]::WriteAllText((Join-Path $PSScriptRoot "$pkgId.installer.yaml"), ($installerYaml -replace "`r`n", "`n") + "`n", $utf8NoBom)

Write-Host "`nGenerated manifests in: $manifestDir" -ForegroundColor Cyan

if (Get-Command winget -ErrorAction SilentlyContinue) {
    Write-Host "Validating manifests with 'winget validate'..." -ForegroundColor Cyan
    $global:LASTEXITCODE = 0
    & winget validate --manifest $manifestDir
    if ($LASTEXITCODE -ne 0) {
        Write-Error "winget validate failed with exit code $LASTEXITCODE."
        exit $LASTEXITCODE
    }
}

# Install script for Patchwork (pw)
[CmdletBinding()]
param(
    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA "Programs\Patchwork\bin"),
    [string]$Repo = "karan-banwasi/Patchwork",
    [switch]$FunctionsOnly,
    [switch]$SkipAttestation,
    [switch]$RequireAttestation,
    [switch]$SelfSign
)

# Force TLS 1.2 / TLS 1.3 for GitHub compatibility on Windows PowerShell
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]'Tls12, Tls13'
} catch {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
}

function Get-ExpectedChecksum {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory = $true)]
        [string]$Content,
        [Parameter(Mandatory = $true)]
        [string]$AssetName,
        [Parameter(Mandatory = $true)]
        [string]$WingetArch
    )

    # 1. Primary: SHA256SUMS format (<64-hex>  <filename>)
    $shaSumsPattern = '(?m)^([A-Fa-f0-9]{64})\s+\*?(?:\.[\/\\])?' + [regex]::Escape($AssetName) + '\s*$'
    $matchSha = [regex]::Match($Content, $shaSumsPattern)
    if ($matchSha.Success) {
        return $matchSha.Groups[1].Value.ToUpper()
    }

    # 2. Fallback: Winget installer YAML format (Architecture: <arch> ... InstallerSha256: <hash>)
    $yamlPattern = "(?ms)Architecture:\s*" + [regex]::Escape($WingetArch) + "\b.*?InstallerSha256:\s*([A-Fa-f0-9]{64})"
    $matchYaml = [regex]::Match($Content, $yamlPattern)
    if ($matchYaml.Success) {
        return $matchYaml.Groups[1].Value.ToUpper()
    }

    return $null
}

function Test-AttestationProvenance {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory = $true)]
        [string]$BinaryPath,
        [Parameter(Mandatory = $true)]
        [string]$Repo,
        [string]$SignerWorkflow,
        [string]$BundleUrl = "",
        [hashtable]$Headers = @{},
        [switch]$SkipAttestation,
        [switch]$RequireAttestation,
        [bool]$HasGh = [bool](Get-Command gh -ErrorAction SilentlyContinue),
        [bool]$HasCosign = [bool](Get-Command cosign -ErrorAction SilentlyContinue),
        [scriptblock]$GhRunner = {
            param($RunnerArgs)
            $prevEap = $ErrorActionPreference
            $ErrorActionPreference = 'Continue'
            try {
                $out = & gh @RunnerArgs 2>&1
                $code = if ($null -ne $global:LASTEXITCODE) { $global:LASTEXITCODE } elseif ($null -ne $LASTEXITCODE) { $LASTEXITCODE } else { 0 }
                return [PSCustomObject]@{
                    Output = ($out | Out-String).Trim()
                    ExitCode = $code
                }
            } finally {
                $ErrorActionPreference = $prevEap
            }
        },
        [scriptblock]$CosignRunner = {
            param($BundlePath, $IdentityRegex, $TargetPath)
            $prevEap = $ErrorActionPreference
            $ErrorActionPreference = 'Continue'
            try {
                $out = & cosign verify-blob --bundle $BundlePath --certificate-identity-regexp $IdentityRegex --certificate-oidc-issuer https://token.actions.githubusercontent.com $TargetPath 2>&1
                $code = if ($null -ne $global:LASTEXITCODE) { $global:LASTEXITCODE } elseif ($null -ne $LASTEXITCODE) { $LASTEXITCODE } else { 0 }
                return [PSCustomObject]@{
                    Output = ($out | Out-String).Trim()
                    ExitCode = $code
                }
            } finally {
                $ErrorActionPreference = $prevEap
            }
        },
        [scriptblock]$DownloadFile = {
            param($Uri, $OutFile, $RequestHeaders)
            Invoke-WebRequest -Uri $Uri -OutFile $OutFile -Headers $RequestHeaders -UseBasicParsing | Out-Null
        }
    )

    if ($SkipAttestation -and $RequireAttestation) {
        throw "Cannot specify both -SkipAttestation and -RequireAttestation."
    }

    if ($SkipAttestation) {
        Write-Warning "Skipping build provenance attestation verification (-SkipAttestation)."
        return $true
    }

    if (-not $HasGh) {
        if ($RequireAttestation) {
            throw "Attestation verification required (-RequireAttestation), but GitHub CLI ('gh') is not installed or available on PATH."
        }
        if (-not $HasCosign -or -not $BundleUrl) {
            throw "Install gh or cosign to verify the release. -SkipAttestation explicitly disables verification."
        }
        if ($BundleUrl -notmatch '^https://') {
            throw "Refusing non-HTTPS signature bundle URL: $BundleUrl"
        }
        $bundle = "$BinaryPath.sigstore.json"
        try {
            & $DownloadFile $BundleUrl $bundle $Headers
            $identity = '^https://github[.]com/(?i:' + [regex]::Escape($Repo) + ')/[.]github/workflows/release[.]yml@(refs/heads/main|refs/tags/v.*)$'
            $cosignRes = & $CosignRunner $bundle $identity $BinaryPath
            $cosignCode = 0
            if ($cosignRes -is [PSCustomObject] -and ($null -ne $cosignRes.PSObject.Properties['ExitCode'])) {
                $cosignCode = [int]$cosignRes.ExitCode
            } elseif ($null -ne $global:LASTEXITCODE) {
                $cosignCode = [int]$global:LASTEXITCODE
            } elseif ($null -ne $LASTEXITCODE) {
                $cosignCode = [int]$LASTEXITCODE
            }
            if ($cosignCode -ne 0) {
                throw "Release signature verification failed."
            }
        } finally { Remove-Item -LiteralPath $bundle -Force -ErrorAction SilentlyContinue }
        return $true
    }

    $verifyArgs = @("attestation", "verify", $BinaryPath, "--repo", $Repo)
    if ($SignerWorkflow) {
        $verifyArgs += @("--signer-workflow", $SignerWorkflow)
    }

    Write-Host "Verifying GitHub build provenance attestation..." -ForegroundColor Cyan
    $result = & $GhRunner $verifyArgs

    $runnerExitCode = 0
    $detail = ""

    if ($result -is [PSCustomObject] -and ($null -ne $result.PSObject.Properties['ExitCode'])) {
        $runnerExitCode = [int]$result.ExitCode
        $detail = if ($null -ne $result.PSObject.Properties['Output']) { [string]$result.Output } else { "" }
    } elseif ($result -is [int]) {
        $runnerExitCode = [int]$result
        $detail = ""
    } elseif ($result -is [System.Collections.IEnumerable] -and -not ($result -is [string]) -and ($result.Count -gt 0) -and ($result[-1] -is [int])) {
        $runnerExitCode = [int]$result[-1]
        $detail = ($result[0..($result.Count - 2)] | Out-String).Trim()
    } else {
        $runnerExitCode = if ($null -ne $global:LASTEXITCODE) { $global:LASTEXITCODE } else { $LASTEXITCODE }
        $detail = ($result | Out-String).Trim()
    }

    if ($runnerExitCode -ne 0) {
        throw "SECURITY WARNING: GitHub build provenance attestation verification failed.`nError: $detail`nRefusing to install unverified binary. (Pass -SkipAttestation to bypass if you trust this binary.)"
    }

    Write-Host "Verified GitHub build provenance attestation." -ForegroundColor Green
    return $true
}

function Set-LocalCodeSignature {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory = $true)]
        [string]$BinaryPath,
        [bool]$IsElevated = (([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator))
    )

    if (-not $IsElevated) {
        throw "Using -SelfSign requires running PowerShell as Administrator to install and trust a local code-signing certificate."
    }

    $certSubject = "CN=Patchwork Local Code Signing"
    $cert = Get-ChildItem -Path "Cert:\LocalMachine\My" -CodeSigningCert -ErrorAction SilentlyContinue |
        Where-Object { $_.Subject -eq $certSubject -and $_.HasPrivateKey -and $_.NotAfter -gt (Get-Date).AddDays(1) } |
        Select-Object -First 1

    if (-not $cert) {
        Write-Host "Creating local code-signing certificate ($certSubject)..." -ForegroundColor Cyan
        $cert = New-SelfSignedCertificate -Type CodeSigningCert -Subject $certSubject -CertStoreLocation "Cert:\LocalMachine\My" -NotAfter (Get-Date).AddYears(5)
    }

    foreach ($storeName in @("Root", "TrustedPublisher")) {
        $store = New-Object System.Security.Cryptography.X509Certificates.X509Store($storeName, [System.Security.Cryptography.X509Certificates.StoreLocation]::LocalMachine)
        $store.Open([System.Security.Cryptography.X509Certificates.OpenFlags]::ReadWrite)
        try {
            $existing = $store.Certificates.Find([System.Security.Cryptography.X509Certificates.X509FindType]::FindByThumbprint, $cert.Thumbprint, $false)
            if ($existing.Count -eq 0) {
                $store.Add($cert)
            }
        } finally {
            $store.Close()
        }
    }

    $sig = Set-AuthenticodeSignature -FilePath $BinaryPath -Certificate $cert -HashAlgorithm SHA256
    if ($sig.Status -ne 'Valid') {
        throw "Failed to Authenticode-sign '$BinaryPath' (Status: $($sig.Status), Message: $($sig.StatusMessage))."
    }
    Write-Host "Locally Authenticode-signed $BinaryPath ($certSubject)." -ForegroundColor Green
}

function Update-UserPathRegistry {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory = $true)]
        [string]$InstallDir,
        [hashtable]$MockRegistry = $null,
        [switch]$SkipBroadcast
    )

    $normalizedTarget = ([Environment]::ExpandEnvironmentVariables($InstallDir)).Trim().TrimEnd('\')
    $rawUserPath = ""
    $valueKind = [Microsoft.Win32.RegistryValueKind]::ExpandString

    $key = $null
    $updated = $false
    try {
        if ($null -ne $MockRegistry) {
            if ($MockRegistry.ContainsKey("Value") -and $null -ne $MockRegistry["Value"]) {
                $rawUserPath = [string]$MockRegistry["Value"]
            }
            if ($MockRegistry.ContainsKey("Kind") -and $null -ne $MockRegistry["Kind"]) {
                $existingKind = [Microsoft.Win32.RegistryValueKind]$MockRegistry["Kind"]
                if ($existingKind -eq [Microsoft.Win32.RegistryValueKind]::ExpandString -or $existingKind -eq [Microsoft.Win32.RegistryValueKind]::String) {
                    $valueKind = $existingKind
                }
            }
        } else {
            $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment", $true)
            if (-not $key) {
                $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey("Environment")
            }
            $existingRaw = $key.GetValue("Path", $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            if ($null -ne $existingRaw) {
                $rawUserPath = [string]$existingRaw
                try {
                    $existingKind = $key.GetValueKind("Path")
                    if ($existingKind -eq [Microsoft.Win32.RegistryValueKind]::ExpandString -or $existingKind -eq [Microsoft.Win32.RegistryValueKind]::String) {
                        $valueKind = $existingKind
                    }
                } catch {
                    $valueKind = [Microsoft.Win32.RegistryValueKind]::ExpandString
                }
            }
        }

        $entries = @($rawUserPath -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
        $alreadyPresent = $false
        foreach ($entry in $entries) {
            $expanded = ([Environment]::ExpandEnvironmentVariables($entry)).Trim().TrimEnd('\')
            if ($expanded -ieq $normalizedTarget) {
                $alreadyPresent = $true
                break
            }
        }

        if (-not $alreadyPresent) {
            Write-Host "Adding $InstallDir to User PATH..." -ForegroundColor Yellow
            $cleanUserPath = $rawUserPath.TrimEnd(';')
            $newUserPath = if ([string]::IsNullOrWhiteSpace($cleanUserPath)) { $InstallDir } else { "$cleanUserPath;$InstallDir" }
            if ($null -ne $MockRegistry) {
                $MockRegistry["Value"] = $newUserPath
                $MockRegistry["Kind"] = $valueKind
            } else {
                $key.SetValue("Path", $newUserPath, $valueKind)
            }
            $updated = $true
        }
    } finally {
        if ($key) {
            $key.Dispose()
        }
    }

    if ($updated -and -not $SkipBroadcast) {
        $procEntries = @($env:PATH -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
        $inProc = $false
        foreach ($entry in $procEntries) {
            if ($entry.Trim().TrimEnd('\') -ieq $normalizedTarget) {
                $inProc = $true
                break
            }
        }
        if (-not $inProc) {
            $env:PATH = if ([string]::IsNullOrWhitespace($env:PATH)) { $InstallDir } else { "$($env:PATH.TrimEnd(';'));$InstallDir" }
        }

        # Broadcast WM_SETTINGCHANGE so running terminal windows update environment without restarting
        try {
            if (-not ('Win32.NativeMethods' -as [type])) {
                Add-Type -Namespace Win32 -Name NativeMethods -MemberDefinition @"
                    [DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Auto)]
                    public static extern IntPtr SendMessageTimeout(
                        IntPtr hWnd, uint Msg, UIntPtr wParam, string lParam,
                        uint fuFlags, uint uTimeout, out UIntPtr lpdwResult);
"@
            }
            $HWND_BROADCAST = [IntPtr]0xffff
            $WM_SETTINGCHANGE = 0x001A
            $SMTO_ABORTIFHUNG = 0x0002
            $result = [UIntPtr]::Zero
            [Win32.NativeMethods]::SendMessageTimeout($HWND_BROADCAST, $WM_SETTINGCHANGE, [UIntPtr]::Zero, "Environment", $SMTO_ABORTIFHUNG, 5000, [ref]$result) | Out-Null
        } catch {
            # Ignore notification failures if P/Invoke is restricted
        }

        Write-Host "PATH updated successfully." -ForegroundColor Green
    }

    return $updated
}

# If dot-sourced or called with -FunctionsOnly, return early after defining functions
if ($FunctionsOnly -or $MyInvocation.InvocationName -eq '.') {
    return
}

$ErrorActionPreference = "Stop"

# Early parameter validation and preflight checks before any network or file operations
if ($SkipAttestation -and $RequireAttestation) {
    Write-Error "Cannot specify both -SkipAttestation and -RequireAttestation."
    exit 1
}

$hasGh = [bool](Get-Command gh -ErrorAction SilentlyContinue)
$hasCosign = [bool](Get-Command cosign -ErrorAction SilentlyContinue)
if (-not $SkipAttestation) {
    if ($RequireAttestation -and -not $hasGh) {
        Write-Error "Attestation verification required (-RequireAttestation), but GitHub CLI ('gh') is not installed or available on PATH."
        exit 1
    }
    if (-not $hasGh -and -not $hasCosign) {
        Write-Error "Install gh or cosign to verify the release. -SkipAttestation explicitly disables verification."
        exit 1
    }
}

$repo = $Repo
$installDir = $InstallDir
$exePath = Join-Path $installDir "pw.exe"
$shaSumsName = "SHA256SUMS"
$legacyManifestName = "KaranBanwasi.Patchwork.installer.yaml"

# Detect System Architecture (amd64 vs arm64)
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64" -or $env:PROCESSOR_ARCHITEW6432 -eq "ARM64") { "arm64" } else { "amd64" }
$assetName = if ($arch -eq "arm64") { "pw-arm64.exe" } else { "pw.exe" }
$wingetArch = if ($arch -eq "arm64") { "arm64" } else { "x64" }

# Warn (do not delete) if a developer build exists in ~\go\bin\pw.exe
$goBinExe = Join-Path $env:USERPROFILE "go\bin\pw.exe"
if (Test-Path -Path $goBinExe) {
    Write-Warning "$goBinExe may shadow the installed pw.exe on PATH; remove it if it is an old dev build."
}

# Ensure target directory exists without removing any existing installation prior to verification
if (-not (Test-Path -Path $installDir)) {
    New-Item -ItemType Directory -Force -Path $installDir | Out-Null
}

$tmpId = [guid]::NewGuid().ToString("N")
$tmpExe = Join-Path $env:TEMP "pw-$tmpId.exe"
$tmpManifest = Join-Path $env:TEMP "pw-$tmpId.manifest"

Write-Host "Installing Patchwork (pw) for $arch..." -ForegroundColor Cyan

$downloaded = $false
$exeAsset = $null
$headers = @{}

# 1. Try downloading latest stable release via GitHub CLI
if ($hasGh) {
    $ghTmpDir = Join-Path $env:TEMP "pw-gh-$tmpId"
    $prevEap = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    try {
        New-Item -ItemType Directory -Path $ghTmpDir -Force | Out-Null
        Write-Host "Attempting download of latest release via GitHub CLI..." -ForegroundColor Cyan
        # Try downloading binary + SHA256SUMS first
        $global:LASTEXITCODE = 0
        & gh release download -R $repo -p $assetName -p $shaSumsName -D $ghTmpDir 2>&1 | Out-Null
        $ghAssetPath = Join-Path $ghTmpDir $assetName
        $ghShaPath = Join-Path $ghTmpDir $shaSumsName
        if ($LASTEXITCODE -eq 0 -and (Test-Path -Path $ghAssetPath) -and (Test-Path -Path $ghShaPath)) {
            Move-Item -Path $ghAssetPath -Destination $tmpExe -Force
            Move-Item -Path $ghShaPath -Destination $tmpManifest -Force
            $downloaded = $true
        } else {
            # Fallback: try downloading binary + legacy Winget manifest
            $global:LASTEXITCODE = 0
            & gh release download -R $repo -p $assetName -p $legacyManifestName -D $ghTmpDir 2>&1 | Out-Null
            $ghLegacyPath = Join-Path $ghTmpDir $legacyManifestName
            if ($LASTEXITCODE -eq 0 -and (Test-Path -Path $ghAssetPath) -and (Test-Path -Path $ghLegacyPath)) {
                Move-Item -Path $ghAssetPath -Destination $tmpExe -Force
                Move-Item -Path $ghLegacyPath -Destination $tmpManifest -Force
                $downloaded = $true
            }
        }
    } catch {
        Write-Verbose "GitHub CLI download did not succeed ($($_.Exception.Message)); falling back to REST API."
    } finally {
        $ErrorActionPreference = $prevEap
        Remove-Item -Path $ghTmpDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}

# 2. Try REST download of latest stable release (/releases/latest excludes drafts and prereleases)
if (-not $downloaded) {
    $token = if ($env:GH_TOKEN) { $env:GH_TOKEN } elseif ($env:GITHUB_TOKEN) { $env:GITHUB_TOKEN } else { "" }
    $headers = @{ "User-Agent" = "PatchworkInstaller" }
    if ($token) {
        $headers["Authorization"] = "Bearer $token"
    }

    try {
        $rel = Invoke-RestMethod -Uri "https://api.github.com/repos/$repo/releases/latest" -Headers $headers -UseBasicParsing
        if ($rel.draft -or $rel.prerelease) {
            throw "Release $($rel.tag_name) is a draft or prerelease."
        }
        $exeAsset = $rel.assets | Where-Object { $_.name -eq $assetName } | Select-Object -First 1
        if (-not $exeAsset) {
            throw "Release $($rel.tag_name) does not contain asset '$assetName'."
        }

        $shaSumsAsset = $rel.assets | Where-Object { $_.name -eq $shaSumsName } | Select-Object -First 1
        $legacyManAsset = $rel.assets | Where-Object { $_.name -eq $legacyManifestName } | Select-Object -First 1

        $manAsset = if ($shaSumsAsset) { $shaSumsAsset } else { $legacyManAsset }
        if (-not $manAsset) {
            throw "Release $($rel.tag_name) does not contain a checksum manifest ('$shaSumsName' or '$legacyManifestName')."
        }

        Write-Host "Downloading release $($rel.tag_name) from GitHub..." -ForegroundColor Cyan

        if ($token -and $exeAsset.url -and $manAsset.url) {
            $apiHeaders = @{
                "User-Agent"    = "PatchworkInstaller"
                "Authorization" = "Bearer $token"
                "Accept"        = "application/octet-stream"
            }
            Invoke-WebRequest -Uri $exeAsset.url -OutFile $tmpExe -Headers $apiHeaders -UseBasicParsing
            Invoke-WebRequest -Uri $manAsset.url -OutFile $tmpManifest -Headers $apiHeaders -UseBasicParsing
        } else {
            Invoke-WebRequest -Uri $exeAsset.browser_download_url -OutFile $tmpExe -Headers $headers -UseBasicParsing
            Invoke-WebRequest -Uri $manAsset.browser_download_url -OutFile $tmpManifest -Headers $headers -UseBasicParsing
        }
        $downloaded = $true
    } catch {
        if (Test-Path -Path $tmpExe) { Remove-Item -Path $tmpExe -Force -ErrorAction SilentlyContinue }
        if (Test-Path -Path $tmpManifest) { Remove-Item -Path $tmpManifest -Force -ErrorAction SilentlyContinue }
        $exMsg = $_.Exception.Message
        Write-Error "Failed to download Patchwork ($exMsg)."
        exit 1
    }
}

# Verify SHA-256 checksum against the release manifest before replacing any existing binary
try {
    $manifestContent = Get-Content -Path $tmpManifest -Raw
    $expectedHash = Get-ExpectedChecksum -Content $manifestContent -AssetName $assetName -WingetArch $wingetArch
    if (-not $expectedHash) {
        throw "Could not find expected SHA256 checksum for '$assetName' in manifest."
    }
    $actualHash = (Get-FileHash -Path $tmpExe -Algorithm SHA256).Hash.ToUpper()

    if ($actualHash -ne $expectedHash) {
        throw "SHA256 verification failed for $assetName (expected $expectedHash, got $actualHash)."
    }
    Write-Host "Verified SHA256 checksum ($($actualHash.Substring(0, 12))...)." -ForegroundColor Green

    $signerWorkflow = "$repo/.github/workflows/release.yml"
    $bundleUrl = if ($exeAsset -and $exeAsset.browser_download_url) { "$($exeAsset.browser_download_url).sigstore.json" } else { "" }
    $null = Test-AttestationProvenance -BinaryPath $tmpExe -Repo $repo -SignerWorkflow $signerWorkflow `
        -BundleUrl $bundleUrl -Headers $headers `
        -SkipAttestation:$SkipAttestation -RequireAttestation:$RequireAttestation -HasGh:$hasGh -HasCosign:$hasCosign

    Move-Item -Path $tmpExe -Destination $exePath -Force
    Unblock-File -Path $exePath -ErrorAction SilentlyContinue
    if ($SelfSign) {
        Set-LocalCodeSignature -BinaryPath $exePath
    }
    Remove-Item -Path $tmpManifest -Force -ErrorAction SilentlyContinue
    Write-Host "Successfully installed pw.exe to $installDir" -ForegroundColor Green
} catch {
    if (Test-Path -Path $tmpExe) { Remove-Item -Path $tmpExe -Force -ErrorAction SilentlyContinue }
    if (Test-Path -Path $tmpManifest) { Remove-Item -Path $tmpManifest -Force -ErrorAction SilentlyContinue }
    Write-Error $_.Exception.Message
    exit 1
}

# Update User PATH if needed (preserving REG_EXPAND_SZ entries)
try {
    $null = Update-UserPathRegistry -InstallDir $installDir
} catch {
    Write-Warning "Could not update User PATH in registry: $($_.Exception.Message). Please add $installDir to PATH manually."
    $env:PATH = if ([string]::IsNullOrWhitespace($env:PATH)) { $installDir } else { "$($env:PATH.TrimEnd(';'));$installDir" }
}

$verified = $false
$verifyErr = ""
if (Test-Path -Path $exePath) {
    try {
        $global:LASTEXITCODE = 0
        & $exePath version
        if ($LASTEXITCODE -eq 0) {
            $verified = $true
        } else {
            $verifyErr = "pw.exe exited with code $LASTEXITCODE"
        }
    } catch {
        $verifyErr = $_.Exception.Message
    }
}

if (-not $verified) {
    if ($verifyErr -match 'Application Control|blocked this file|AppLocker') {
        Write-Warning @"
pw.exe was installed to $installDir, but Windows Application Control (Smart App Control / WDAC / AppLocker) blocked it from running.
Prebuilt GitHub release binaries are verified via SHA256SUMS and GitHub attestations, but do not yet carry a commercial Microsoft Authenticode signature, or your PC policy may restrict executables in %LOCALAPPDATA%.

To fix this, choose one of the following options:
  1. Re-run in an Administrator PowerShell to locally trust and Authenticode-sign pw.exe:
     irm https://raw.githubusercontent.com/$repo/main/install.ps1 -OutFile install.ps1; .\install.ps1 -SelfSign
  2. If policy blocks %LOCALAPPDATA%, install into Program Files (as Administrator):
     irm https://raw.githubusercontent.com/$repo/main/install.ps1 -OutFile install.ps1; .\install.ps1 -InstallDir "`$env:ProgramFiles\Patchwork\bin" -SelfSign
  3. Or adjust Windows Security -> App & browser control -> Smart App Control.
"@
    } elseif ($verifyErr) {
        Write-Warning "pw.exe was installed to $installDir, but failed its startup check: $verifyErr"
    } else {
        Write-Warning "pw.exe was not found at $exePath after installation."
    }
    exit 1
}

Write-Host "`nPatchwork has been installed successfully!" -ForegroundColor Green
Write-Host "Run 'pw --help' or 'pw check' in a new terminal window to get started." -ForegroundColor Cyan

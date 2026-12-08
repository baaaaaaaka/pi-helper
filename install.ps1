[CmdletBinding()]
param(
  [string]$Repo = $(if ($env:PIH_REPO) { $env:PIH_REPO } else { 'baaaaaaaka/pi-helper' }),
  [string]$Version = $(if ($env:PIH_VERSION) { $env:PIH_VERSION } else { 'latest' }),
  [string]$InstallDir = $(if ($env:PIH_INSTALL_DIR) { $env:PIH_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'pi-helper\bin' }),
  [switch]$Help
)

$ErrorActionPreference = 'Stop'

function Get-LatestTag([string]$Repo) {
  try {
    $response = Invoke-WebRequest -Uri "$releaseBase/$Repo/releases/latest" -UseBasicParsing -TimeoutSec 30
    $finalUri = $response.BaseResponse.ResponseUri
    if (-not $finalUri) { $finalUri = $response.BaseResponse.RequestMessage.RequestUri }
    $tag = ($finalUri.AbsolutePath.TrimEnd('/') -split '/')[-1]
    if ($tag -and $tag -ne 'latest') { return $tag }
  } catch {
    Write-Verbose "Release redirect failed: $_"
  }
  return (Invoke-RestMethod -Uri "$apiBase/repos/$Repo/releases/latest" -TimeoutSec 30).tag_name
}

function Get-VerifiedArtifact([string]$Name) {
  $file = Join-Path $tmp $Name
  $pattern = '^([0-9a-fA-F]{64})\s+\*?' + [regex]::Escape($Name) + '$'
  $match = @(Select-String -LiteralPath $checksums -Pattern $pattern)
  if ($match.Count -ne 1) { throw "Missing or duplicate checksum for $Name" }
  Invoke-WebRequest -UseBasicParsing -Uri "$url/$Name" -OutFile $file -TimeoutSec 300
  if ($match[0].Matches[0].Groups[1].Value -ne (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash) {
    throw "Checksum verification failed for $Name"
  }
  return $file
}

function Publish-File([string]$Source, [string]$Target) {
  if (Test-Path -LiteralPath $Target) {
    $item = Get-Item -LiteralPath $Target -Force
    if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
      throw "Cannot replace $Target"
    }
    if ((Get-FileHash -LiteralPath $Source).Hash -eq (Get-FileHash -LiteralPath $Target).Hash) { return }
    [IO.File]::Replace($Source, $Target, $null)
  } else {
    [IO.File]::Move($Source, $Target)
  }
}

function Publish-Runtime([string]$Archive) {
  $runtimeDir = Join-Path $dir '.pih-runtime'
  $hash = (Get-FileHash -LiteralPath $Archive -Algorithm SHA256).Hash.ToLowerInvariant()
  $target = Join-Path $runtimeDir $hash
  $null = New-Item -ItemType Directory -Force -Path $runtimeDir
  if (-not (Test-Path -LiteralPath $target -PathType Container)) {
    $unpack = Join-Path $tmp 'runtime'
    $null = New-Item -ItemType Directory -Path $unpack
    & tar.exe -xzf $Archive -C $unpack
    if ($LASTEXITCODE -ne 0) { throw 'Could not extract the release runtime.' }
    foreach ($entry in @('node/pi-launcher/src/main.ts', 'node/pih-control/src/egress-preload.ts',
                         'node/pih-host/src/main.ts', 'node/pih-bridge/package.json',
                         'node/pih-bridge/src/identity.ts', 'node/pih-bridge/src/index.ts')) {
      if (-not (Test-Path -LiteralPath (Join-Path $unpack $entry) -PathType Leaf)) {
        throw "The release runtime is missing $entry."
      }
    }
    [IO.Directory]::Move($unpack, $target)
  }
  $bridge = Join-Path $runtimeDir 'pih-bridge'
  $null = New-Item -ItemType Directory -Force -Path (Join-Path $bridge 'src')
  foreach ($entry in @('package.json', 'src/identity.ts', 'src/index.ts')) {
    $staged = Join-Path $tmp ([IO.Path]::GetFileName($entry))
    Copy-Item -LiteralPath (Join-Path $target "node/pih-bridge/$entry") -Destination $staged
    Publish-File $staged (Join-Path $bridge $entry)
  }
  $pointer = Join-Path $tmp 'current'
  [IO.File]::WriteAllText($pointer, "$hash`n")
  Publish-File $pointer (Join-Path $runtimeDir 'current')
  $env:PIH_EGRESS_DIR = Join-Path $target 'node/pih-control/src'
}

function New-PiLauncher([string]$Target) {
  if ((Test-Path -LiteralPath (Join-Path $dir 'pi.exe')) -or
      (Test-Path -LiteralPath (Join-Path $dir 'pi.bat')) -or
      (Test-Path -LiteralPath (Join-Path $dir 'pi.ps1'))) {
    throw "A Pi command already exists in $dir. Choose a separate directory with -InstallDir."
  }
  if ((Test-Path -LiteralPath $Target) -and
      -not (Select-String -LiteralPath $Target -SimpleMatch '@rem pi-helper managed launcher' -Quiet)) {
    throw "$Target already exists. Choose a separate directory with -InstallDir."
  }
  $source = Join-Path $tmp 'pi.cmd'
  @'
@echo off
@rem pi-helper managed launcher
setlocal
set "PATH=%~dp0;%PATH%"
set "PIH_RELEASE="
set /p PIH_RELEASE=<"%~dp0.pih-runtime\current"
if not defined PIH_RELEASE exit /b 1
set "PIH_EGRESS_DIR=%~dp0.pih-runtime\%PIH_RELEASE%\node\pih-control\src"
"%~dp0pih.exe" run -- pi %*
'@ | Set-Content -Encoding Ascii -LiteralPath $source
  return $source
}

function Prepend-PathEntry([string]$PathText, [string]$Entry) {
  $rest = @($PathText -split ';' | Where-Object { $_ -and $_.TrimEnd('\') -ine $Entry.TrimEnd('\') })
  return (@($Entry) + $rest) -join ';'
}

if ($Help) {
  Write-Host 'pi-helper installer. Usage: install.ps1 [-Repo owner/name] [-Version vX.Y.Z|latest] [-InstallDir path]'
  exit 0
}
if ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne 'X64') {
  throw 'The Windows release asset requires x64.'
}
$releaseBase = 'https://github.com'
if ($env:PIH_RELEASE_BASE) { $releaseBase = $env:PIH_RELEASE_BASE.TrimEnd('/') }
$apiBase = 'https://api.github.com'
if ($env:PIH_API_BASE) { $apiBase = $env:PIH_API_BASE.TrimEnd('/') }
if ($Version -eq 'latest') { $Version = Get-LatestTag $Repo }
$Version = $Version -replace '^v', ''
if ($Version -cnotmatch '^[0-9][a-zA-Z0-9.-]*$') { throw 'Invalid release version.' }

$dir = [IO.Path]::GetFullPath($InstallDir)
$null = New-Item -ItemType Directory -Force -Path $dir
$tmp = Join-Path $dir ('.pih-install-' + [Guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory -Path $tmp
$target = Join-Path $dir 'pih.exe'
try {
  $launcher = Join-Path $dir 'pi.cmd'
  $script = New-PiLauncher $launcher
  $url = "$releaseBase/$Repo/releases/download/v$Version"
  $checksums = Join-Path $tmp 'checksums.txt'
  Invoke-WebRequest -UseBasicParsing -Uri "$url/checksums.txt" -OutFile $checksums -TimeoutSec 30
  $binary = Get-VerifiedArtifact "pih_${Version}_windows_amd64.exe"
  $runtime = Get-VerifiedArtifact "pih_runtime_${Version}.tar.gz"
  Publish-Runtime $runtime
  Publish-File $binary $target
  Publish-File $script $launcher
} finally {
  Remove-Item -LiteralPath $tmp -Recurse -Force
}

$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
$updatedPath = Prepend-PathEntry $userPath $dir
if ($updatedPath -cne $userPath) { [Environment]::SetEnvironmentVariable('Path', $updatedPath, 'User') }
$env:Path = Prepend-PathEntry $env:Path $dir
if ([Environment]::GetEnvironmentVariable('PIH_EGRESS_DIR', 'User') -ne $env:PIH_EGRESS_DIR) {
  [Environment]::SetEnvironmentVariable('PIH_EGRESS_DIR', $env:PIH_EGRESS_DIR, 'User')
}
Write-Host "Installed $target"
if ([Console]::IsInputRedirected) {
  Write-Host 'Rerun the installer in a terminal to finish Pi setup.'
} else {
  & $target setup
  if ($LASTEXITCODE -ne 0) { throw "Pi setup failed with exit code $LASTEXITCODE." }
  $bridge = Join-Path $dir '.pih-runtime/pih-bridge'
  & $launcher install $bridge
  if ($LASTEXITCODE -ne 0) { throw "Pi bridge install failed with exit code $LASTEXITCODE." }
}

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
    # Without a final release GitHub redirects /releases/latest to /releases.
    if ($tag -match '^v[0-9]') { return $tag }
  } catch {
    Write-Verbose "Release redirect failed: $_"
  }
  try {
    $tag = (Invoke-RestMethod -Uri "$apiBase/repos/$Repo/releases/latest" -TimeoutSec 30).tag_name
  } catch {
    Write-Verbose "Latest release lookup failed: $_"
  }
  if ($tag -match '^v[0-9]') { return $tag }
  throw 'Cannot determine the latest final release (none may be published yet). Pass -Version vX.Y.Z, or a prerelease such as -Version vX.Y.Z-rc.N.'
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

function Expand-Runtime([string]$Archive, [string]$Destination) {
  $start = [Diagnostics.ProcessStartInfo]::new()
  $start.FileName = Join-Path ([Environment]::SystemDirectory) 'tar.exe'
  $start.WorkingDirectory = [IO.Path]::GetDirectoryName($Archive)
  # A relative archive name avoids tar interpreting the drive letter as a remote host.
  $start.Arguments = '-xf "./{0}" -C "{1}"' -f [IO.Path]::GetFileName($Archive), $Destination
  $start.UseShellExecute = $false
  $start.CreateNoWindow = $true
  $start.RedirectStandardInput = $true
  $timeout = [TimeSpan]::FromSeconds(30)
  Write-Verbose 'Extracting the runtime archive with Windows tar.'
  $process = [Diagnostics.Process]::Start($start)
  try {
    $process.StandardInput.Close()
    if (-not $process.WaitForExit([int]$timeout.TotalMilliseconds)) {
      try { $process.Kill() } catch { if (-not $process.HasExited) { throw } }
      $terminationGraceMs = 5000
      if (-not $process.WaitForExit($terminationGraceMs)) { throw 'Windows tar did not exit after termination.' }
      throw "Windows tar timed out after $($timeout.TotalSeconds) seconds."
    }
    if ($process.ExitCode -ne 0) { throw "Could not extract the release runtime (tar exit code $($process.ExitCode))." }
  } finally {
    $process.Dispose()
  }
}

function Repair-RuntimeEntry([string]$Source, [string]$RuntimeDir, [string]$Entry) {
  $dest = Join-Path $RuntimeDir $Entry
  $parent = $RuntimeDir
  # Provider paths can expand aliases, so use the known relative components.
  foreach ($component in ((Split-Path -Parent $Entry) -split '[/\\]')) {
    $parent = Join-Path $parent $component
    if (Test-Path -LiteralPath $parent) {
      $item = Get-Item -LiteralPath $parent -Force
      if (-not $item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw "Cannot replace $dest"
      }
    } else {
      $null = New-Item -ItemType Directory -Force -Path $parent
    }
  }
  Publish-File $Source $dest
}

function Publish-Runtime([string]$Archive) {
  Write-Verbose 'Hashing the runtime archive.'
  $hash = (Get-FileHash -LiteralPath $Archive -Algorithm SHA256).Hash.ToLowerInvariant()
  Write-Verbose 'Checking installed runtime entries.'
  $runtimeDir = Join-Path ([IO.Path]::GetFullPath($dir)) '.pih-runtime'
  $target = Join-Path $runtimeDir $hash
  $null = New-Item -ItemType Directory -Force -Path $runtimeDir
  $entries = @('node/pi-launcher/src/main.ts', 'node/pih-control/src/egress-preload.ts',
               'node/pih-host/src/main.ts', 'node/pih-bridge/package.json',
               'node/pih-bridge/src/identity.ts', 'node/pih-bridge/src/index.ts')
  $missing = @($entries | Where-Object { -not (Test-Path -LiteralPath (Join-Path $target $_) -PathType Leaf) })
  if ($missing.Count -gt 0) {
    $unpack = Join-Path $tmp 'runtime'
    $null = New-Item -ItemType Directory -Path $unpack
    Expand-Runtime $Archive $unpack
    Write-Verbose 'Checking the extracted runtime entries.'
    foreach ($entry in $entries) {
      if (-not (Test-Path -LiteralPath (Join-Path $unpack $entry) -PathType Leaf)) {
        throw "The release runtime is missing $entry."
      }
    }
    if (Test-Path -LiteralPath $target -PathType Container) {
      Write-Verbose 'Repairing installed runtime entries.'
      foreach ($entry in $entries) {
        Repair-RuntimeEntry (Join-Path $unpack $entry) $runtimeDir "$hash/$entry"
      }
    } else {
      [IO.Directory]::Move($unpack, $target)
    }
  }
  Write-Verbose 'Publishing the runtime bridge and version pointer.'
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
  Write-Verbose 'Runtime publication completed.'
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
"%~dp0pih.exe" pi-launch %*
'@ | Set-Content -Encoding Ascii -LiteralPath $source
  return $source
}

function Select-InstalledRelease([string]$Candidate, [string]$Archive) {
  foreach ($helper in @($Candidate, $target)) {
    if (-not (Test-Path -LiteralPath $helper -PathType Leaf)) { continue }
    try {
      $helpText = & $helper install-bootstrap --help 2>$null
    } catch {
      continue
    }
    if ($LASTEXITCODE -eq 0 -and ($helpText -contains 'Select the verified installer release')) {
      & $helper install-bootstrap $Candidate $Version $Archive
      if ($LASTEXITCODE -ne 0) { throw "Could not select pih version $Version." }
      return
    }
  }
}

function Prepend-PathEntry([string]$PathText, [string]$Entry) {
  $rest = @($PathText -split ';' | Where-Object { $_ -and $_.TrimEnd('\') -ine $Entry.TrimEnd('\') })
  return (@($Entry) + $rest) -join ';'
}

if ($Help) {
  Write-Host 'pi-helper installer. Usage: install.ps1 [-Repo owner/name] [-Version vX.Y.Z|latest] [-InstallDir path]'
  exit 0
}
$arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture) {
  X64 { 'amd64' }
  Arm64 { 'arm64' }
  default { throw 'Unsupported architecture.' }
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
  $compat = Join-Path $dir 'pi-helper.cmd'
  $compatSource = Join-Path $tmp 'pi-helper.cmd'
  if ((Test-Path -LiteralPath $compat) -and
      -not (Select-String -LiteralPath $compat -SimpleMatch '@rem pi-helper compatibility command' -Quiet)) {
    throw "Cannot replace $compat"
  }
  @'
@echo off
@rem pi-helper compatibility command
"%~dp0pih.exe" %*
'@ | Set-Content -Encoding Ascii -LiteralPath $compatSource
  $script = New-PiLauncher $launcher
  $url = "$releaseBase/$Repo/releases/download/v$Version"
  $checksums = Join-Path $tmp 'checksums.txt'
  Invoke-WebRequest -UseBasicParsing -Uri "$url/checksums.txt" -OutFile $checksums -TimeoutSec 30
  $binary = Get-VerifiedArtifact "pih_${Version}_windows_${arch}.exe"
  $runtime = Get-VerifiedArtifact "pih_runtime_${Version}.tar.gz"
  Select-InstalledRelease $binary $runtime
  Publish-Runtime $runtime
  Publish-File $binary $target
  Publish-File $script $launcher
  Publish-File $compatSource $compat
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

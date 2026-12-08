[CmdletBinding()]
param(
  [string]$Repo = 'baaaaaaaka/pi-helper',
  [string]$Version = 'latest',
  [string]$InstallDir = (Join-Path $env:LOCALAPPDATA 'pi-helper\bin'),
  [switch]$Help
)

$ErrorActionPreference = 'Stop'
if ($Help) {
  Write-Host 'pi-helper installer. Usage: install.ps1 [-Repo owner/name] [-Version vX.Y.Z|latest] [-InstallDir path]'
  exit 0
}
if ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne 'X64') {
  throw 'The Windows release asset requires x64.'
}
$releaseBase = 'https://github.com'
if ($env:PIH_RELEASE_BASE) { $releaseBase = $env:PIH_RELEASE_BASE.TrimEnd('/') }
if ($Version -eq 'latest') {
  $apiBase = 'https://api.github.com'
  if ($env:PIH_API_BASE) { $apiBase = $env:PIH_API_BASE.TrimEnd('/') }
  $Version = (Invoke-RestMethod -Uri "$apiBase/repos/$Repo/releases/latest").tag_name
}
$Version = $Version -replace '^v', ''
if ($Version -cnotmatch '^[0-9][a-zA-Z0-9.-]*$') { throw 'Invalid release version.' }

$asset = "pih_${Version}_windows_amd64.exe"
$url = "$releaseBase/$Repo/releases/download/v$Version"
$dir = [IO.Path]::GetFullPath($InstallDir)
$null = New-Item -ItemType Directory -Force -Path $dir
$tmp = Join-Path $dir ('.pih-install-' + [Guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory -Path $tmp
try {
  $binary = Join-Path $tmp $asset
  $checksums = Join-Path $tmp 'checksums.txt'
  Invoke-WebRequest -UseBasicParsing -Uri "$url/$asset" -OutFile $binary
  Invoke-WebRequest -UseBasicParsing -Uri "$url/checksums.txt" -OutFile $checksums
  $pattern = '^([0-9a-fA-F]{64})\s+\*?' + [regex]::Escape($asset) + '$'
  $match = Select-String -LiteralPath $checksums -Pattern $pattern
  if (@($match).Count -ne 1 -or $match.Matches[0].Groups[1].Value -ne (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash) {
    throw "Checksum verification failed for $asset"
  }
  $target = Join-Path $dir 'pih.exe'
  if ([IO.File]::Exists($target)) {
    [IO.File]::Replace($binary, $target, $null)
  } else {
    [IO.File]::Move($binary, $target)
  }
} finally {
  Remove-Item -LiteralPath $tmp -Recurse -Force
}

$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($userPath -split ';') -notcontains $dir) {
  [Environment]::SetEnvironmentVariable('Path', ("$dir;$userPath").TrimEnd(';'), 'User')
}
if (($env:Path -split ';') -notcontains $dir) { $env:Path = "$dir;$env:Path" }
Write-Host "Installed $target"
Write-Host 'Run pih setup to configure Pi.'

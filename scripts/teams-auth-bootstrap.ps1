[CmdletBinding()]
param(
  [string]$Pih = "",
  [string]$TenantId = "",
  [Alias("WriteClientId", "ChatClientId")]
  [string]$ClientId = "",
  [string]$ReadClientId = "",
  [switch]$NoOpenControl,
  [switch]$Help
)

$ErrorActionPreference = "Stop"
if ($PSVersionTable.PSVersion.Major -ge 7 -or $PSVersionTable.PSVersion.Major -eq 5) {
  $PSNativeCommandUseErrorActionPreference = $true
}

function Show-Usage {
  @"
Usage: .\teams-auth-bootstrap.ps1 [options]

Interactively configure Teams Graph auth, sign in, and bootstrap the Teams
helper service.

Options:
  -Pih PATH   pih/pi-helper executable to run
  -TenantId ID       Microsoft Entra tenant ID
  -ClientId ID       Teams Graph write-capable public client ID
  -ReadClientId ID   optional Teams Graph read-only public client ID
                    (-WriteClientId and -ChatClientId are accepted as aliases)
  -NoOpenControl     skip printing the control chat link

The read client defaults to the write client. If you configure a separate
read client, the script signs in to both clients.

Environment defaults:
  PIH_TEAMS_SETUP_PIH
  PIH_TEAMS_SETUP_TENANT_ID or PIH_TEAMS_TENANT_ID
  PIH_TEAMS_SETUP_CLIENT_ID, PIH_TEAMS_SETUP_WRITE_CLIENT_ID,
  PIH_TEAMS_SETUP_CHAT_CLIENT_ID, or PIH_TEAMS_CLIENT_ID
  PIH_TEAMS_SETUP_READ_CLIENT_ID or PIH_TEAMS_READ_CLIENT_ID
"@
}

function Write-Section([string]$Title) {
  Write-Host ""
  Write-Host "============================================================"
  Write-Host $Title
  Write-Host "============================================================"
  Write-Host ""
}

function Resolve-Pih {
  if (-not [string]::IsNullOrWhiteSpace($script:Pih)) {
    return
  }
  if (-not [string]::IsNullOrWhiteSpace($env:PIH_TEAMS_SETUP_PIH)) {
    $script:Pih = $env:PIH_TEAMS_SETUP_PIH
    return
  }
  $cmd = Get-Command pih -ErrorAction SilentlyContinue
  if ($cmd) {
    $script:Pih = $cmd.Source
    return
  }
  $cmd = Get-Command pi-helper -ErrorAction SilentlyContinue
  if ($cmd) {
    $script:Pih = $cmd.Source
    return
  }
  throw "could not find pih or pi-helper in PATH; rerun with -Pih PATH"
}

function Prompt-Required([string]$Name, [string]$Prompt, [string]$Value) {
  while ([string]::IsNullOrWhiteSpace($Value)) {
    $Value = Read-Host $Prompt
    if ([string]::IsNullOrWhiteSpace($Value) -and [Console]::IsInputRedirected) {
      throw "$Name is required"
    }
  }
  return $Value
}

function Invoke-Pih([string[]]$ArgsList) {
  $global:LASTEXITCODE = $null
  & $script:Pih @ArgsList
  $exitCode = $LASTEXITCODE
  if ($null -ne $exitCode -and $exitCode -ne 0) {
    throw "pih failed with exit code ${exitCode}: $($ArgsList -join ' ')"
  }
}

if ($MyInvocation.BoundParameters.ContainsKey("Help")) {
  Show-Usage
  exit 0
}

if ([string]::IsNullOrWhiteSpace($TenantId)) {
  $TenantId = if (-not [string]::IsNullOrWhiteSpace($env:PIH_TEAMS_SETUP_TENANT_ID)) {
    $env:PIH_TEAMS_SETUP_TENANT_ID
  } else {
    $env:PIH_TEAMS_TENANT_ID
  }
}
if ([string]::IsNullOrWhiteSpace($ClientId)) {
  foreach ($candidate in @(
      $env:PIH_TEAMS_SETUP_CLIENT_ID,
      $env:PIH_TEAMS_SETUP_WRITE_CLIENT_ID,
      $env:PIH_TEAMS_SETUP_CHAT_CLIENT_ID,
      $env:PIH_TEAMS_CLIENT_ID)) {
    if (-not [string]::IsNullOrWhiteSpace($candidate)) {
      $ClientId = $candidate
      break
    }
  }
}
if ([string]::IsNullOrWhiteSpace($ReadClientId)) {
  foreach ($candidate in @($env:PIH_TEAMS_SETUP_READ_CLIENT_ID, $env:PIH_TEAMS_READ_CLIENT_ID)) {
    if (-not [string]::IsNullOrWhiteSpace($candidate)) {
      $ReadClientId = $candidate
      break
    }
  }
}

Write-Section "STEP 1/4: Configure Teams Graph auth"
Resolve-Pih
$TenantId = Prompt-Required "tenant id" "Microsoft Entra tenant ID" $TenantId
$ClientId = Prompt-Required "client id" "Teams Graph public client ID" $ClientId
if ([string]::IsNullOrWhiteSpace($ReadClientId)) {
  $ReadClientId = $ClientId
}

Write-Host "Using: $Pih"
Write-Host "This writes local auth metadata only. Client IDs are not secrets."
Invoke-Pih @(
  "teams", "auth", "config",
  "--tenant-id", $TenantId,
  "--read-client-id", $ReadClientId,
  "--client-id", $ClientId
)

Write-Section "STEP 2/4: Sign in with Microsoft device login"
Write-Host "A device login code may appear next. Open the shown URL, enter the code, and finish SSO/MFA."
if ($ReadClientId -ne $ClientId) {
  Invoke-Pih @("teams", "auth", "read")
}
Invoke-Pih @("teams", "auth", "full")

Write-Section "STEP 3/4: Verify local Teams auth cache"
if ($ReadClientId -ne $ClientId) {
  Invoke-Pih @("teams", "auth", "read-status")
}
Invoke-Pih @("teams", "auth", "full-status")

Write-Section "STEP 4/4: Bootstrap the Teams helper service"
Write-Host "If Windows or WSL asks for permission, follow the prompt. When bootstrap asks for confirmation, type yes and press Enter."
Invoke-Pih @("teams", "service", "bootstrap")
Invoke-Pih @("teams", "service", "start")
if (-not $NoOpenControl) {
  Invoke-Pih @("teams", "control")
}

Write-Section "DONE"
Write-Host "Teams auth and service bootstrap completed."
Write-Host "Next: open the Teams control chat and send help."

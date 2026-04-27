#Requires -RunAsAdministrator
<#
.SYNOPSIS
  Installs ddns-service as a Windows service via NSSM.

.DESCRIPTION
  By default, the script finds ddns-service.exe relative to its own location
  (..\ddns-service.exe), so it works regardless of the parent folder name
  (C:\Program Files\ddns-service, C:\Program Files\DDNS-local, etc.).

.PARAMETER ExePath
  Full path to ddns-service.exe. If not passed, defaults to ..\ddns-service.exe
  relative to this script.

.PARAMETER ServiceName
  Service name. Default: DDNSService.

.EXAMPLE
  .\scripts\install-service.ps1
  .\scripts\install-service.ps1 -ExePath "D:\tools\ddns\ddns-service.exe"
  .\scripts\install-service.ps1 -ServiceName "DDNS-home"
#>
[CmdletBinding()]
param(
    [string]$ExePath,
    [string]$ServiceName = 'DDNSService'
)

$ErrorActionPreference = 'Stop'

if (-not $ExePath) {
    $ExePath = Join-Path $PSScriptRoot '..\ddns-service.exe'
}

try {
    $ExePath = (Resolve-Path -LiteralPath $ExePath -ErrorAction Stop).ProviderPath
} catch {
    throw "ddns-service.exe not found at '$ExePath'. Pass -ExePath <full path> or place the exe one level up from this script."
}

$nssm = Get-Command nssm -ErrorAction SilentlyContinue
if (-not $nssm) {
    throw "nssm is not on PATH. Install it (e.g. 'winget install NSSM.NSSM') and reopen the shell."
}

$dataDir = Join-Path $env:ProgramData 'ddns-service'
$logsDir = Join-Path $dataDir 'logs'
New-Item -ItemType Directory -Force -Path $logsDir | Out-Null

& sc.exe query $ServiceName 2>$null | Out-Null
if ($LASTEXITCODE -eq 0) {
    Write-Host "Service '$ServiceName' already exists — removing first."
    & nssm stop   $ServiceName confirm | Out-Null
    & nssm remove $ServiceName confirm | Out-Null
}

Write-Host "Installing '$ServiceName' pointing at $ExePath"
$appDir = Split-Path $ExePath -Parent
& nssm install $ServiceName "$ExePath" run
& nssm set $ServiceName AppDirectory      "$appDir"
& nssm set $ServiceName AppStdout         (Join-Path $logsDir 'stdout.log')
& nssm set $ServiceName AppStderr         (Join-Path $logsDir 'stderr.log')
& nssm set $ServiceName Start             SERVICE_AUTO_START
& nssm set $ServiceName AppExit Default   Restart
& nssm set $ServiceName AppRestartDelay   5000
& nssm set $ServiceName Description       "Cloudflare Dynamic DNS client (keeps A/AAAA records pointed at current public IP)"

Write-Host "Starting '$ServiceName'"
& nssm start $ServiceName

Start-Sleep -Seconds 2
$status = & nssm status $ServiceName
Write-Host "Service status: $status"
Write-Host "Logs: $logsDir"

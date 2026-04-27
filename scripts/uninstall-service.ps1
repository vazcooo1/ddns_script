#Requires -RunAsAdministrator
<#
.SYNOPSIS
  Stops and removes the ddns-service NSSM service.
  Leaves %ProgramData%\ddns-service intact (config + logs).

.PARAMETER ServiceName
  Service name. Default: DDNSService.

.EXAMPLE
  .\scripts\uninstall-service.ps1
  .\scripts\uninstall-service.ps1 -ServiceName "DDNS-home"
#>
[CmdletBinding()]
param(
    [string]$ServiceName = 'DDNSService'
)

$ErrorActionPreference = 'Stop'

$nssm = Get-Command nssm -ErrorAction SilentlyContinue
if (-not $nssm) { throw "nssm is not on PATH." }

& sc.exe query $ServiceName 2>$null | Out-Null
if ($LASTEXITCODE -ne 0) {
    Write-Host "Service '$ServiceName' is not installed — nothing to do."
    exit 0
}

Write-Host "Stopping '$ServiceName'"
& nssm stop $ServiceName confirm | Out-Null

Write-Host "Removing '$ServiceName'"
& nssm remove $ServiceName confirm | Out-Null

Write-Host "Done. Config and logs remain under $env:ProgramData\ddns-service — delete manually if desired."

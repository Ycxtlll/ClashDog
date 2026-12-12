# ClashDog build script
# Usage: .\build.ps1            (version from git describe, fallback dev)
#        $env:VERSION="v0.1.0"; .\build.ps1
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

if (-not $env:VERSION) {
    $env:VERSION = (git describe --tags --always 2>$null)
    if (-not $env:VERSION) { $env:VERSION = 'dev' }
}

New-Item -ItemType Directory -Force -Path dist | Out-Null

$ldflags = "-s -w -X main.version=$env:VERSION"
Write-Host "building dist\clashdog.exe ($env:VERSION) ..."
go build -trimpath -ldflags $ldflags -o dist\clashdog.exe .
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Get-Item dist\clashdog.exe | Select-Object Name, @{n='SizeMB';e={[math]::Round($_.Length/1MB,2)}}
Write-Host "OK"
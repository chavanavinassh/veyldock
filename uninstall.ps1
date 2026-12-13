# VeylDock Uninstaller for Windows 10/11 (PowerShell)
# Usage:
#   .\uninstall.ps1 [-KeepData] [-InstallDir "C:\Program Files\VeylDock"]
#
# Copyright 2026 DML Labs - Apache 2.0
#Requires -Version 5.1
param(
    [string]$InstallDir = "$env:LOCALAPPDATA\VeylDock",
    [string]$DataDir    = "$env:APPDATA\VeylDock",
    [switch]$KeepData
)

$ErrorActionPreference = "Stop"

function Write-Info { Write-Host "[veyldock] $args" -ForegroundColor Cyan   }
function Write-Ok   { Write-Host "[veyldock] $args" -ForegroundColor Green  }
function Write-Warn { Write-Host "[veyldock] $args" -ForegroundColor Yellow }

Write-Info "VeylDock Windows Uninstaller"

# ── Stop any running veyldock processes ──────────────────────────────────────
$running = Get-Process -Name veyldock -ErrorAction SilentlyContinue
if ($running) {
    Write-Info "Stopping veyldock process(es)..."
    $running | Stop-Process -Force
    Write-Ok "Stopped"
}

# ── Remove binary ────────────────────────────────────────────────────────────
$Binary = "$InstallDir\veyldock.exe"
if (Test-Path $Binary) {
    Remove-Item $Binary -Force
    Write-Ok "Removed $Binary"
} else {
    Write-Warn "Binary not found at $Binary — already removed?"
}

# Remove install dir if empty
if ((Test-Path $InstallDir) -and (Get-ChildItem $InstallDir -ErrorAction SilentlyContinue).Count -eq 0) {
    Remove-Item $InstallDir -Force
}

# ── Remove PATH entry ────────────────────────────────────────────────────────
$CurrentPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($CurrentPath -like "*$InstallDir*") {
    $NewPath = ($CurrentPath -split ";" | Where-Object { $_ -ne $InstallDir }) -join ";"
    [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
    Write-Ok "Removed $InstallDir from PATH"
}

# ── Data directory ────────────────────────────────────────────────────────────
if (-not $KeepData -and (Test-Path $DataDir)) {
    $confirm = Read-Host "Remove data directory $DataDir ? This deletes all stored emails. [y/N]"
    if ($confirm -eq "y" -or $confirm -eq "Y") {
        Remove-Item $DataDir -Recurse -Force
        Write-Ok "Data directory removed"
    } else {
        Write-Ok "Keeping data directory"
    }
} elseif ($KeepData) {
    Write-Ok "Data directory preserved (-KeepData)"
}

Write-Ok "VeylDock uninstalled successfully"

[CmdletBinding()]
param(
    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA 'CrocNearby\app'),
    [switch]$AddFirewallRule
)

$ErrorActionPreference = 'Stop'

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$appRoot = Split-Path -Parent $scriptDir
$sourceDir = Join-Path $appRoot 'app\build\windows\x64\runner\Release'

if (-not (Test-Path $sourceDir)) {
    throw "Release bundle not found at $sourceDir. Run build-windows.ps1 first."
}

$required = @(
    'croc_nearby_app.exe',
    'croc_engine.dll',
    'croc_ble_winrt.dll',
    'flutter_windows.dll',
    'data'
)
foreach ($item in $required) {
    if (-not (Test-Path (Join-Path $sourceDir $item))) {
        throw "Missing required bundle item: $item in $sourceDir"
    }
}

Write-Host "Installing Croc Windows bundle to $InstallDir..."
New-Item -ItemType Directory -Force $InstallDir | Out-Null

# Copy executables, runtime DLLs, and data/ without build intermediates (.lib, .exp, .pdb).
Get-ChildItem -Path $sourceDir | Where-Object {
    $_.PSIsContainer -or ($_.Extension -in @('.exe', '.dll'))
} | ForEach-Object {
    $dest = Join-Path $InstallDir $_.Name
    if ($_.PSIsContainer) {
        if (Test-Path $dest) { Remove-Item -Recurse -Force $dest }
        Copy-Item -Recurse -Force $_.FullName $dest
    } else {
        Copy-Item -Force $_.FullName $dest
    }
}

$exePath = Join-Path $InstallDir 'croc_nearby_app.exe'

# Create Start Menu shortcut for the current user.
$startMenu = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs'
if (Test-Path $startMenu) {
    $shortcutPath = Join-Path $startMenu 'Croc.lnk'
    $shell = New-Object -ComObject WScript.Shell
    $shortcut = $shell.CreateShortcut($shortcutPath)
    $shortcut.TargetPath = $exePath
    $shortcut.WorkingDirectory = $InstallDir
    $shortcut.Description = 'Croc Nearby & Croc Chat'
    $shortcut.Save()
    Write-Host "Created Start Menu shortcut: $shortcutPath"
}

if ($AddFirewallRule) {
    $isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    if (-not $isAdmin) {
        Write-Warning 'Run this script as Administrator with -AddFirewallRule to configure Windows Firewall rules.'
    } else {
        foreach ($proto in @('TCP', 'UDP')) {
            $ruleName = "Croc Nearby ($proto Inbound)"
            $existing = Get-NetFirewallRule -DisplayName $ruleName -ErrorAction SilentlyContinue
            if ($existing) { Remove-NetFirewallRule -DisplayName $ruleName }
            New-NetFirewallRule `
                -DisplayName $ruleName `
                -Direction Inbound `
                -Action Allow `
                -Program $exePath `
                -Protocol $proto `
                -Profile Private,Public | Out-Null
            Write-Host "Configured Windows Firewall rule: $ruleName"
        }
    }
} else {
    Write-Host "Note: If Windows Firewall blocks LAN/P2P discovery or transfers, run as Administrator:"
    Write-Host "  powershell -ExecutionPolicy Bypass -File `"$($MyInvocation.MyCommand.Path)`" -AddFirewallRule"
}

Write-Host "Installed successfully: $exePath"

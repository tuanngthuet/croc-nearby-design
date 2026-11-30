[CmdletBinding()]
param(
    [ValidateSet('release', 'debug')]
    [string]$Mode = 'release',
    [switch]$SkipFlutter,
    [switch]$SkipEmbedFirebase
)

$ErrorActionPreference = 'Stop'

function Resolve-Tool {
    param(
        [string[]]$Names,
        [string[]]$FallbackPaths,
        [string]$Label
    )
    foreach ($name in $Names) {
        $cmd = Get-Command $name -ErrorAction SilentlyContinue
        if ($cmd -and $cmd.Source -and ($cmd.Source -notlike '*\WindowsApps\*')) {
            return $cmd.Source
        }
    }
    foreach ($path in $FallbackPaths) {
        if (Test-Path $path) {
            return $path
        }
    }
    throw "Missing required tool: $Label. Install it or add it to PATH."
}

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$appRoot = Split-Path -Parent $scriptDir

$goExe = Resolve-Tool -Names @('go') -FallbackPaths @(
    'C:\Program Files\Go\bin\go.exe',
    'C:\Go\bin\go.exe',
    "$env:USERPROFILE\GO\bin\go.exe",
    "$env:USERPROFILE\go\bin\go.exe",
    'C:\msys64\ucrt64\bin\go.exe',
    'C:\msys64\mingw64\bin\go.exe'
) -Label 'Go 1.27+'

$gccExe = Resolve-Tool -Names @('x86_64-w64-mingw32-gcc', 'gcc') -FallbackPaths @(
    'C:\msys64\mingw64\bin\x86_64-w64-mingw32-gcc.exe',
    'C:\msys64\ucrt64\bin\x86_64-w64-mingw32-gcc.exe',
    'C:\msys64\ucrt64\bin\gcc.exe',
    'C:\msys64\mingw64\bin\gcc.exe'
) -Label 'MinGW-w64 GCC (x86_64-w64-mingw32-gcc)'

$pythonExe = Resolve-Tool -Names @('python', 'python3') -FallbackPaths @(
    "$env:LOCALAPPDATA\Python\bin\python.exe",
    'C:\msys64\mingw64\bin\python3.exe'
) -Label 'Python 3'

if (-not $SkipEmbedFirebase) {
    Write-Host '[1/3] Embedding Firebase FCM config...'
    & $pythonExe (Join-Path $appRoot 'scripts\embed-firebase.py')
    if ($LASTEXITCODE -ne 0) {
        throw "embed-firebase.py failed with exit code $LASTEXITCODE"
    }
}

$buildDir = Join-Path $appRoot 'app\build\croc-engine'
New-Item -ItemType Directory -Force $buildDir | Out-Null
$dllPath = Join-Path $buildDir 'croc_engine.dll'

Write-Host "[2/3] Building $dllPath via CGo..."
$gccDir = Split-Path -Parent $gccExe
$prevPath = $env:PATH
try {
    $env:PATH = "$gccDir;$env:PATH"
    $env:CGO_ENABLED = '1'
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CC = $gccExe

    Push-Location (Join-Path $appRoot 'bridge')
    try {
        & $goExe build -trimpath -buildmode=c-shared -ldflags='-s -w' -o $dllPath .
        if ($LASTEXITCODE -ne 0) {
            throw "go build croc_engine.dll failed with exit code $LASTEXITCODE"
        }
    } finally {
        Pop-Location
    }
} finally {
    $env:PATH = $prevPath
}

if (-not (Test-Path $dllPath)) {
    throw "Expected $dllPath to exist after build."
}
Write-Host "Built $dllPath ($((Get-Item $dllPath).Length) bytes)"

if ($SkipFlutter) {
    Write-Host '[3/3] Skipping Flutter build (-SkipFlutter).'
    exit 0
}

$userFlutterCandidates = @()
if (Test-Path "$env:USERPROFILE\Flutter") {
    $userFlutterCandidates = Get-ChildItem -Path "$env:USERPROFILE\Flutter" -Directory -ErrorAction SilentlyContinue |
        ForEach-Object { Join-Path $_.FullName 'flutter\bin\flutter.bat' }
}

$flutterBat = Resolve-Tool -Names @('flutter') -FallbackPaths (@(
    'C:\src\flutter\bin\flutter.bat',
    'C:\flutter\bin\flutter.bat',
    "$env:USERPROFILE\flutter\bin\flutter.bat"
) + $userFlutterCandidates) -Label 'Flutter SDK'

Write-Host "[3/3] Building Flutter Windows ($Mode)..."
$env:CROC_ENGINE_LIBRARY = ($dllPath -replace '\\', '/')
Push-Location (Join-Path $appRoot 'app')
try {
    & $flutterBat pub get
    if ($LASTEXITCODE -ne 0) {
        throw "flutter pub get failed with exit code $LASTEXITCODE"
    }
    & $flutterBat build windows "--$Mode"
    if ($LASTEXITCODE -ne 0) {
        throw "flutter build windows --$Mode failed with exit code $LASTEXITCODE"
    }
} finally {
    Pop-Location
}

$bundleDir = Join-Path $appRoot "app\build\windows\x64\runner\$Mode"
if (Test-Path $bundleDir) {
    Copy-Item -Force $dllPath (Join-Path $bundleDir 'croc_engine.dll')
    Write-Host "Windows bundle ready: $bundleDir"
}

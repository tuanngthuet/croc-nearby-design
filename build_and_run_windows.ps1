$ErrorActionPreference = "Stop"

$RootDir = $PSScriptRoot
$CoreDir = Join-Path $RootDir "new-app\core"
$AppDir  = Join-Path $RootDir "new-app\app"

Write-Host "=== [1/4] Kiem tra cong cu Go, GCC (MSYS2) va Flutter ===" -ForegroundColor Cyan

# Them GCC (MSYS2) va Go vao PATH cua phien hien tai
$ExtraPaths = @(
    "C:\Program Files\Go\bin",
    "C:\Users\Son\GO\bin",
    "C:\msys64\ucrt64\bin",
    "C:\Users\Son\Flutter\flutter_windows_3.50.0-stable\flutter\bin"
)
foreach ($p in $ExtraPaths) {
    if ((Test-Path $p) -and ($env:PATH -notlike "*$p*")) {
        $env:PATH = "$p;$env:PATH"
    }
}

go version
gcc --version | Select-Object -First 1
flutter --version | Select-Object -First 1

Write-Host "`n=== [2/4] Tai dependencies & chay Unit Test Go Core ===" -ForegroundColor Cyan
Set-Location $CoreDir
$env:CGO_ENABLED = "1"
go mod tidy
go test -v ./session ./crocadapter ./nearby

Write-Host "`n=== [3/4] Build Go shared library (core.dll) ===" -ForegroundColor Cyan
$DllOutApp = Join-Path $AppDir "core.dll"
go build -buildmode=c-shared -o $DllOutApp ./cabi
Write-Host "Da tao: $DllOutApp" -ForegroundColor Green

$DebugRunnerDir = Join-Path $AppDir "build\windows\x64\runner\Debug"
if (Test-Path $DebugRunnerDir) {
    Copy-Item $DllOutApp (Join-Path $DebugRunnerDir "core.dll") -Force
}

Write-Host "`n=== [4/4] Chay Flutter App tren Windows ===" -ForegroundColor Cyan
Set-Location $AppDir
flutter pub get
flutter run -d windows

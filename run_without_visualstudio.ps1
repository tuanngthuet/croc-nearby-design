$ErrorActionPreference = "Stop"

$RootDir = $PSScriptRoot
$PyServer = Join-Path $RootDir "new-app\core\local_core_server.py"

Write-Host "=== [1/2] Chay Self-Test Tinh nang 1 (Ma croc + QR) & Tinh nang 2 (Nearby LAN + SHA-256) ===" -ForegroundColor Cyan
python $PyServer --self-test

Write-Host "`n=== [2/2] Khoi chay Croc Nearby Desktop (Khong bi Application Control chan) ===" -ForegroundColor Cyan
Write-Host "Cua so ung dung se tu dong mo tren Microsoft Edge. Nhan Ctrl+C de dung." -ForegroundColor Green
python $PyServer

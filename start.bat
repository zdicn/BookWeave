@echo off
chcp 65001 >nul
cd /d "%~dp0"

if not exist config.local.json (
  echo [BookWeave] config.local.json is missing.
  echo 1. Copy config.example.json to config.local.json
  echo 2. Fill in your API key, then run this script again.
  pause
  exit /b 1
)

echo [BookWeave] Starting at http://localhost:8080
bookweave.exe serve
pause

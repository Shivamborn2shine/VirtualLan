@echo off
title VLan HyperBeam - Firewall Setup
net session >nul 2>&1
if %errorlevel% neq 0 (
    echo Requesting Administrator privileges to add Windows Firewall rules...
    powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
    exit /b
)
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\setup-firewall.ps1"
echo.
pause

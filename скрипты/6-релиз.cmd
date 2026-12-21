@echo off
chcp 65001 >nul
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp06-релиз.ps1" %*
if errorlevel 1 pause

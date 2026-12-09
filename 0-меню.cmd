@echo off
chcp 65001 >nul
setlocal EnableExtensions
cd /d "%~dp0"

rem Меню операций: тот же список, что у панели, но без браузера.
rem Нужно, когда база лежит и починить её больше нечем.
rem Путь к выгрузке берётся из выгрузка.txt, если 2-развернуть уже запускали.

set "CFG=%~1"
if defined CFG set "CFG=%CFG:"=%"
if not defined CFG if exist "%~dp0выгрузка.txt" set /p CFG=<"%~dp0выгрузка.txt"
if defined CFG set "CFG=%CFG:"=%"
if defined CFG set "G1_CFG=%CFG%"

bin\graph1c.exe menu
exit /b %errorlevel%

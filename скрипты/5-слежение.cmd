@echo off
chcp 65001 >nul
setlocal EnableExtensions
cd /d "%~dp0"

rem Слежение за выгрузкой: как только файлы изменились — update, queries-load,
rem verify. Окно держать открытым, как и окно базы.

set "CFG=%~1"
if defined CFG set "CFG=%CFG:"=%"
if not defined CFG if exist "%~dp0выгрузка.txt" set /p CFG=<"%~dp0выгрузка.txt"
if defined CFG set "CFG=%CFG:"=%"

if not defined CFG goto nopath

rem Коды health: 0 — пригодна, 3 — отвечает, но пуста, 1 — не отвечает.
bin\graph1c.exe health >nul 2>&1
set "КОД=%ERRORLEVEL%"
if "%КОД%"=="0" goto baseok
if "%КОД%"=="3" goto baseok
goto nobase

:baseok
echo.
echo  Слежу за выгрузкой: %CFG%
echo  Остановить — Ctrl+C в этом окне.
echo.

bin\graph1c-watch.exe -cfg "%CFG%"

echo.
echo  Слежение остановлено.
pause
exit /b 0

:nopath
echo.
echo  Путь к выгрузке не указан и в выгрузка.txt его нет.
echo  Запустите один раз 2-развернуть.cmd.
echo.
pause
exit /b 2

:nobase
echo.
echo  База не отвечает на 127.0.0.1:8000. Запустите 1-база.cmd.
echo.
pause
exit /b 3

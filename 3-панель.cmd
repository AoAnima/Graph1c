@echo off
chcp 65001 >nul
setlocal EnableExtensions
cd /d "%~dp0"

rem Веб-панель. Каталог страниц передаётся явно: без -web панель ищет web\
rem относительно текущего каталога и на чужой машине не находит его.

set "CFG=%~1"
if defined CFG set "CFG=%CFG:"=%"
if not defined CFG if exist "%~dp0выгрузка.txt" set /p CFG=<"%~dp0выгрузка.txt"
if defined CFG set "CFG=%CFG:"=%"

if not exist "%~dp0web\index.html" goto noweb

rem Коды health: 0 — пригодна, 3 — отвечает, но пуста, 1 — не отвечает.
bin\graph1c.exe health >nul 2>&1
set "КОД=%ERRORLEVEL%"
if "%КОД%"=="0" goto baseok
if "%КОД%"=="3" goto baseok
goto nobase

:baseok
echo.
echo  Панель: http://127.0.0.1:8099   Остановить — Ctrl+C в этом окне.
if defined CFG echo  Выгрузка (для текста методов): %CFG%
echo.

rem Браузер открывается через три секунды — панель успевает подняться, а окно
rem с ошибкой, если она не поднялась, остаётся на виду.
start "" cmd /c "timeout /t 3 >nul & explorer http://127.0.0.1:8099"

bin\graph1c-web.exe -listen 127.0.0.1:8099 -web "%~dp0web" -cfg "%CFG%"

echo.
echo  Панель остановлена.
pause
exit /b 0

:noweb
echo.
echo  Нет каталога web с index.html рядом с этим файлом.
echo  Пакет собран без страниц панели — программе показывать нечего.
echo.
pause
exit /b 2

:nobase
echo.
echo  База не отвечает на 127.0.0.1:8000.
echo  Запустите 1-база.cmd и дождитесь строки «Startup complete».
echo.
pause
exit /b 3

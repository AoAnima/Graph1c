@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"

rem Хранилище surrealkv, а не rocksdb: рабочая база проекта лежит именно так,
rem и при переходе на rocksdb SurrealDB заводит пустое хранилище рядом, не
rem замечая старого. См. БАЗА.md.

set "SURREAL="
for %%f in ("surrealdb\surreal-*.exe") do set "SURREAL=%%~ff"
if not defined SURREAL goto noengine

if not exist "data" mkdir "data"

echo.
echo  SurrealDB слушает 127.0.0.1:8000, данные в data\db
echo.
echo  ЭТО ОКНО И ЕСТЬ БАЗА. Свернуть можно, закрыть нельзя:
echo  без него не работают ни панель, ни MCP-сервер для агента.
echo  Остановить — Ctrl+C в этом окне.
echo.
"%SURREAL%" start --no-banner --user root --pass root --bind 127.0.0.1:8000 surrealkv:data\db

echo.
echo  База остановлена.
pause
exit /b 0

:noengine
echo.
echo  Не найден surrealdb\surreal-*.exe рядом с этим файлом.
echo.
echo  Если пакет собран без SurrealDB, скачайте его с surrealdb.com
echo  и положите в папку surrealdb\ (файл вида surreal-v3.3.0.windows-amd64.exe).
echo.
pause
exit /b 1

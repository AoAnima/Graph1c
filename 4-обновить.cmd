@echo off
chcp 65001 >nul
setlocal EnableExtensions
cd /d "%~dp0"

rem Обычная работа после новой выгрузки из 1С: update достаёт только изменившееся
rem по хешам, queries-load пересобирает корпус, verify сверяет счётчики.

set "CFG=%~1"
if defined CFG set "CFG=%CFG:"=%"
if not defined CFG if exist "%~dp0выгрузка.txt" set /p CFG=<"%~dp0выгрузка.txt"
if defined CFG set "CFG=%CFG:"=%"

if not defined CFG goto nopath
if not exist "%CFG%\Configuration.xml" goto badpath

rem Коды health: 0 — пригодна, 3 — отвечает, но пуста, 1 — не отвечает.
bin\graph1c.exe health >nul 2>&1
set "КОД=%ERRORLEVEL%"
if "%КОД%"=="0" goto baseok
if "%КОД%"=="3" goto baseok
goto nobase

:baseok
echo.
echo  Выгрузка: %CFG%
echo.

echo 1/3  Обновляю изменившееся в выгрузке
bin\graph1c.exe update -cfg "%CFG%"
if errorlevel 1 goto failed

echo.
echo 2/3  Пересобираю корпус запросов
bin\graph1c.exe queries-load -cfg "%CFG%"
if errorlevel 1 goto failed

echo.
echo 3/3  Сверяю счётчики
bin\graph1c.exe verify
if errorlevel 1 goto failed

echo.
echo  ГОТОВО. Панель можно не перезапускать — она читает базу при каждом запросе.
echo.
pause
exit /b 0

:nopath
echo.
echo  Путь к выгрузке не указан и в выгрузка.txt его нет.
echo  Запустите один раз 2-развернуть.cmd или так: 4-обновить.cmd "D:\выгрузки\1С_Конфигурация"
echo.
pause
exit /b 2

:badpath
echo.
echo  В каталоге нет Configuration.xml:
echo    %CFG%
echo.
pause
exit /b 2

:nobase
echo.
echo  База не отвечает на 127.0.0.1:8000. Запустите 1-база.cmd.
echo.
pause
exit /b 3

:failed
echo.
echo  Обновление не прошло. Корпус запросов не пересобирался, если упал шаг 1:
echo это нарочно — по негодной выгрузке он собрался бы и выглядел исправным.
echo Разбор ошибки: РУКОВОДСТВО.md, раздел «Что делать когда».
echo.
pause
exit /b 1

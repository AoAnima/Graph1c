@echo off
chcp 65001 >nul
setlocal EnableExtensions
cd /d "%~dp0"

rem Развёртывание с нуля: граф из XML-выгрузки, справка платформы, глава 8,
rem корпус запросов, проверка. База должна быть уже запущена (1-база.cmd).

set "CFG=%~1"
if defined CFG set "CFG=%CFG:"=%"

if not defined CFG if exist "%~dp0выгрузка.txt" set /p CFG=<"%~dp0выгрузка.txt"
if defined CFG set "CFG=%CFG:"=%"

if not defined CFG (
	echo.
	echo  Нужен каталог XML-выгрузки конфигурации 1С.
	echo  Это папка, внутри которой лежат Configuration.xml, Catalogs\, Documents\.
	echo.
	set /p CFG=Путь к выгрузке: 
	set "CFG=%CFG:"=%"
)

if not defined CFG goto nopath
if not exist "%CFG%\Configuration.xml" goto badpath

echo %CFG%>"%~dp0выгрузка.txt"

rem Коды health: 0 — база пригодна, 3 — отвечает, но граф ещё не загружен
rem (обычное состояние новой машины), 1 — не отвечает вовсе.
bin\graph1c.exe health >nul 2>&1
set "КОД=%ERRORLEVEL%"
if "%КОД%"=="0" goto baseok
if "%КОД%"=="3" goto baseok
goto nobase

:baseok
echo.
echo  Выгрузка: %CFG%
echo  Путь записан в выгрузка.txt — его читают 0-меню, 3-панель, 4-обновить, 5-слежение.
echo.

echo 1/5  Граф объектов и модулей из выгрузки (5-8 минут)
bin\graph1c.exe ingest -cfg "%CFG%"
if errorlevel 1 goto failed

echo.
echo 2/5  Справка платформы из архивов .hbk (нужна установленная 1С; если её нет — шаг пропустится)
bin\graph1c.exe help-build
if errorlevel 1 echo      справка платформы не собрана — это не ошибка пакета, остальное работает

echo.
echo 3/5  Справочник по главе 8 «Работа с запросами»
bin\graph1c.exe guide-load
if errorlevel 1 goto failed

echo.
echo 4/5  Корпус рабочих запросов конфигурации
bin\graph1c.exe queries-load -cfg "%CFG%"
if errorlevel 1 goto failed

echo.
echo 5/5  Проверка базы
bin\graph1c.exe health
set "ЗД=%ERRORLEVEL%"
if "%ЗД%"=="0" goto allok
if "%ЗД%"=="3" goto nofull
goto failed

:allok
echo.
echo  ГОТОВО. Дальше: 3-панель.cmd — откроется http://127.0.0.1:8099
echo.
pause
exit /b 0

:nofull
echo.
echo  Граф загружен, но база неполная: пусты help_doc и cfg_alias.
echo  Это значит, что не собрана справка платформы - шаг 2 пропущен,
echo  потому что на машине не нашлись файлы .hbk.
echo.
echo  Граф, корпус запросов и глава 8 работают. Не работают только
echo  cfg_help и help_search - ответы из справки платформы.
echo  Если 1С установлена, путь можно задать явно:
echo    bin\graph1c.exe help-build -hbk "C:\Program Files (x86)\1cv8\8.3.27.2130\bin"
echo.
pause
exit /b 0

:nopath
echo.
echo  Путь не указан — разворачивать нечего.
echo  Запустите так: 2-развернуть.cmd "D:\выгрузки\1С_Конфигурация_УТ10Монарх"
echo.
pause
exit /b 2

:badpath
echo.
echo  В каталоге нет Configuration.xml:
echo    %CFG%
echo  Похоже, это не корень XML-выгрузки. Нужна папка, где лежит сам Configuration.xml.
echo.
pause
exit /b 2

:nobase
echo.
echo  База не отвечает на 127.0.0.1:8000.
echo  Сначала запустите 1-база.cmd и дождитесь строки «Startup complete».
echo.
pause
exit /b 3

:failed
echo.
echo  ШАГ НЕ ВЫПОЛНЕН. Сообщение об ошибке — выше.
echo  Разбираться по порядку: РУКОВОДСТВО.md, раздел «Что делать когда».
echo.
pause
exit /b 1

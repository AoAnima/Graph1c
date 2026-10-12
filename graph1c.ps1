<#
    graph1c.ps1 — те же цели, что и в Makefile, но через PowerShell.

    Нужен потому, что make в этой машине не установлен. Скрипт ничего не
    выдумывает: он вызывает тот же bin\graph1c.exe теми же флагами.

    Файл обязан лежать в UTF-8 с BOM: Windows PowerShell 5.1 читает .ps1
    без BOM как ANSI, и кириллица в именах и в пути к выгрузке рассыпается.

    Использование:
        .\graph1c.ps1 ingest
        .\graph1c.ps1 update
        .\graph1c.ps1 verify
        .\graph1c.ps1 watch
        .\graph1c.ps1 watch-once
        .\graph1c.ps1 ingest -Cfg "..\ДругаяВыгрузка"
        .\graph1c.ps1 help
#>

[CmdletBinding()]
param(
    # Команда: help, build, update, ingest, verify, counters, probe, apply, test, clean,
    #          mcp, web, watch, watch-once, watch-build
    [Parameter(Position = 0)]
    [string]$Команда = 'help',

    # Каталог XML-выгрузки конфигурации.
    [string]$Cfg = '..\Конфигурации\1С_Конфигурация_УТ10Монарх09-10-2026-m16',

    # Как watcher замечает изменения: fs — по событиям файловой системы,
    # poll — по опросу. Значение уходит в -mode как есть.
    [ValidateSet('fs', 'poll')]
    [string]$Mode = 'fs',

    # Период страховки в режиме fs и период проверки в режиме poll.
    [string]$Interval = '5m',

    # Сколько ждать тишины после события, прежде чем разбирать.
    [string]$Debounce = '30s',

    # Подключение к SurrealDB.
    # Имена -Namespace/-Database, а не -Ns/-Db: короткое -Db в PowerShell
    # конфликтует со встроенным псевдонимом -Debug и скрипт не запускается.
    [string]$Addr      = '127.0.0.1:8000',
    [string]$User      = 'root',
    [string]$Pass      = 'root',
    [string]$Namespace = 'graph1c',
    [string]$Database  = 'graph1c',

    # Адрес веб-панели.
    [string]$Listen = '127.0.0.1:8099'
)

$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

$root   = Split-Path -Parent $MyInvocation.MyCommand.Path
$binary = Join-Path $root 'bin\graph1c.exe'
$mcp    = Join-Path $root 'bin\graph1c-mcp.exe'
$web    = Join-Path $root 'bin\graph1c-web.exe'
$watch  = Join-Path $root 'bin\graph1c-watch.exe'
$go     = 'C:\go\bin\go.exe'

Set-Location $root
if (-not (Test-Path $go)) { $go = 'go' }

function Собрать {
    Write-Host "собираю $binary" -ForegroundColor DarkGray
    & $go build -o $binary '.\cmd\graph1c'
    if ($LASTEXITCODE -ne 0) { throw "сборка не удалась: $LASTEXITCODE" }
}

function СобратьMcp {
    Write-Host "собираю $mcp" -ForegroundColor DarkGray
    & $go build -o $mcp '.\cmd\graph1c-mcp'
    if ($LASTEXITCODE -ne 0) { throw "сборка mcp не удалась: $LASTEXITCODE" }
}

function СобратьWeb {
    Write-Host "собираю $web" -ForegroundColor DarkGray
    & $go build -o $web '.\cmd\graph1c-web'
    if ($LASTEXITCODE -ne 0) { throw "сборка web не удалась: $LASTEXITCODE" }
}

function СобратьWatch {
    Write-Host "собираю $watch" -ForegroundColor DarkGray
    & $go build -o $watch '.\cmd\graph1c-watch'
    if ($LASTEXITCODE -ne 0) { throw "сборка watch не удалась: $LASTEXITCODE" }
}

# Запустить graph1c с заданными аргументами, предварительно собрав бинарь.
function Выполнить {
    param([string[]]$Аргументы)
    Собрать
    & $binary @Аргументы
    if ($LASTEXITCODE -ne 0) { throw "graph1c завершился с кодом $LASTEXITCODE" }
}

$подключение = @('-addr', $Addr, '-user', $User, '-pass', $Pass, '-ns', $Namespace, '-db', $Database)

switch ($Команда.ToLower()) {

    'help' {
        Write-Host @"
graph1c — цели

  .\graph1c.ps1 build     собрать bin\graph1c.exe
  .\graph1c.ps1 update    обновить граф по новой выгрузке (инкрементально)
  .\graph1c.ps1 ingest    загрузить всё заново (полная перезагрузка)
  .\graph1c.ps1 verify    сверить счётчики с фактами
  .\graph1c.ps1 counters  пересчитать частоты и счётчики
  .\graph1c.ps1 probe     что лежит в базе
  .\graph1c.ps1 mcp       запустить MCP-сервер (обычно подключает агент)
  .\graph1c.ps1 web       запустить веб-панель на $Listen
  .\graph1c.ps1 watch     следить за выгрузкой, разбирать при изменениях
  .\graph1c.ps1 watch-once  одна проверка и выход (для расписания)
  .\graph1c.ps1 apply     применить schema.surql
  .\graph1c.ps1 test      прогнать тесты
  .\graph1c.ps1 clean     убрать bin

Путь к выгрузке по умолчанию: $Cfg
Другой путь: .\graph1c.ps1 ingest -Cfg "..\ДругаяВыгрузка"

watch по умолчанию: режим $Mode, страховка $Interval, дебаунс $Debounce.
Другой режим: .\graph1c.ps1 watch -Mode poll -Interval 10m
"@
    }

    'build' { Собрать; СобратьMcp; СобратьWeb; СобратьWatch }

    # Следить за выгрузкой и разбирать её при изменениях. Блокирующий вызов:
    # сервис живёт, пока его не остановили.
    #
    # Собираются оба бинаря: watcher запускает graph1c.exe, и без него он
    # отработал бы вхолостую, посчитав изменения и не сделав ничего.
    'watch' {
        Собрать
        СобратьWatch
        & $watch -cfg $Cfg -mode $Mode -interval $Interval -debounce $Debounce @подключение
        if ($LASTEXITCODE -ne 0) { throw "watch завершился с кодом $LASTEXITCODE" }
    }

    # Разовая проверка: сравнивает выгрузку с файлом состояния и, если
    # изменилась, разбирает. Ненулевой код возврата — разбор не удался,
    # поэтому по расписанию об отказе станет известно.
    'watch-once' {
        Собрать
        СобратьWatch
        & $watch -cfg $Cfg -once @подключение
        $код = $LASTEXITCODE
        if ($код -ne 0) { throw "watch-once: разбор не удался или выгрузка не прочитана (код $код)" }
    }

    'watch-build' { СобратьWatch }

    # MCP-сервер говорит по stdio: запускать его вручную не нужно, к нему
    # подключается агент. Здесь он поднимается для проверки вручную.
    'mcp' {
        СобратьMcp
        & $mcp -addr $Addr -user $User -pass $Pass -ns $Namespace -db $Database -cfg $Cfg
    }

    'mcp-build' { СобратьMcp }

    # Веб-панель: блокирующий вызов, она живёт, пока открыта вкладка.
    # -cfg отдаёт каталог выгрузки: без него ручка /api/source не может показать
    # тело метода — в базе текста модулей нет.
    'web' {
        СобратьWeb
        & $web -addr $Addr -user $User -pass $Pass -ns $Namespace -db $Database -listen $Listen -cfg $Cfg
    }

    'web-build' { СобратьWeb }

    'queries-load' { Выполнить (@('queries-load', '-cfg', $Cfg) + $подключение) }

    'guide-load' {
        Собрать
        # Файл главы называется с пробелами и двойным подчёркиванием, поэтому
        # ищем по маске, а не перечисляем имя в параметре.
        $глава = @(Get-ChildItem -LiteralPath $root -File -Filter "*Работа с запросами*.htm*" |
                    Sort-Object Name | Select-Object -First 1)
        if(-not $глава) {
            Write-Host "глава не найдена в $root" -ForegroundColor Red
            exit 1
        }
        Write-Host ("глава: " + $глава[0].Name) -ForegroundColor DarkGray
        & $binary guide-load -guide $глава[0].FullName
    }

    'update'   { Выполнить (@('update', '-cfg', $Cfg) + $подключение) }
    'ingest'   { Выполнить (@('ingest', '-cfg', $Cfg) + $подключение) }
    'verify'   { Выполнить (@('verify') + $подключение) }
    'counters' { Выполнить (@('counters') + $подключение) }
    'probe'    { Выполнить (@('probe') + $подключение) }
    'apply'    { Выполнить (@('apply', '-cfg', $Cfg) + $подключение) }

    'test' {
        # Тесты собираются в каталог проекта: запуск .exe из %TEMP% на этой
        # машине блокируется правами, и go test падает с «Access is denied».
        & $go test -c -o 'bin\ingest.test.exe' '.\internal\ingest'
        if ($LASTEXITCODE -ne 0) { throw "не собрался тест" }
        & '.\bin\ingest.test.exe' '-test.v=true'
        $код = $LASTEXITCODE
        Remove-Item 'bin\ingest.test.exe' -ErrorAction SilentlyContinue
        if ($код -ne 0) { throw "тесты не прошли: $код" }
    }

    'clean' {
        if (Test-Path 'bin') { Remove-Item 'bin' -Recurse -Force }
        New-Item -ItemType Directory -Path 'bin' | Out-Null
        Write-Host "bin очищен"
    }

    default {
        Write-Host "неизвестная команда: $Команда" -ForegroundColor Red
        Write-Host "доступные: help, build, update, ingest, verify, counters, probe, apply, test, clean,"
        Write-Host "           mcp, web, watch, watch-once, watch-build"
        exit 2
    }
}
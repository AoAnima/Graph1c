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
    [string]$Cfg = '..\Конфигурации\1С_Конфигурация_УТ10Монарх13-10-2026',

    # Как watcher замечает изменения: fs — по событиям файловой системы,
    # poll — по опросу. Значение уходит в -mode как есть.
    [ValidateSet('fs', 'poll')]
    [string]$Mode = 'fs',

    # Период страховки в режиме fs и период проверки в режиме poll.
    [string]$Interval = '5m',

    # Сколько ждать тишины после события, прежде чем разбирать.
    [string]$Debounce = '30s',

    # Файл главы «Работа с запросами» для guide-load. Пусто — искать по проекту.
    [string]$Guide = '',

    # Файл справки платформы docs.db для help-load. Пусто — искать в 1c-mcp-help.
    [string]$Docs = '',

    # Каталог установки платформы с файлами .hbk для help-build.
    # Пусто — искать в C:\Program Files (x86)\1cv8\*\bin.
    [string]$Hbk = '',

    # rebuild: пересобирать принудительно, даже если база цела.
    [switch]$Force,

    # release: куда положить пакет, и что в него положить.
    [string]$Out = '',
    [switch]$WithSurrealDB,
    [switch]$WithSource,
    [switch]$SkipBuild,
    [switch]$Keep,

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
$release = Join-Path $root 'bin\graph1c-release.exe'
$go     = 'C:\go\bin\go.exe'

Set-Location $root
if (-not (Test-Path $go)) { $go = 'go' }

# СобратьПрограмму собирает бинарь, когда это возможно, и берёт готовый, когда
# невозможно.
#
# Зачем это сложнее, чем просто вызвать go build. Скрипт один и тот же и в
# рабочем проекте, и в распакованном релиз-пакете. В пакете исходников нет
# (они кладутся только по --with-source), но бинари уже собраны. Без этой
# проверки любой запуск на развёрнутой машине падал бы на попытке собрать то,
# чего собрать не из чего, — и падал бы молча, если бы Go был установлен.
#
# Четыре случая:
#   есть бинарь и есть исходники -> собираем, бинарь мог устареть
#   есть бинарь, нет исходников  -> берём готовый
#   нет бинаря, есть исходники   -> собираем
#   нет ни того, ни другого       -> это неисправимо, падаем с внятным текстом
function СобратьПрограмму {
    param(
        [Parameter(Mandatory)] [string]$Имя,
        [Parameter(Mandatory)] [string]$Цель,
        [Parameter(Mandatory)] [string]$Исходник
    )

    $бинарьЕсть = Test-Path $Цель
    $исходникиЕсть = Test-Path $Исходник

    if ($бинарьЕсть -and -not $исходникиЕсть) {
        Write-Host "$Имя уже собран, исходников в пакете нет — беру готовый" -ForegroundColor DarkGray
        return
    }
    if (-not $бинарьЕсть -and -not $исходникиЕсть) {
        throw "$Имя нет ни готовым ($Цель), ни исходниками ($Исходник). Соберите пакет заново или запустите .\graph1c.ps1 release -WithSource"
    }

    Write-Host "собираю $Цель" -ForegroundColor DarkGray
    & $go build -o $Цель $Исходник
    if ($LASTEXITCODE -ne 0) { throw "сборка $Имя не удалась: $LASTEXITCODE" }
}

# НайтиКаталогПлатформы ищет каталог bin платформы с файлами .hbk.
#
# Искать приходится потому, что версия платформы стоит в пути и меняется при
# каждом обновлении. Прописать в скрипте 8.3.27.2130 — значит через полгода
# упереться в «каталог не найден» и не понять почему. Берётся самая свежая
# установленная версия: сортировка по имени обратная, и при равной длине
# номера версий это даёт нужный порядок.
#
# Пусто на выходе означает «платформа не установлена» — вызывающий код обязан
# сказать об этом вслух, потому что без справки cfg_help отвечает «ничего не
# найдено», и это неотличимо от «справка есть, но ничего не подошло».
function НайтиКаталогПлатформы {
    $корни = @()
    foreach ($переменная in 'ProgramFiles(x86)', 'ProgramFiles', 'LOCALAPPDATA') {
        $значение = [Environment]::GetEnvironmentVariable($переменная)
        if ($значение) { $корни += (Join-Path $значение '1cv8') }
    }
    foreach ($корень in $корни) {
        if (-not (Test-Path -LiteralPath $корень)) { continue }
        $версии = @(Get-ChildItem -LiteralPath $корень -Directory -ErrorAction SilentlyContinue |
                    Sort-Object Name -Descending)
        foreach ($версия in $версии) {
            $bin = Join-Path $версия.FullName 'bin'
            if (Test-Path -LiteralPath $bin) {
                $есть = @(Get-ChildItem -LiteralPath $bin -Filter '*.hbk' -File -ErrorAction SilentlyContinue)
                if ($есть.Count -gt 0) { return $bin }
            }
        }
    }
    return ''
}

function Собрать       { СобратьПрограмму -Имя 'graph1c'      -Цель $binary -Исходник '.\cmd\graph1c' }
function СобратьMcp    { СобратьПрограмму -Имя 'graph1c-mcp'  -Цель $mcp    -Исходник '.\cmd\graph1c-mcp' }
function СобратьWeb    { СобратьПрограмму -Имя 'graph1c-web'  -Цель $web    -Исходник '.\cmd\graph1c-web' }
function СобратьWatch  { СобратьПрограмму -Имя 'graph1c-watch' -Цель $watch -Исходник '.\cmd\graph1c-watch' }
function СобратьRelease { СобратьПрограмму -Имя 'graph1c-release' -Цель $release -Исходник '.\cmd\graph1c-release' }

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
  .\graph1c.ps1 health    проверить пригодность базы, ничего не меняя
  .\graph1c.ps1 rebuild   починить базу, если она разъехалась
  .\graph1c.ps1 help-build  собрать справку платформы из .hbk
  .\graph1c.ps1 counters  пересчитать частоты и счётчики
  .\graph1c.ps1 probe     что лежит в базе
  .\graph1c.ps1 mcp       запустить MCP-сервер (обычно подключает агент)
  .\graph1c.ps1 web       запустить веб-панель на $Listen
  .\graph1c.ps1 watch     следить за выгрузкой, разбирать при изменениях
  .\graph1c.ps1 watch-once  одна проверка и выход (для расписания)
  .\graph1c.ps1 apply     применить schema.surql
  .\graph1c.ps1 test      прогнать тесты
  .\graph1c.ps1 clean     убрать bin
  .\graph1c.ps1 release   собрать релиз-пакет в dist
  .\graph1c.ps1 release -WithSource -Keep  пакет с исходниками, состав не удалять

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

    # Самопроверяющаяся пересборка. Сначала смотрит, цела ли база, и если да —
    # заканчивается, ничего не трогая. Если не цела или расходятся счётчики —
    # чинит сама и проверяет результат.
    #
    # Коды возврата различаются намеренно: по одному «ошибка» непонятно,
    # чинилось что-то или нет.
    #   0 — база была цела либо починилась
    #   5 — пересборка прошла, но счётчики не сошлись
    #   6 — пересборка прошла, но база непригодна
    'rebuild' {
        Собрать
        $hbk = $Hbk
        if (-not $hbk) { $hbk = НайтиКаталогПлатформы }

        $арг = @('rebuild', '-cfg', $Cfg) + $подключение
        if ($hbk -and (Test-Path -LiteralPath $hbk)) {
            $арг += @('-hbk', $hbk)
        }
        else {
            # Откат на прежний путь через docs.db. Он тянет 312 МБ из соседнего
            # проекта, поэтому к нему приходим только когда платформа не
            # найдена, — то есть когда взять .hbk неоткуда.
            Write-Host "каталог платформы не найден, пробую прежний путь через docs.db" -ForegroundColor Yellow
            $docs = $Docs
            if (-not $docs) {
                $docs = Join-Path (Split-Path -Parent $root) '1c-mcp-help\data\docs.db'
            }
            if (Test-Path -LiteralPath $docs) { $арг += @('-help', $docs) }
        }
        if ($Guide) { $арг += @('-guide', $Guide) }
        if ($Force) { $арг += '-force' }

        & $binary @арг
        $код = $LASTEXITCODE
        if ($код -eq 5) { throw "пересборка прошла, но счётчики не сошлись" }
        if ($код -eq 6) { throw "пересборка оставила базу непригодной" }
        if ($код -ne 0) { throw "rebuild завершился с кодом $код" }
    }

    # Проверка пригодности без починки. Ненулевой код — читать базу нельзя.
    'health' { Выполнить (@('health') + $подключение) }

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

    # Справка платформы. Команда apply пересоздаёт таблицы, и help_doc с
    # cfg_alias после неё пусты: cfg_help и help_search молча начинают отвечать
    # «ничего не найдено», ничем не отличаясь от «справки нет».
    #
    # Загружать приходится раз в 313 МБ SQLite, и он лежит не в проекте, а в
    # соседнем 1c-mcp-help. Путь поэтому задан по умолчанию, но переопределяется.
    # Справка платформы прямо из .hbk, без промежуточной базы.
    #
    # Прежний путь требовал docs.db на 312 МБ из соседнего проекта. Пока он был
    # нужен, справка была отдельным хрупким звеном: забытый или сломанный файл
    # давал пустую справку, а cfg_help отвечал при этом «ничего не найдено» —
    # тем же текстом, что и на пустой базе.
    'help-build' {
        $hbk = $Hbk
        if (-not $hbk) { $hbk = НайтиКаталогПлатформы }
        if (-not $hbk) {
            Write-Host "каталог платформы с файлами .hbk не найден" -ForegroundColor Red
            Write-Host 'укажите путь: .\graph1c.ps1 help-build -Hbk "C:\Program Files (x86)\1cv8\8.3.27.2130\bin"' -ForegroundColor Red
            exit 1
        }
        Write-Host ("справка: " + $hbk) -ForegroundColor DarkGray
        Выполнить (@('help-build', '-hbk', $hbk) + $подключение)
    }

    'help-load' {
        $docs = $Docs
        if (-not $docs) {
            $docs = Join-Path (Split-Path -Parent $root) '1c-mcp-help\data\docs.db'
        }
        if (-not (Test-Path -LiteralPath $docs)) {
            Write-Host "файл справки не найден: $docs" -ForegroundColor Red
            Write-Host "укажите путь: .\graph1c.ps1 help-load -Docs <docs.db>" -ForegroundColor Red
            exit 1
        }
        Write-Host ("справка: " + $docs) -ForegroundColor DarkGray
        Выполнить (@('help-load', '-help', $docs) + $подключение)
    }

    'guide-load' {
        Собрать

        # Путь к главе можно задать явно. Это надёжнее поиска: в рабочем
        # проекте глава лежит в корне, а в распакованном релиз-пакете — в
        # подпапке справка\. Поиск только в корне на развёрнутой машине
        # заканчивался словами «глава не найдена», хотя глава рядом.
        if ($Guide) {
            if (-not (Test-Path -LiteralPath $Guide)) {
                Write-Host "файл главы не найден: $Guide" -ForegroundColor Red
                exit 1
            }
            $глава = @(Get-Item -LiteralPath $Guide)
        }
        else {
            # Имя файла содержит пробелы и двойное подчёркивание, поэтому
            # ищем по маске, а не перечисляем имя. Поиск с -Recurse обязателен:
            # без него подпапка справка\ не просматривается.
            $глава = @(Get-ChildItem -LiteralPath $root -Recurse -File -Filter "*Работа с запросами*.htm*" |
                        Sort-Object Name | Select-Object -First 1)
            if (-not $глава) {
                Write-Host "глава не найдена в $root (искали во всех подпапках)" -ForegroundColor Red
                Write-Host "укажите путь явно: .\graph1c.ps1 guide-load -Guide <файл.htm>" -ForegroundColor Red
                exit 1
            }
        }
        Write-Host ("глава: " + $глава[0].FullName.Replace($root, '')) -ForegroundColor DarkGray
        & $binary guide-load -guide $глава[0].FullName
        if ($LASTEXITCODE -ne 0) { throw "guide-load завершился с кодом $LASTEXITCODE" }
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

    # Сборка релиз-пакета: четыре программы, схема, документация, манифест и
    # хеши. Ненулевой код — пакет не собран, и причины перечислены в выводе.
    #
    # Собирается программой проекта, а не скриптом: язык Go в проекте и так
    # обязателен, а отдельный скрипт требовал бы на целевой машине ещё и
    # интерпретатор ради одной команды.
    'release' {
        СобратьRelease
        $арг = @('release')
        if ($Out)   { $арг += @('-out', $Out) }
        if ($WithSurrealDB) { $арг += '-with-surrealdb' }
        if ($WithSource)    { $арг += '-with-source' }
        if ($SkipBuild)     { $арг += '-skip-build' }
        if ($Keep)          { $арг += '-keep' }

        & $release @арг
        if ($LASTEXITCODE -ne 0) { throw "release завершился с кодом $LASTEXITCODE" }
    }

    'release-build' { СобратьRelease }

    'clean' {
        if (Test-Path 'bin') { Remove-Item 'bin' -Recurse -Force }
        New-Item -ItemType Directory -Path 'bin' | Out-Null
        Write-Host "bin очищен"
    }

    default {
        Write-Host "неизвестная команда: $Команда" -ForegroundColor Red
        Write-Host "доступные: help, build, update, ingest, verify, counters, probe, apply, test, clean,"
        Write-Host "           mcp, web, watch, watch-once, watch-build, guide-load, queries-load"
        Write-Host "           health, rebuild, help-build, help-load"
        Write-Host "           release, release-build"
        exit 2
    }
}

<#
    check_mcp_tools.ps1 — проверка бинаря graph1c-mcp без перезапуска работающего сервера.

    Зачем. Перезапуск чата процесс MCP не поднимает: он живёт отдельно и держит
    в памяти тот бинарь, с которым стартовал. Поэтому после пересборки новые
    инструменты и правки остаются невидимыми, пока процесс не поднят заново.

    Как. Поднимается отдельный экземпляр сервера — свой stdin и stdout, рабочие
    процессы не трогаются. Спрашивается tools/list, затем делаются боевые вызовы
    tools/call.

    Режим обмена — байтовый. На Windows текстовая запись в stdin ломает канал с
    «Invalid argument», и скрипт падает на втором сообщении, выдавая это за
    поломку сервера. Поэтому в stdin пишутся байты UTF-8, а не строка.

    Запуск:
        .\check_mcp_tools.ps1

    Файл обязан лежать в UTF-8 с BOM: Windows PowerShell 5.1 читает .ps1
    без BOM как ANSI, и кириллица в именах рассыпается.
#>

[CmdletBinding()]
param(
    # Каталог XML-выгрузки: без него ручка с телом метода не работает.
    [string]$Cfg = '..\Конфигурации\1С_Конфигурация_УТ10Монарх13-10-2026',

    # Подключение к SurrealDB.
    [string]$Addr      = '127.0.0.1:8000',
    [string]$User      = 'root',
    [string]$Pass      = 'root',
    [string]$Namespace = 'graph1c',
    [string]$Database  = 'graph1c'
)

$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

$root = Split-Path -Parent $MyInvocation.MyCommand.Path
$exe  = Join-Path $root 'bin\graph1c-mcp.exe'

$вызовы = @(
    @{ имя = 'query_guide'
       аргументы = @{ section = '8.2.'; limit = 1 }
       ожидаем   = @('Источники данных', 'виртуальные') }

    @{ имя = 'query_examples'
       аргументы = @{ table = 'РегистрНакопления.ТоварыНаСкладах'; limit = 1 }
       ожидаем   = @('ВЫБРАТЬ', '.bsl') }

    # Поиск конструкции по кодовому имени латиницей. Это единственный путь к
    # LEFTJOIN и подобным: по-русски в kw их нет, в теле документа латинского
    # кода тоже нет. Раньше where=имена подставлял kw и возвращал пустоту.
    @{ имя = 'help_search'
       аргументы = @{ q = 'LEFTJOIN'; src = 'shquery_ru'; where = 'имена'; limit = 3 }
       ожидаем   = @('LEFTJOIN') }

    @{ имя = 'help_search'
       аргументы = @{ q = 'ISNULL'; src = 'shquery_ru'; where = 'имена'; limit = 3 }
       ожидаем   = @('ISNULL') }
)

if (-not (Test-Path -LiteralPath $exe)) {
    Write-Host "нет бинаря: $exe" -ForegroundColor Red
    exit 1
}

$psi = [Diagnostics.ProcessStartInfo]::new()
$psi.FileName               = $exe
$psi.Arguments              = "-addr $Addr -user $User -pass $Pass -ns $Namespace -db $Database -cfg `"$Cfg`""
$psi.UseShellExecute        = $false
$psi.RedirectStandardInput  = $true
$psi.RedirectStandardOutput = $true
$psi.RedirectStandardError  = $true
$psi.CreateNoWindow         = $true
# Кодировка чтения задаётся явно: иначе ответы с русскими заголовками приходят
# в кодировке консоли и разбираются в молоко.
$psi.StandardOutputEncoding = [Text.Encoding]::UTF8

$процесс = [Diagnostics.Process]::new()
$процесс.StartInfo = $psi
if (-not $процесс.Start()) {
    Write-Host "сервер не запустился: $exe" -ForegroundColor Red
    exit 1
}

# Отправить пишет JSON в stdin байтами UTF-8.
function Отправить {
    param([Parameter(Mandatory)][hashtable]$сообщение)
    $байты = [Text.Encoding]::UTF8.GetBytes(($сообщение | ConvertTo-Json -Depth 10 -Compress) + "`n")
    $процесс.StandardInput.BaseStream.Write($байты, 0, $байты.Length)
    $процесс.StandardInput.BaseStream.Flush()
}

# Ждать читает строки, пока не найдёт ответ с нужным id.
function Ждать {
    param([Parameter(Mandatory)][int]$id)
    while ($true) {
        $строка = $процесс.StandardOutput.ReadLine()
        if ($null -eq $строка) { return $null }
        if (-not $строка.Trim()) { continue }
        $сообщение = $строка | ConvertFrom-Json
        if ($сообщение.id -eq $id) { return $сообщение }
    }
}

$плохо = 0

try {
    Отправить @{ jsonrpc = '2.0'; id = 1; method = 'initialize'
                params = @{ protocolVersion = '2024-11-05'; capabilities = @{}
                            clientInfo = @{ name = 'proverka'; version = '1' } } }
    $null = Ждать 1
    Отправить @{ jsonrpc = '2.0'; method = 'notifications/initialized' }

    Отправить @{ jsonrpc = '2.0'; id = 2; method = 'tools/list'; params = @{} }
    $ответ = Ждать 2
    if ($null -eq $ответ) {
        Write-Host 'сервер не ответил на tools/list' -ForegroundColor Red
        exit 1
    }

    $инструменты = @($ответ.result.tools | ForEach-Object { $_.name } | Sort-Object)
    Write-Host "инструментов в бинаре: $($инструменты.Count)"
    Write-Host ('   ' + ($инструменты -join ', '))

    foreach ($имя in @('query_guide', 'query_examples')) {
        if ($инструменты -notcontains $имя) {
            Write-Host "НЕТ ИНСТРУМЕНТА $имя" -ForegroundColor Red
            $плохо++
        }
    }

    $id = 10
    foreach ($вызов in $вызовы) {
        $id++
        Отправить @{ jsonrpc = '2.0'; id = $id; method = 'tools/call'
                     params = @{ name = $вызов.имя; arguments = $вызов.аргументы } }
        $ответ = Ждать $id
        $подпись = "$($вызов.имя) $(($вызов.аргументы.GetEnumerator() | ForEach-Object { "$($_.Key)=$($_.Value)" }) -join ' ')"

        if ($null -eq $ответ) {
            Write-Host "  НЕТ ОТВЕТА $подпись" -ForegroundColor Red
            $плохо++
            continue
        }
        if ($ответ.PSObject.Properties.Name -contains 'error') {
            Write-Host "  ОШИБКА $подпись : $($ответ.error | ConvertTo-Json -Compress -Depth 5)" -ForegroundColor Red
            $плохо++
            continue
        }

        $результат = $ответ.result
        $текст = (@($результат.content | ForEach-Object { $_.text }) -join '')
        if ($результат.isError) {
            $кусок = if ($текст.Length -gt 160) { $текст.Substring(0, 160) } else { $текст }
            Write-Host "  ОТКАЗ $подпись : $кусок" -ForegroundColor Red
            $плохо++
            continue
        }

        Write-Host "  ок  $подпись - $($текст.Length) символов"
        foreach ($надо in $вызов.ожидаем) {
            if (-not $текст.Contains($надо)) {
                Write-Host "      НЕТ '$надо'" -ForegroundColor Red
                $плохо++
            }
        }
    }
}
finally {
    if (-not $процесс.HasExited) {
        $процесс.Kill()
        $процесс.WaitForExit(5000) | Out-Null
    }
    $процесс.Dispose()
}

exit $(if ($плохо) { 1 } else { 0 })
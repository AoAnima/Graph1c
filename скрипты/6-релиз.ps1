# Сборка релиз-пакета Graph1c в ZIP-архив.
#
# Состав пакета (рантайм graph1c-runner):
#   bin\graph1c-runner.exe             (пересобирается из исходников, GUI-подсистема)
#   bin\graph1c-updater.exe            (внешний обновлятор, запускается runner'ом)
#   bin\graph1c-runner.settings.json   (относительные пути dbData)
#   bin\icon.jpeg                      (иконка трея)
#   bin\ИНСТРУКЦИЯ_MCP_ДЛЯ_АГЕНТОВ.md  (памятка агенту)
#   web\*                              (статикa панели)
#   migrations\                        (внешние версионированные миграции схемы)
#   schema.surql                       (справочная сводка схемы)
#   *.md                               (инструкции и документация)
#   справка\*                          (глава 8 для guide-load)
#   data\db\                           (пустой каталог данных, если его нет)
#
# SurrealDB и stdio-обёртка намеренно НЕ входят в релиз:
#   surrealdb\surreal.exe кладётся на сервере отдельно (см. УСТАНОВКА.md);
#   MCP подключается к runner по HTTP.
#
# Запуск:
#   powershell -ExecutionPolicy Bypass -File скрипты\6-релиз.ps1
#   powershell -ExecutionPolicy Bypass -File скрипты\6-релиз.ps1 -Version 20261217
#   powershell -ExecutionPolicy Bypass -File скрипты\6-релиз.ps1 -SkipBuild
#
# -SkipBuild упаковывает уже лежащие в bin\ exe без пересборки.
# -OutDir задаёт другой каталог для архива (по умолчанию dist\).

[CmdletBinding()]
param(
    [string]$Version = (Get-Date -Format 'yyyyMMdd-HHmm'),
    [string]$OutDir = '',
    [switch]$SkipBuild,
    [switch]$KeepStaging
)

$ErrorActionPreference = 'Stop'

$корень = Split-Path -Parent $PSScriptRoot
$bin = Join-Path $корень 'bin'
if ($OutDir) {
    if (-not [System.IO.Path]::IsPathRooted($OutDir)) { $OutDir = Join-Path $корень $OutDir }
    $dist = $OutDir
} else {
    $dist = Join-Path $корень 'dist'
}
$имяПакета = "graph1c-$Version"
$staging = Join-Path ([System.IO.Path]::GetTempPath()) $имяПакета
$архив = Join-Path $dist "$имяПакета.zip"

function Шаг([string]$текст) { Write-Host "==> $текст" }
function Ошибка([string]$текст) { Write-Error $текст; exit 1 }

function НайтиGo {
    $кандидат = 'C:\go\bin\go.exe'
    if (Test-Path -LiteralPath $кандидат) { return $кандидат }
    $cmd = Get-Command go.exe -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    return $null
}

function ПроверитьGUI([string]$путь) {
    $bytes = [System.IO.File]::ReadAllBytes($путь)
    if ($bytes.Length -lt 0x40) { return $false }
    $pe = [BitConverter]::ToInt32($bytes, 0x3C)
    $subsystem = [BitConverter]::ToUInt16($bytes, $pe + 0x5C)
    return ($subsystem -eq 2)
}

try {
    if (Test-Path -LiteralPath $staging) { Remove-Item -LiteralPath $staging -Recurse -Force }
    $null = New-Item -ItemType Directory -Force -Path (Join-Path $staging 'bin')
    $null = New-Item -ItemType Directory -Force -Path (Join-Path $staging 'web')
    $null = New-Item -ItemType Directory -Force -Path (Join-Path $staging 'data\db')

    # --- бинари: runner (GUI) и updater (консольный, запускается скрытно) ---
    $runner = Join-Path $staging 'bin\graph1c-runner.exe'
    $updater = Join-Path $staging 'bin\graph1c-updater.exe'
    if ($SkipBuild) {
        Шаг 'Копирую готовые graph1c-runner.exe и graph1c-updater.exe из bin (без пересборки)'
        foreach ($файл in @('graph1c-runner.exe', 'graph1c-updater.exe')) {
            $источник = Join-Path $bin $файл
            if (-not (Test-Path -LiteralPath $источник)) {
                Ошибка "нет файла: $источник (соберите без -SkipBuild или выполните make build)"
            }
            Copy-Item -LiteralPath $источник -Destination (Join-Path $staging "bin\$файл")
        }
    } else {
        $go = НайтиGo
        if (-not $go) { Ошибка 'Go не найден (ожидался C:\go\bin\go.exe или go.exe в PATH)' }
        Шаг "Собираю graph1c-runner (GUI) и graph1c-updater через $go"
        Push-Location $корень
        try {
            & $go build -ldflags "-H=windowsgui -X graph1c/internal/version.Version=$Version" -o $runner ./cmd/graph1c-runner
            if ($LASTEXITCODE -ne 0) { Ошибка 'сборка graph1c-runner завершилась с ошибкой' }
            & $go build -ldflags "-X graph1c/internal/version.Version=$Version" -o $updater ./cmd/graph1c-updater
            if ($LASTEXITCODE -ne 0) { Ошибка 'сборка graph1c-updater завершилась с ошибкой' }
        } finally {
            Pop-Location
        }
    }
    if (-not (ПроверитьGUI $runner)) { Ошибка 'graph1c-runner.exe не GUI (PE Subsystem != 2)' }

    # --- статика, миграции, документация и глава 8 ---
    Шаг 'Копирую web, migrations, schema.surql, документацию, главу 8, иконку и инструкцию'
    Copy-Item -Path (Join-Path $корень 'web\*') -Destination (Join-Path $staging 'web') -Recurse
    $миграции = Join-Path $корень 'migrations'
    if (-not (Test-Path -LiteralPath (Join-Path $миграции 'service')) -or -not (Test-Path -LiteralPath (Join-Path $миграции 'graph'))) {
        Ошибка 'нет каталога migrations\service или migrations\graph — без него runner не запустится'
    }
    Copy-Item -LiteralPath $миграции -Destination (Join-Path $staging 'migrations') -Recurse
    Copy-Item -LiteralPath (Join-Path $корень 'schema.surql') -Destination (Join-Path $staging 'schema.surql')
    Get-ChildItem -LiteralPath $корень -Filter '*.md' -File | ForEach-Object {
        Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $staging $_.Name)
    }
    $справка = Join-Path $staging 'справка'
    $главаФайлы = @(Get-ChildItem -LiteralPath $корень -File -ErrorAction SilentlyContinue |
        Where-Object { $_.Extension -ieq '.htm' -or $_.Extension -ieq '.html' })
    if ($главаФайлы.Count -gt 0) {
        $null = New-Item -ItemType Directory -Force -Path $справка
        foreach ($файл in $главаФайлы) {
            Copy-Item -LiteralPath $файл.FullName -Destination (Join-Path $справка $файл.Name)
            $основа = [System.IO.Path]::GetFileNameWithoutExtension($файл.Name)
            $ресурсы = Join-Path $корень ($основа + '_files')
            if (Test-Path -LiteralPath $ресурсы) {
                Copy-Item -LiteralPath $ресурсы -Destination (Join-Path $справка ($основа + '_files')) -Recurse
            }
        }
    }
    Copy-Item -LiteralPath (Join-Path $bin 'icon.jpeg') -Destination (Join-Path $staging 'bin\icon.jpeg')
    Copy-Item -LiteralPath (Join-Path $bin 'ИНСТРУКЦИЯ_MCP_ДЛЯ_АГЕНТОВ.md') -Destination (Join-Path $staging 'bin\ИНСТРУКЦИЯ_MCP_ДЛЯ_АГЕНТОВ.md')

    # --- настройки: пути относительные от bin\, без чужих локальных путей ---
    Шаг 'Пишу graph1c-runner.settings.json с относительными путями'
    $настройки = [ordered]@{
        cfg                   = ''
        hbk                   = ''
        dbBin                 = '..\surrealdb\surreal.exe'
        dbData                = '..\data\db'
        dumpMode              = 'incremental'
        updateMode            = 'update'
        updateAuto            = $true
        updateRepo            = 'AoAnima/Graph1c'
        updateIntervalMinutes = 360
        updateBackup          = $true
        updateBackupKeep      = 1
    }
    $json = $настройки | ConvertTo-Json -Depth 4
    $utf8БезBOM = New-Object System.Text.UTF8Encoding($false)
    [System.IO.File]::WriteAllText((Join-Path $staging 'bin\graph1c-runner.settings.json'), $json + "`n", $utf8БезBOM)

    # --- архив ---
    $null = New-Item -ItemType Directory -Force -Path $dist
    if (Test-Path -LiteralPath $архив) { Remove-Item -LiteralPath $архив -Force }
    Шаг "Упаковываю в $архив"
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [System.IO.Compression.ZipFile]::CreateFromDirectory(
        $staging,
        $архив,
        [System.IO.Compression.CompressionLevel]::Optimal,
        $true)

    $хеш = (Get-FileHash -LiteralPath $архив -Algorithm SHA256).Hash.ToLower()
    $хешФайл = "$архив.sha256"
    [System.IO.File]::WriteAllText($хешФайл, ($хеш + "  " + (Split-Path -Leaf $архив) + "`n"), $utf8БезBOM)
    $размер = [math]::Round((Get-Item -LiteralPath $архив).Length / 1MB, 1)
    Write-Host ''
    Write-Host "Готово: $архив"
    Write-Host "Размер: $размер МБ"
    Write-Host "SHA256: $хеш"
    Write-Host "Файл суммы: $хешФайл"
} finally {
    if (-not $KeepStaging -and (Test-Path -LiteralPath $staging)) {
        Remove-Item -LiteralPath $staging -Recurse -Force -ErrorAction SilentlyContinue
    }
}

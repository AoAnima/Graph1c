# Публикация релиза Graph1c: сборка архива, push ветки и тега, GitHub Release.
#
# Изменения должны быть закоммичены. Скрипт:
#   1. проверяет чистое рабочее дерево (если не указан -AllowDirty);
#   2. собирает релизный ZIP и .sha256 через 6-релиз.ps1;
#   3. пушит текущую ветку и тег v<версия>;
#   4. создаёт GitHub Release и прикладывает ZIP и .sha256.
#
# Запуск:
#   powershell -ExecutionPolicy Bypass -File скрипты\7-опубликовать-релиз.ps1 -Version 20261221-1200
#   powershell -ExecutionPolicy Bypass -File скрипты\7-опубликовать-релиз.ps1 -Version ... -SkipBuild
#   powershell -ExecutionPolicy Bypass -File скрипты\7-опубликовать-релиз.ps1 -Version ... -Draft
#   powershell -ExecutionPolicy Bypass -File скрипты\7-опубликовать-релиз.ps1 -Version ... -SkipPush

[CmdletBinding()]
param(
    [string]$Version = (Get-Date -Format 'yyyyMMdd-HHmm'),
    [string]$Repo = 'AoAnima/Graph1c',
    [switch]$SkipBuild,
    [switch]$SkipPush,
    [switch]$Draft,
    [switch]$AllowDirty
)

$ErrorActionPreference = 'Stop'
$корень = Split-Path -Parent $PSScriptRoot
Set-Location $корень

function Шаг([string]$текст) { Write-Host "==> $текст" }
function Ошибка([string]$текст) { Write-Error $текст; exit 1 }

if (-not (Get-Command git -ErrorAction SilentlyContinue)) { Ошибка 'git не найден' }
if (-not (Get-Command gh -ErrorAction SilentlyContinue)) { Ошибка 'GitHub CLI (gh) не найден' }
if ($Version -notmatch '^[0-9A-Za-z._-]+$') { Ошибка "недопустимая версия: $Version" }

$статус = & git status --porcelain
if ($LASTEXITCODE -ne 0) { Ошибка 'не удалось проверить состояние git' }
if ($статус -and -not $AllowDirty) {
    Ошибка 'в рабочем дереве есть незакоммиченные изменения — закоммитьте их или запустите с -AllowDirty'
}
$ветка = (& git rev-parse --abbrev-ref HEAD).Trim()
if ($LASTEXITCODE -ne 0 -or -not $ветка -or $ветка -eq 'HEAD') {
    Ошибка 'нельзя публиковать релиз из detached HEAD'
}
$тег = "v$Version"
& git rev-parse -q --verify "refs/tags/$тег" *> $null
if ($LASTEXITCODE -eq 0) { Ошибка "тег $тег уже существует" }

# --- сборка ---
$параметрыСборки = @{ Version = $Version }
if ($SkipBuild) { $параметрыСборки['SkipBuild'] = $true }
Шаг "Собираю релиз $Version"
& (Join-Path $PSScriptRoot '6-релиз.ps1') @параметрыСборки
if ($LASTEXITCODE -ne 0) { Ошибка "сборка релиза завершилась с ошибкой (код $LASTEXITCODE)" }

$архив = Join-Path (Join-Path $корень 'dist') "graph1c-$Version.zip"
$хэшФайл = "$архив.sha256"
if (-not (Test-Path -LiteralPath $архив)) { Ошибка "нет архива: $архив" }
if (-not (Test-Path -LiteralPath $хэшФайл)) { Ошибка "нет файла суммы: $хэшФайл" }

# --- git push ---
if (-not $SkipPush) {
    Шаг "Пушу ветку $ветка"
    & git push -u origin $ветка
    if ($LASTEXITCODE -ne 0) { Ошибка "не удалось запушить ветку $ветка" }
    Шаг "Ставлю тег $тег"
    & git tag -a $тег -m "Graph1c $Version"
    if ($LASTEXITCODE -ne 0) { Ошибка "не удалось создать тег $тег" }
    Шаг "Пушу тег $тег"
    & git push origin $тег
    if ($LASTEXITCODE -ne 0) { Ошибка "не удалось запушить тег $тег" }
} else {
    Шаг 'Push пропущен (-SkipPush)'
}

# --- GitHub Release ---
Шаг "Создаю GitHub Release $тег в $Repo"
$заметки = "Graph1c $Version. Автоматическое обновление: runner проверяет этот релиз и запускает graph1c-updater.exe."
$аргументыРелиза = @(
    'release', 'create', $тег, $архив, $хэшФайл,
    '--repo', $Repo,
    '--title', "Graph1c $Version",
    '--notes', $заметки
)
if ($Draft) { $аргументыРелиза += '--draft' }
& gh @аргументыРелиза
if ($LASTEXITCODE -ne 0) { Ошибка "не удалось создать GitHub Release $тег" }

Write-Host ''
Write-Host "Релиз опубликован: https://github.com/$Repo/releases/tag/$тег"
Write-Host "Архив: $архив"
Write-Host "Сумма: $хэшФайл"

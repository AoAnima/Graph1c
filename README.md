# Graph1c

> **v2 (graph1c-runner):** один бинарь `bin/graph1c-runner.exe` без режимов/ключей.
> Запуск = SurrealDB + веб-панель + MCP HTTP endpoint (`/mcp`).
> Для MCP-клиентов со stdio (OpenCode/Antigravity) есть тонкая обёртка `bin/graph1c-mcp-stdio.exe`.

Graph1c строит граф конфигурации 1С в SurrealDB: объекты метаданных, связи по типам реквизитов, модули, объявления и граф вызовов методов.

## Быстрый запуск

```powershell
bin\graph1c-runner.exe
```

После запуска:
- веб-панель: `http://127.0.0.1:8099/login` (вход `admin` / `P@sS`, сессия 30 дней)
- операции (rebuild/ingest/update/...): `http://127.0.0.1:8099/ops.html`
- токены MCP: `http://127.0.0.1:8099/tokens.html` (ссылка есть на странице операций)
- MCP endpoint (HTTP): `http://127.0.0.1:8099/mcp` — только с `Authorization: Bearer <токен>`

Runner сам ищет `surrealdb/surreal.exe` и каталог данных `data/db` рядом с проектом/бинарём.

Для удалённого доступа запускайте с `-tls`: runner включает HTTPS и при
отсутствии своих файлов создаёт самоподписанный сертификат в `data\tls\`
(`cert.pem`, `key.pem`; SAN: `localhost`, имя машины, `127.0.0.1`, `::1`,
локальные IP). Свои файлы задаются флагами `-tls-cert` / `-tls-key`. По
умолчанию сервер слушает `0.0.0.0:8099` (`-listen` меняет адрес).

## MCP для ИИ-агентов

MCP-сервер встроен в `graph1c-runner.exe` и доступен по HTTP. Токены доступа
выпускаются на странице `/tokens.html`: у токена есть имя владельца, срок
действия и фиксированный набор разрешённых баз. Токен видит только свои
конфигурации; без токена `/mcp` отвечает 401.

- endpoint: `http://127.0.0.1:8099/mcp` (JSON-RPC 2.0 / MCP)

### Подключение OpenCode

Основной вариант — remote HTTP с заголовком `Authorization` (готовый JSON
показывает `/tokens.html`):

```json
{
  "mcp": {
    "servers": {
      "graph1c": {
        "type": "remote",
        "url": "http://127.0.0.1:8099/mcp",
        "headers": {
          "Authorization": "Bearer g1c_..."
        }
      }
    }
  }
}
```

Запасной вариант — stdio-обёртка (для OpenCode/Antigravity):

```json
{
  "mcp": {
    "servers": {
      "graph1c": {
        "type": "local",
        "command": [
          "C:\\Users\\Пользователь\\Desktop\\В работе\\Graph1c\\bin\\graph1c-mcp-stdio.exe",
          "-url",
          "http://127.0.0.1:8099/mcp",
          "-token",
          "g1c_..."
        ]
      }
    }
  }
}
```

Токен можно задать переменной окружения `GRAPH1C_TOKEN` вместо `-token`. Для
HTTPS с самоподписанным сертификатом добавьте `-insecure` (или
`GRAPH1C_INSECURE_TLS=1`). Обёртка не содержит логики инструментов — она только
проксирует stdio в HTTP `/mcp` запущенного `graph1c-runner.exe`.

Для remote MCP в OpenCode при запуске runner с `-tls` используйте локальный
HTTP endpoint `http://127.0.0.1:8098/mcp` (открывается только на loopback,
флаг `-local-listen`), чтобы не настраивать доверие к самоподписанному
сертификату.

## Несколько конфигураций

Один экземпляр SurrealDB хранит несколько конфигураций 1С: одна конфигурация =
одно пространство имён, у каждой свой MCP endpoint и своя панель.

```powershell
bin\graph1c-runner.exe configs add -id ut10 -cfg "C:\Выгрузки\УТ10" -panel 127.0.0.1:8099
bin\graph1c-runner.exe ingest -config ut10
bin\graph1c-runner.exe serve  -config ut10

bin\graph1c-runner.exe configs add -id ut11 -cfg "C:\Выгрузки\УТ11" -panel 127.0.0.1:8100
bin\graph1c-runner.exe ingest -config ut11
bin\graph1c-runner.exe serve  -config ut11
```

Реестр хранится в SurrealDB, в служебном пространстве `graph1c` (`graph1c/graph1c`,
таблица `cfg_config`). Там же, только в `graph1c/graph1c`, лежат общие для всех
конфигураций справка платформы (`help_doc`), псевдонимы (`cfg_alias`) и
справочник главы 8 (`cfg_query_doc`). В БД каждой конфигурации хранится её граф
и собственный корпус рабочих запросов `cfg_query_text`. Конфигурации не могут
занимать пространство `graph1c`; база по умолчанию совпадает с пространством
имён конфигурации. После `configs add` первая запись становится конфигурацией по
умолчанию: `bin\graph1c-runner.exe` без аргументов обслуживает именно её.
Подробности, правила ID и ограничения — в [CONFIGS.md](CONFIGS.md).

## Схема, миграции и версия

Схема разделена на сервисную и графовую части и лежит внешними
версионированными миграциями в каталоге `migrations/`
(`migrations/service/*.surql`, `migrations/graph/*.surql`). Runner читает их
при запуске; при старте `serve` применяет недостающие миграции к служебной БД
и каждой конфигурации из реестра, версия, контрольная сумма и время
применения пишутся в `cfg_meta`. Ошибка миграции останавливает запуск с
понятным сообщением. Правка файлов миграций не требует пересборки `exe`;
`schema.surql` оставлен в пакете только как справочная сводка.

Версия бинаря передаётся через `-ldflags -X
graph1c/internal/version.Version=<метка>`, пишется в журнал `serve`, видна в
панели (вверху и в блоке «Справка и синтаксический помощник») и отдаётся
`GET /api/health`. В правом сайдбаре `/ops.html` блок справки показывает
счётчики `help_doc`/`cfg_alias`/`cfg_query_doc`, дату и версию загрузки,
статус фоновой автозагрузки, кнопки `help-build`/`guide-load` и журнал.

В панели можно переименовать загруженную конфигурацию (меняется только
отображаемое название) и загрузить ZIP-архив XML-выгрузки с компьютера: для
новой конфигурации он распакуется в `data\dumps\<id>\` и запустит полную
сборку, для существующей — доступны «Обновить из архива» (update) и
«Пересобрать из архива» (build). После успешного обновления/сборки корпус
`cfg_query_text` пересобирается автоматически; при старте сервиса и при
обновлении пустые справка платформы и справочник запросов загружаются
автоматически, а если источники не найдены — выводится сообщение «не найдено».

Обновление на удалённом сервере может выполняться автоматически: runner
периодически проверяет GitHub Releases (по умолчанию `AoAnima/Graph1c`) и при
наличии новой версии запускает внешний `bin\graph1c-updater.exe`. Обновлятор
скачивает и проверяет архив, штатно останавливает runner, делает резервную
копию `data\db`, заменяет `runner`, `updater`, `web\`, `migrations\`,
документацию и `справка\`, перезапускает сервис и при ошибке откатывается.
Для приватного репозитория нужен GitHub-токен (`updateToken`,
`GRAPH1C_UPDATE_TOKEN` или поле в блоке «Обновление программы» панели).
Проверка и ручной запуск доступны в правом сайдбаре `/ops.html`; ручки
`/api/update`, `/api/update/check`, `/api/update/install`. Подробности,
флаги, журнал и публикация релиза — в [ОБНОВЛЕНИЕ.md](ОБНОВЛЕНИЕ.md).

## Сборка

```powershell
make build VERSION=20261218-1200
# или
go build -ldflags "-H=windowsgui -X graph1c/internal/version.Version=20261218-1200" -o bin/graph1c-runner.exe ./cmd/graph1c-runner
go build -ldflags "-X graph1c/internal/version.Version=20261218-1200" -o bin/graph1c-updater.exe ./cmd/graph1c-updater
go build -ldflags "-X graph1c/internal/version.Version=20261218-1200" -o bin/graph1c-mcp-stdio.exe ./cmd/graph1c-mcp-stdio
```

## CLI (совместимость)

CLI-команды остались для операций/скриптов: `apply`, `ingest`, `update`, `rebuild`, `verify`, `health`, `probe`, `version`, `help-build`, `guide-load`, `queries-load`. `docs-check` и `mcp-check` сохранены в CLI и в `ops.Найти`, но скрыты из списка операций в `/api/ops`. `help-build` и `guide-load` всегда пишут в служебную БД `graph1c/graph1c`; `queries-load` пишет `cfg_query_text` в БД выбранной конфигурации.

Пример:

```powershell
bin\graph1c-runner.exe ingest -cfg "C:\path\to\xml" -addr 127.0.0.1:8000 -user root -pass root -ns graph1c -db graph1c
```

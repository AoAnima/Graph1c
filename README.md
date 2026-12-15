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
- веб-панель: `http://127.0.0.1:8099/`
- операции (rebuild/ingest/update/...): `http://127.0.0.1:8099/ops.html`
- MCP endpoint (HTTP): `http://127.0.0.1:8099/mcp`

Runner сам ищет `surrealdb/surreal.exe` и каталог данных `data/db` рядом с проектом/бинарём.

## MCP для ИИ-агентов

MCP-сервер встроен в `graph1c-runner.exe` и доступен по HTTP:

- endpoint: `http://127.0.0.1:8099/mcp` (JSON-RPC 2.0 / MCP)

### Подключение OpenCode (через stdio-обёртку)

OpenCode запускает MCP как stdio-команду, поэтому используем тонкую обёртку:

```json
{
  "mcp": {
    "graph1c": {
      "type": "local",
      "command": [
        "C:\\Users\\Пользователь\\Desktop\\В работе\\Graph1c\\bin\\graph1c-mcp-stdio.exe",
        "-url",
        "http://127.0.0.1:8099/mcp"
      ],
      "enabled": true
    }
  }
}
```

Обёртка не содержит логики инструментов — она только проксирует stdio в HTTP `/mcp` запущенного `graph1c-runner.exe`.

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
таблица `cfg_config`). Конфигурации не могут занимать пространство `graph1c`;
база по умолчанию совпадает с пространством имён конфигурации.
После `configs add` первая запись становится конфигурацией по умолчанию:
`bin\graph1c-runner.exe` без аргументов обслуживает именно её. Подробности,
правила ID и ограничения — в [CONFIGS.md](CONFIGS.md).

## Сборка

```powershell
make build
# или
go build -ldflags "-H=windowsgui" -o bin/graph1c-runner.exe ./cmd/graph1c-runner
go build -o bin/graph1c-mcp-stdio.exe ./cmd/graph1c-mcp-stdio
```

## CLI (совместимость)

CLI-команды остались для операций/скриптов: `apply-schema`, `ingest`, `update`, `rebuild`, `verify`, `help-build`, `guide-load`, `queries-load`, `health`.

Пример:

```powershell
bin\graph1c-runner.exe ingest -cfg "C:\path\to\xml" -addr 127.0.0.1:8000 -user root -pass root -ns graph1c -db graph1c
```

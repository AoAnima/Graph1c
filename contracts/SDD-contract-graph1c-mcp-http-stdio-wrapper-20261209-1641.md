# SDD: Graph1c runner — MCP по HTTP в одном сервисе + stdio-обёртка

Дата/время: 2026-12-09 16:41
Статус: Черновик (требует согласования перед реализацией)

## Контекст и проблема

Текущий `graph1c-runner.exe` (контракт `SDD-contract-graph1c-runner-unify-20261209-1529.md`) объединяет DB+web+CLI, но MCP для агентов запускается как stdio-процесс (`graph1c-runner.exe mcp ...`) и/или через авто-детект stdin-pipe. Это конфликтует с требованием пользователя:

- запускать **один** бинарь `graph1c-runner.exe` без ключей и без режимов;
- бинарь одновременно поднимает SurrealDB, веб-панель и MCP для агентов;
- MCP должен быть доступен агентам по сетевому протоколу MCP (HTTP endpoint), а не требовать отдельного режима сервиса.

Пользовательское решение (прямое указание): MCP endpoint предоставляется самим `graph1c-runner.exe` по HTTP (протокол MCP). Если клиенту (OpenCode/Antigravity) нужен stdio — делается тонкая внешняя обёртка `stdin/stdout <-> HTTP/MCP` к уже запущенному runner. Обёртка не является режимом основного сервиса.

## Цель

Сделать `graph1c-runner.exe` единым всегда-включённым сервисом: DB + web-панель + MCP HTTP endpoint. Для stdio-клиентов поставить тонкую обёртку.

## Область изменений

### 1) Основной бинарь `cmd/graph1c-runner` (без режимов)

- Запуск без аргументов: поднимает SurrealDB (управляемый), web-панель и MCP HTTP endpoint в одном процессе.
- Никаких пользовательских режимов `serve/mcp` в UX. Аргументы CLI-команд (ingest/update/rebuild/...) остаются только для совместимости существующих ops/скриптов **внутри** проекта (не обязательный пользовательский UX). При запуске двойным кликом/без аргументов — только сервис.
- Поведение по умолчанию: HTTP listen `127.0.0.1:8099` (как сейчас), SurrealDB по текущим настройкам/автопоиску.

### 2) MCP HTTP endpoint в web-сервере

- В существующем HTTP-сервере runner добавляется endpoint MCP: `POST /mcp` (JSON-RPC 2.0, MCP).
- Минимально поддерживаемые методы (как уже реализовано в stdio MCP): `initialize`, `notifications/initialized` (no-op), `ping`, `tools/list`, `tools/call`, `resources/list`, `resources/read`, `prompts/list`, `prompts/get`.
- Ответы — JSON (`application/json`). Для уведомлений (запрос без `id`) — `202 Accepted` без тела.
- Обработчики инструментов/ресурсов/промптов переиспользуются из `internal/mcp` (без дублирования логики инструментов).
- `internal/mcp` рефакторится на транспортно-независимое ядро (обработка JSON-RPC запроса -> ответ) + адаптеры: stdio (для обёртки) и HTTP handler (для runner).

### 3) Тонкая stdio-обёртка (для OpenCode/Antigravity)

- Новый небольшой бинарь: `cmd/graph1c-mcp-stdio` (имя exe: `graph1c-mcp-stdio.exe`).
- Назначение: читать MCP JSON-RPC сообщения из stdin, пересылать POST на `http://127.0.0.1:8099/mcp` (URL настраивается флагом `-url`, по умолчанию localhost), писать JSON-RPC ответ в stdout.
- Это **внешняя обёртка**, не режим основного runner.
- Логи только stderr.
- Не поднимает SurrealDB и не содержит бизнес-логики MCP; только транспортный мост.

### 4) Конфигурация OpenCode

- В `C:\Users\Пользователь\.config\opencode\opencode.json` MCP `graph1c` переключается на обёртку:
  - `command`: `...\Graph1c\bin\graph1c-mcp-stdio.exe -url http://127.0.0.1:8099/mcp`
- Runner при этом должен быть уже запущен пользователем (один бинарь). Обёртка при недоступном runner возвращает понятную MCP/JSON-RPC ошибку в stderr/ответе.

### 5) Makefile / README

- `make build` собирает `bin/graph1c-runner.exe` и `bin/graph1c-mcp-stdio.exe`.
- `make run` запускает только `bin/graph1c-runner.exe` (без ключей).
- README обновляется: основной запуск — один exe; для stdio-клиентов — обёртка; MCP endpoint — `/mcp`.

## Не цели

- Не менять бизнес-логику инструментов Graph1c.
- Не внедрять удалённую авторизацию MCP (локальный сценарий, 127.0.0.1).
- Не делать прогресс-стриминг ingest в панели (отдельная задача).
- Не удалять внутренние CLI-команды, если они используются ops/внутренними вызовами (но не рекламировать как пользовательские режимы).

## Критерии приёмки

1. `go build ./cmd/graph1c-runner` и `go build ./cmd/graph1c-mcp-stdio` проходят.
2. `go test ./...` проходит.
3. Запуск `graph1c-runner.exe` без аргументов поднимает web-панель и `/api/ops` отвечает; SurrealDB стартует/подключается как раньше.
4. `POST /mcp` с `initialize` возвращает корректный MCP JSON-RPC ответ с `protocolVersion` и `serverInfo`.
5. `POST /mcp` с `tools/list` возвращает список инструментов.
6. `graph1c-mcp-stdio.exe -url http://127.0.0.1:8099/mcp` проксирует stdio запросы в HTTP endpoint и возвращает ответы.
7. OpenCode-конфиг использует новый stdio-wrapper (не старый `graph1c-mcp.exe`, не `runner mcp`).
8. Никаких ручных режимов запуска для пользователя: основной сценарий — один exe.

## Риски

- MCP Streamable HTTP имеет нюансы (SSE/streaming) — для текущих клиентов достаточно JSON-RPC POST; при необходимости расширить позже.
- Обёртка зависит от уже запущенного runner: нужна понятная ошибка подключения.
- Текущий запущенный runner нельзя заменить до остановки процесса (учтено).

## План внедрения (после согласования)

1. Закоммитить состояние репозитория.
2. Рефакторинг `internal/mcp`: выделить `ОбработатьЗапрос` (transport-agnostic).
3. Добавить HTTP MCP handler в `internal/web`/`internal/mcp` и подключить в runner.
4. Упростить `cmd/graph1c-runner/main.go`: один путь запуска сервиса без пользовательских режимов.
5. Добавить `cmd/graph1c-mcp-stdio` (прокси stdin/stdout -> HTTP).
6. Обновить Makefile/README/opencode config.
7. Сборка, `go test ./...`, ручная проверка initialize/tools/list через HTTP и через stdio-wrapper.
8. Обновить дневник контрактов, отметить критерии приёмки фактами.

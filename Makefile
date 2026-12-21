# Graph1c v2: единый бинарь graph1c-runner + stdio-обёртка для MCP-клиентов.
# По умолчанию: собрать runner и wrapper.

BINARY = bin/graph1c-runner.exe
UPDATER = bin/graph1c-updater.exe
STDIO  = bin/graph1c-mcp-stdio.exe
ADDR   = 127.0.0.1:8000
USER   = root
PASS   = root
NS     = graph1c
DBNAME = graph1c
LISTEN = 127.0.0.1:8099
CFG    ?= 
DBBIN  ?= surrealdb/surreal.exe
DBDATA ?= data/db
# Версия бинаря подставляется в internal/version.Version через -ldflags -X.
# Релизный скрипт передаёт сюда метку времени; для локальной сборки можно
# задать явно: make build VERSION=20261218-1200.
VERSION ?= dev

.PHONY: all build run serve mcp ingest update rebuild verify health apply-schema help-build guide-load queries-load test test-race check vet clean

all: build

build:
	# windowsgui убирает чёрное окно консоли у трей-приложения: runner живёт
	# в системном лотке, а его журнал нужен только при запуске из терминала.
	go build -ldflags "-H=windowsgui -X graph1c/internal/version.Version=$(VERSION)" -o $(BINARY) ./cmd/graph1c-runner
	go build -ldflags "-X graph1c/internal/version.Version=$(VERSION)" -o $(UPDATER) ./cmd/graph1c-updater
	go build -ldflags "-X graph1c/internal/version.Version=$(VERSION)" -o $(STDIO) ./cmd/graph1c-mcp-stdio

# Запуск сервиса: SurrealDB + web-панель + MCP HTTP endpoint (один бинарь, без режимов)
run: build
	$(BINARY)

serve: run

# Stdio-обёртка MCP для клиентов (OpenCode/Antigravity). Требует запущенный runner.
mcp: build
	$(STDIO) -url http://$(LISTEN)/mcp

apply-schema: build
	$(BINARY) apply -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME)

ingest: build
	$(BINARY) ingest -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME) -cfg "$(CFG)"

update: build
	$(BINARY) update -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME) -cfg "$(CFG)"

rebuild: build
	$(BINARY) rebuild -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME) -cfg "$(CFG)"

verify: build
	$(BINARY) verify -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME)

health: build
	$(BINARY) health -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME)

help-build: build
	$(BINARY) help-build -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME)

guide-load: build
	$(BINARY) guide-load -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME)

queries-load: build
	$(BINARY) queries-load -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME) -cfg "$(CFG)"

test:
	go test ./...

vet:
	go vet ./...

# -race требует cgo и C-компилятор. На Windows это mingw-w64 (gcc), путь к нему
# запоминается через `go env -w CC=...`. Без компилятора цель падает на сборке
# runtime/cgo — это ограничение машины, а не тестов.
test-race:
	CGO_ENABLED=1 go test -race ./internal/web ./internal/ops ./internal/store ./internal/mcp

check: vet test test-race

clean:
	rm -f $(BINARY) $(UPDATER) $(STDIO)

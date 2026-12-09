# Graph1c v2: единый бинарь graph1c-runner.
# По умолчанию: собрать runner.

BINARY = bin/graph1c-runner.exe
ADDR   = 127.0.0.1:8000
USER   = root
PASS   = root
NS     = graph1c
DBNAME = graph1c
LISTEN = 127.0.0.1:8099
CFG    ?=
DBBIN  ?= surrealdb/surreal.exe
DBDATA ?= data/db

.PHONY: all build run serve mcp ingest update rebuild verify health apply-schema help-build guide-load queries-load test clean

all: build

build:
	go build -o $(BINARY) ./cmd/graph1c-runner

# Запуск панели + MCP + автостарт SurrealDB (основной режим)
run: build
	$(BINARY) serve -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME) \
		-listen $(LISTEN) -web web -cfg "$(CFG)" -db-bin "$(DBBIN)" -db-data "$(DBDATA)"

serve: run

# Только MCP stdio (для настройки MCP-клиента вручную)
mcp: build
	$(BINARY) mcp -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME) \
		-cfg "$(CFG)" -db-bin "$(DBBIN)" -db-data "$(DBDATA)"

apply-schema: build
	$(BINARY) apply-schema -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DBNAME)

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

clean:
	rm -f $(BINARY)

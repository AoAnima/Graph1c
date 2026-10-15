# Graph1c — граф конфигурации 1С в SurrealDB.
#
# Путь к выгрузке по умолчанию. В целях используется прямой слэш: обратный
# слэш make считает экранированием и портит кириллицу в пути.
CFG ?= ../1С_Конфигурация_УТ10Монарх

# Подключение к SurrealDB.
ADDR ?= 127.0.0.1:8000
USER ?= root
PASS ?= root
NS   ?= graph1c
DB   ?= graph1c

GO   ?= go
BIN  := bin/graph1c.exe
MCP  := bin/graph1c-mcp.exe
WEB  := bin/graph1c-web.exe
WATCH := bin/graph1c-watch.exe
RELEASE := bin/graph1c-release.exe
SRC  := ./cmd/graph1c
MCPSRC := ./cmd/graph1c-mcp
WEBSRC := ./cmd/graph1c-web
WATCHSRC := ./cmd/graph1c-watch
RELEASESRC := ./cmd/graph1c-release

# Как следит watcher за выгрузкой и как часто страхует по опросу.
MODE     ?= fs
INTERVAL ?= 5m
DEBOUNCE ?= 30s

# Адрес веб-панели.
LISTEN ?= 127.0.0.1:8099

# Ключи сборки релиз-пакета. Пусто — обычный пакет; примеры:
#   make release RELEASEFLAGS=-with-source
#   make release RELEASEFLAGS="-with-source -keep"
RELEASEFLAGS ?=

# Общие флаги подключения для всех команд.
ПОДКЛЮЧЕНИЕ := -addr $(ADDR) -user $(USER) -pass $(PASS) -ns $(NS) -db $(DB)

.PHONY: help build update ingest verify counters probe apply test clean mcp mcp-build web web-build watch watch-build watch-once

help:
	@echo "graph1c — цели Makefile"
	@echo ""
	@echo "  make build     собрать bin\graph1c.exe и bin\graph1c-mcp.exe"
	@echo "  make update    обновить граф по новой выгрузке (инкрементально)"
	@echo "  make ingest    загрузить всё заново (полная перезагрузка)"
	@echo "  make verify    сверить счётчики с фактами"
	@echo "  make counters  пересчитать частоты и счётчики"
	@echo "  make probe     что лежит в базе"
	@echo "  make mcp       запустить MCP-сервер по stdio"
	@echo "  make web       запустить веб-панель на $(LISTEN)"
	@echo "  make watch     следить за выгрузкой и разбирать её при изменениях"
	@echo "  make watch-once  одна проверка и выход (для расписания)"
	@echo "  make menu      список операций в терминале, без веб-панели"
	@echo "  make apply     применить schema.surql"
	@echo "  make test      прогнать тесты"
	@echo "  make clean     убрать bin"
	@echo ""
	@echo "Переопределение пути: make update CFG=\"../ДругаяВыгрузка\""
	@echo "Путь к выгрузке программы ищут сами; CFG нужен только для make."

build:
	@mkdir bin 2>nul
	$(GO) build -o $(BIN) $(SRC)
	$(GO) build -o $(MCP) $(MCPSRC)
	$(GO) build -o $(WEB) $(WEBSRC)
	$(GO) build -o $(WATCH) $(WATCHSRC)
	$(GO) build -o $(RELEASE) $(RELEASESRC)

# Меню программы: список операций с описанием и подтверждением сноса.
# Нужно тогда, когда веб-панель не поднялась: база лежит, а починить её и есть
# задача.
menu: build
	$(BIN) menu $(ПОДКЛЮЧЕНИЕ)

# Инкрементальное обновление: переписываются только изменившиеся модули.
update: build
	$(BIN) update -cfg "$(CFG)" $(ПОДКЛЮЧЕНИЕ)

# Полная перезагрузка: база сносится и наполняется заново.
ingest: build
	$(BIN) ingest -cfg "$(CFG)" $(ПОДКЛЮЧЕНИЕ)

verify: build
	$(BIN) verify $(ПОДКЛЮЧЕНИЕ)

counters: build
	$(BIN) counters $(ПОДКЛЮЧЕНИЕ)

probe: build
	$(BIN) probe $(ПОДКЛЮЧЕНИЕ)

apply: build
	$(BIN) apply -cfg "$(CFG)" $(ПОДКЛЮЧЕНИЕ)

test:
	$(GO) test -c -o bin/ingest.test.exe ./internal/ingest
	bin/ingest.test.exe
	-del bin/ingest.test.exe

mcp-build:
	$(GO) build -o $(MCP) $(MCPSRC)

mcp: mcp-build
	$(MCP) -cfg "$(CFG)" $(ПОДКЛЮЧЕНИЕ)

web-build:
	$(GO) build -o $(WEB) $(WEBSRC)

web: web-build
	$(WEB) -listen $(LISTEN) $(ПОДКЛЮЧЕНИЕ)

watch-build:
	$(GO) build -o $(WATCH) $(WATCHSRC)

# Следить за выгрузкой: при изменениях запускает update, queries-load, verify.
watch: watch-build build
	$(WATCH) -cfg "$(CFG)" -mode $(MODE) -interval $(INTERVAL) -debounce $(DEBOUNCE) $(ПОДКЛЮЧЕНИЕ)

# Одна проверка и выход: ненулевой код возврата, если разбор не удался.
watch-once: watch-build build
	$(WATCH) -cfg "$(CFG)" -once $(ПОДКЛЮЧЕНИЕ)

# Сборка релиз-пакета: четыре программы, схема, документация, манифест и хеши.
# Пакет не собирается, если не хватает программы или схемы, — отправлять
# получателю архив, из которого нечего запускать, незачем.
release-build:
	$(GO) build -o $(RELEASE) $(RELEASESRC)

release: release-build
	$(RELEASE) $(RELEASEFLAGS)

clean:
	@if exist bin rmdir /s /q bin
	@mkdir bin
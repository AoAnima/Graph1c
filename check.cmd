@echo off
rem Проверка проекта на Windows без make: vet, тесты и race-детектор.
rem Для -race нужен C-компилятор (mingw-w64). Путь задаётся один раз:
rem   go env -w CC=C:\path\to\mingw64\bin\gcc.exe
setlocal
set CGO_ENABLED=1

go vet ./...
if errorlevel 1 exit /b 1

go test ./...
if errorlevel 1 exit /b 1

go test -race ./internal/web ./internal/ops ./internal/store ./internal/mcp ./internal/neterr ./cmd/graph1c-mcp-stdio
if errorlevel 1 exit /b 1

echo OK

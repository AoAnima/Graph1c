package main

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"graph1c/internal/configs"
	mcpserver "graph1c/internal/mcp"
	"graph1c/internal/store"
	"graph1c/internal/tools"
	"graph1c/internal/web"
)

func TestНовыйСерверОграничиваетЧтение(t *testing.T) {
	сервер := новыйСервер("127.0.0.1:0", http.NotFoundHandler())
	if сервер.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("ReadHeaderTimeout = %s, ожидалось 10s", сервер.ReadHeaderTimeout)
	}
	if сервер.ReadTimeout != 60*time.Second {
		t.Errorf("ReadTimeout = %s, ожидалось 60s", сервер.ReadTimeout)
	}
	if сервер.IdleTimeout != 120*time.Second {
		t.Errorf("IdleTimeout = %s, ожидалось 120s", сервер.IdleTimeout)
	}
	// Долгий MCP-вызов не должен обрываться таймаутом записи.
	if сервер.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %s, ожидалось 0 (не задан)", сервер.WriteTimeout)
	}
}

func TestИнструментыMCPТребуютConfigID(t *testing.T) {
	путь := filepath.Join(t.TempDir(), configs.ИмяФайла)
	реестр := configs.Реестр{
		Версия: configs.ТекущаяВерсия,
		Конфигурации: []configs.Конфигурация{
			{ID: "ut10", Пространство: "ut10", База: "ut10", Выгрузка: `C:\ut10`},
			{ID: "ut11", Пространство: "ut11", База: "ut11", Выгрузка: `C:\ut11`},
		},
	}
	if err := configs.Сохранить(путь, реестр); err != nil {
		t.Fatal(err)
	}
	менеджер, err := web.НовыйМенеджерКонфигураций(&configs.Файл{Путь: путь}, "127.0.0.1:8000", "root", "root", "")
	if err != nil {
		t.Fatal(err)
	}
	среда := tools.Новый(store.Создать("127.0.0.1:8000", "root", "root", "graph1c", "graph1c"), "")
	инструменты := инструментыMCP(менеджер, среда)

	найти := func(имя string) *mcpserver.Tool {
		for _, и := range инструменты {
			if и.Name == имя {
				return и
			}
		}
		t.Fatalf("инструмент %s не зарегистрирован", имя)
		return nil
	}

	поиск := найти("cfg_object_find")
	if поиск.InputSchema == nil || поиск.InputSchema.Properties["config_id"] == nil {
		t.Fatal("в cfg_object_find нет config_id")
	}
	результат, err := поиск.Handler(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if !результат.IsError || len(результат.Content) == 0 ||
		!strings.Contains(результат.Content[0].Text, "config_id") ||
		!strings.Contains(результат.Content[0].Text, "ut10") ||
		!strings.Contains(результат.Content[0].Text, "ut11") {
		t.Fatalf("ожидалась ошибка со списком id, получено: %+v", результат)
	}

	if err := менеджер.УстановитьАктивный("ut11"); err != nil {
		t.Fatal(err)
	}
	// Выбор активной не заменяет флаг default: MCP без config_id всё ещё
	// обязан получить ошибку со списком ID.
	результат, err = поиск.Handler(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if !результат.IsError || len(результат.Content) == 0 ||
		!strings.Contains(результат.Content[0].Text, "config_id") {
		t.Fatalf("активная конфигурация не должна подменять default для MCP: %+v", результат)
	}
	if err := менеджер.УстановитьПоУмолчанию("ut11"); err != nil {
		t.Fatal(err)
	}
	список := найти("cfg_list_configs")
	результат, err = список.Handler(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	text := результат.Content[0].Text
	for _, часть := range []string{
		`"id": "ut10"`, `"id": "ut11"`,
		`"active": "ut11"`, `"default": "ut11"`,
		`"default": true`, `"default": false`,
	} {
		if !strings.Contains(text, часть) {
			t.Fatalf("в cfg_list_configs нет %q: %s", часть, text)
		}
	}
	if strings.Contains(text, `C:\ut10`) {
		t.Fatalf("cfg_list_configs отдал локальный путь: %s", text)
	}
}

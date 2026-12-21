package main

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"graph1c/internal/configs"
	mcpserver "graph1c/internal/mcp"
	"graph1c/internal/store"
	"graph1c/internal/tools"
	"graph1c/internal/web"
)

func тестовыйМенеджер(t *testing.T, конфигурации ...configs.Конфигурация) *web.МенеджерКонфигураций {
	t.Helper()
	путь := filepath.Join(t.TempDir(), configs.ИмяФайла)
	реестр := configs.Реестр{
		Версия:       configs.ТекущаяВерсия,
		Конфигурации: конфигурации,
	}
	if err := configs.Сохранить(путь, реестр); err != nil {
		t.Fatal(err)
	}
	менеджер, err := web.НовыйМенеджерКонфигураций(&configs.Файл{Путь: путь}, "127.0.0.1:8000", "root", "root", "")
	if err != nil {
		t.Fatal(err)
	}
	return менеджер
}

func триКонфигурации() []configs.Конфигурация {
	return []configs.Конфигурация{
		{ID: "ut10", Пространство: "ut10", База: "ut10", Выгрузка: `C:\ut10`},
		{ID: "ut11", Пространство: "ut11", База: "ut11", Выгрузка: `C:\ut11`},
		{ID: "ut12", Пространство: "ut12", База: "ut12", Выгрузка: `C:\ut12`},
	}
}

func областьС(id ...string) *областьТокена {
	о := &областьТокена{имяВладельца: "тест", конфиги: map[string]bool{}}
	for _, к := range id {
		о.конфиги[к] = true
	}
	return о
}

func TestРазрешитьДляMCPСОбластью(t *testing.T) {
	менеджер := тестовыйМенеджер(t, триКонфигурации()...)
	if err := менеджер.УстановитьПоУмолчанию("ut11"); err != nil {
		t.Fatal(err)
	}
	о := областьС("ut10", "ut11")

	_, каталог, err := разрешитьДляMCPСОбластью(менеджер, "ut11", о)
	if err != nil || каталог != `C:\ut11` {
		t.Fatalf("разрешённый явный id: каталог=%q err=%v", каталог, err)
	}
	_, каталог, err = разрешитьДляMCPСОбластью(менеджер, "", о)
	if err != nil || каталог != `C:\ut11` {
		t.Fatalf("без id должен выбраться default: каталог=%q err=%v", каталог, err)
	}

	_, _, err = разрешитьДляMCPСОбластью(менеджер, "ut12", о)
	if err == nil || !strings.Contains(err.Error(), "не разрешена") ||
		!strings.Contains(err.Error(), "ut10, ut11") {
		t.Fatalf("явный запрещённый id: %v", err)
	}

	// default запрещён токеном — без config_id ошибка со списком разрешённых.
	о2 := областьС("ut10")
	_, каталог, err = разрешитьДляMCPСОбластью(менеджер, "", о2)
	if err != nil || каталог != `C:\ut10` {
		t.Fatalf("единственная разрешённая база должна выбираться без id: каталог=%q err=%v", каталог, err)
	}
	о3 := областьС("ut10", "ut12")
	_, _, err = разрешитьДляMCPСОбластью(менеджер, "", о3)
	if err == nil || !strings.Contains(err.Error(), "config_id") ||
		!strings.Contains(err.Error(), "ut10, ut12") {
		t.Fatalf("без default среди разрешённых: %v", err)
	}

	_, _, err = разрешитьДляMCPСОбластью(менеджер, "", областьС("нет-такой"))
	if err == nil || !strings.Contains(err.Error(), "ни одна") {
		t.Fatalf("пустая область: %v", err)
	}

	// Без области (nil) поведение прежнее.
	_, каталог, err = разрешитьДляMCPСОбластью(менеджер, "", nil)
	if err != nil || каталог != `C:\ut11` {
		t.Fatalf("без области должен работать default: каталог=%q err=%v", каталог, err)
	}
}

func TestСписокКонфигурацийФильтруетсяПоТокену(t *testing.T) {
	менеджер := тестовыйМенеджер(t, триКонфигурации()...)
	if err := менеджер.УстановитьПоУмолчанию("ut11"); err != nil {
		t.Fatal(err)
	}
	среда := tools.Новый(store.Создать("127.0.0.1:8000", "root", "root", "graph1c", "graph1c"), "")
	var список *mcpserver.Tool
	for _, и := range инструментыMCP(менеджер, среда) {
		if и.Name == "cfg_list_configs" {
			список = и
			break
		}
	}
	if список == nil {
		t.Fatal("нет cfg_list_configs")
	}
	ctx := context.WithValue(context.Background(), ключОбласти{}, областьС("ut10"))
	результат, err := список.Handler(ctx, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	текст := результат.Content[0].Text
	if !strings.Contains(текст, `"id": "ut10"`) {
		t.Fatalf("нет разрешённой базы: %s", текст)
	}
	if strings.Contains(текст, `"id": "ut11"`) || strings.Contains(текст, `"id": "ut12"`) {
		t.Fatalf("в списке есть запрещённые базы: %s", текст)
	}
	if strings.Contains(текст, `"default": "ut11"`) {
		t.Fatalf("default запрещённой базы раскрыт: %s", текст)
	}
}

func TestАдресДляБраузера(t *testing.T) {
	случаи := map[string]string{
		"0.0.0.0:8099":     "127.0.0.1:8099",
		":8099":            "127.0.0.1:8099",
		"[::]:8099":        "127.0.0.1:8099",
		"192.168.1.5:8099": "192.168.1.5:8099",
		"127.0.0.1:8099":   "127.0.0.1:8099",
	}
	for вход, ожидание := range случаи {
		if получено := адресДляБраузера(вход); получено != ожидание {
			t.Errorf("адресДляБраузера(%q) = %q, ожидалось %q", вход, получено, ожидание)
		}
	}
}

func TestОбеспечитьСертификат(t *testing.T) {
	каталог := t.TempDir()
	сертПуть, ключПуть, err := обеспечитьСертификат(каталог)
	if err != nil {
		t.Fatal(err)
	}
	данные, err := os.ReadFile(сертПуть)
	if err != nil {
		t.Fatal(err)
	}
	блок, _ := pem.Decode(данные)
	if блок == nil {
		t.Fatal("сертификат не PEM")
	}
	серт, err := x509.ParseCertificate(блок.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	естьLocalhost := false
	for _, имя := range серт.DNSNames {
		if имя == "localhost" {
			естьLocalhost = true
		}
	}
	if !естьLocalhost {
		t.Errorf("в SAN нет localhost: %v", серт.DNSNames)
	}
	естьLoopback := false
	for _, ip := range серт.IPAddresses {
		if ip.String() == "127.0.0.1" {
			естьLoopback = true
		}
	}
	if !естьLoopback {
		t.Errorf("в SAN нет 127.0.0.1: %v", серт.IPAddresses)
	}
	if _, err := os.Stat(ключПуть); err != nil {
		t.Fatalf("нет ключа: %v", err)
	}
	// Повторный вызов не перегенерирует файлы.
	сертПуть2, ключПуть2, err := обеспечитьСертификат(каталог)
	if err != nil || сертПуть2 != сертПуть || ключПуть2 != ключПуть {
		t.Fatalf("повторный вызов: %q %q %v", сертПуть2, ключПуть2, err)
	}
	данные2, _ := os.ReadFile(сертПуть2)
	if string(данные) != string(данные2) {
		t.Fatal("сертификат перегенерирован без причины")
	}
}

func TestЗащитаMCPТокеномБезТокена(t *testing.T) {
	вызван := false
	обработчик := защитаMCPТокеном(nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		вызван = true
		w.WriteHeader(http.StatusOK)
	}))
	запрос := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0"}`))
	ответ := httptest.NewRecorder()
	обработчик.ServeHTTP(ответ, запрос)
	if ответ.Code != http.StatusUnauthorized {
		t.Fatalf("код = %d, ожидалось 401", ответ.Code)
	}
	if !strings.Contains(ответ.Header().Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("нет WWW-Authenticate Bearer: %q", ответ.Header().Get("WWW-Authenticate"))
	}
	if !strings.Contains(ответ.Body.String(), "-32001") {
		t.Fatalf("нет JSON-RPC ошибки -32001: %s", ответ.Body.String())
	}
	if вызван {
		t.Fatal("обработчик MCP вызван без токена")
	}

	запрос2 := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	запрос2.Header.Set("Authorization", "Basic xxx")
	ответ2 := httptest.NewRecorder()
	обработчик.ServeHTTP(ответ2, запрос2)
	if ответ2.Code != http.StatusUnauthorized {
		t.Fatalf("Basic-заголовок: код = %d, ожидалось 401", ответ2.Code)
	}
}

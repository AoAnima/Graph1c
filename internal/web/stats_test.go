package web

// P-13: карточка базы должна собираться одним пакетным запросом, а при отказе
// пакета — не терять всё, а дочитывать таблицы по одной, как раньше.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"graph1c/internal/store"
)

// базаСтатистики поднимает поддельную SurrealDB и записывает тексты запросов.
func базаСтатистики(t *testing.T, обработчик func(запрос string) string) (*store.Клиент, func() []string) {
	t.Helper()
	var мутекс sync.Mutex
	var запросы []string
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		тело, ошибка := io.ReadAll(r.Body)
		if ошибка != nil {
			http.Error(w, "плохой запрос", http.StatusBadRequest)
			return
		}
		запрос := string(тело)
		мутекс.Lock()
		запросы = append(запросы, запрос)
		мутекс.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, обработчик(запрос))
	}))
	t.Cleanup(сервер.Close)
	return store.Создать(сервер.URL, "пользователь", "пароль", "ns", "db"), func() []string {
		мутекс.Lock()
		defer мутекс.Unlock()
		return append([]string(nil), запросы...)
	}
}

func ответБазы(результат string) string {
	return `{"status":"OK","result":` + результат + `}`
}

// TestСтатистикаБазыОднимЗапросом: девять счётчиков, мета и виды приходят
// одним HTTP-запросом; значения раскладываются по своим местам.
func TestСтатистикаБазыОднимЗапросом(t *testing.T) {
	к, журнал := базаСтатистики(t, func(запрос string) string {
		switch {
		case strings.Contains(запрос, "FROM cfg_call_freq GROUP ALL"):
			части := make([]string, 0, 11)
			for i := 0; i < 9; i++ {
				части = append(части, ответБазы(fmt.Sprintf(`[{"count":%d}]`, 101+i)))
			}
			части = append(части, ответБазы(`[{"k":"version","v":"1"}]`))
			части = append(части, ответБазы(`[{"type":"Документ","count":7}]`))
			return "[" + strings.Join(части, ",") + "]"
		case strings.Contains(запрос, "FROM cfg_meta WHERE"):
			return "[" + ответБазы(`[]`) + "]" // хеша схемы нет — это не мешает счётчикам
		case strings.Contains(запрос, "RETURN 1"):
			return "[" + ответБазы(`1`) + "]"
		default:
			t.Errorf("неожиданный запрос: %s", запрос)
			return "[" + ответБазы(`[]`) + "]"
		}
	})

	п := &Панель{к: к}
	стат := п.статистикаБазы()

	счётчики, _ := стат["counts"].(map[string]int)
	таблицы := []string{"cfg_object", "cfg_module", "cfg_declaration", "cfg_call", "cfg_ref", "cfg_use", "cfg_method", "cfg_call_freq", "help_doc"}
	for i, таблица := range таблицы {
		if получили, ждали := счётчики[таблица], 101+i; получили != ждали {
			t.Errorf("%s: count %d, ждали %d", таблица, получили, ждали)
		}
	}
	мета, _ := стат["meta"].(map[string]any)
	if мета["version"] != "1" {
		t.Errorf("мета не разобрана: %v", мета)
	}
	типы, _ := стат["kinds"].([]map[string]any)
	if len(типы) != 1 || типы[0]["kind"] != "Документ" || типы[0]["count"] != 7 {
		t.Errorf("виды не разобраны: %v", типы)
	}

	// Проверка, что базы и пакет — по одному запросу: всего два обращения
	// вместо тринадцати. Проверка схемы здесь в базу не ходит: schema.surql
	// не лежит рядом с тестовым бинарником, и состояние схемы определяется
	// без запроса — карточка от этого счётчики не теряет.
	запросы := журнал()
	if len(запросы) != 2 {
		t.Fatalf("обращений к базе %d, ждали 2: %v", len(запросы), запросы)
	}
	пакет := запросы[1]
	for _, таблица := range таблицы {
		if !strings.Contains(пакет, "FROM "+таблица+" GROUP ALL;") {
			t.Errorf("в пакете нет счётчика %s: %s", таблица, пакет)
		}
	}
	if !strings.Contains(пакет, "SELECT k, v FROM cfg_meta;") {
		t.Errorf("в пакете нет меты: %s", пакет)
	}
	if !strings.Contains(пакет, "GROUP BY type") {
		t.Errorf("в пакете нет распределения по видам: %s", пакет)
	}
}

// TestСтатистикаБазыЗапаснойОбход: если пакет не прошёл (например, не готова
// схема), карточка не должна остаться пустой — таблицы дочитываются по одной.
func TestСтатистикаБазыЗапаснойОбход(t *testing.T) {
	к, журнал := базаСтатистики(t, func(запрос string) string {
		switch {
		// Пакет узнаётся по нескольким операторам сразу: одиночные запросы
		// счётчиков и меты похожи на его части.
		case strings.Contains(запрос, "FROM cfg_object GROUP ALL;") &&
			strings.Contains(запрос, "FROM help_doc GROUP ALL;"):
			return `[{"status":"ERR","result":"нет таблицы"}]`
		case strings.Contains(запрос, "RETURN 1"):
			return "[" + ответБазы(`1`) + "]"
		case strings.Contains(запрос, "GROUP BY type"):
			return "[" + ответБазы(`[{"type":"Документ","count":7}]`) + "]"
		case strings.Contains(запрос, "FROM cfg_meta;"):
			return "[" + ответБазы(`[{"k":"version","v":"1"}]`) + "]"
		case strings.Contains(запрос, "GROUP ALL;"):
			return "[" + ответБазы(`[{"count":5}]`) + "]"
		default:
			t.Errorf("неожиданный запрос: %s", запрос)
			return "[" + ответБазы(`[]`) + "]"
		}
	})

	п := &Панель{к: к}
	стат := п.статистикаБазы()

	счётчики, _ := стат["counts"].(map[string]int)
	if len(счётчики) != 9 {
		t.Fatalf("счётчиков %d, ждали 9: %v", len(счётчики), счётчики)
	}
	for таблица, количество := range счётчики {
		if количество != 5 {
			t.Errorf("%s: count %d, ждали 5", таблица, количество)
		}
	}
	мета, _ := стат["meta"].(map[string]any)
	if мета["version"] != "1" {
		t.Errorf("мета не разобрана: %v", мета)
	}
	типы, _ := стат["kinds"].([]map[string]any)
	if len(типы) != 1 || типы[0]["kind"] != "Документ" {
		t.Errorf("виды не разобраны: %v", типы)
	}

	// 2 служебных запроса (проверка базы + пакет) + 9 счётчиков + мета +
	// виды = 13. Проверка схемы в тесте в базу не ходит, см. первый тест.
	if запросов := журнал(); len(запросов) != 13 {
		t.Fatalf("обращений к базе %d, ждали 13: %v", len(запросов), запросов)
	}
}

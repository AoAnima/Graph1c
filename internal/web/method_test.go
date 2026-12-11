package web

// P-15: связи метода собираются тремя обращениями к базе вместо пяти.
// Объявления и вызывающие идут одним пакетом, а вид и имя владельца читаются
// через module.owner в тех же запросах — отдельный запрос видов не нужен.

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

func серверМетода(t *testing.T, обработчик func(запрос string) string) (*store.Клиент, func() []string) {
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

// TestСвязиМетодаТриОбращения проверяет пакет объявлений и вызывающих,
// склейку по объектам и заполнение вида и имени прямо из module.owner.
func TestСвязиМетодаТриОбращения(t *testing.T) {
	к, журнал := серверМетода(t, func(запрос string) string {
		switch {
		case strings.Contains(запрос, "WHERE method = ") && strings.Contains(запрос, "FROM cfg_call"):
			return `[` +
				`{"status":"OK","result":[{"object":"Документ.Заказ","path":"Documents/Заказ/Ext/ObjectModule.bsl","line":10}]},` +
				`{"status":"OK","result":[{"object":"Справочник.Товар","kind":"Справочник","name":"Товар","places":2}]}` +
				`]`
		case strings.Contains(запрос, "FROM cfg_call WHERE module IN"):
			return `[{"status":"OK","result":[` +
				`{"name":"СтрНайти","places":3},` +
				`{"name":"МойМетод","places":1}` +
				`]}]`
		case strings.Contains(запрос, "FROM cfg_declaration WHERE method IN"):
			return `[{"status":"OK","result":[` +
				`{"name":"cfg_method:СтрНайти","object":"ОбщийМодуль.Стр","kind":"ОбщийМодуль","owner_name":"Стр"},` +
				`{"name":"cfg_method:МойМетод","object":"Документ.Заказ","kind":"Документ","owner_name":"Заказ"}` +
				`]}]`
		default:
			t.Errorf("неожиданный запрос: %s", запрос)
			return `[{"status":"OK","result":[]}]`
		}
	})

	п := &Панель{к: к}
	о, ошибка := п.связиМетода("МойМетод", 20)
	if ошибка != nil {
		t.Fatal(ошибка)
	}

	if len(о.Объявлен) != 1 || о.Объявлен[0].Ключ != "Документ.Заказ" || о.Объявлен[0].Строка != 10 {
		t.Errorf("объявления не разобраны: %+v", о.Объявлен)
	}
	if len(о.Зовут) != 1 {
		t.Fatalf("вызывающих %d, ждали 1: %+v", len(о.Зовут), о.Зовут)
	}
	зовут := о.Зовут[0]
	if зовут.Ключ != "Справочник.Товар" || зовут.Вид != "Справочник" || зовут.Имя != "Товар" {
		t.Errorf("вызывающий разобран неверно: %+v", зовут)
	}
	if зовут.Сторона != "вызывает" || зовут.Места != 2 {
		t.Errorf("сторона или места не те: %+v", зовут)
	}
	if о.ВсегоЗовут != 2 {
		t.Errorf("всего вызывающих мест %d, ждали 2", о.ВсегоЗовут)
	}

	if len(о.Зовёт) != 2 {
		t.Fatalf("вызываемых %d, ждали 2: %+v", len(о.Зовёт), о.Зовёт)
	}
	// Порядок — по убыванию мест вызова.
	if о.Зовёт[0].Ключ != "ОбщийМодуль.Стр" || о.Зовёт[0].Вид != "ОбщийМодуль" || о.Зовёт[0].Имя != "Стр" {
		t.Errorf("первый вызываемый разобран неверно: %+v", о.Зовёт[0])
	}
	if о.Зовёт[0].Места != 3 || о.Зовёт[1].Ключ != "Документ.Заказ" || о.Зовёт[1].Места != 1 {
		t.Errorf("порядок или места вызываемых неверны: %+v", о.Зовёт)
	}
	if о.ВсегоЗовёт != 4 {
		t.Errorf("всего вызываемых мест %d, ждали 4", о.ВсегоЗовёт)
	}

	запросы := журнал()
	if len(запросы) != 3 {
		t.Fatalf("обращений к базе %d, ждали 3: %v", len(запросы), запросы)
	}
	if !strings.Contains(запросы[0], "FROM cfg_declaration") ||
		!strings.Contains(запросы[0], "FROM cfg_call") {
		t.Errorf("первый пакет не содержит оба запроса: %s", запросы[0])
	}
}

// TestСвязиМетодаБезОбъявлений: если метод нигде не объявлен, второго запроса
// быть не должно, но вызывающие всё равно приходят с видом и именем.
func TestСвязиМетодаБезОбъявлений(t *testing.T) {
	к, журнал := серверМетода(t, func(запрос string) string {
		if !strings.Contains(запрос, "WHERE method = ") {
			t.Errorf("лишний запрос: %s", запрос)
		}
		return `[` +
			`{"status":"OK","result":[]},` +
			`{"status":"OK","result":[{"object":"Справочник.Товар","kind":"Справочник","name":"Товар","places":1}]}` +
			`]`
	})

	п := &Панель{к: к}
	о, ошибка := п.связиМетода("ПлатформенныйМетод", 20)
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if len(о.Зовут) != 1 || о.Зовут[0].Вид != "Справочник" || о.Зовут[0].Имя != "Товар" {
		t.Errorf("вызывающий без вида и имени: %+v", о.Зовут)
	}
	if о.Причина != "метод нигде не объявлен в этой конфигурации" {
		t.Errorf("причина %q", о.Причина)
	}
	if запросы := журнал(); len(запросы) != 1 {
		t.Fatalf("обращений к базе %d, ждали 1: %v", len(запросы), запросы)
	}
}

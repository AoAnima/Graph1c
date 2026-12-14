package ingest

// P-19: частичное обновление не должно затирать вид и тело методов,
// объявленных в неизменённых модулях. Из изменённых модулей такие методы
// только вызываются, поэтому писать им пустые kind и body нельзя.

import (
	"strings"
	"testing"

	"graph1c/internal/bsl"
	"graph1c/internal/store"
)

// TestЗагрузитьКодНеТрогаетВидИТелоВызываемых закрепляет форму запросов:
// объявленные имена пишутся с kind и body, вызываемые — отдельным upsert без
// этих колонок. Сквозная проверка на живой базе — в p19_live_test.go.
func TestЗагрузитьКодНеТрогаетВидИТелоВызываемых(t *testing.T) {
	сервер, журнал := записывающийСервер(t)
	к := store.Создать(сервер.URL, "root", "root", "graph1c", "graph1c")

	модули := []Модуль{{
		Путь: "Documents/Заказ/Ext/ObjectModule.bsl",
		Имя:  "ObjectModule.bsl",
		Вид:  "ObjectModule",
		Хеш:  "хеш",
		Объявления: []bsl.Объявление{{
			Имя: "Свой", Вид: "Процедура",
			Строка: 1, КонецСтрока: 3, Строк: 3,
			Тело: "Свой = 1;",
		}},
		Вызовы: []bsl.Вызов{{
			Путь: "Чужой", Имя: "Чужой", ВОбъявлении: "Свой", Строка: 2,
		}},
	}}
	итог := Итог{}
	if err := загрузитьКод(к, модули, &итог, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if итог.Методов != 2 {
		t.Fatalf("узлов методов %d, ждали 2", итог.Методов)
	}

	var свой, чужой string
	for _, запрос := range журнал() {
		if !strings.HasPrefix(запрос, "INSERT INTO cfg_method ") {
			continue
		}
		switch {
		case strings.Contains(запрос, "'Свой'"):
			свой = запрос
		case strings.Contains(запрос, "'Чужой'"):
			чужой = запрос
		}
	}
	if свой == "" {
		t.Fatal("объявленный метод не записан")
	}
	if !strings.Contains(свой, "kind = $input.kind") ||
		!strings.Contains(свой, "body = $input.body") {
		t.Errorf("объявленный метод пишется без вида или тела: %s", свой)
	}
	if чужой == "" {
		t.Fatal("вызываемый метод не записан")
	}
	if !strings.HasPrefix(чужой, "INSERT INTO cfg_method (id, name, builtin, declared) ") {
		t.Errorf("вызываемый метод пишется не тем набором колонок: %s", чужой)
	}
	if strings.Contains(чужой, "kind") || strings.Contains(чужой, "body") {
		t.Errorf("вызываемый метод затирает вид или тело: %s", чужой)
	}
}

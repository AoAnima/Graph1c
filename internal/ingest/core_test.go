package ingest

// Q-03: тесты ядра ingest без живой базы. Покрыты две вещи, ошибки в которых
// тихо ломают весь граф: привязка модуля к объекту метаданных и запись пачками.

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

// записывающийСервер принимает любые запросы и складывает их тексты.
func записывающийСервер(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var мутекс sync.Mutex
	var запросы []string
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		тело, ошибка := io.ReadAll(r.Body)
		if ошибка != nil {
			http.Error(w, "плохой запрос", http.StatusBadRequest)
			return
		}
		мутекс.Lock()
		запросы = append(запросы, string(тело))
		мутекс.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `[{"status":"OK","result":null}]`)
	}))
	t.Cleanup(сервер.Close)
	return сервер, func() []string {
		мутекс.Lock()
		defer мутекс.Unlock()
		return append([]string(nil), запросы...)
	}
}

// TestВидМодуля закрепляет имена видов, которые попадают в cfg_module.kind.
// Ошибка здесь незаметна: модуль загрузится, но с чужим видом.
func TestВидМодуля(t *testing.T) {
	случаи := []struct {
		имя  string
		ждём string
	}{
		{"Form.bin", "FormModule"}, // форма обычной формы лежит бинарём
		{"Module.bsl", "Module"},   // модуль объекта/набора записей
		{"ObjectModule.bsl", "ObjectModule"},
		{"ManagerModule.bsl", "ManagerModule"},
		{"FormModule.bsl", "FormModule"},
		{"CommandModule.bsl", "CommandModule"},
		{"OrdinaryModule.bsl", "Module"}, // Ordinary отбрасывается
		{"RecordModule.bsl", "RecordModule"},
		{"Справка.txt", "Справка.txt"}, // не модуль — возвращается как есть
	}
	for _, с := range случаи {
		if получили := видМодуля(с.имя); получили != с.ждём {
			t.Errorf("видМодуля(%q) = %q, ждали %q", с.имя, получили, с.ждём)
		}
	}
}

// TestОбъектМодуля проверяет привязку путей модулей к объектам. Пути взяты из
// настоящей выгрузки УТ: модуль формы и модуль команды требуют двух обрезок
// (/Ext/, затем /Forms/ или /Commands/), иначе владелец не находится.
func TestОбъектМодуля(t *testing.T) {
	объекты := map[string]string{
		"Catalogs/Номенклатура":         "Справочник.Номенклатура",
		"Documents/Заказ":               "Документ.Заказ",
		"CommonModules/Обмен":           "ОбщийМодуль.Обмен",
		"InformationRegisters/Цены":     "РегистрСведений.Цены",
		"AccumulationRegisters/Остатки": "РегистрНакопления.Остатки",
	}
	случаи := []struct {
		путь string
		ждём string
	}{
		{"Catalogs/Номенклатура/Ext/ObjectModule.bsl", "Справочник.Номенклатура"},
		{"Documents/Заказ/Ext/ObjectModule.bsl", "Документ.Заказ"},
		{"CommonModules/Обмен/Ext/Module.bsl", "ОбщийМодуль.Обмен"},
		// Модуль формы: сначала теряется /Ext/, потом /Forms/.
		{"Catalogs/Номенклатура/Forms/ФормаЭлемента/Ext/Form/Module.bsl", "Справочник.Номенклатура"},
		// Обычная форма: Form.bin под /Ext/.
		{"Documents/Заказ/Forms/ФормаДокумента/Ext/Form.bin", "Документ.Заказ"},
		// Модуль команды.
		{"Documents/Заказ/Commands/Печать/Ext/CommandModule.bsl", "Документ.Заказ"},
		// Модуль менеджера и модуль набора записей.
		{"InformationRegisters/Цены/Ext/ManagerModule.bsl", "РегистрСведений.Цены"},
		{"AccumulationRegisters/Остатки/Ext/RecordModule.bsl", "РегистрНакопления.Остатки"},
		// Неизвестный путь: запасной поиск по родительскому каталогу.
		{"Catalogs/Номенклатура/Ext/Неизвестный.bsl", "Справочник.Номенклатура"},
		// Совсем неизвестный путь — пустой владелец, а не чужой.
		{"Reports/НетВКарте/Ext/ObjectModule.bsl", ""},
	}
	for _, с := range случаи {
		if получили := объектМодуля(с.путь, объекты); получили != с.ждём {
			t.Errorf("объектМодуля(%q) = %q, ждали %q", с.путь, получили, с.ждём)
		}
	}
}

// TestВставитьПачкамиПроверяетРазмерыИХвост: записи уходят пачками заданного
// размера, идентификатор не обновляется, остальные колонки — обновляются.
// Ошибка в хвосте превращает повторную загрузку в дубли или потерю данных.
func TestВставитьПачкамиПроверяетРазмерыИХвост(t *testing.T) {
	сервер, журнал := записывающийСервер(t)
	к := store.Создать(сервер.URL, "root", "root", "graph1c", "graph1c")

	строки := []string{
		`{id: cfg_object:А, kind: "Справочник", name: "А"}`,
		`{id: cfg_object:Б, kind: "Справочник", name: "Б"}`,
		`{id: cfg_object:В, kind: "Справочник", name: "В"}`,
		`{id: cfg_object:Г, kind: "Справочник", name: "Г"}`,
		`{id: cfg_object:Д, kind: "Справочник", name: "Д"}`,
	}
	err := вставитьПачками(к, "cfg_object",
		[]string{"id", "kind", "name"}, строки, 2)
	if err != nil {
		t.Fatal(err)
	}
	запросы := журнал()
	if len(запросы) != 3 { // 2 + 2 + 1
		t.Fatalf("пачек %d, ждали 3: %v", len(запросы), запросы)
	}
	for i, запрос := range запросы {
		if !strings.HasPrefix(запрос, "INSERT INTO cfg_object (id, kind, name) VALUES ") {
			t.Errorf("пачка %d: неожиданный заголовок: %s", i, запрос)
		}
		if !strings.Contains(запрос, "ON DUPLICATE KEY UPDATE kind = $input.kind, name = $input.name") {
			t.Errorf("пачка %d: нет обновления колонок: %s", i, запрос)
		}
		if strings.Contains(запрос, "id = $input.id") {
			t.Errorf("пачка %d: идентификатор попал в обновление: %s", i, запрос)
		}
	}
	последняя := запросы[2]
	if !strings.Contains(последняя, "cfg_object:Д") || strings.Contains(последняя, "cfg_object:В") {
		t.Errorf("последняя пачка не та: %s", последняя)
	}
}

// TestВставитьПачкамиПустоНеХодитВБазу: пустой список — это нормальный случай
// (у объекта нет, например, прав), и лишний запрос к базе не нужен.
func TestВставитьПачкамиПустоНеХодитВБазу(t *testing.T) {
	сервер, журнал := записывающийСервер(t)
	к := store.Создать(сервер.URL, "root", "root", "graph1c", "graph1c")

	if err := вставитьПачками(к, "cfg_object", []string{"id"}, nil, 2); err != nil {
		t.Fatal(err)
	}
	if len(журнал()) != 0 {
		t.Fatalf("пустой список отправил %d запросов", len(журнал()))
	}
}

// TestВставитьРёбраПоляИТайблицаПроверяет порядок полей в INSERT RELATION:
// он у каждой таблицы свой, и перепутанные поля молча портят рёбра.
func TestВставитьРёбраПоляИТайблицаПроверяет(t *testing.T) {
	сервер, журнал := записывающийСервер(t)
	к := store.Создать(сервер.URL, "root", "root", "graph1c", "graph1c")

	рёбра := []string{
		`{in: cfg_object:А, out: cfg_object:Б, via: "Реквизит", name: "Владелец"}`,
		`{in: cfg_object:Б, out: cfg_object:В, via: "ТЧ", name: "Строки"}`,
	}
	if err := вставитьРёбра(к, "cfg_ref", рёбра, 1); err != nil {
		t.Fatal(err)
	}
	запросы := журнал()
	if len(запросы) != 2 {
		t.Fatalf("пачек %d, ждали 2", len(запросы))
	}
	if !strings.HasPrefix(запросы[0], "INSERT RELATION INTO cfg_ref (in, out, via, name) VALUES ") {
		t.Errorf("неожиданные поля cfg_ref: %s", запросы[0])
	}

	if err := вставитьРёбра(к, "cfg_call", []string{`{in: cfg_method:А, out: cfg_method:Б, line: 1, module: "M", full: "F"}`}, 10); err != nil {
		t.Fatal(err)
	}
	запросы = журнал()
	if len(запросы) != 3 {
		t.Fatalf("после cfg_call запросов %d, ждали 3", len(запросы))
	}
	if !strings.HasPrefix(запросы[2], "INSERT RELATION INTO cfg_call (in, out, line, module, full) VALUES ") {
		t.Errorf("неожиданные поля cfg_call: %s", запросы[2])
	}

	if err := вставитьРёбра(к, "cfg_use", рёбра, 10); err == nil {
		t.Fatal("неизвестная таблица не дала ошибку")
	}
}

// TestСнятьОбёртка: ссылки в ответах SurrealDB приходят как «обёртки» вида
// {id: cfg_object:Имя}, а иногда строкой. Оба вида должны давать одно имя.
func TestСнятьОбёртка(t *testing.T) {
	случаи := map[string]string{
		"cfg_object:Документ.Заказ":       "Документ.Заказ",
		"cfg_method:Документ.Заказ.Метод": "Документ.Заказ.Метод",
		"Документ.Заказ":                  "Документ.Заказ",
	}
	for вход, ждём := range случаи {
		if получили := снятьОбёртку(вход); получили != ждём {
			t.Errorf("снятьОбёртка(%q) = %q, ждали %q", вход, получили, ждём)
		}
	}
}

// TestМассивСтрок: экранирование кавычек и обратных слэшей — иначе имена
// объектов с кавычками ломают запрос. Кавычка здесь одинарная, SurrealQL.
func TestМассивСтрок(t *testing.T) {
	получили := массивСтрок([]string{`Обычный`, `С 'кавычкой'`, `С \слэшем`})
	ждали := `['Обычный', 'С \'кавычкой\'', 'С \\слэшем']`
	if получили != ждали {
		t.Fatalf("массивСтрок = %s, ждали %s", получили, ждали)
	}
	if пусто := массивСтрок(nil); пусто != "[]" {
		t.Fatalf("пустой массив = %q, ждали []", пусто)
	}
}

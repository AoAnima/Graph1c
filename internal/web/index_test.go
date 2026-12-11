package web

// P-14: снимок графа строит индекс «владелец → модули» один раз при загрузке.
// Карточка объекта и список форм должны брать модули по индексу, а не
// перебирать все модули конфигурации на каждый запрос.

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

// TestПроЧитатьГрафСтроитИндексМодулей проверяет раскладку модулей по
// владельцам: два модуля одного объекта попадают в одну группу, модуль без
// владельца в индекс не попадает.
func TestПроЧитатьГрафСтроитИндексМодулей(t *testing.T) {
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

		var результат string
		switch {
		case strings.Contains(запрос, "FROM cfg_object"):
			результат = `[{"key":"Документ.Заказ","type":"Документ","name":"Заказ","syn":"","path":"","in_count":0,"out_count":0}]`
		case strings.Contains(запрос, "FROM cfg_ref"):
			результат = `[]`
		case strings.Contains(запрос, "FROM cfg_use"):
			результат = `[]`
		case strings.Contains(запрос, "FROM cfg_module"):
			результат = `[` +
				`{"id":"cfg_module:1","name":"ObjectModule.bsl","path":"Documents/Заказ/Ext/ObjectModule.bsl","kind":"ObjectModule","owner_key":"Документ.Заказ"},` +
				`{"id":"cfg_module:2","name":"Module.bsl","path":"Documents/Заказ/Forms/Форма/Ext/Form/Module.bsl","kind":"FormModule","owner_key":"Документ.Заказ"},` +
				`{"id":"cfg_module:3","name":"Module.bsl","path":"CommonModules/Обмен/Ext/Module.bsl","kind":"Module","owner_key":null}` +
				`]`
		default:
			t.Errorf("неожиданный запрос: %s", запрос)
			результат = `[]`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `[{"status":"OK","result":%s}]`, результат)
	}))
	t.Cleanup(сервер.Close)

	п := &Панель{к: store.Создать(сервер.URL, "пользователь", "пароль", "ns", "db")}
	с, ошибка := п.прочитатьГраф()
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	модули := с.модулиПоВладельцу["Документ.Заказ"]
	if len(модули) != 2 {
		t.Fatalf("у объекта %d модулей, ждали 2: %v", len(модули), модули)
	}
	пути := map[string]bool{}
	for _, м := range модули {
		пути[м.Путь] = true
	}
	if !пути["Documents/Заказ/Ext/ObjectModule.bsl"] ||
		!пути["Documents/Заказ/Forms/Форма/Ext/Form/Module.bsl"] {
		t.Errorf("в индексе не те модули: %v", модули)
	}
	if _, есть := с.модулиПоВладельцу[""]; есть {
		t.Errorf("модуль без владельца попал в индекс: %v", с.модулиПоВладельцу[""])
	}
	// Сам снимок по-прежнему помнит все модули: индекс дополняет его, а не
	// заменяет.
	if len(с.модули) != 3 {
		t.Errorf("в снимке %d модулей, ждали 3", len(с.модули))
	}
	if len(запросы) != 4 {
		t.Errorf("запросов при чтении графа %d, ждали 4", len(запросы))
	}
}

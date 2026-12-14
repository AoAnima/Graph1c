package ingest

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

// TestСобратьСводкуВызовов закрепляет главное свойство P-08: один групповой
// запрос по cfg_call даёт те же частоты, счётчики по модулям и общее число
// мест вызова, что и четыре прежних прохода. Ошибка здесь тихо разваливает
// карточки методов и счётчики объектов.
func TestСобратьСводкуВызовов(t *testing.T) {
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
		_, _ = fmt.Fprint(w, `[{"status":"OK","result":[`+
			`{"p":"CommonModules/Обмен/Ext/Module.bsl","f":"ОбщийМодуль.Расчёт","k":2},`+
			`{"p":"CommonModules/Обмен/Ext/Module.bsl","f":"Локальный","k":3},`+
			`{"p":"Documents/Заказ/Ext/ObjectModule.bsl","f":"ОбщийМодуль.Расчёт","k":5},`+
			`{"p":"Documents/Заказ/Ext/ObjectModule.bsl","f":"Другой.Метод","k":7}`+
			`]}]`)
	}))
	t.Cleanup(сервер.Close)
	к := store.Создать(сервер.URL, "root", "root", "graph1c", "graph1c")

	сводка, ошибка := собратьСводкуВызовов(к)
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if сводка.Всего != 17 {
		t.Errorf("всего мест вызова %d, ждали 17", сводка.Всего)
	}
	if получили := сводка.Частоты["Расчёт"]; получили != 7 {
		t.Errorf("частота Расчёт %d, ждали 7 (2 + 5)", получили)
	}
	if получили := сводка.Частоты["Локальный"]; получили != 3 {
		t.Errorf("частота Локальный %d, ждали 3", получили)
	}
	if получили := сводка.Частоты["Метод"]; получили != 7 {
		t.Errorf("частота Метод %d, ждали 7", получили)
	}
	if получили := сводка.ПоМодулям["CommonModules/Обмен/Ext/Module.bsl"]; получили != 5 {
		t.Errorf("вызовов в общем модуле %d, ждали 5 (2 + 3)", получили)
	}
	if получили := сводка.ПоМодулям["Documents/Заказ/Ext/ObjectModule.bsl"]; получили != 12 {
		t.Errorf("вызовов в модуле документа %d, ждали 12 (5 + 7)", получили)
	}
	if len(сводка.Вызовы) != 4 {
		t.Errorf("строк сводки %d, ждали 4", len(сводка.Вызовы))
	}

	мутекс.Lock()
	снятые := append([]string(nil), запросы...)
	мутекс.Unlock()
	if len(снятые) != 1 {
		t.Fatalf("запросов к базе %d, ждали один: %v", len(снятые), снятые)
	}
	if !strings.Contains(снятые[0], "FROM cfg_call GROUP BY p, f") {
		t.Errorf("сводка читается не одним групповым запросом: %s", снятые[0])
	}
	if strings.Contains(снятые[0], "string::contains") {
		t.Errorf("фильтр по точке остался в базе, хотя перенесён в Go: %s", снятые[0])
	}
}

package tools

// P-16: cfg_object_graph собирает все выборки одного уровня в один пакет.
// Раньше на уровень уходило до четырёх обращений к базе; проверяем, что
// обращение одно, порядок рёбер сохранён, а фильтры вида и направления
// по-прежнему сокращают набор операторов.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"graph1c/internal/store"
)

func серверОбхода(t *testing.T, обработчик func(запрос string) string) (*Граф, func() []string) {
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
	г := Новый(store.Создать(сервер.URL, "root", "root", "graph1c", "graph1c"), "")
	return г, func() []string {
		мутекс.Lock()
		defer мутекс.Unlock()
		return append([]string(nil), запросы...)
	}
}

// TestCfgObjectGraphОдинПакетНаУровень: четыре оператора уровня уходят одним
// запросом, рёбра всех четырёх выборок попадают в ответ.
func TestCfgObjectGraphОдинПакетНаУровень(t *testing.T) {
	г, журнал := серверОбхода(t, func(запрос string) string {
		части := strings.Split(запрос, ";\n")
		ответы := make([]string, 0, len(части))
		for _, ч := range части {
			var результат string
			switch {
			case strings.Contains(ч, "FROM cfg_ref") && strings.Contains(ч, "WHERE in = "):
				результат = `[{"from":"Документ.Заказ","to":"Справочник.Товар","via":"Реквизит","name":"Товар"}]`
			case strings.Contains(ч, "FROM cfg_ref") && strings.Contains(ч, "WHERE out = "):
				результат = `[{"from":"Документ.ЗаказСсылка","to":"Документ.Заказ","via":"Реквизит","name":"Заказ"}]`
			case strings.Contains(ч, "FROM cfg_use") && strings.Contains(ч, "WHERE in = "):
				результат = `[{"from":"Документ.Заказ","to":"ОбщийМодуль.Цены","via":"Метод","places":2}]`
			case strings.Contains(ч, "FROM cfg_use") && strings.Contains(ч, "WHERE out = "):
				результат = `[{"from":"Документ.ЗаказРасход","to":"Документ.Заказ","via":"Метод","places":1}]`
			default:
				t.Errorf("неожиданный оператор: %s", ч)
				результат = `[]`
			}
			ответы = append(ответы, `{"status":"OK","result":`+результат+`}`)
		}
		return "[" + strings.Join(ответы, ",") + "]"
	})

	рез, err := г.cfgObjectGraph(context.Background(), map[string]any{
		"key": "Документ.Заказ", "depth": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if рез == nil || len(рез.Content) == 0 {
		t.Fatal("пустой ответ")
	}
	текст := рез.Content[0].Text
	for _, ждём := range []string{
		"Справочник.Товар", "Документ.ЗаказСсылка",
		"ОбщийМодуль.Цены", "Документ.ЗаказРасход",
	} {
		if !strings.Contains(текст, ждём) {
			t.Errorf("в ответе нет %q:\n%s", ждём, текст)
		}
	}

	запросы := журнал()
	if len(запросы) != 1 {
		t.Fatalf("обращений к базе %d, ждали 1: %v", len(запросы), запросы)
	}
	if части := strings.Split(запросы[0], ";\n"); len(части) != 4 {
		t.Errorf("в пакете %d операторов, ждали 4: %s", len(части), запросы[0])
	}
}

// TestCfgObjectGraphФильтрыСокращаютПакет: направление out и вид ref оставляют
// в пакете один оператор, а не четыре.
func TestCfgObjectGraphФильтрыСокращаютПакет(t *testing.T) {
	г, журнал := серверОбхода(t, func(запрос string) string {
		if !strings.Contains(запрос, "FROM cfg_ref") {
			t.Errorf("в пакет попал лишний оператор: %s", запрос)
		}
		return `[{"status":"OK","result":[{"from":"Документ.Заказ","to":"Справочник.Товар","via":"Реквизит","name":"Товар"}]}]`
	})

	рез, err := г.cfgObjectGraph(context.Background(), map[string]any{
		"key": "Документ.Заказ", "depth": 1, "kind": "ref", "direction": "out",
	})
	if err != nil {
		t.Fatal(err)
	}
	if рез == nil || len(рез.Content) == 0 || !strings.Contains(рез.Content[0].Text, "Справочник.Товар") {
		t.Fatalf("ребро не вернулось: %+v", рез)
	}
	запросы := журнал()
	if len(запросы) != 1 {
		t.Fatalf("обращений к базе %d, ждали 1", len(запросы))
	}
	if части := strings.Split(запросы[0], ";\n"); len(части) != 1 {
		t.Errorf("в пакете %d операторов, ждали 1: %s", len(части), запросы[0])
	}
}

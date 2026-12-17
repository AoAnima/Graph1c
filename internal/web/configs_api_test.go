package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestСписокКонфигурацийОтдаётУмолчание(t *testing.T) {
	м, _ := newTestManager(t)
	if err := м.УстановитьАктивный("ut11"); err != nil {
		t.Fatal(err)
	}
	п := &Панель{менеджерКонфигураций: м}
	запрос := httptest.NewRequest(http.MethodGet, "/api/configs", nil)
	ответ := httptest.NewRecorder()
	п.обработатьСписокКонфигураций(ответ, запрос)
	if ответ.Code != http.StatusOK {
		t.Fatalf("код ответа %d: %s", ответ.Code, ответ.Body.String())
	}
	var данные struct {
		Configs []struct {
			ID      string `json:"id"`
			Default bool   `json:"default"`
		} `json:"configs"`
		Active  string `json:"active"`
		Default string `json:"default"`
	}
	if err := json.Unmarshal(ответ.Body.Bytes(), &данные); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if данные.Active != "ut11" || данные.Default != "ut11" {
		t.Fatalf("active=%q default=%q, ожидали ut11", данные.Active, данные.Default)
	}
	найдено := 0
	for _, к := range данные.Configs {
		switch {
		case к.ID == "ut11" && к.Default:
			найдено++
		case к.ID == "ut10" && к.Default:
			t.Fatalf("ut10 ошибочно помечена по умолчанию: %+v", данные.Configs)
		}
	}
	if найдено != 1 {
		t.Fatalf("флаг default должен быть ровно у ut11: %+v", данные.Configs)
	}
}

func TestВыборКонфигурацииОтдаётУмолчание(t *testing.T) {
	м, _ := newTestManager(t)
	п := &Панель{менеджерКонфигураций: м}
	запрос := httptest.NewRequest(http.MethodPost, "/api/configs/ut11/select", nil)
	ответ := httptest.NewRecorder()
	п.обработатьВыбратьКонфигурацию(ответ, запрос, "ut11")
	if ответ.Code != http.StatusOK {
		t.Fatalf("код ответа %d: %s", ответ.Code, ответ.Body.String())
	}
	var данные map[string]any
	if err := json.Unmarshal(ответ.Body.Bytes(), &данные); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if данные["default"] != "ut11" || данные["active"] != "ut11" {
		t.Fatalf("ответ выбора: %+v", данные)
	}
	if got := м.ПоУмолчанию(); got != "ut11" {
		t.Fatalf("по умолчанию после выбора: %q", got)
	}
}

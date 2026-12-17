package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"graph1c/internal/configs"
)

func TestСписокКонфигурацийОтдаётУмолчание(t *testing.T) {
	м, _ := newTestManager(t)
	if err := м.УстановитьПоУмолчанию("ut11"); err != nil {
		t.Fatal(err)
	}
	if err := м.УстановитьАктивный("ut10"); err != nil {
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
	if данные.Active != "ut10" || данные.Default != "ut11" {
		t.Fatalf("active=%q default=%q, ожидали active ut10 / default ut11", данные.Active, данные.Default)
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

func TestВыборКонфигурацииМеняетТолькоАктивную(t *testing.T) {
	м, путь := newTestManager(t)
	if err := м.УстановитьПоУмолчанию("ut11"); err != nil {
		t.Fatal(err)
	}
	п := &Панель{менеджерКонфигураций: м}
	запрос := httptest.NewRequest(http.MethodPost, "/api/configs/ut10/select", nil)
	ответ := httptest.NewRecorder()
	п.обработатьВыбратьКонфигурацию(ответ, запрос, "ut10")
	if ответ.Code != http.StatusOK {
		t.Fatalf("код ответа %d: %s", ответ.Code, ответ.Body.String())
	}
	var данные map[string]any
	if err := json.Unmarshal(ответ.Body.Bytes(), &данные); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if данные["active"] != "ut10" || данные["default"] != "ut11" {
		t.Fatalf("ответ выбора: %+v", данные)
	}
	if got := м.Активный(); got != "ut10" {
		t.Fatalf("активная после выбора: %q", got)
	}
	if got := м.ПоУмолчанию(); got != "ut11" {
		t.Fatalf("выбор в сайдбаре изменил по умолчанию: %q", got)
	}
	реестр, err := configs.Прочитать(путь)
	if err != nil {
		t.Fatal(err)
	}
	if реестр.ПоУмолчанию != "ut11" {
		t.Fatalf("выбор в сайдбаре перезаписал реестр: %q", реестр.ПоУмолчанию)
	}
}

func TestПереключательУмолчания(t *testing.T) {
	м, путь := newTestManager(t)
	if err := м.УстановитьАктивный("ut10"); err != nil {
		t.Fatal(err)
	}
	п := &Панель{менеджерКонфигураций: м}

	вызвать := func(id string, тело string) *httptest.ResponseRecorder {
		t.Helper()
		запрос := httptest.NewRequest(http.MethodPost, "/api/configs/"+id+"/default", bytes.NewBufferString(тело))
		ответ := httptest.NewRecorder()
		п.обработатьКонфигурациюПоУмолчанию(ответ, запрос, id)
		return ответ
	}

	ответ := вызвать("ut11", `{"default": true}`)
	if ответ.Code != http.StatusOK {
		t.Fatalf("включение флага: код %d: %s", ответ.Code, ответ.Body.String())
	}
	if got := м.ПоУмолчанию(); got != "ut11" {
		t.Fatalf("по умолчанию после включения: %q", got)
	}
	if got := м.Активный(); got != "ut10" {
		t.Fatalf("включение флага сменило активную конфигурацию: %q", got)
	}
	var данные map[string]any
	if err := json.Unmarshal(ответ.Body.Bytes(), &данные); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if данные["ok"] != true || данные["default"] != "ut11" {
		t.Fatalf("ответ включения: %+v", данные)
	}
	реестр, err := configs.Прочитать(путь)
	if err != nil {
		t.Fatal(err)
	}
	if реестр.ПоУмолчанию != "ut11" {
		t.Fatalf("включение не сохранено в реестр: %q", реестр.ПоУмолчанию)
	}

	// Снятие чужого флага — no-op: по умолчанию остаётся ut11.
	ответ = вызвать("ut10", `{"default": false}`)
	if ответ.Code != http.StatusOK {
		t.Fatalf("снятие чужого флага: код %d: %s", ответ.Code, ответ.Body.String())
	}
	if got := м.ПоУмолчанию(); got != "ut11" {
		t.Fatalf("чужой флаг снят: %q", got)
	}

	ответ = вызвать("ut11", `{"default": false}`)
	if ответ.Code != http.StatusOK {
		t.Fatalf("снятие флага: код %d: %s", ответ.Code, ответ.Body.String())
	}
	if got := м.ПоУмолчанию(); got != "" {
		t.Fatalf("флаг не снят: %q", got)
	}
	if got := м.Активный(); got != "ut10" {
		t.Fatalf("снятие флага сменило активную конфигурацию: %q", got)
	}
	реестр, err = configs.Прочитать(путь)
	if err != nil {
		t.Fatal(err)
	}
	if реестр.ПоУмолчанию != "" {
		t.Fatalf("снятие не сохранено в реестр: %q", реестр.ПоУмолчанию)
	}

	if ответ := вызвать("нет-такой", `{"default": true}`); ответ.Code != http.StatusBadRequest {
		t.Fatalf("неизвестный id: код %d: %s", ответ.Code, ответ.Body.String())
	}
	if ответ := вызвать("ut11", `{}`); ответ.Code != http.StatusBadRequest {
		t.Fatalf("без поля default: код %d: %s", ответ.Code, ответ.Body.String())
	}
}

package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"graph1c/internal/ops"
)

// Надзорные проверки docs-check и mcp-check скрыты только из списка панели;
// реализации, пакеты и CLI-поиск операций остаются на месте.
func TestОписатьДляПанелиСкрываетТолькоНадзорныеПроверки(t *testing.T) {
	видимые := описатьДляПанели()
	имена := map[string]bool{}
	for _, о := range видимые {
		имена[о.Имя] = true
	}
	for _, скрытая := range []string{"docs-check", "mcp-check"} {
		if имена[скрытая] {
			t.Errorf("операция %s не должна показываться в /api/ops", скрытая)
		}
		if _, есть := ops.Найти(скрытая); !есть {
			t.Errorf("операция %s пропала из реестра/CLI", скрытая)
		}
	}
	for _, нужная := range []string{"health", "verify", "help-build", "guide-load", "queries-load"} {
		if !имена[нужная] {
			t.Errorf("операция %s пропала из панели", нужная)
		}
	}
}

// /api/health отдаёт версию бинаря без привязки к выбранной конфигурации.
func TestHealthОтдаётВерсию(t *testing.T) {
	п := &Панель{}
	запрос := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	ответ := httptest.NewRecorder()
	п.Обработчик().ServeHTTP(ответ, запрос)
	if ответ.Code != http.StatusOK {
		t.Fatalf("код ответа %d: %s", ответ.Code, ответ.Body.String())
	}
	var данные struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if ошибка := json.Unmarshal(ответ.Body.Bytes(), &данные); ошибка != nil {
		t.Fatalf("ответ не JSON: %v", ошибка)
	}
	if !данные.OK || данные.Version == "" {
		t.Fatalf("ответ /api/health: %+v", данные)
	}
}

package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestОтдатьПишет500ПриОшибкеСериализации закрывает C-07: раньше ошибка
// json.Marshal превращалась в пустое тело с кодом 200, то есть в «данных нет».
func TestОтдатьПишет500ПриОшибкеСериализации(t *testing.T) {
	рекордер := httptest.NewRecorder()
	отдать(рекордер, make(chan int))

	if рекордер.Code != http.StatusInternalServerError {
		t.Fatalf("код %d, ждали 500", рекордер.Code)
	}
	тело := рекордер.Body.String()
	if !strings.Contains(тело, "сериализация ответа") {
		t.Fatalf("в теле нет причины: %q", тело)
	}
}

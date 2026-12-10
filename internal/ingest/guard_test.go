package ingest

// C-08: объявления и рёбра вызовов пишутся без очистки и без детерминированных
// идентификаторов. Повторный Запустить на непустой базе раньше молча задваивал
// данные; теперь проверка пустоты в начале возвращает внятную ошибку.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"graph1c/internal/store"
)

// поддельныйСчётчик отвечает на count-запросы заданными числами. nil —
// пустой результат, как после сноса таблиц: таблицы ещё не существуют.
func поддельныйСчётчик(t *testing.T, числа map[string]int) *httptest.Server {
	t.Helper()
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		тело, ошибка := io.ReadAll(r.Body)
		if ошибка != nil {
			http.Error(w, "плохой запрос", http.StatusBadRequest)
			return
		}
		запрос := string(тело)
		var результат any = []any{}
		for таблица, n := range числа {
			if strings.Contains(запрос, "FROM "+таблица) {
				результат = []map[string]int{{"n": n}}
			}
		}
		данные, ошибка := json.Marshal(результат)
		if ошибка != nil {
			http.Error(w, "не удалось собрать ответ", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `[{"status":"OK","result":%s}]`, данные)
	}))
	t.Cleanup(сервер.Close)
	return сервер
}

// TestЗапуститьОтказываетсяПисатьПоверхКода проверяет главное требование C-08:
// повторный вызов без сноса даёт понятную ошибку, а не удвоение.
func TestЗапуститьОтказываетсяПисатьПоверхКода(t *testing.T) {
	сервер := поддельныйСчётчик(t, map[string]int{"cfg_declaration": 12, "cfg_call": 34})
	к := store.Создать(сервер.URL, "root", "root", "graph1c", "graph1c")

	_, err := Запустить(к, "нет-такой-выгрузки", nil)
	if err == nil {
		t.Fatal("повторная загрузка не отказалась работать")
	}
	for _, ждём := range []string{"cfg_declaration", "12", "задвоит"} {
		if !strings.Contains(err.Error(), ждём) {
			t.Errorf("в ошибке нет %q: %v", ждём, err)
		}
	}
	// Проверка срабатывает до чтения выгрузки: иначе ошибка про несуществующий
	// каталог скрыла бы настоящую причину.
	if strings.Contains(err.Error(), "не найдена") {
		t.Errorf("загрузка успела прочитать выгрузку: %v", err)
	}
}

// TestЗапуститьИдётДальшеПриПустыхТаблицах: пустой ответ на count (таблицы
// ещё не созданы после сноса) не должен блокировать нормальную загрузку.
func TestЗапуститьИдётДальшеПриПустыхТаблицах(t *testing.T) {
	сервер := поддельныйСчётчик(t, nil)
	к := store.Создать(сервер.URL, "root", "root", "graph1c", "graph1c")

	_, err := Запустить(к, "нет-такой-выгрузки", nil)
	if err == nil {
		t.Fatal("ждали ошибку чтения выгрузки")
	}
	if strings.Contains(err.Error(), "задвоит") {
		t.Fatalf("пустые таблицы приняты за заполненные: %v", err)
	}
	if !strings.Contains(err.Error(), "выгрузка конфигурации не найдена") {
		t.Fatalf("не дошли до чтения выгрузки: %v", err)
	}
}

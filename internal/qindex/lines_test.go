package qindex

// P-05: нумерация строк хранит только начала строк, а номер строки для
// байтового смещения находится бинарным поиском. Прежняя таблица занимала
// восемь байт на каждый байт модуля. Здесь сверяем новый способ со старой
// побайтовой таблицей на всех смещениях: номера строк меняться не должны.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"graph1c/internal/store"
)

// побайтоваяНумерация — прежняя реализация, оставленная эталоном в тесте.
func побайтоваяНумерация(исходник string) []int {
	номера := make([]int, len(исходник)+1)
	строка := 1
	for i := 0; i < len(исходник); i++ {
		номера[i] = строка
		if исходник[i] == '\n' {
			строка++
		}
	}
	номера[len(исходник)] = строка
	return номера
}

func TestНумерацияСтрокСовпадаетСПобайтовой(t *testing.T) {
	случаи := []struct {
		имя   string
		текст string
	}{
		{"пустой", ""},
		{"одна строка", "Процедура Тест()"},
		{"конец с переводом", "а\n"},
		{"две строки", "а\nб"},
		{"CRLF", "Первая\r\nВторая\r\nТретья"},
		{"кириллица и CRLF", "// Комментарий\r\nЗапрос = \"ВЫБРАТЬ\r\n| Ссылка\";\r\n"},
		{"перевод в начале", "\nа"},
		{"только переводы", "\n\n\n"},
	}
	for _, с := range случаи {
		t.Run(с.имя, func(t *testing.T) {
			начала := нумерацияСтрок(с.текст)
			эталон := побайтоваяНумерация(с.текст)
			if len(начала) > len(эталон) {
				t.Fatalf("начал строк %d, а байтовых записей всего %d", len(начала), len(эталон))
			}
			for смещение := 0; смещение <= len(с.текст); смещение++ {
				получено := номерСтроки(начала, смещение)
				if получено != эталон[смещение] {
					t.Fatalf("смещение %d: строка %d, ждали %d\nтекст: %q",
						смещение, получено, эталон[смещение], с.текст)
				}
			}
		})
	}
}

// модульСCRLF создаёт модуль с кириллицей и переводами строк CRLF.
// Запрос начинается на третьей строке.
func модульСCRLF(t *testing.T) string {
	t.Helper()
	корень := t.TempDir()
	каталог := filepath.Join(корень, "DataProcessors", "Тест", "Ext")
	if err := os.MkdirAll(каталог, 0o755); err != nil {
		t.Fatal(err)
	}
	содержимое := "// Модуль объекта\r\n" +
		"Процедура Тест()\r\n" +
		"\tЗапрос = \"ВЫБРАТЬ\r\n" +
		"\t| Ссылка\r\n" +
		"\t|ИЗ\r\n" +
		"\t| Справочник.Номенклатура\";\r\n" +
		"КонецПроцедуры\r\n"
	if err := os.WriteFile(filepath.Join(каталог, "ObjectModule.bsl"),
		[]byte(содержимое), 0o644); err != nil {
		t.Fatal(err)
	}
	return корень
}

func TestИзвлечьНомерСтрокиКириллицаИCRLF(t *testing.T) {
	запросы, err := Извлечь(модульСCRLF(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(запросы) != 1 {
		t.Fatalf("запросов %d, ждали 1", len(запросы))
	}
	з := запросы[0]
	if з.Строка != 3 {
		t.Errorf("строка %d, ждали 3 (кавычка на третьей строке)", з.Строка)
	}
	if !strings.Contains(з.Текст, "Справочник.Номенклатура") {
		t.Errorf("текст запроса обрезан: %q", з.Текст)
	}
	if з.Модуль != "DataProcessors/Тест/Ext/ObjectModule.bsl" {
		t.Errorf("путь модуля %q", з.Модуль)
	}
}

// TestЗалитьСохраняетНомераСтрок проверяет не только число записей, но и то,
// что номер строки в INSERT совпадает с прежним разбором.
func TestЗалитьСохраняетНомераСтрок(t *testing.T) {
	var мутекс sync.Mutex
	var вставки []string
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		тело, ошибка := io.ReadAll(r.Body)
		if ошибка != nil {
			http.Error(w, "плохой запрос", http.StatusBadRequest)
			return
		}
		запрос := string(тело)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(запрос, "INSERT INTO cfg_query_text"):
			мутекс.Lock()
			вставки = append(вставки, запрос)
			мутекс.Unlock()
			_, _ = fmt.Fprint(w, `[{"status":"OK","result":null}]`)
		case strings.Contains(запрос, "count() AS n FROM cfg_query_text"):
			_, _ = fmt.Fprint(w, `[{"status":"OK","result":[{"n":1}]}]`)
		default:
			_, _ = fmt.Fprint(w, `[{"status":"OK","result":[]}]`)
		}
	}))
	t.Cleanup(сервер.Close)

	к := store.Создать(сервер.URL, "root", "root", "graph1c", "graph1c")
	загружено, err := Залить(к, модульСCRLF(t), func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	if загружено != 1 {
		t.Fatalf("загружено %d запросов, ждали 1", загружено)
	}
	мутекс.Lock()
	defer мутекс.Unlock()
	if len(вставки) != 1 {
		t.Fatalf("вставок %d, ждали 1", len(вставки))
	}
	// В кортеже после пути модуля идёт номер строки.
	if !strings.Contains(вставки[0], ", 3, ") {
		t.Errorf("в INSERT нет номера строки 3: %s", вставки[0])
	}
}

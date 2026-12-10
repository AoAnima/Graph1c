package tools

import (
	"context"
	"strings"
	"testing"
	"time"

	"graph1c/internal/mcp"
	"graph1c/internal/store"
)

// Это интеграционные тесты: они бьют по настоящей базе. Без базы проверять
// нечего, а падать из-за того что сервер не поднят, неправильно — это
// состояние машины, а не код.
func живаяБаза(t *testing.T) *Граф {
	t.Helper()
	к := store.Создать("127.0.0.1:8000", "root", "root", "graph1c", "graph1c")
	if _, err := к.Выполнить("RETURN 1;"); err != nil {
		t.Skipf("база недоступна, пропускаю: %v", err)
	}
	return Новый(к, "")
}

// таблицаЗаполнена пропускает тест, если таблица пуста. Пустая таблица — это
// состояние стенда, а не дефект кода: наполнение проверяет своя операция, а не
// каждый прогон go test.
func таблицаЗаполнена(t *testing.T, г *Граф, таблица, чем string) {
	t.Helper()
	var ответ []struct {
		N int `json:"n"`
	}
	if err := г.к.Значение(
		"SELECT count() AS n FROM "+таблица+" GROUP ALL", &ответ); err != nil {
		t.Skipf("%s не читается, пропускаю: %v", таблица, err)
	}
	if len(ответ) == 0 || ответ[0].N == 0 {
		t.Skipf("%s пуста (%s), пропускаю", таблица, чем)
	}
}

func корпусЗапросовЕсть(t *testing.T, г *Граф) {
	t.Helper()
	таблицаЗаполнена(t, г, "cfg_query_text", "queries-load")
}

func справкаЗагружена(t *testing.T, г *Граф) {
	t.Helper()
	таблицаЗаполнена(t, г, "help_doc", "help-build")
}

// вывести достаёт текст результата инструмента.
//
// Приведение здесь было главной ошибкой первой версии теста: any(res) к
// анонимной структуре даёт false всегда, потому что res — это *mcp.ToolResult,
// а не анонимный тип с теми же полями. Функция молча возвращала пустую строку,
// и тест проходил, не проверив ничего. Тип берём настоящий.
func вывести(t *testing.T, res *mcp.ToolResult) string {
	t.Helper()
	if res == nil {
		t.Fatal("инструмент вернул nil без ошибки")
	}
	части := make([]string, 0, len(res.Content))
	for _, c := range res.Content {
		if c.Text != "" {
			части = append(части, c.Text)
		}
	}
	if len(части) == 0 {
		t.Fatal("в результате нет ни одного блока текста")
	}
	return strings.Join(части, "\n")
}

func TestПроверкаQueryGuide(t *testing.T) {
	г := живаяБаза(t)
	справкаЗагружена(t, г)
	ctx := context.Background()

	проверки := []struct {
		имя    string
		арг    map[string]any
		должны []string
	}{
		{
			имя:    "точный раздел 8.2.",
			арг:    map[string]any{"section": "8.2."},
			должны: []string{"Источники данных", "виртуальные", "реальные"},
		},
		{
			имя:    "раздел с подразделами 8.4.15.",
			арг:    map[string]any{"section": "8.4.15."},
			должны: []string{"8.4.15.1.", "8.4.15.6.", "Псевдонимы итогов"},
		},
		{
			имя:    "поиск по слову",
			арг:    map[string]any{"q": "виртуальные"},
			должны: []string{"8.2."},
		},
		{
			имя:    "поиск по двум словам",
			арг:    map[string]any{"q": "временные таблицы"},
			должны: []string{"ПОМЕСТИТЬ"},
		},
		{
			// Ссылка на грамматику обязана разрешаться: раздел «Упорядочивание
			// результатов запроса» дословно повторяет заголовок документа
			// справки, и ref.title обязан вернуть название.
			имя:    "раздел со ссылкой на грамматику",
			арг:    map[string]any{"section": "8.4.14."},
			должны: []string{"grammar", "Упорядочивание"},
		},
	}

	for _, п := range проверки {
		t.Run(п.имя, func(t *testing.T) {
			начало := time.Now()
			res, err := г.queryGuide(ctx, п.арг)
			if err != nil {
				t.Fatalf("ошибка: %v", err)
			}
			с := вывести(t, res)
			t.Logf("%d символов за %v", len(с), time.Since(начало).Round(time.Millisecond))

			for _, надо := range п.должны {
				if !strings.Contains(с, надо) {
					t.Errorf("в ответе нет %q — инструмент отдаёт не то:\n%s",
						надо, с[:min(700, len(с))])
				}
			}
			if strings.Contains(с, "ничего не найдено") {
				t.Errorf("инструмент ответил «ничего не найдено»:\n%s",
					с[:min(700, len(с))])
			}
		})
	}

	// Без аргументов инструмент обязан объяснить, что именно нужно, а не
	// вернуть пустоту.
	t.Run("без аргументов объясняет", func(t *testing.T) {
		res, err := г.queryGuide(ctx, map[string]any{})
		if err != nil {
			t.Fatalf("ошибка: %v", err)
		}
		if !res.IsError {
			t.Error("ответ без isError: агент не поймёт, что делать дальше")
		}
		с := вывести(t, res)
		if !strings.Contains(с, "section") {
			t.Errorf("в объяснении не названы нужные параметры:\n%s", с)
		}
	})
}

func TestПроверкаQueryExamples(t *testing.T) {
	г := живаяБаза(t)
	корпусЗапросовЕсть(t, г)
	ctx := context.Background()

	проверки := []struct {
		имя    string
		арг    map[string]any
		должны []string
	}{
		{
			// По регистру: обязаны прийти тексты из модулей.
			имя:    "по регистру",
			арг:    map[string]any{"table": "РегистрНакопления.ТоварыНаСкладах", "limit": 3},
			должны: []string{"ВЫБРАТЬ", ".bsl"},
		},
		{
			имя:    "по справочнику",
			арг:    map[string]any{"table": "Справочник.Номенклатура", "limit": 2},
			должны: []string{"ВЫБРАТЬ"},
		},
		{
			// Виртуальная форма: «.Остатки» в аргументе не должна ломать отбор.
			имя:    "виртуальная форма",
			арг:    map[string]any{"table": "РегистрНакопления.ТоварыНаСкладах.Остатки", "limit": 2},
			должны: []string{"ВЫБРАТЬ"},
		},
		{
			имя:    "временные таблицы",
			арг:    map[string]any{"feature": "temp", "limit": 2},
			должны: []string{"ВЫБРАТЬ"},
		},
		{
			имя:    "по слову",
			арг:    map[string]any{"q": "ПОМЕСТИТЬ", "limit": 2},
			должны: []string{"ВЫБРАТЬ"},
		},
	}

	for _, п := range проверки {
		t.Run(п.имя, func(t *testing.T) {
			начало := time.Now()
			res, err := г.queryExamples(ctx, п.арг)
			if err != nil {
				t.Fatalf("ошибка: %v", err)
			}
			с := вывести(t, res)
			t.Logf("%d символов за %v", len(с), time.Since(начало).Round(time.Millisecond))

			for _, надо := range п.должны {
				if !strings.Contains(с, надо) {
					t.Errorf("в ответе нет %q:\n%s", надо, с[:min(700, len(с))])
				}
			}
			if strings.Contains(с, "ничего не найдено") {
				t.Errorf("инструмент ответил «ничего не найдено»:\n%s",
					с[:min(700, len(с))])
			}
			if strings.Contains(с, "ERR:") {
				t.Errorf("в ответе ошибка базы:\n%s", с[:min(700, len(с))])
			}
		})
	}

	// Непонятная конструкция — понятный отказ.
	t.Run("непонятная конструкция отказана", func(t *testing.T) {
		res, err := г.queryExamples(ctx, map[string]any{"feature": "ерунда"})
		if err != nil {
			t.Fatalf("ошибка: %v", err)
		}
		if !res.IsError {
			t.Error("ответ без isError: неизвестная конструкция пройдена как обычный запрос")
		}
	})

	// Без аргументов — объяснение, что нужно.
	t.Run("без аргументов объясняет", func(t *testing.T) {
		res, err := г.queryExamples(ctx, map[string]any{})
		if err != nil {
			t.Fatalf("ошибка: %v", err)
		}
		if !res.IsError {
			t.Error("ответ без isError")
		}
		с := вывести(t, res)
		if !strings.Contains(с, "table") {
			t.Errorf("в объяснении не назван table:\n%s", с)
		}
	})
}

// Корпус и справочник обязаны быть на месте, если корпус залит. Пустой корпус
// — это состояние стенда, а не дефект кода; проверку наполнения делает
// queries-load. Здесь проверяется, что залитый корпус не меньше ожидаемого.
func TestКорпусНаполнен(t *testing.T) {
	г := живаяБаза(t)
	корпусЗапросовЕсть(t, г)

	for _, проверка := range []struct {
		таблица string
		минимум int
	}{
		{"cfg_query_doc", 80},
		{"cfg_query_text", 3000},
	} {
		var ответ []struct {
			N int `json:"n"`
		}
		if err := г.к.Значение(
			"SELECT count() AS n FROM "+проверка.таблица+" GROUP ALL", &ответ); err != nil {
			t.Fatalf("%s: %v", проверка.таблица, err)
		}
		if len(ответ) == 0 {
			t.Fatalf("%s пуста", проверка.таблица)
		}
		if ответ[0].N < проверка.минимум {
			t.Errorf("%s: %d записей, ждали не меньше %d",
				проверка.таблица, ответ[0].N, проверка.минимум)
		} else {
			t.Logf("%s: %d записей", проверка.таблица, ответ[0].N)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

package tools

import (
	"strings"
	"testing"
)

// Показать, какой SQL строится для разных значений where.
// Пустой результат при where=имена означал бы, что фильтр не применяется,
// и поиск по кодовым именам конструкций языка запросов не работает.
func TestПоказатьSQLПоиска(t *testing.T) {
	случаи := []struct {
		где    string
		корпус string
	}{
		{"имена", "shquery_ru"},
		{"текст", "shquery_ru"},
		{"всё", ""},
		{"заголовки", "shquery_ru"},
		{"", ""},
	}
	for _, с := range случаи {
		sql := запросПоиска("LEFTJOIN", с.где, с.корпус, 5)
		гдеУсловие := sql
		if i := strings.Index(sql, " WHERE "); i >= 0 {
			гдеУсловие = sql[i+7:]
			if j := strings.Index(гдеУсловие, " ORDER BY "); j >= 0 {
				гдеУсловие = гдеУсловие[:j]
			}
		}
		t.Logf("where=%-10q src=%-12q → %s", с.где, с.корпус, гдеУсловие)
	}
}

// Настоящая проверка: поиск по кодовому имени конструкции обязан что-то найти.
// LEFTJOIN в корпусе есть, но латинским словом в kw и body его нет — ищется
// только по полю name.
func TestПоискПоКодовомуИмени(t *testing.T) {
	г := живаяБаза(t)
	справкаЗагружена(t, г)
	запросы := []struct {
		имя string
		арг map[string]any
	}{
		{"LEFTJOIN по именам", map[string]any{"q": "LEFTJOIN", "where": "имена", "src": "shquery_ru", "limit": 5}},
		{"LEFTJOIN по-русски", map[string]any{"q": "Левое внешнее соединение", "where": "заголовки", "src": "shquery_ru", "limit": 5}},
		{"GROUPStatement по именам", map[string]any{"q": "GROUPStatement", "where": "имена", "src": "shquery_ru", "limit": 5}},
		{"ISNULL по именам", map[string]any{"q": "ISNULL", "where": "имена", "src": "shquery_ru", "limit": 5}},
		{"ORDERBYSection по именам", map[string]any{"q": "ORDERBYSection", "where": "имена", "src": "shquery_ru", "limit": 5}},
	}
	for _, п := range запросы {
		t.Run(п.имя, func(t *testing.T) {
			res, err := г.helpSearch(nil, п.арг)
			if err != nil {
				t.Fatalf("ошибка: %v", err)
			}
			с := вывести(t, res)
			if strings.Contains(с, "ничего не найдено") {
				t.Errorf("кодовое имя не найдено: %s", с)
			}
		})
	}

	// Имени, которого в корпусе нет, не найтись не должно — иначе инструмент
	// вернёт чужое вместо честного «нет такого».
	t.Run("несуществующее имя не выдумывается", func(t *testing.T) {
		res, err := г.helpSearch(nil, map[string]any{
			"q": "ВЫБРАТЬЧТОТО", "where": "имена", "src": "shquery_ru", "limit": 5})
		if err != nil {
			t.Fatalf("ошибка: %v", err)
		}
		if с := вывести(t, res); !strings.Contains(с, "ничего не найдено") {
			t.Errorf("на выдуманное имя найдено что-то: %s", с[:min(300, len(с))])
		}
	})
}

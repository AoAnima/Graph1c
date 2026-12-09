package help

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"graph1c/internal/store"
)

// TestЭкранированиеТела — охрана вокруг кавычка().
//
// На живом тексте справки экранирование один раз не сработало, и выглядело это
// как «неожиданный идентификатор» в середине запроса. Причина выяснялась
// перебором, а не чтением кода: тело справки содержит одинарные кавычки,
// двойные кавычки и обратные слэши в одной строке.
func TestЭкранированиеТела(t *testing.T) {
	// Тест пишет в настоящую базу, поэтому без явного разрешения он молчит:
	// иначе `go test ./...` трогает рабочую базу на 8000 и падает от её
	// содержимого — path='3' совпадает с реальным документом справки, и
	// проверка «найдена ровно одна строка» ломается на чужих данных.
	if os.Getenv("GRAPH1C_TEST") == "" {
		t.Skip("нужен живой SurrealDB: GRAPH1C_TEST=1")
	}
	к := store.Создать("127.0.0.1:8000", "root", "root", "graph1c", "graph1c")

	куски := []string{
		`обычный текст без ничего`,
		`НСтр("ru = 'Периодительность';")`,
		`Сообщить(НСтр("ru = 'Периодичность номера документа - год: ';"))`,
		`путь C:\Windows\System32`,
		`символы ' " \ и ещё`,
		"табуляция\tи перенос\nстроки",
		"одиночная '",
		`НСтр("ru = ''уже удвоено'';")`,
	}
	for i, кусок := range куски {
		запрос := fmt.Sprintf("INSERT INTO help_doc (id, src, path, depth, parent, section, name, kind, title, since, body, kw) "+
			"VALUES (type::record('help_doc', 'zprobebody#%d'), 'zprobebody', '%d', 0, '', '', 'x', 'doc', '', '', %s, '') "+
			"ON DUPLICATE KEY UPDATE body = $input.body RETURN NONE;", i, i, store.Кавычка(кусок))
		if _, err := к.Выполнить(запрос); err != nil {
			t.Errorf("кусок %d не вставился: %v\n  текст: %q\n  запрос: %s",
				i, err, кусок, обрезать(запрос, 260))
			continue
		}
		// Отбор по условию отдаёт массив объектов, а не строку: разбор прямо в
		// string падает «cannot unmarshal array into Go value of type string».
		var сохранено []struct {
			Тело string `json:"body"`
		}
		if err := к.Значение(fmt.Sprintf("SELECT body FROM help_doc WHERE path = '%d'", i), &сохранено); err != nil {
			t.Errorf("кусок %d не прочитан: %v", i, err)
			continue
		}
		if len(сохранено) != 1 {
			t.Errorf("кусок %d прочитан %d раз, ждали одну запись", i, len(сохранено))
			continue
		}
		if сохранено[0].Тело != кусок {
			t.Errorf("кусок %d исказился на пути туда-обратно\n  было:  %q\n  стало: %q",
				i, кусок, сохранено[0].Тело)
		}
	}
	for i := range куски {
		к.Выполнить(fmt.Sprintf("DELETE help_doc WHERE path = '%d';", i))
	}
	к.Выполнить("DELETE help_doc WHERE src = 'zprobebody';")
}

func обрезать(с string, n int) string {
	с = strings.ReplaceAll(с, "\n", "⏎")
	if len(с) <= n {
		return с
	}
	return с[:n] + "…"
}

// TestПробелФлага — заглушка, чтобы тест не падал без базы.
func TestПропускЕслиНетБазы(t *testing.T) {
	if os.Getenv("GRAPH1C_TEST") == "" {
		t.Skip("нужен живой SurrealDB: GRAPH1C_TEST=1")
	}
}

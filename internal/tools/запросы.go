package tools

import (
	"context"
	"fmt"
	"strings"

	"graph1c/internal/mcp"
)

//Инструменты доступа к корпусу запросов: методика из документации и работающие
// примеры из самой конфигурации.
//
// Зачем два инструмента, а не один. Глава 8 документации отвечает на вопрос
// «как это устроено» — классы таблиц, виртуальные поля, временные таблицы.
// Корпус из 3775 текстов отвечает на вопрос «как здесь принято» — с работающим
// кодом, который компилируется и считает верно. Справочку без примеров легко
// понять неправильно, а пример без справочки — скопировать вместе с ошибкой.

// queryGuide отдаёт методику из главы «Работа с запросами».
//
// С section — точный раздел по номеру пункта (8.2., 8.3., 8.4.9.1.2).
// С q — полнотекстовый поиск по заголовкам и тексту.
//
// Поиск идёт точными словами: анализатор платформы не умеет подстановочный
// знак и словоформу, поэтому «виртуальн*» не найдёт ничего, а «виртуальные»
// найдёт. Об этом честнее сказать агенту, чем вернуть пустой результат.
func (г *Граф) queryGuide(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	раздел, _ := mcp.Args(args).String("section", "")
	запрос, _ := mcp.Args(args).String("q", "")
	лимит, _ := mcp.Args(args).Int("limit", 8, 1, 40)
	if лимит < 1 {
		лимит = 8
	}
	if лимит > 40 {
		лимит = 40
	}

	switch {
	case раздел != "":
		// Точный раздел плюс его подразделы: методика не помещается в заголовок.
		return г.выполнить(
			шаг{"раздел " + раздел, fmt.Sprintf(
				"SELECT number, title, depth, words, code_count, "+
					"body, code, ref.title AS grammar "+
					"FROM cfg_query_doc WHERE number = %s "+
					"GROUP BY number, title, depth, words, code_count, body, code, ref",
				кавычка(раздел))},
			// Подразделы нумеруются как 8.4.15.1., а не 8.4.15.…, поэтому диапазоном
			// сравнением не взять: «8.3.» попал бы внутрь «8.2.» при обратном знаке,
			// а с прямым знаком результат всегда пуст.
			шаг{"подразделы " + раздел, fmt.Sprintf(
				"SELECT number, title, code_count, words "+
					"FROM cfg_query_doc WHERE string::starts_with(number, %s) AND number != %s "+
					"GROUP BY number, title, code_count, words ORDER BY number LIMIT %d",
				кавычка(раздел), кавычка(раздел), лимит)},
		), nil

	case запрос != "":
		слова := разобратьСлова(запрос)
		if len(слова) == 0 {
			return mcp.ErrorResult("q обязателен: слово или фраза для поиска"), nil
		}
		// Два шага, а не один: полнотекстовый индекс обслуживает ровно одно
		// поле, и смешивать заголовок с текстом в условии нельзя.
		var шаги []шаг
		for i, поле := range []string{"title", "body", "code"} {
			условие := условиеПоиска(слова, i+1)
			if условие == "" {
				continue
			}
			шаги = append(шаги, шаг{
				имя: "найдено в " + поле,
				текст: fmt.Sprintf(
					"SELECT number, title, depth, code_count, "+
						"search::score(%d) AS score, "+
						"string::slice(body, 0, 1200) AS fragment "+
						"FROM cfg_query_doc WHERE %s.%s LIMIT %d",
					i+1, поле, условие, лимит),
			})
		}
		return г.выполнить(шаги...), nil
	}

	return mcp.ErrorResult(
		"нужен section (номер пункта, например 8.2.) или q (слово для поиска)"), nil
}

// queryExamples отдаёт работающие тексты запросов из конфигурации.
//
// Это не документация, а код, который уже считает: его можно брать за образец.
// С table — примеры по таблице-источнику, с q — по словам в тексте запроса.
// Собранные конкатенацией тексты по умолчанию скрыты: в них потеряны имена
// таблиц, и копировать такой пример нельзя.
func (г *Граф) queryExamples(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	таблица, _ := mcp.Args(args).String("table", "")
	запрос, _ := mcp.Args(args).String("q", "")
	свойство, _ := mcp.Args(args).String("feature", "")
	включитьСборные := mcp.Args(args).Bool("include_assembled", false)
	лимит, _ := mcp.Args(args).Int("limit", 5, 1, 30)
	if лимит < 1 {
		лимит = 5
	}
	if лимит > 30 {
		лимит = 30
	}

	где := make([]string, 0, 3)
	if !включитьСборные {
		где = append(где, "assembled = false")
	}

	var порядок = "lines ASC"
	switch свойство {
	case "temp", "временные":
		где = append(где, "has_temp = true")
		порядок = "chars ASC"
	case "sub", "nested", "вложенные":
		где = append(где, "has_sub = true")
		порядок = "chars ASC"
	case "uni", "union", "объединение", "объединения":
		где = append(где, "has_uni = true")
	case "":
	default:
		return mcp.ErrorResult(
			"feature не понятен: нужно temp, sub или uni"), nil
	}

	шаги := make([]шаг, 0, 2)
	if таблица != "" {
		// Ищем и по точной форме, и по базовой: агент обычно знает регистр,
		// а не конкретный срез. «ТоварыВРезервеНаСкладах» найдёт и «.Остатки».
		шаги = append(шаги, шаг{"примеры по таблице " + таблица, fmt.Sprintf(
			"SELECT module, line, lines, chars, has_temp, has_sub, has_uni, "+
				"string::slice(text, 0, 4000) AS text, tables "+
				"FROM cfg_query_text WHERE (%s) AND (tables CONTAINS %s OR tables CONTAINS %s) "+
				"ORDER BY %s LIMIT %d",
			соединить(где, " AND "),
			кавычка(таблица), кавычка(базоваяТаблица(таблица)),
			порядок, лимит)})
	}
	if запрос != "" {
		слова := разобратьСлова(запрос)
		if len(слова) == 0 {
			return mcp.ErrorResult("q обязателен: слово для поиска"), nil
		}
		шаги = append(шаги, шаг{"примеры по словам " + запрос, fmt.Sprintf(
			"SELECT module, line, lines, chars, tables, "+
				"string::slice(text, 0, 4000) AS text "+
				"FROM cfg_query_text WHERE (%s) AND text @1@ %s "+
				"ORDER BY search::score(1) DESC LIMIT %d",
			соединить(где, " AND "), кавычка(слова[0]), лимит)})
	}
	if len(шаги) == 0 {
		return mcp.ErrorResult(
			"нужен table (например РегистрНакопления.ТоварыНаСкладах) " +
				"или q (слово в тексте запроса)"), nil
	}
	return г.выполнить(шаги...), nil
}

// условиеПоиска строит условие полнотекста по нескольким словам.
//
// Слова соединяются через ИЛИ, а не через И: анализатор не умеет словоформу,
// и запрос «соединение временных таблиц» при И не нашёл бы ничего, хотя
// раздел «Временные таблицы» есть. С ИЛИ лишнее слово расширяет выдачу.
func условиеПоиска(слова []string, номерУсловия int) string {
	условия := make([]string, 0, len(слова))
	for _, с := range слова {
		условия = append(условия, fmt.Sprintf("@%d@ %s", номерУсловия, кавычка(с)))
	}
	return strings.Join(условия, " OR ")
}

// разобратьСлова режет фразу на слова длиной от двух букв.
func разобратьСлова(фраза string) []string {
	поля := strings.Fields(strings.ToLower(фраза))
	слова := make([]string, 0, len(поля))
	for _, с := range поля {
		с = strings.Trim(с, ".,;:!?()«»\"")
		if len([]rune(с)) < 2 {
			continue
		}
		слова = append(слова, с)
	}
	return слова
}

// базоваяТаблица убирает имя виртуальной таблицы: из
// «РегистрНакопления.Товары.Остатки» делает «РегистрНакопления.Товары».
func базоваяТаблица(таблица string) string {
	for _, хвост := range []string{".ОстаткиИОбороты", ".Остатки", ".Обороты"} {
		if strings.HasSuffix(таблица, хвост) {
			return strings.TrimSuffix(таблица, хвост)
		}
	}
	return таблица
}

// соединить склеивает условия, не оставляя висячих AND при пустом списке.
func соединить(части []string, разделитель string) string {
	if len(части) == 0 {
		return "true"
	}
	return strings.Join(части, разделитель)
}

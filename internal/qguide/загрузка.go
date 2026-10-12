package qguide

import (
	"fmt"
	"strings"

	"graph1c/internal/store"
)

// Залить переносит разделы главы в cfg_query_doc.
//
// Порядок важен: сперва чистка, потом документы. Идентификатор раздела — это
// номер пункта (8.4.9.1.2), он детерминирован, поэтому повторная загрузка
// обновляет записи, а не плодит новые.
func Залить(к *store.Клиент, путь string, журнал func(string, ...any)) (int, error) {
	разделы, err := Загрузить(путь)
	if err != nil {
		return 0, err
	}

	// Чистка полная: глава перезагружается целиком, и разделы, которых в
	// новой редакции документации больше нет, не должны оставаться.
	if _, err := к.Выполнить("DELETE cfg_query_doc;"); err != nil {
		return 0, fmt.Errorf("очистка справочника: %w", err)
	}

	колонки := []string{"id", "number", "title", "depth", "parent", "body", "code", "code_count", "words"}
	строки := make([]string, 0, len(разделы))
	для := разделы

	for _, р := range для {
		код := strings.Join(р.Код, "\n%%%\n")
		строки = append(строки, fmt.Sprintf(
			"(%s, %s, %s, %d, %s, %s, %s, %d, %d)",
			кавычка(р.Номер), кавычка(р.Номер+"."), кавычка(р.Заголовок),
			р.Глубина,
			идЗапись("cfg_query_doc", р.Родитель),
			кавычка(р.Текст), кавычка(код),
			len(р.Код), len(strings.Fields(р.Текст))))
	}

	итог := 0
	for начало := 0; начало < len(строки); начало += 500 {
		конец := начало + 500
		if конец > len(строки) {
			конец = len(строки)
		}
		_, err := к.Выполнить(
			"INSERT INTO cfg_query_doc (" + strings.Join(колонки, ", ") + ") VALUES " +
				strings.Join(строки[начало:конец], ", ") + " RETURN NONE;")
		if err != nil {
			return итог, fmt.Errorf("запись разделов %d-%d: %w", начало, конец, err)
		}
		итог += конец - начало
	}

	// Сверка: пустой ответ без ошибки выглядит как успешная запись.
	ответы, err := к.Выполнить("SELECT count() AS n FROM cfg_query_doc GROUP ALL;")
	if err != nil {
		return итог, fmt.Errorf("сверка справочника: %w", err)
	}
	факт, есть := число(ответы)
	if !есть {
		return итог, fmt.Errorf("сверка не вернула число")
	}
	if факт != итог {
		return итог, fmt.Errorf("в базе %d разделов, а загружали %d", факт, итог)
	}

	журнал("справочник запросов: разделов %d, текста %d символов, блоков кода %d",
		итог, словВсего(разделы), кодВсего(разделы))
	return итог, nil
}

// свестиСправку возвращает связи «раздел справочника → документ грамматики».
//
// Нужны, чтобы агент видел оба описания сразу: методику из главы и грамматику
// из корпуса справки. Совпадение — по точному заголовку; заголовки в главе
// повторяют названия документов справки («Внутреннее соединение» и т. п.).
func СвестиСправку(к *store.Клиент, журнал func(string, ...any)) (int, error) {
	ответы, err := к.Выполнить(
		"SELECT id, title FROM cfg_query_doc WHERE title != '' GROUP BY id, title")
	if err != nil {
		return 0, fmt.Errorf("чтение справочника: %w", err)
	}
	var разделы []struct {
		Ид       string `json:"id"`
		Название string `json:"title"`
	}
	if len(ответы) > 0 {
		if err := распаковать(ответы[0].Result, &разделы); err != nil {
			return 0, err
		}
	}

	ответы, err = к.Выполнить(
		"SELECT title, id FROM help_doc WHERE src = 'shquery_ru' AND title != '' " +
			"GROUP BY title, id")
	if err != nil {
		return 0, fmt.Errorf("чтение справки: %w", err)
	}
	var документы []struct {
		Название string `json:"title"`
		Ид       string `json:"id"`
	}
	if len(ответы) > 0 {
		if err := распаковать(ответы[0].Result, &документы); err != nil {
			return 0, err
		}
	}

	поиск := make(map[string]string, len(документы))
	for _, д := range документы {
		поиск[д.Название] = д.Ид
	}

	// По одному UPDATE на раздел: SET ref = (a, b) читается как кортеж и
	// падает на «expected this delimiter to close».
	итог := 0
	порция := 50
	for начало := 0; начало < len(разделы); начало += порция {
		конец := начало + порция
		if конец > len(разделы) {
			конец = len(разделы)
		}
		запросы := make([]string, 0, конец-начало)
		for _, р := range разделы[начало:конец] {
			ид, есть := поиск[р.Название]
			if !есть {
				continue
			}
			запросы = append(запросы, fmt.Sprintf(
				"UPDATE cfg_query_doc SET ref = %s WHERE id = %s;",
				идЗапись("help_doc", ид), кавычка(р.Ид)))
			итог++
		}
		if len(запросы) == 0 {
			continue
		}
		_, err := к.Выполнить(strings.Join(запросы, " ") + " RETURN NONE;")
		if err != nil {
			return итог, fmt.Errorf("связывание %d-%d: %w", начало, конец, err)
		}
	}
	журнал("справочник связан с грамматикой: %d разделов", итог)
	return итог, nil
}

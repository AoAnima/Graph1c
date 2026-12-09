package qindex

import (
	"encoding/json"
	"fmt"
	"strings"

	"graph1c/internal/store"
)

// Залить переносит тексты запросов из выгрузки в cfg_query_text.
//
// Таблица чистится целиком перед записью: корпус привязан к конкретной выгрузке,
// и запрос из модуля, которого в новой выгрузке уже нет, должен исчезнуть,
// иначе агент будет ссылаться на несуществующий код.
func Залить(к *store.Клиент, корень string, журнал func(string, ...any)) (int, error) {
	запросы, err := Извлечь(корень)
	if err != nil {
		return 0, err
	}

	модулей := map[string]bool{}
	сборных, скд := 0, 0
	for _, з := range запросы {
		модулей[з.Модуль] = true
		if з.Сборный {
			сборных++
		}
		if з.Источник == "skd" {
			скд++
		}
	}
	журнал("найдено запросов: %d в %d источниках (из них сборных: %d, макетов СКД: %d)",
		len(запросы), len(модулей), сборных, скд)

	// Связываем каждый запрос с объектом-владельцем (и для bsl, и для skd).
	владелецПоМодулю, владелецПоПрефиксу := загрузитьКартуВладельцев(к)

	if _, err := к.Выполнить("DELETE cfg_query_text;"); err != nil {
		return 0, fmt.Errorf("очистка корпуса запросов: %w", err)
	}

	колонки := []string{
		"id", "module", "line", "text", "lines", "chars",
		"has_temp", "has_sub", "has_uni", "assembled", "tables",
		"source", "owner", "mod",
	}

	строки := make([]string, 0, len(запросы))
	for _, з := range запросы {
		временные, вложенные, объединяет, таблицы := Разметить(з.Текст)
		источник := з.Источник
		if источник == "" {
			источник = "bsl"
		}
		владелец := определитьВладельца(з.Модуль, источник, владелецПоМодулю, владелецПоПрефиксу)
		модЗапись := "NONE"
		if источник == "bsl" {
			модЗапись = идЗаписи("cfg_module", з.Модуль)
		}
		строки = append(строки, fmt.Sprintf(
			"(%s, %s, %d, %s, %d, %d, %s, %s, %s, %s, %s, %s, %s, %s)",
			store.Кавычка(з.ID), store.Кавычка(з.Модуль), з.Строка,
			store.Кавычка(з.Текст),
			len(strings.Split(з.Текст, "\n")), len([]rune(з.Текст)),
			булево(временные), булево(вложенные), булево(объединяет),
			булево(з.Сборный),
			список(таблицы),
			store.Кавычка(источник),
			идЗаписи("cfg_object", владелец),
			модЗапись,
		))
	}

	итог := 0
	// Пакет режем по байтам, а не по числу записей: тексты запросов отличаются
	// по длине на порядок, и 500 коротких проходят, а 500 длинных дают
	// «413 length limit exceeded». Порядок тот же, что у загрузчика справки.
	const пределПартии = 120 * 1024
	начало := 0
	for начало < len(строки) {
		конец := начало
		вес := 0
		for конец < len(строки) {
			длина := len(строки[конец]) + 2
			if конец > начало && вес+длина > пределПартии {
				break
			}
			вес += длина
			конец++
		}
		_, err := к.Выполнить(
			"INSERT INTO cfg_query_text (" + strings.Join(колонки, ", ") + ") VALUES " +
				strings.Join(строки[начало:конец], ", ") + " RETURN NONE;")
		if err != nil {
			return итог, fmt.Errorf("запись запросов %d-%d: %w", начало, конец, err)
		}
		итог += конец - начало
		начало = конец
	}

	// Сверка обязательна: пустой ответ без ошибки выглядит как успешная запись.
	ответы, err := к.Выполнить("SELECT count() AS n FROM cfg_query_text GROUP ALL;")
	if err != nil {
		return итог, fmt.Errorf("сверка корпуса запросов: %w", err)
	}
	var счётчики []struct {
		N int `json:"n"`
	}
	if len(ответы) > 0 && len(ответы[0].Result) > 0 {
		if err := json.Unmarshal(ответы[0].Result, &счётчики); err != nil {
			return итог, fmt.Errorf("разбор ответа сверки: %w", err)
		}
	}
	if len(счётчики) == 0 {
		return итог, fmt.Errorf("сверка не вернула число")
	}
	if счётчики[0].N != итог {
		return итог, fmt.Errorf("в базе %d запросов, а загружали %d", счётчики[0].N, итог)
	}

	журнал("корпус запросов загружен: %d записей", итог)
	return итог, nil
}

// булево печатает true/false как литералы SurrealQL.
func булево(значение bool) string {
	if значение {
		return "true"
	}
	return "false"
}

// список печатает массив строк как list[..] с экранированием.
func список(значения []string) string {
	if len(значения) == 0 {
		return "[]"
	}
	части := make([]string, 0, len(значения))
	for _, з := range значения {
		части = append(части, store.Кавычка(з))
	}
	return "[" + strings.Join(части, ", ") + "]"
}

// идЗаписи возвращает идентификатор записи или NONE, если ключа нет.
func идЗаписи(таблица, ключ string) string {
	if ключ == "" {
		return "NONE"
	}
	экранированный := strings.ReplaceAll(ключ, "'", "\\'")
	return fmt.Sprintf("type::record('%s', '%s')", таблица, экранированный)
}

func загрузитьКартуВладельцев(к *store.Клиент) (map[string]string, map[string]string) {
	поМодулю := map[string]string{}
	поПрефиксу := map[string]string{}

	var модули []struct {
		Путь     string `json:"path"`
		Владелец string `json:"owner"`
	}
	if err := к.Значение("SELECT path, owner.key AS owner FROM cfg_module WHERE owner != NONE", &модули); err == nil {
		for _, м := range модули {
			if м.Путь != "" && м.Владелец != "" {
				поМодулю[м.Путь] = м.Владелец
			}
		}
	}

	var объекты []struct {
		Ключ string `json:"key"`
		Путь string `json:"path"`
	}
	if err := к.Значение("SELECT key, path FROM cfg_object WHERE path != ''", &объекты); err == nil {
		for _, о := range объекты {
			if о.Ключ != "" && о.Путь != "" {
				поПрефиксу[strings.TrimSuffix(о.Путь, ".xml")] = о.Ключ
			}
		}
	}
	return поМодулю, поПрефиксу
}

func определитьВладельца(путь, источник string, поМодулю, поПрефиксу map[string]string) string {
	if источник == "bsl" {
		if в, ок := поМодулю[путь]; ок {
			return в
		}
	}
	чистый := путь
	for _, маркер := range []string{"/Ext/", "/Templates/", "/Forms/", "/Commands/"} {
		if i := strings.Index(чистый, маркер); i >= 0 {
			чистый = чистый[:i]
		}
	}
	if в, ок := поПрефиксу[чистый]; ок {
		return в
	}
	return ""
}

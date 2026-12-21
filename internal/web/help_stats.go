package web

import (
	"encoding/json"
	"fmt"
	"strings"
)

// состояниеСправки собирает сведения для блока «Справка и синтаксический
// помощник»: счётчики help_doc, cfg_alias, cfg_query_doc и метаданные
// загрузки из cfg_meta служебной БД graph1c/graph1c.
func (п *Панель) состояниеСправки() map[string]any {
	ответ := map[string]any{
		"ok":     false,
		"counts": map[string]int{},
		"meta":   map[string]string{},
	}
	if п.справка != nil {
		ответ["process"] = п.справка.Состояние()
	}
	кс := п.клиентСервиса()
	if кс == nil {
		ответ["error"] = "клиент служебной БД не настроен"
		return ответ
	}

	счётчики := map[string]int{}
	таблицы := []string{"help_doc", "cfg_alias", "cfg_query_doc"}
	операторы := make([]string, 0, len(таблицы)+1)
	for _, таблица := range таблицы {
		операторы = append(операторы, fmt.Sprintf("SELECT count() AS count FROM %s GROUP ALL;", таблица))
	}
	операторы = append(операторы,
		"SELECT k, v FROM cfg_meta WHERE k IN ['help_loaded_at','help_version','help_source',"+
			"'guide_loaded_at','guide_version','guide_source',"+
			"'schema_version','schema_hash','schema_applied_at'];")
	ответы, ошибкаПакета := кс.Выполнить(strings.Join(операторы, "\n"))
	if ошибкаПакета == nil {
		for i, таблица := range таблицы {
			if i >= len(ответы) {
				break
			}
			if количество, годится := разобратьСчётчик(ответы[i].Result); годится {
				счётчики[таблица] = количество
			}
		}
		if len(ответы) > len(таблицы) {
			мета := map[string]string{}
			разобратьМетуСтрок(ответы[len(таблицы)].Result, мета)
			ответ["meta"] = мета
		}
		ответ["counts"] = счётчики
		ответ["ok"] = true
		return ответ
	}

	// Запасной путь: если пакет упал на неготовой таблице, собираем то, что
	// читается, по одному оператору. Блок не должен оставаться пустым.
	for _, таблица := range таблицы {
		var строки []struct {
			Количество int `json:"count"`
		}
		запрос := fmt.Sprintf("SELECT count() AS count FROM %s GROUP ALL;", таблица)
		if ошибка := кс.Значение(запрос, &строки); ошибка == nil && len(строки) > 0 {
			счётчики[таблица] = строки[0].Количество
		}
	}
	мета := map[string]string{}
	var строки []struct {
		Ключ     string `json:"k"`
		Значение string `json:"v"`
	}
	if ошибка := кс.Значение(
		"SELECT k, v FROM cfg_meta WHERE k IN ['help_loaded_at','help_version','help_source',"+
			"'guide_loaded_at','guide_version','guide_source',"+
			"'schema_version','schema_hash','schema_applied_at'];",
		&строки); ошибка == nil {
		for _, строка := range строки {
			мета[строка.Ключ] = строка.Значение
		}
	}
	ответ["counts"] = счётчики
	ответ["meta"] = мета
	ответ["error"] = ошибкаПакета.Error()
	return ответ
}

func разобратьМетуСтрок(результат json.RawMessage, мета map[string]string) {
	var строки []struct {
		Ключ     string `json:"k"`
		Значение string `json:"v"`
	}
	if ошибка := json.Unmarshal(результат, &строки); ошибка != nil {
		return
	}
	for _, строка := range строки {
		мета[строка.Ключ] = строка.Значение
	}
}

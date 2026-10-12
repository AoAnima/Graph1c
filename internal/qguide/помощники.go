package qguide

import (
	"encoding/json"
	"fmt"
	"strings"

	"graph1c/internal/store"
)

// кавычка — обёртка ради единообразия: в проекте экранирование строк живёт
// в store, и дублировать его незачем.
func кавычка(значение string) string { return store.Кавычка(значение) }

// идЗапись возвращает идентификатор записи или NONE, если ключа нет.
//
// NONE, а не пустая строка: поле parent в схеме option<record<...>>,
// и пустая строка упадёт разбором, хотя сервер ответит «OK».
func идЗапись(таблица, ключ string) string {
	if ключ == "" {
		return "NONE"
	}
	экранированный := strings.ReplaceAll(ключ, "'", "\\'")
	return fmt.Sprintf("type::record('%s', '%s')", таблица, экранированный)
}

// число достаёт единственное числовое значение из ответа запроса.
func число(ответы []store.Ответ) (int, bool) {
	if len(ответы) == 0 || len(ответы[0].Result) == 0 {
		return 0, false
	}
	var записи []struct {
		N int `json:"n"`
	}
	if err := json.Unmarshal(ответы[0].Result, &записи); err != nil {
		return 0, false
	}
	if len(записи) == 0 {
		return 0, false
	}
	return записи[0].N, true
}

// распаковать разворачивает json.RawMessage из ответа SurrealDB.
func распаковать(сырое json.RawMessage, куда any) error {
	return json.Unmarshal(сырое, куда)
}

func словВсего(разделы []*Раздел) int {
	итог := 0
	for _, р := range разделы {
		итог += len(strings.Fields(р.Текст))
	}
	return итог
}

func кодВсего(разделы []*Раздел) int {
	итог := 0
	for _, р := range разделы {
		итог += len(р.Код)
	}
	return итог
}

// длина — длина строки в байтах, чтобы видеть верхнюю границу запроса.
func длина(строки []string) int {
	итог := 0
	for _, с := range строки {
		итог += len([]byte(с))
	}
	return итог
}

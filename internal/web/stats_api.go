package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ручкиСтатистики регистрирует API статистики базы и выгрузки.
func (п *Панель) ручкиСтатистики(м *http.ServeMux) {
	м.HandleFunc("/api/db-stats", func(w http.ResponseWriter, r *http.Request) {
		отдать(w, п.статистикаБазы())
	})

	м.HandleFunc("/api/dump-stats", func(w http.ResponseWriter, r *http.Request) {
		путь := strings.TrimSpace(r.URL.Query().Get("cfg"))
		if путь == "" {
			путь = п.текущиеНастройки().выгрузка
		}
		стат, ошибкаОценки := оценитьВыгрузку(путь)
		if ошибкаОценки != nil {
			ошибка(w, ошибкаОценки)
			return
		}
		отдать(w, стат)
	})

	м.HandleFunc("/api/ops/history", func(w http.ResponseWriter, r *http.Request) {
		лимит := 20
		отдать(w, map[string]any{
			"items": п.руководитель.ИсторияОпераций(лимит),
		})
	})
}

func (п *Панель) статистикаБазы() map[string]any {
	ответ := map[string]any{
		"db":     п.состояниеБазы(),
		"schema": п.состояниеСхемы(),
		"counts": map[string]any{},
		"kinds":  []any{},
		"meta":   map[string]any{},
	}
	состояниеБазы, _ := ответ["db"].(map[string]any)
	состояниеСхемы, _ := ответ["schema"].(map[string]any)
	базаОк, _ := состояниеБазы["ok"].(bool)
	схемаСтатус, _ := состояниеСхемы["status"].(string)
	if !базаОк {
		ответ["fullness"] = "broken"
		ответ["fullnessReason"] = "База недоступна"
		return ответ
	}
	if схемаСтатус != "ok" {
		ответ["fullness"] = "broken"
		ответ["fullnessReason"] = "Схема не готова: " + схемаСтатус
		// но счётчики всё равно попробуем получить
	}

	счётчики := map[string]int{}
	// Справка help_doc живёт в служебной БД и в карточку выбранной
	// конфигурации не входит — её показывает отдельный блок «Справка и
	// синтаксический помощник».
	таблицы := []string{"cfg_object", "cfg_module", "cfg_declaration", "cfg_call", "cfg_ref", "cfg_use", "cfg_method", "cfg_call_freq"}
	мета := map[string]any{}
	типы := []map[string]any{}

	ответы, ошибкаПакета := п.к.Выполнить(пакетСтатистики(таблицы))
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
			разобратьМету(ответы[len(таблицы)].Result, мета)
		}
		if len(ответы) > len(таблицы)+1 {
			типы = разобратьВиды(ответы[len(таблицы)+1].Result)
		}
	} else {
		// Пакет падает целиком, если не готова хоть одна таблица. При
		// неготовой схеме панель должна показать хотя бы то, что читается,
		// поэтому повторяем по одному запросу, как было раньше.
		for _, таблица := range таблицы {
			количество, ошибкаТаблицы := п.посчитатьТаблицу(таблица)
			if ошибкаТаблицы == nil {
				счётчики[таблица] = количество
			}
		}
		п.прочитатьМетаВКарту(мета)
		типы = п.прочитатьВиды()
	}
	ответ["counts"] = счётчики
	ответ["meta"] = мета
	ответ["kinds"] = типы

	объекты := счётчики["cfg_object"]
	модули := счётчики["cfg_module"]
	вызовы := счётчики["cfg_call"]
	ссылки := счётчики["cfg_ref"]
	полнота := "empty"
	причина := "Граф пуст"
	switch {
	case схемаСтатус != "ok":
		полнота = "broken"
		причина = "Схема не применена или повреждена"
	case объекты == 0 && модули == 0:
		полнота = "empty"
		причина = "Объекты и модули не загружены"
	case объекты > 0 && (модули == 0 || вызовы == 0):
		полнота = "partial"
		причина = "Данные загружены частично (не хватает модулей/вызовов/связей)"
	default:
		полнота = "ready"
		причина = fmt.Sprintf("База содержит данные: объектов %d, модулей %d, вызовов %d, ссылок %d", объекты, модули, вызовы, ссылки)
	}
	ответ["fullness"] = полнота
	ответ["fullnessReason"] = причина
	ответ["generatedAt"] = time.Now().Format(time.RFC3339)
	return ответ
}

func (п *Панель) посчитатьТаблицу(таблица string) (int, error) {
	var строки []struct {
		Количество int `json:"count"`
	}
	запрос := fmt.Sprintf("SELECT count() AS count FROM %s GROUP ALL;", таблица)
	if ошибка := п.к.Значение(запрос, &строки); ошибка != nil {
		return 0, ошибка
	}
	if len(строки) == 0 {
		return 0, nil
	}
	return строки[0].Количество, nil
}

// запросВидов — распределение объектов по видам метаданных. Используется и в
// пакете статистики, и в запасном обходе по одному запросу.
const запросВидов = "SELECT type, count() AS count FROM cfg_object GROUP BY type ORDER BY count DESC LIMIT 30;"

// пакетСтатистики собирает все данные карточки базы в один запрос. Раньше
// каждый счётчик шёл отдельным обращением: 11 кругов до базы на каждое
// открытие панели, хотя нужны они одновременно.
func пакетСтатистики(таблицы []string) string {
	части := make([]string, 0, len(таблицы)+2)
	for _, таблица := range таблицы {
		части = append(части, fmt.Sprintf("SELECT count() AS count FROM %s GROUP ALL;", таблица))
	}
	части = append(части, "SELECT k, v FROM cfg_meta;", запросВидов)
	return strings.Join(части, "\n")
}

// разобратьСчётчик достаёт count из результата одного оператора пакета.
// Второе значение — удалось ли разобрать ответ: при ошибке счётчик просто не
// попадёт в карточку, как и раньше.
func разобратьСчётчик(результат json.RawMessage) (int, bool) {
	var строки []struct {
		Количество int `json:"count"`
	}
	if ошибка := json.Unmarshal(результат, &строки); ошибка != nil {
		return 0, false
	}
	if len(строки) == 0 {
		return 0, true
	}
	return строки[0].Количество, true
}

func разобратьМету(результат json.RawMessage, мета map[string]any) {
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

// видОбъекта — одна строка распределения по видам метаданных.
type видОбъекта struct {
	Вид        string `json:"type"`
	Количество int    `json:"count"`
}

func видыИзСтрок(строки []видОбъекта) []map[string]any {
	типы := make([]map[string]any, 0, len(строки))
	for _, строка := range строки {
		типы = append(типы, map[string]any{"kind": строка.Вид, "count": строка.Количество})
	}
	return типы
}

func разобратьВиды(результат json.RawMessage) []map[string]any {
	var строки []видОбъекта
	if ошибка := json.Unmarshal(результат, &строки); ошибка != nil {
		return []map[string]any{}
	}
	return видыИзСтрок(строки)
}

func (п *Панель) прочитатьВиды() []map[string]any {
	var строки []видОбъекта
	if ошибка := п.к.Значение(запросВидов, &строки); ошибка != nil {
		return []map[string]any{}
	}
	return видыИзСтрок(строки)
}

func (п *Панель) прочитатьМетаВКарту(мета map[string]any) {
	var строки []struct {
		Ключ     string `json:"k"`
		Значение string `json:"v"`
	}
	if ошибка := п.к.Значение("SELECT k, v FROM cfg_meta;", &строки); ошибка != nil {
		return
	}
	for _, строка := range строки {
		мета[строка.Ключ] = строка.Значение
	}
}

// оценитьВыгрузку сканирует каталог выгрузки и возвращает статистику объёма.
func оценитьВыгрузку(путь string) (map[string]any, error) {
	результат := map[string]any{
		"path":      путь,
		"exists":    false,
		"kinds":     []any{},
		"warnings":  []string{},
		"startedAt": time.Now().Format(time.RFC3339),
	}
	if strings.TrimSpace(путь) == "" {
		результат["warnings"] = []string{"Путь выгрузки не указан"}
		return результат, nil
	}
	сведения, ошибка := os.Stat(путь)
	if ошибка != nil || !сведения.IsDir() {
		результат["warnings"] = []string{"Каталог выгрузки не найден: " + путь}
		return результат, nil
	}
	результат["exists"] = true

	предупреждения := []string{}
	if _, err := os.Stat(filepath.Join(путь, "Configuration.xml")); err != nil {
		предупреждения = append(предупреждения, "Configuration.xml не найден в корне выгрузки (возможно указан не тот каталог)")
	}

	количествоXML := 0
	количествоBSL := 0
	количествоПрочих := 0
	общийРазмер := int64(0)
	объектыПоВидам := map[string]int{}
	модулиКандидаты := 0

	ошибкаОбхода := filepath.WalkDir(путь, func(текущийПуть string, элемент os.DirEntry, ошибкаВхода error) error {
		if ошибкаВхода != nil {
			return nil
		}
		if элемент.IsDir() {
			return nil
		}
		инфо, ошибкаИнфо := элемент.Info()
		if ошибкаИнфо == nil {
			общийРазмер += инфо.Size()
		}
		имя := strings.ToLower(элемент.Name())
		расширение := strings.ToLower(filepath.Ext(имя))
		switch расширение {
		case ".xml":
			количествоXML++
			// считаем объекты по верхним каталогам выгрузки (Documents/Catalogs/...)
			относительный, errRel := filepath.Rel(путь, текущийПуть)
			if errRel == nil {
				части := strings.Split(filepath.ToSlash(относительный), "/")
				if len(части) == 3 && strings.EqualFold(части[2], filepath.Base(части[1])+".xml") {
					объектыПоВидам[части[0]]++
				}
			}
		case ".bsl":
			количествоBSL++
			модулиКандидаты++
		default:
			количествоПрочих++
		}
		return nil
	})
	if ошибкаОбхода != nil {
		предупреждения = append(предупреждения, "Ошибка обхода каталога: "+ошибкаОбхода.Error())
	}

	виды := make([]map[string]any, 0, len(объектыПоВидам))
	ключи := make([]string, 0, len(объектыПоВидам))
	for ключ := range объектыПоВидам {
		ключи = append(ключи, ключ)
	}
	sort.Strings(ключи)
	всегоОбъектов := 0
	for _, ключ := range ключи {
		количество := объектыПоВидам[ключ]
		всегоОбъектов += количество
		виды = append(виды, map[string]any{"kind": ключ, "count": количество})
	}

	результат["filesXml"] = количествоXML
	результат["filesBsl"] = количествоBSL
	результат["filesOther"] = количествоПрочих
	результат["filesTotal"] = количествоXML + количествоBSL + количествоПрочих
	результат["totalBytes"] = общийРазмер
	результат["totalMb"] = float64(общийРазмер) / 1024 / 1024
	результат["objectsTotal"] = всегоОбъектов
	результат["modulesCandidate"] = модулиКандидаты
	результат["kinds"] = виды
	результат["warnings"] = предупреждения
	результат["finishedAt"] = time.Now().Format(time.RFC3339)
	return результат, nil
}

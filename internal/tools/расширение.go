package tools

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"graph1c/internal/bsl"
	"graph1c/internal/cfgdump"
	"graph1c/internal/mcp"
)

// методОбъекта — компактная шапка объявления метода вместе с размером, задачами и вызовами.
type методОбъекта struct {
	Path          string   `json:"path"`
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	Line          int      `json:"line"`
	EndLine       int      `json:"end_line,omitempty"`
	Lines         int      `json:"lines,omitempty"`
	Export        bool     `json:"export,omitempty"`
	Directive     string   `json:"directive,omitempty"`
	DocComment    string   `json:"doc_comment,omitempty"`
	Tasks         []string `json:"tasks,omitempty"`
	Signature     string   `json:"signature,omitempty"`
	CallsInternal []string `json:"calls_internal,omitempty"`
	CallsExternal []string `json:"calls_external,omitempty"`
	BoundToForm   []string `json:"bound_to_form,omitempty"`
}

// cfgObjectCode возвращает объявленные методы объекта с размером, шапками,
// #задача и исходящими вызовами (внутренними и внешними).
func (г *Граф) cfgObjectCode(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Документ.ЗаказПокупателя"), nil
	}
	key = нормализоватьКлюч(key)
	фильтрМодуля, _ := mcp.Args(args).String("module", "")
	толькоЭкспорт := mcp.Args(args).Bool("export_only", false)
	полный := mcp.Args(args).Bool("full", false)
	limit, _ := mcp.Args(args).Int("limit", 200, 1, 1000)

	итог, пояснение, сбой := г.собратьМетодыОбъекта(ctx, key, фильтрМодуля, толькоЭкспорт, limit)
	if len(итог) == 0 {
		if сбой != nil {
			return mcp.ErrorResult("не удалось собрать методы %s: %v", key, сбой), nil
		}
		return mcp.TextResult(пояснение), nil
	}

	var текст string
	if полный {
		тело, err := json.MarshalIndent(итог, "", "  ")
		if err != nil {
			return mcp.ErrorResult("сериализация: %v", err), nil
		}
		текст = fmt.Sprintf("### методы %s (%d)\n%s", key, len(итог), тело)
	} else {
		// Компактная группировка по модулям: имя, вид, экспорт, строки, задачи, шапка.
		var b strings.Builder
		fmt.Fprintf(&b, "## Методы %s (%d)\n", key, len(итог))
		порядокМодулей := make([]string, 0, 4)
		поМодулю := map[string][]методОбъекта{}
		for _, м := range итог {
			if _, ок := поМодулю[м.Path]; !ок {
				порядокМодулей = append(порядокМодулей, м.Path)
			}
			поМодулю[м.Path] = append(поМодулю[м.Path], м)
		}
		for _, путь := range порядокМодулей {
			fmt.Fprintf(&b, "\n### `%s` (%d)\n", путь, len(поМодулю[путь]))
			for _, м := range поМодулю[путь] {
				строка := fmt.Sprintf("- `%s` (%s", м.Name, м.Kind)
				if м.Export {
					строка += ", Экспорт"
				}
				if м.EndLine > м.Line {
					строка += fmt.Sprintf(", стр. %d–%d (%d)", м.Line, м.EndLine, м.Lines)
				} else {
					строка += fmt.Sprintf(", стр. %d", м.Line)
				}
				строка += ")"
				if len(м.Tasks) > 0 {
					строка += " [" + strings.Join(м.Tasks, ", ") + "]"
				}
				if len(м.BoundToForm) > 0 {
					строка += " | форма: " + strings.Join(м.BoundToForm, "; ")
				}
				if м.DocComment != "" {
					строка += " — " + обрезатьРуны(strings.ReplaceAll(м.DocComment, "\n", " "), 100)
				}
				b.WriteString(строка + "\n")
			}
		}
		if len(итог) >= limit {
			fmt.Fprintf(&b, "\n> shown=%d по limit=%d, возможно truncated=true — увеличьте limit или `full=true` для сигнатур и вызовов.\n", len(итог), limit)
		} else {
			b.WriteString("\n> full=true — сигнатуры, комментарии и списки вызовов.\n")
		}
		текст = strings.TrimSpace(b.String())
	}
	if блок := секцияПредупреждений(строкиОшибки(сбой)); блок != "" {
		текст += "\n\n" + блок
	}
	return mcp.TextResult(текст), nil
}

// собратьМетодыОбъекта возвращает методы объекта. Пояснение заполняется, когда
// данных нет по законной причине (нет модулей, нет объявлений, фильтр пуст).
// Ошибка означает сбой базы и может прийти вместе с частичными данными.
func (г *Граф) собратьМетодыОбъекта(ctx context.Context, key, фильтрМодуля string, толькоЭкспорт bool, limit int) ([]методОбъекта, string, error) {
	var модули []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT path, kind FROM cfg_module WHERE owner = %s ORDER BY kind, path",
		запись("cfg_object", key)), &модули); err != nil {
		return nil, "", fmt.Errorf("чтение модулей %s: %w", key, err)
	}
	if len(модули) == 0 {
		return nil, fmt.Sprintf("у объекта %s нет модулей", key), nil
	}

	условия := make([]string, 0, len(модули))
	низФильтр := strings.ToLower(фильтрМодуля)
	for _, м := range модули {
		if низФильтр != "" && !strings.Contains(strings.ToLower(м.Path), низФильтр) {
			continue
		}
		условия = append(условия, "module = "+запись("cfg_module", м.Path))
	}
	if len(условия) == 0 {
		return nil, fmt.Sprintf("у %s нет модулей, подходящих под %q", key, фильтрМодуля), nil
	}

	запросЛимит := limit
	if толькоЭкспорт && запросЛимит < 1000 {
		запросЛимит = 1000
	}

	var сырые []struct {
		Path       string   `json:"path"`
		Name       string   `json:"name"`
		Kind       string   `json:"kind"`
		Line       int      `json:"line"`
		EndLine    int      `json:"end_line"`
		Lines      int      `json:"lines"`
		Export     bool     `json:"export"`
		Directive  string   `json:"directive"`
		DocComment string   `json:"doc_comment"`
		Tasks      []string `json:"tasks"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT module.path AS path, method.name AS name, kind, line, "+
			"end_line, lines, export, directive, doc_comment, tasks "+
			"FROM cfg_declaration WHERE %s ORDER BY path, line LIMIT %d",
		strings.Join(условия, " OR "), запросЛимит), &сырые); err != nil {
		return nil, "", fmt.Errorf("чтение объявлений %s: %w", key, err)
	}
	if len(сырые) == 0 {
		return nil, fmt.Sprintf("в модулях объекта %s не найдено объявлений методов", key), nil
	}

	// Собираем множество имён методов самого объекта, чтобы отличать внутренние вызовы от внешних.
	своиМетоды := make(map[string]bool, len(сырые))
	for _, м := range сырые {
		своиМетоды[м.Name] = true
	}

	// Забираем исходящие вызовы для каждого метода модулей этого объекта из cfg_call.
	var сбои []error
	внутрВызовы, внешВызовы, err := г.вызовыМетодовМодулей(ctx, условия, своиМетоды)
	if err != nil {
		сбои = append(сбои, err)
	}
	привязкиФорм, err := г.привязкиФормОбъекта(ctx, key)
	if err != nil {
		сбои = append(сбои, err)
	}

	// Кэшируем прочитанные и разобранные модули с диска (используется для сигнатур,
	// а также для дозаполнения метаданных, если в базе старые записи с end_line = 0).
	строкиМодуля := map[string][]string{}
	разборМодуля := map[string]map[int]bsl.Объявление{}
	получитьФайл := func(путь string) ([]string, map[int]bsl.Объявление) {
		if с, есть := строкиМодуля[путь]; есть {
			return с, разборМодуля[путь]
		}
		if г.корень == "" {
			строкиМодуля[путь] = nil
			return nil, nil
		}
		исх, err := cfgdump.ПрочитатьИсходникМодуля(filepath.Join(г.корень, filepath.FromSlash(путь)))
		if err != nil {
			строкиМодуля[путь] = nil
			return nil, nil
		}
		норм := strings.ReplaceAll(исх, "\r\n", "\n")
		с := strings.Split(норм, "\n")
		строкиМодуля[путь] = с

		объяв, _ := bsl.Разобрать(исх)
		карта := make(map[int]bsl.Объявление, len(объяв))
		for _, о := range объяв {
			карта[о.Строка] = о
		}
		разборМодуля[путь] = карта
		return с, карта
	}

	итог := make([]методОбъекта, 0, len(сырые))
	for _, м := range сырые {
		эл := методОбъекта{
			Path:       м.Path,
			Kind:       м.Kind,
			Name:       м.Name,
			Line:       м.Line,
			EndLine:    м.EndLine,
			Lines:      м.Lines,
			Export:     м.Export,
			Directive:  м.Directive,
			DocComment: м.DocComment,
			Tasks:      м.Tasks,
		}
		if строки, разбор := получитьФайл(м.Path); len(строки) > 0 {
			дир, сигн, эксп := разобратьСигнатуру(строки, м.Line)
			эл.Signature = сигн
			if эл.EndLine == 0 {
				if о, ок := разбор[м.Line]; ок {
					эл.EndLine = о.КонецСтрока
					эл.Lines = о.Строк
					эл.Export = о.Экспорт
					if эл.Directive == "" {
						эл.Directive = о.Директива
					}
					if эл.DocComment == "" {
						эл.DocComment = о.КомментарийШапка
					}
					if len(эл.Tasks) == 0 {
						эл.Tasks = о.Задачи
					}
				} else {
					эл.Export = эксп
					if эл.Directive == "" {
						эл.Directive = дир
					}
				}
			}
		}
		if вн := внутрВызовы[м.Path+"|"+м.Name]; len(вн) > 0 {
			эл.CallsInternal = вн
		}
		if вш := внешВызовы[м.Path+"|"+м.Name]; len(вш) > 0 {
			эл.CallsExternal = вш
		}
		if пр := привязкиФорм[м.Path+"|"+м.Name]; len(пр) > 0 {
			эл.BoundToForm = пр
		} else if пр := привязкиФорм[м.Name]; len(пр) > 0 && strings.Contains(м.Path, "/Forms/") {
			эл.BoundToForm = пр
		}
		if толькоЭкспорт && !эл.Export {
			continue
		}
		итог = append(итог, эл)
		if len(итог) >= limit {
			break
		}
	}

	if len(итог) == 0 {
		return nil, fmt.Sprintf("у объекта %s нет экспортных методов (или -cfg не задан)", key), errors.Join(сбои...)
	}
	return итог, "", errors.Join(сбои...)
}

func (г *Граф) вызовыМетодовМодулей(ctx context.Context, условияМодуля []string, своиМетоды map[string]bool) (внутренние, внешние map[string][]string, err error) {
	внутренние = map[string][]string{}
	внешние = map[string][]string{}
	if len(условияМодуля) == 0 {
		return внутренние, внешние, nil
	}
	var строки []struct {
		Path   string `json:"p"`
		Caller string `json:"caller"`
		Callee string `json:"callee"`
		Full   string `json:"full"`
	}
	запрос := fmt.Sprintf(
		"SELECT module.path AS p, in.name AS caller, out.name AS callee, full "+
			"FROM cfg_call WHERE %s LIMIT 4000",
		strings.Join(условияМодуля, " OR "))
	if err := г.к.ЗначениеКонтекст(ctx, запрос, &строки); err != nil {
		return внутренние, внешние, fmt.Errorf("вызовы методов: %w", err)
	}

	виделиВн := map[string]map[string]bool{}
	виделиВш := map[string]map[string]bool{}
	for _, с := range строки {
		if с.Path == "" || с.Caller == "" || с.Callee == "" {
			continue
		}
		ключ := с.Path + "|" + с.Caller
		естьТочка := strings.Contains(с.Full, ".")
		if !естьТочка && своиМетоды[с.Callee] {
			if с.Callee == с.Caller {
				continue
			}
			if виделиВн[ключ] == nil {
				виделиВн[ключ] = map[string]bool{}
			}
			if !виделиВн[ключ][с.Callee] {
				виделиВн[ключ][с.Callee] = true
				внутренние[ключ] = append(внутренние[ключ], с.Callee)
			}
			continue
		}
		метка := с.Full
		if метка == "" {
			метка = с.Callee
		}
		if виделиВш[ключ] == nil {
			виделиВш[ключ] = map[string]bool{}
		}
		if !виделиВш[ключ][метка] && len(внешние[ключ]) < 20 {
			виделиВш[ключ][метка] = true
			внешние[ключ] = append(внешние[ключ], метка)
		}
	}
	for k := range внутренние {
		sort.Strings(внутренние[k])
	}
	for k := range внешние {
		sort.Strings(внешние[k])
	}
	return внутренние, внешние, nil
}

// привязкиФормОбъекта возвращает карту "<модуль>|<обработчик>" -> ["Форма.Элемент.Событие"] (и fallback по имени).
func (г *Граф) привязкиФормОбъекта(ctx context.Context, key string) (map[string][]string, error) {
	out := map[string][]string{}
	var rows []struct {
		Form    string `json:"form"`
		Module  string `json:"module"`
		Element string `json:"element"`
		Event   string `json:"event"`
		Handler string `json:"handler"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT form, module, element, event, handler FROM cfg_form_event "+
			"WHERE object = %s AND handler != '' LIMIT 1000",
		запись("cfg_object", key)), &rows); err != nil {
		return out, fmt.Errorf("привязки форм к обработчикам: %w", err)
	}
	seen := map[string]map[string]bool{}
	add := func(k, label string) {
		if seen[k] == nil {
			seen[k] = map[string]bool{}
		}
		if !seen[k][label] {
			seen[k][label] = true
			out[k] = append(out[k], label)
		}
	}
	for _, r := range rows {
		label := r.Form + ": " + r.Element + "." + r.Event
		if r.Module != "" {
			add(r.Module+"|"+r.Handler, label)
		}
		add(r.Handler, label)
	}
	return out, nil
}

// разобратьСигнатуру извлекает директиву (&НаСервере и др.), полный заголовок
// процедуры/функции (включая многострочные параметры) и признак Экспорт.
func разобратьСигнатуру(строки []string, строка int) (директива, сигнатура string, экспорт bool) {
	if строка < 1 || строка > len(строки) {
		return "", "", false
	}
	индекс := строка - 1
	// Ищем директиву компиляции в 1–2 строках непосредственно над объявлением.
	for i := индекс - 1; i >= 0 && i >= индекс-2; i-- {
		тримм := strings.TrimSpace(строки[i])
		if strings.HasPrefix(тримм, "&") {
			директива = тримм
			break
		}
		if тримм != "" && !strings.HasPrefix(тримм, "//") {
			break
		}
	}

	// Собираем заголовок от объявления до закрывающей скобки (+ Экспорт).
	var части []string
	виделЗакр := false
	for i := индекс; i < len(строки) && i < индекс+12; i++ {
		кусок := strings.TrimSpace(строки[i])
		if комментар := strings.Index(кусок, "//"); комментар >= 0 {
			кусок = strings.TrimSpace(кусок[:комментар])
		}
		if кусок == "" {
			continue
		}
		части = append(части, кусок)
		if strings.Contains(кусок, ")") {
			виделЗакр = true
			// Если Экспорт на той же строке или следующей — проверяем ниже.
			низ := strings.ToLower(кусок)
			if strings.Contains(низ, "экспорт") {
				экспорт = true
				break
			}
			// Проверяем следующую строку: бывает перенос слова «Экспорт».
			if i+1 < len(строки) {
				след := strings.ToLower(strings.TrimSpace(строки[i+1]))
				if strings.HasPrefix(след, "экспорт") {
					части = append(части, strings.TrimSpace(строки[i+1]))
					экспорт = true
				}
			}
			break
		}
	}
	if !виделЗакр && len(части) > 0 {
		низ := strings.ToLower(strings.Join(части, " "))
		экспорт = strings.Contains(низ, "экспорт")
	}
	сигнатура = strings.Join(части, " ")
	return директива, сигнатура, экспорт
}

// cfgModuleSource читает фрагмент произвольного файла .bsl из каталога выгрузки.
func (г *Граф) cfgModuleSource(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	if г.корень == "" {
		return mcp.ErrorResult("сервер запущен без -cfg: чтение файлов модулей недоступно"), nil
	}
	путь, err := mcp.Args(args).String("path", "")
	if err != nil || strings.TrimSpace(путь) == "" {
		return mcp.ErrorResult("path обязателен: например Documents/ЗаказПокупателя/Ext/ObjectModule.bsl"), nil
	}
	line, _ := mcp.Args(args).Int("line", 0, 0, 1000000)
	around, _ := mcp.Args(args).Int("around", 25, 0, 200)
	from, _ := mcp.Args(args).Int("from", 0, 0, 1000000)
	to, _ := mcp.Args(args).Int("to", 0, 0, 1000000)

	абсКорень, err := filepath.Abs(г.корень)
	if err != nil {
		return mcp.ErrorResult("ошибка корня выгрузки: %v", err), nil
	}
	чистый := filepath.Clean(filepath.FromSlash(strings.TrimLeft(путь, "/\\")))
	цель := filepath.Join(абсКорень, чистый)
	абсЦель, err := filepath.Abs(цель)
	if err != nil || (абсЦель != абсКорень && !strings.HasPrefix(абсЦель, абсКорень+string(filepath.Separator))) {
		return mcp.ErrorResult("некорректный путь модуля: %s", путь), nil
	}

	исх, err := cfgdump.ПрочитатьИсходникМодуля(абсЦель)
	if err != nil {
		return mcp.ErrorResult("файл не прочитан (%s): %v", путь, err), nil
	}

	норм := strings.ReplaceAll(исх, "\r\n", "\n")
	строки := strings.Split(норм, "\n")
	всего := len(строки)

	var старт, финиш int
	if from > 0 || to > 0 {
		if from < 1 {
			from = 1
		}
		if to < from {
			to = from + 100
		}
		if to-from+1 > 400 {
			to = from + 399
		}
		старт = from
		финиш = to
	} else {
		центр := line
		if центр < 1 {
			центр = 1
		}
		старт = центр - around
		финиш = центр + around
	}
	if старт < 1 {
		старт = 1
	}
	if финиш > всего {
		финиш = всего
	}
	if старт > всего {
		return mcp.ErrorResult("строка %d за пределами файла %s (всего %d строк)", старт, путь, всего), nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s (строки %d–%d из %d)\n", filepath.ToSlash(чистый), старт, финиш, всего)
	for i := старт - 1; i < финиш; i++ {
		маркер := "   "
		if line > 0 && i == line-1 {
			маркер = " → "
		}
		fmt.Fprintf(&b, "%s%5d  %s\n", маркер, i+1, строки[i])
	}
	return mcp.TextResult(b.String()), nil
}

// cfgDocFlow собирает сводный паспорт документа или регистра за один вызов.
//
// Движения берутся из cfg_ref (via='Движение'), ввод на основании — из cfg_ref
// (via='НаОсновании'), XML-выгрузка не читается. Состав — без фильтра видов.
func (г *Граф) cfgDocFlow(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Документ.ЗаказПокупателя"), nil
	}
	key = нормализоватьКлюч(key)
	опц := разобратьОпцииПаспорта(args, 40)
	limit := опц.Лимит
	if сырые, _ := mcp.Args(args).String("sections", ""); strings.TrimSpace(сырые) == "" {
		// Паспорт документа/регистра по умолчанию показывает движения и регистраторов.
		опц.Секции["movements"] = true
		опц.Секции["movers"] = true
	}
	куда := запись("cfg_object", key)

	запросы := []string{
		fmt.Sprintf("SELECT key, type, name, syn, kind, path, in_count, out_count, modules, defined, calls FROM cfg_object WHERE key = %s", кавычка(key)),
	}
	добавить := func(запрос string) int {
		запросы = append(запросы, запрос)
		return len(запросы) - 1
	}
	iДвижения, iРегистраторы, iОсобые, iЧлены, iСсылкиВх, iСсылкиИсх, iВызовыВх, iВызовыИсх, iМодули := -1, -1, -1, -1, -1, -1, -1, -1, -1
	if опц.Секции["movements"] {
		iДвижения = добавить(fmt.Sprintf("SELECT out.key AS register FROM cfg_ref WHERE in = %s AND via = 'Движение' ORDER BY register LIMIT %d", куда, limit))
	}
	if опц.Секции["movers"] {
		iРегистраторы = добавить(fmt.Sprintf("SELECT in.key AS document FROM cfg_ref WHERE out = %s AND via = 'Движение' ORDER BY document LIMIT %d", куда, limit))
	}
	if опц.Секции["based_on"] {
		iОсобые = добавить(fmt.Sprintf("SELECT in.key AS from_obj, out.key AS to_obj, via, name FROM cfg_ref WHERE (in = %s OR out = %s) AND via IN ['НаОсновании', 'Подписка', 'Подсистема'] ORDER BY via, from_obj, to_obj LIMIT %d", куда, куда, limit))
	}
	if опц.Секции["members"] {
		iЧлены = добавить(fmt.Sprintf("SELECT kind, name, syn, type, comment FROM cfg_member WHERE object = %s ORDER BY kind, name", куда))
	}
	if опц.Секции["refs"] {
		iСсылкиВх = добавить(fmt.Sprintf("SELECT in.key AS owner, via, name AS member FROM cfg_ref WHERE out = %s AND via NOT IN ['Движение', 'НаОсновании', 'Подписка', 'Подсистема'] ORDER BY owner, via LIMIT %d", куда, limit))
		iСсылкиИсх = добавить(fmt.Sprintf("SELECT out.key AS target, via, name AS member FROM cfg_ref WHERE in = %s AND via NOT IN ['Движение', 'НаОсновании', 'Подписка', 'Подсистема'] ORDER BY target, via LIMIT %d", куда, limit))
	}
	if опц.Секции["use"] {
		iВызовыВх = добавить(fmt.Sprintf("SELECT in.key AS caller, via, places FROM cfg_use WHERE out = %s ORDER BY places DESC, caller LIMIT %d", куда, limit))
		iВызовыИсх = добавить(fmt.Sprintf("SELECT out.key AS callee, via, places FROM cfg_use WHERE in = %s ORDER BY places DESC, callee LIMIT %d", куда, limit))
	}
	if опц.Секции["modules"] {
		iМодули = добавить(fmt.Sprintf("SELECT path, kind FROM cfg_module WHERE owner = %s ORDER BY kind, path", куда))
	}
	ответы, err := г.к.ВыполнитьКонтекст(ctx, strings.Join(запросы, ";\n"))
	if err != nil {
		return mcp.ErrorResult("запрос не выполнен: %v", err), nil
	}

	п := &паспортСекции{Key: key}
	если := func(i int, раздел string, dst any) {
		if i >= 0 && i < len(ответы) {
			п.предупредить(раздел, декор(ответы[i].Result, dst))
		}
	}
	если(0, "объект", &п.ObjRows)
	if iДвижения >= 0 && iДвижения < len(ответы) {
		var движения []struct {
			Register string `json:"register"`
		}
		п.предупредить("движения", декор(ответы[iДвижения].Result, &движения))
		for _, r := range движения {
			п.Movements = append(п.Movements, r.Register)
		}
	}
	if iРегистраторы >= 0 && iРегистраторы < len(ответы) {
		var регистраторы []struct {
			Document string `json:"document"`
		}
		п.предупредить("регистраторы", декор(ответы[iРегистраторы].Result, &регистраторы))
		for _, r := range регистраторы {
			п.Movers = append(п.Movers, r.Document)
		}
	}
	если(iОсобые, "особые связи", &п.SpecialRef)
	если(iЧлены, "состав", &п.Members)
	если(iСсылкиВх, "входящие ссылки", &п.RefIn)
	если(iСсылкиИсх, "исходящие ссылки", &п.RefOut)
	если(iВызовыВх, "кто использует объект", &п.UseIn)
	если(iВызовыИсх, "что использует объект", &п.UseOut)
	если(iМодули, "модули", &п.Modules)

	if опц.Секции["queries"] {
		п.Queries, err = г.чтоЧитаетОбъектЗапросами(ctx, key, limit)
		п.предупредить("запросы объекта", err)
	}
	if опц.Секции["readers"] {
		п.Readers, err = г.ктоЧитаетОбъектЗапросами(ctx, key, limit)
		п.предупредить("читатели объекта", err)
	}
	if опц.Секции["methods"] || опц.Секции["tasks"] {
		методы, _, сбойМетодов := г.собратьМетодыОбъекта(ctx, key, "", false, 60)
		п.Methods = методы
		п.предупредить("методы", сбойМетодов)
	}
	if опц.Секции["std_attrs"] || опц.Секции["virt_tables"] {
		пас, сбойСвойств := г.загрузитьПаспортСвойств(ctx, key)
		п.предупредить("свойства объекта", сбойСвойств)
		if пас != nil {
			п.StdAttrs = СтандартныеРеквизиты(пас)
			п.VirtTables = ВиртуальныеТаблицы(пас)
		}
	}
	if опц.Секции["form_events"] {
		п.FormEvents, err = г.собратьСобытияФормОбъекта(ctx, key, limit)
		п.предупредить("события форм", err)
	}
	if опц.Секции["rights"] {
		п.Rights, err = г.праваОбъекта(ctx, key, 30)
		п.предупредить("права объекта", err)
	}
	проставитьСвязиМету(п)
	проставитьМету(п, опц)
	return mcp.TextResult(рендерПаспорта(п, опц)), nil
}

// прочитатьBasedOn извлекает элементы <BasedOn><xr:Item>...</xr:Item></BasedOn>
// из XML-файла документа и переводит их в русские ключи «Вид.Имя».
func прочитатьBasedOn(файл string) []string {
	f, err := os.Open(файл)
	if err != nil {
		return nil
	}
	defer f.Close()

	декодер := xml.NewDecoder(f)
	вBasedOn := false
	вItem := false
	var буфер strings.Builder
	var итог []string

	for {
		токен, err := декодер.Token()
		if err == io.EOF || err != nil {
			break
		}
		switch t := токен.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "BasedOn":
				вBasedOn = true
			case "Item":
				if вBasedOn {
					вItem = true
					буфер.Reset()
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "BasedOn":
				вBasedOn = false
			case "Item":
				if вItem {
					вItem = false
					сырой := strings.TrimSpace(буфер.String())
					if сырой != "" {
						итог = append(итог, перевестиКлючXML(сырой))
					}
				}
			}
		case xml.CharData:
			if вItem {
				буфер.Write(t)
			}
		}
	}
	return итог
}

func перевестиКлючXML(сырой string) string {
	префикс, имя, ок := strings.Cut(сырой, ".")
	if !ок {
		return сырой
	}
	switch префикс {
	case "Document":
		return "Документ." + имя
	case "Catalog":
		return "Справочник." + имя
	case "BusinessProcess":
		return "БизнесПроцесс." + имя
	case "Task":
		return "Задача." + имя
	default:
		return сырой
	}
}

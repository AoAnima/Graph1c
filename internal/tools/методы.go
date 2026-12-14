package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"graph1c/internal/cfgdump"
	"graph1c/internal/mcp"
	"graph1c/internal/textproc"
)

// cfgMethodFind ищет метод по подстроке имени (без учёта регистра).
func (г *Граф) cfgMethodFind(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, err := mcp.Args(args).String("q", "")
	if err != nil || q == "" {
		return mcp.ErrorResult("q обязателен: подстрока имени метода"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 20, 1, 200)
	var условия []string
	условия = append(условия, fmt.Sprintf("string::contains(string::lowercase(name), %s)", кавычка(strings.ToLower(q))))
	for _, w := range strings.Fields(q) {
		for _, v := range textproc.ВариантыСлова(w) {
			if len([]rune(v)) < 4 || strings.EqualFold(v, q) {
				continue
			}
			условия = append(условия, fmt.Sprintf("string::contains(string::lowercase(name), %s)", кавычка(v)))
			if len(условия) >= 6 {
				break
			}
		}
		if len(условия) >= 6 {
			break
		}
	}
	return г.выполнить(ctx, шаг{"методы", fmt.Sprintf(
		"SELECT name, kind, builtin, calls, declared FROM cfg_method "+
			"WHERE %s ORDER BY calls DESC, name LIMIT %d",
		strings.Join(условия, " OR "), limit)}), nil
}

// cfgMethodCard отдаёт объявления метода и модули, из которых его вызывают.
func (г *Граф) cfgMethodCard(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	name, err := mcp.Args(args).String("name", "")
	if err != nil || name == "" {
		return mcp.ErrorResult("name обязателен: имя процедуры или функции"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 30, 1, 500)
	куда := запись("cfg_method", name)

	return г.выполнить(ctx,
		шаг{"метод", fmt.Sprintf(
			"SELECT name, kind, builtin, calls, declared FROM cfg_method WHERE name = %s",
			кавычка(name))},
		шаг{"где объявлен (kind — Процедура или Функция)", fmt.Sprintf(
			"SELECT module, kind, line FROM cfg_declaration WHERE method = %s "+
				"ORDER BY module, line LIMIT %d", куда, limit)},
		шаг{"из каких модулей вызывается", fmt.Sprintf(
			"SELECT module, count() AS call_sites FROM cfg_call WHERE in = %s "+
				"GROUP BY module ORDER BY call_sites DESC LIMIT %d", куда, limit)},
	), nil
}

// cfgMethodNeighbors отдаёт вызывающих и вызываемых с опциональным фильтром по объекту/модулю.
func (г *Граф) cfgMethodNeighbors(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	name, err := mcp.Args(args).String("name", "")
	if err != nil || name == "" {
		return mcp.ErrorResult("name обязателен: имя метода"), nil
	}
	объект, _ := mcp.Args(args).String("object", "")
	объект = нормализоватьКлюч(объект)
	модуль, _ := mcp.Args(args).String("module", "")
	limit, _ := mcp.Args(args).Int("limit", 30, 1, 500)
	куда := запись("cfg_method", name)

	фильтрМодуля := ""
	switch {
	case модуль != "":
		фильтрМодуля = " AND module = " + запись("cfg_module", модуль)
	case объект != "":
		var пути []struct {
			Path string `json:"path"`
		}
		if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
			"SELECT path FROM cfg_module WHERE owner = %s", запись("cfg_object", объект)), &пути); err != nil {
			return mcp.ErrorResult("поиск модулей объекта %s: %v", объект, err), nil
		}
		if len(пути) == 0 {
			return mcp.TextResult(fmt.Sprintf("у объекта %s нет модулей", объект)), nil
		}
		условия := make([]string, 0, len(пути))
		for _, п := range пути {
			условия = append(условия, "module = "+запись("cfg_module", п.Path))
		}
		фильтрМодуля = " AND (" + strings.Join(условия, " OR ") + ")"
	}

	return г.выполнить(ctx,
		шаг{"метод вызывает (исходящие рёбра)", fmt.Sprintf(
			"SELECT out.name AS peer, count() AS edges FROM cfg_call "+
				"WHERE in = %s%s GROUP BY peer ORDER BY edges DESC LIMIT %d", куда, фильтрМодуля, limit)},
		шаг{"метод вызывается (входящие рёбра)", fmt.Sprintf(
			"SELECT in.name AS peer, count() AS edges FROM cfg_call "+
				"WHERE out = %s%s GROUP BY peer ORDER BY edges DESC LIMIT %d", куда, фильтрМодуля, limit)},
	), nil
}

// cfgMethodUsage отвечает на вопрос «где это объявлено и где вызывается».
//
// Два разных вопроса, и в базе они лежат в разных таблицах: объявления — в
// cfg_declaration, вызовы — в cfg_call. Соединять их в одну выборку нельзя:
// разные таблицы, а соединения SurrealQL в 3.3.0 не различают поля, и колонка
// приходит пустой.
//
// Места вызова сворачиваются по тройке «объект, модуль, строка», а не по имени
// метода: иначе агрегат теряет номера строк, а по ним находят вызов глазами.
func (г *Граф) cfgMethodUsage(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	сырое, err := mcp.Args(args).String("name", "")
	if err != nil || сырое == "" {
		return mcp.ErrorResult("name обязателен: имя метода, можно с квалификатором"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 100, 1, 2000)

	// Квалификатор отбрасывается: МаркетплейсыАПИ.СформироватьЗадания… и
	// СформироватьЗадания… — один и тот же метод в базе, он лежит под коротким
	// именем. Отбор по квалификатору при этом уже сделан загрузкой и даёт связь
	// на уровне объектов.
	имя := сырое
	if i := strings.LastIndex(имя, "."); i > 0 {
		имя = имя[i+1:]
	}
	куда := запись("cfg_method", имя)

	return г.выполнить(ctx,
		шаг{"объявлено — объект, модуль, строка", fmt.Sprintf(
			"SELECT module.owner.key AS object, module.path AS path, line, kind "+
				"FROM cfg_declaration WHERE method = %s ORDER BY path, line", куда)},
		шаг{"вызывается — объект, модуль, строка, сколько раз", fmt.Sprintf(
			"SELECT module.owner.key AS object, module.path AS path, line, count() AS n "+
				"FROM cfg_call WHERE out = %s AND module.owner != NONE "+
				"GROUP BY object, path, line ORDER BY n DESC, path, line LIMIT %d",
			куда, limit)},
		шаг{"итого по объектам — кто вызывает", fmt.Sprintf(
			"SELECT module.owner.key AS object, count() AS places "+
				"FROM cfg_call WHERE out = %s AND module.owner != NONE "+
				"GROUP BY object ORDER BY places DESC LIMIT %d", куда, limit)},
		шаг{"привязано к событиям и командам форм (cfg_form_event)", fmt.Sprintf(
			"SELECT object.key AS object, form, kind, element, event, module "+
				"FROM cfg_form_event WHERE handler = %s ORDER BY object, form, element LIMIT %d",
			кавычка(имя), limit)},
		шаг{"это метод платформы или код конфигурации", fmt.Sprintf(
			"SELECT name, builtin, calls, declared FROM cfg_method WHERE name = %s",
			кавычка(имя))},
	), nil
}

// cfgMethodSearch ищет методы по полнотексту тела.
func (г *Граф) cfgMethodSearch(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, err := mcp.Args(args).String("q", "")
	if err != nil || q == "" {
		return mcp.ErrorResult("q обязателен: слово для поиска в коде методов"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 20, 1, 100)

	условие := fmt.Sprintf(
		"SELECT name, body FROM cfg_method WHERE body @@ %s LIMIT %d", кавычка(q), limit)

	ответы, err := г.к.ВыполнитьКонтекст(ctx, условие)
	if err != nil {
		// Fallback: если полнотекстовый поиск не работает, используем CONTAINS
		условие = fmt.Sprintf(
			"SELECT name, body FROM cfg_method WHERE string::contains(string::lowercase(body), %s) LIMIT %d",
			кавычка(strings.ToLower(q)), limit)
		ответы, err = г.к.ВыполнитьКонтекст(ctx, условие)
		if err != nil {
			return mcp.ErrorResult("запрос не выполнен: %v", err), nil
		}
	}

	var методы []struct {
		Name string `json:"name"`
		Body string `json:"body"`
	}
	if len(ответы) > 0 {
		_ = json.Unmarshal(ответы[0].Result, &методы)
	}
	if len(методы) == 0 {
		return mcp.TextResult(fmt.Sprintf("Методов, содержащих %q, не найдено.", q)), nil
	}

	// Подтягиваем места объявлений (объект, модуль, строка) для найденных методов.
	местаПоИмени := map[string][]string{}
	фильтры := make([]string, 0, len(методы))
	for _, м := range методы {
		фильтры = append(фильтры, "method = "+запись("cfg_method", м.Name))
	}
	var объявления []struct {
		Method string `json:"name"`
		Object string `json:"object"`
		Path   string `json:"path"`
		Line   int    `json:"line"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT method.name AS name, module.owner.key AS object, module.path AS path, line "+
			"FROM cfg_declaration WHERE %s ORDER BY path, line", strings.Join(фильтры, " OR ")),
		&объявления); err == nil {
		for _, о := range объявления {
			метка := fmt.Sprintf("%s:%d", о.Path, о.Line)
			if о.Object != "" {
				метка = о.Object + " (" + метка + ")"
			}
			местаПоИмени[о.Method] = append(местаПоИмени[о.Method], метка)
		}
	}

	var куски []string
	for _, м := range методы {
		фрагмент := обрезатьРуны(м.Body, 300)
		заголовок := "### " + м.Name
		if где := местаПоИмени[м.Name]; len(где) > 0 {
			if len(где) > 5 {
				где = append(где[:5], fmt.Sprintf("...и ещё %d", len(где)-5))
			}
			заголовок += "\nОбъявлен: " + strings.Join(где, "; ")
		}
		куски = append(куски, заголовок+"\n"+фрагмент)
	}
	return mcp.TextResult(strings.Join(куски, "\n\n")), nil
}

// обрезатьРуны безопасно обрезает строку по числу символов, не разрывая UTF-8.
//
// Раньше здесь строился []rune всей строки: на длинном теле это лишняя копия,
// хотя нужны только первые max символов.
func обрезатьРуны(s string, max int) string {
	if max < 0 {
		max = 0
	}
	номер := 0
	for байт := range s {
		if номер == max {
			return s[:байт] + "..."
		}
		номер++
	}
	return s
}

// cfgMethodSource достаёт текст метода.
//
// Если задан каталог выгрузки (-cfg), сначала читает реальный исходник с диска
// по объявлениям из cfg_declaration (с комментариями, строковыми литералами,
// путями модулей и номерами строк), с опциональным фильтром object / module.
// Поле cfg_method.body используется как запасной вариант без -cfg (или если
// файл не найден на диске).
func (г *Граф) cfgMethodSource(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	name, err := mcp.Args(args).String("name", "")
	if err != nil || name == "" {
		return mcp.ErrorResult("name обязателен: имя метода"), nil
	}
	объект, _ := mcp.Args(args).String("object", "")
	объект = нормализоватьКлюч(объект)
	модуль, _ := mcp.Args(args).String("module", "")
	around, _ := mcp.Args(args).Int("around", 40, 0, 400)
	куда := запись("cfg_method", name)

	// Если переданы object/module или задан каталог выгрузки — читаем с диска.
	if г.корень != "" || объект != "" || модуль != "" {
		где := []string{"method = " + куда}
		if модуль != "" {
			где = append(где, "module = "+запись("cfg_module", модуль))
		} else if объект != "" {
			где = append(где, "module.owner = "+запись("cfg_object", объект))
		}
		var места []struct {
			Module string `json:"path"`
			Object string `json:"object"`
			Line   int    `json:"line"`
		}
		if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
			"SELECT module.path AS path, module.owner.key AS object, line "+
				"FROM cfg_declaration WHERE %s ORDER BY path, line", strings.Join(где, " AND ")),
			&места); err != nil {
			return mcp.ErrorResult("запрос не выполнен: %v", err), nil
		}
		if len(места) == 0 {
			if объект != "" || модуль != "" {
				return mcp.TextResult(fmt.Sprintf(
					"Метод %s не объявлен в указанном объекте/модуле.", name)), nil
			}
			return mcp.TextResult(fmt.Sprintf(
				"Метод %s не объявлен ни в одном модуле конфигурации — "+
					"похоже, это метод платформы, тела у него нет.", name)), nil
		}

		if г.корень != "" {
			var куски []string
			for _, м := range места {
				исх, err := cfgdump.ПрочитатьИсходникМодуля(filepath.Join(г.корень, filepath.FromSlash(м.Module)))
				if err != nil || исх == "" {
					if err != nil {
						куски = append(куски, fmt.Sprintf("%s:%d — файл не прочитан: %v", м.Module, м.Line, err))
					} else {
						куски = append(куски, fmt.Sprintf("%s:%d — исходный код модуля пуст", м.Module, м.Line))
					}
					continue
				}
				куски = append(куски, вырезатьМетод(исх, м.Line, around, м.Module))
			}
			return mcp.TextResult(strings.Join(куски, "\n\n---\n\n")), nil
		}
	}

	// Запасной путь: очищенное тело из базы (когда -cfg не задан).
	var строки []struct {
		Body     string `json:"body"`
		Declared int    `json:"declared"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT body, declared FROM cfg_method WHERE id = %s", куда), &строки); err == nil &&
		len(строки) > 0 && строки[0].Body != "" {
		предупр := ""
		if строки[0].Declared > 1 {
			предупр = fmt.Sprintf("\n> ВНИМАНИЕ: метод объявлен в %d модулях; в базе хранится очищенное тело только первого из них (задайте -cfg для чтения с диска).\n",
				строки[0].Declared)
		}
		return mcp.TextResult(fmt.Sprintf("### %s%s\n\n%s", name, предупр, строки[0].Body)), nil
	}

	return mcp.ErrorResult(
		"Тело метода %s недоступно: сервер запущен без -cfg, а в базе поле body пустое.", name), nil
}

// путьМодуля снимает обёртку записи с идентификатора модуля:
// cfg_module:`Catalogs/Номенклатура/Ext/ObjectModule.bsl` → путь.
func путьМодуля(ид string) string {
	ст := strings.TrimPrefix(ид, "cfg_module:")
	return strings.Trim(ст, "`")
}

// вырезатьМетод выделяет тело метода от строки объявления до КонецПроцедуры /
// КонецФункции (захватывая до 2 строк перед объявлением для директив/комментариев).
// При around > 0 ограничивает длину вывода (минимум 120 строк), чтобы крупные
// обработчики не переполняли контекст; при around == 0 отдаёт метод целиком.
func вырезатьМетод(src string, строка, around int, модуль string) string {
	норм := strings.ReplaceAll(src, "\r\n", "\n")
	строки := strings.Split(норм, "\n")
	if строка < 1 || строка > len(строки) {
		return fmt.Sprintf("%s: строка %d за пределами модуля (%d строк)",
			модуль, строка, len(строки))
	}

	начало := строка - 1 - 2
	if начало < 0 {
		начало = 0
	}
	конец := len(строки)
	нашёлКонец := false
	for i := строка; i < len(строки); i++ {
		тримм := strings.ToLower(strings.TrimSpace(строки[i]))
		if тримм == "конецпроцедуры" || тримм == "конецфункции" ||
			strings.HasPrefix(тримм, "конецпроцедуры ") ||
			strings.HasPrefix(тримм, "конецфункции ") ||
			strings.HasPrefix(тримм, "конецпроцедуры;") ||
			strings.HasPrefix(тримм, "конецфункции;") ||
			strings.HasPrefix(тримм, "конецпроцедуры/") ||
			strings.HasPrefix(тримм, "конецфункции/") {
			конец = i + 1
			нашёлКонец = true
			break
		}
	}
	if !нашёлКонец {
		return вырезать(норм, строка, around, модуль)
	}
	обрезан := false
	if around > 0 {
		лимит := around * 3
		if лимит < 120 {
			лимит = 120
		}
		if конец-начало > лимит {
			конец = начало + лимит
			обрезан = true
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (строки %d–%d)\n", модуль, начало+1, конец)
	for i := начало; i < конец; i++ {
		маркер := "   "
		if i == строка-1 {
			маркер = " → "
		}
		fmt.Fprintf(&b, "%s%5d  %s\n", маркер, i+1, строки[i])
	}
	if обрезан {
		fmt.Fprintf(&b, "... (обрезано по лимиту; передайте around=0 для полного тела)\n")
	}
	return b.String()
}

// вырезать достаёт фрагмент вокруг строки объявления.
func вырезать(src string, строка, вокруг int, модуль string) string {
	строки := strings.Split(src, "\n")
	if строка < 1 || строка > len(строки) {
		return fmt.Sprintf("%s: строка %d за пределами модуля (%d строк)",
			модуль, строка, len(строки))
	}
	начало := строка - 1 - вокруг
	if начало < 0 {
		начало = 0
	}
	конец := строка + вокруг
	if конец > len(строки) {
		конец = len(строки)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (строки %d–%d)\n", модуль, начало+1, конец)
	for i := начало; i < конец; i++ {
		маркер := "   "
		if i == строка-1 {
			маркер = " → "
		}
		fmt.Fprintf(&b, "%s%5d  %s\n", маркер, i+1, строки[i])
	}
	return b.String()
}

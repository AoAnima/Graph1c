package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"graph1c/internal/cfgdump"
	"graph1c/internal/mcp"
	"graph1c/internal/textproc"
)

// каноническийВид сообщает, что первая часть квалифицированного имени —
// известный вид объекта метаданных.
func каноническийВид(s string) (string, bool) {
	в := нормализоватьВид(s)
	switch в {
	case "Документ", "Справочник", "Отчёт", "Обработка", "Перечисление",
		"РегистрСведений", "РегистрНакопления", "РегистрРасчёта", "РегистрБухгалтерии",
		"ОбщийМодуль", "Подсистема", "Роль", "Константа", "ПланВидовХарактеристик",
		"ПланСчетов", "ПланОбмена", "БизнесПроцесс", "Задача", "ЖурналДокументов",
		"РегламентноеЗадание", "ПодпискаНаСобытие", "ОбщийРеквизит",
		"ОпределяемыйТип", "ФункциональнаяОпция":
		return в, true
	}
	return "", false
}

// разобратьИмяМетода отделяет имя метода от квалификатора вида
// «Документ.ЗаказНаРаскрой.ОбработкаЗаполнения» или
// «Документ.ЗаказНаРаскрой.ObjectModule.ОбработкаЗаполнения».
// Явные object/module имеют приоритет; префикс не отбрасывается, а становится
// фильтром по объекту или модулю.
func разобратьИмяМетода(сырое, объект, модуль string) (имя, объект2, модуль2 string) {
	имя = strings.TrimSpace(сырое)
	объект2 = нормализоватьКлюч(strings.TrimSpace(объект))
	модуль2 = strings.ReplaceAll(strings.TrimSpace(модуль), "\\", "/")
	части := strings.Split(имя, ".")
	if len(части) < 2 {
		return имя, объект2, модуль2
	}
	метод := strings.TrimSpace(части[len(части)-1])
	if метод == "" {
		return имя, объект2, модуль2
	}
	префикс := части[:len(части)-1]
	if len(префикс) >= 2 {
		if вид, ок := каноническийВид(префикс[0]); ок {
			if объект2 == "" && strings.TrimSpace(префикс[1]) != "" {
				объект2 = вид + "." + strings.TrimSpace(префикс[1])
			}
			if len(префикс) > 2 && модуль2 == "" {
				модуль2 = strings.Join(префикс[2:], ".")
			}
			return метод, объект2, модуль2
		}
	}
	if модуль2 == "" && объект2 == "" {
		if len(префикс) == 1 {
			// «ИмяМодуля.Метод» или «ИмяОбъекта.Метод» без вида — ищем по модулю.
			модуль2 = strings.TrimSpace(префикс[0])
		} else if len(префикс) > 1 {
			модуль2 = strings.TrimSpace(префикс[len(префикс)-1])
		}
	}
	return метод, объект2, модуль2
}

// фильтрМодулей возвращает пути модулей, подходящих под object/module.
// nil без ошибки означает, что фильтр не задан.
func (г *Граф) фильтрМодулей(ctx context.Context, объект, модуль string) ([]string, error) {
	объект = нормализоватьКлюч(strings.TrimSpace(объект))
	модуль = strings.ReplaceAll(strings.TrimSpace(модуль), "\\", "/")
	if объект == "" && модуль == "" {
		return nil, nil
	}
	var условия []string
	if объект != "" {
		условия = append(условия, "owner = "+запись("cfg_object", объект))
	}
	if модуль != "" {
		условия = append(условия, fmt.Sprintf(
			"string::contains(string::lowercase(path), %s)", кавычка(strings.ToLower(модуль))))
	}
	var строки []struct {
		Path string `json:"path"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT path FROM cfg_module WHERE %s ORDER BY path",
		strings.Join(условия, " AND ")), &строки); err != nil {
		return nil, fmt.Errorf("поиск модулей по фильтру: %w", err)
	}
	пути := make([]string, 0, len(строки))
	for _, с := range строки {
		if с.Path != "" {
			пути = append(пути, с.Path)
		}
	}
	return пути, nil
}

func условиеМодулейПути(пути []string) string {
	if len(пути) == 0 {
		return ""
	}
	части := make([]string, 0, len(пути))
	for _, п := range пути {
		части = append(части, "module = "+запись("cfg_module", п))
	}
	return "(" + strings.Join(части, " OR ") + ")"
}

// условияПоискаИмени собирает условия по подстроке имени и словоформам.
func условияПоискаИмени(q string) []string {
	условия := []string{fmt.Sprintf(
		"string::contains(string::lowercase(name), %s)", кавычка(strings.ToLower(q)))}
	for _, w := range strings.Fields(q) {
		for _, v := range textproc.ВариантыСлова(w) {
			if len([]rune(v)) < 4 || strings.EqualFold(v, q) {
				continue
			}
			условия = append(условия, fmt.Sprintf(
				"string::contains(string::lowercase(name), %s)", кавычка(strings.ToLower(v))))
			if len(условия) >= 6 {
				return условия
			}
		}
	}
	return условия
}

// именаМетодовВМодулях возвращает множество имён методов, объявленных в модулях.
func (г *Граф) именаМетодовВМодулях(ctx context.Context, пути []string) (map[string]bool, error) {
	итог := map[string]bool{}
	условие := условиеМодулейПути(пути)
	if условие == "" {
		return итог, nil
	}
	var строки []struct {
		Name string `json:"name"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT method.name AS name FROM cfg_declaration WHERE %s", условие), &строки); err != nil {
		return nil, fmt.Errorf("объявления в выбранных модулях: %w", err)
	}
	for _, с := range строки {
		if с.Name != "" {
			итог[с.Name] = true
		}
	}
	return итог, nil
}

// cfgMethodFind ищет метод по подстроке имени (без учёта регистра).
// object/module ограничивают поиск модулями владельца; квалифицированное имя
// вида Документ.ЗаказНаРаскрой.ОбработкаЗаполнения тоже задаёт фильтр.
func (г *Граф) cfgMethodFind(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, err := mcp.Args(args).String("q", "")
	if err != nil || q == "" {
		return mcp.ErrorResult("q обязателен: подстрока имени метода"), nil
	}
	q = strings.TrimSpace(q)
	объект, _ := mcp.Args(args).String("object", "")
	модуль, _ := mcp.Args(args).String("module", "")
	limit, _ := mcp.Args(args).Int("limit", 20, 1, 200)
	if strings.Contains(q, ".") {
		q2, о2, м2 := разобратьИмяМетода(q, объект, модуль)
		if q2 != "" {
			q, объект, модуль = q2, о2, м2
		}
	}
	пути, err := г.фильтрМодулей(ctx, объект, модуль)
	if err != nil {
		return mcp.ErrorResult("поиск методов: %v", err), nil
	}
	if (strings.TrimSpace(объект) != "" || strings.TrimSpace(модуль) != "") && len(пути) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"модули по фильтру object=%q module=%q не найдены", объект, модуль)), nil
	}
	условия := условияПоискаИмени(q)
	лимитЗапроса := limit
	if len(пути) > 0 {
		лимитЗапроса = 1000
	}
	запрос := fmt.Sprintf(
		"SELECT name, kind, builtin, calls, declared FROM cfg_method "+
			"WHERE %s ORDER BY calls DESC, name LIMIT %d",
		strings.Join(условия, " OR "), лимитЗапроса)
	if len(пути) == 0 {
		return г.выполнить(ctx, шаг{"методы", запрос}), nil
	}
	разрешены, err := г.именаМетодовВМодулях(ctx, пути)
	if err != nil {
		return mcp.ErrorResult("поиск методов: %v", err), nil
	}
	var найдено []struct {
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Builtin  bool   `json:"builtin"`
		Calls    int    `json:"calls"`
		Declared int    `json:"declared"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, запрос, &найдено); err != nil {
		return mcp.ErrorResult("поиск методов: %v", err), nil
	}
	итог := make([]any, 0, limit)
	for _, м := range найдено {
		if !разрешены[м.Name] {
			continue
		}
		итог = append(итог, м)
		if len(итог) >= limit {
			break
		}
	}
	if len(итог) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"методы по %q в модулях object=%q module=%q не найдены", q, объект, модуль)), nil
	}
	b, _ := json.MarshalIndent(итог, "", "  ")
	return mcp.TextResult(fmt.Sprintf("### методы (%d)\n%s", len(итог), b)), nil
}

// cfgMethodCard отдаёт объявления метода и модули, из которых его вызывают.
//
// Если объявлений несколько и владелец не указан, сначала возвращается
// компактная сводка с владельцами и подсказкой object/module: полный список —
// только по явному запросу (full=true или object/module).
func (г *Граф) cfgMethodCard(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	сырое, err := mcp.Args(args).String("name", "")
	if err != nil || сырое == "" {
		return mcp.ErrorResult("name обязателен: имя процедуры или функции"), nil
	}
	объект, _ := mcp.Args(args).String("object", "")
	модуль, _ := mcp.Args(args).String("module", "")
	name, объект, модуль := разобратьИмяМетода(сырое, объект, модуль)
	полный := mcp.Args(args).Bool("full", false)
	limit, _ := mcp.Args(args).Int("limit", 30, 1, 500)
	_, лимитЗадан := args["limit"]
	if полный && !лимитЗадан {
		limit = 500
	}
	фильтрЗадан := объект != "" || модуль != ""
	пути, err := г.фильтрМодулей(ctx, объект, модуль)
	if err != nil {
		return mcp.ErrorResult("карточка метода: %v", err), nil
	}
	if фильтрЗадан && len(пути) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"модули по фильтру object=%q module=%q не найдены", объект, модуль)), nil
	}
	условиеМодулей := условиеМодулейПути(пути)
	допМодуль := ""
	if условиеМодулей != "" {
		допМодуль = " AND " + условиеМодулей
	}
	куда := запись("cfg_method", name)

	var методы []struct {
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Builtin  bool   `json:"builtin"`
		Calls    int    `json:"calls"`
		Declared int    `json:"declared"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT name, kind, builtin, calls, declared FROM cfg_method WHERE name = %s",
		кавычка(name)), &методы); err != nil {
		return mcp.ErrorResult("карточка метода: %v", err), nil
	}

	var объявления []struct {
		Object string `json:"object"`
		Path   string `json:"path"`
		Line   int    `json:"line"`
		Kind   string `json:"kind"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT module.owner.key AS object, module.path AS path, line, kind "+
			"FROM cfg_declaration WHERE method = %s%s ORDER BY path, line LIMIT %d",
		куда, допМодуль, limit+1), &объявления); err != nil {
		return mcp.ErrorResult("карточка метода: %v", err), nil
	}
	большеОбъявлений := len(объявления) > limit
	if большеОбъявлений {
		объявления = объявления[:limit]
	}

	var владельцы []struct {
		Object string `json:"object"`
		N      int    `json:"n"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT module.owner.key AS object, count() AS n FROM cfg_declaration "+
			"WHERE method = %s%s GROUP BY object ORDER BY n DESC, object LIMIT 50",
		куда, допМодуль), &владельцы); err != nil {
		return mcp.ErrorResult("карточка метода: %v", err), nil
	}

	if len(методы) == 0 && len(объявления) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"метод %s не найден ни в cfg_method, ни в объявлениях (возможно, метод платформы)", name)), nil
	}

	объявлено := 0
	вид := ""
	вызовов := 0
	builtin := false
	if len(методы) > 0 {
		объявлено = методы[0].Declared
		вид = методы[0].Kind
		вызовов = методы[0].Calls
		builtin = методы[0].Builtin
	}
	if фильтрЗадан {
		// declared/calls в узле метода — глобальные счётчики по всей
		// конфигурации; при фильтре считаем только в выбранных модулях.
		var итогОбъявлений []struct {
			N int `json:"n"`
		}
		if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
			"SELECT count() AS n FROM cfg_declaration WHERE method = %s%s GROUP ALL",
			куда, допМодуль), &итогОбъявлений); err == nil {
			объявлено = 0
			if len(итогОбъявлений) > 0 {
				объявлено = итогОбъявлений[0].N
			}
		}
		var итогВызовов []struct {
			N int `json:"n"`
		}
		if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
			"SELECT count() AS n FROM cfg_call WHERE out = %s%s AND module.owner != NONE GROUP ALL",
			куда, допМодуль), &итогВызовов); err == nil {
			вызовов = 0
			if len(итогВызовов) > 0 {
				вызовов = итогВызовов[0].N
			}
		}
	}
	if объявлено == 0 {
		объявлено = len(объявления)
	}

	сводка := фильтрЗадан || полный || лимитЗадан || объявлено <= 1

	var b strings.Builder
	заголовок := fmt.Sprintf("## Метод `%s`\n", name)
	мета := []string{}
	if вид != "" {
		мета = append(мета, "вид: "+вид)
	}
	if builtin {
		мета = append(мета, "метод платформы")
	}
	мета = append(мета, fmt.Sprintf("вызовов: %d", вызовов))
	мета = append(мета, fmt.Sprintf("объявлений: %d", объявлено))
	мета = append(мета, fmt.Sprintf("объектов-владельцев: %d", len(владельцы)))
	b.WriteString(заголовок + strings.Join(мета, " | ") + "\n")

	if фильтрЗадан {
		b.WriteString(fmt.Sprintf("\nФильтр: `%s`\n", strings.TrimSpace(strings.Join([]string{объект, модуль}, " "))))
	}

	if !сводка {
		// Компактная сводка по владельцам: полные объявления — по запросу.
		показатьВладельцев := len(владельцы)
		if показатьВладельцев > 10 {
			показатьВладельцев = 10
		}
		fmt.Fprintf(&b, "\n### Владельцы (показано %d из %d)\n", показатьВладельцев, len(владельцы))
		for i := 0; i < показатьВладельцев; i++ {
			в := владельцы[i]
			fmt.Fprintf(&b, "- `%s` — %d\n", в.Object, в.N)
		}
		if len(владельцы) > показатьВладельцев {
			fmt.Fprintf(&b, "- … ещё %d объектов\n", len(владельцы)-показатьВладельцев)
		}
		примеров := len(объявления)
		if примеров > 5 {
			примеров = 5
		}
		if примеров > 0 {
			fmt.Fprintf(&b, "\n### Примеры объявлений (%d)\n", примеров)
			for i := 0; i < примеров; i++ {
				о := объявления[i]
				fmt.Fprintf(&b, "- `%s` — `%s`:%d (%s)\n", о.Object, о.Path, о.Line, о.Kind)
			}
		}
		fmt.Fprintf(&b, "\n> total=%d, shown=%d, truncated=true — уточните `object=...` или `module=...`; полный список — `full=true`.\n",
			объявлено, примеров)
	} else {
		fmt.Fprintf(&b, "\n### Где объявлен (показано %d из %d)\n", len(объявления), объявлено)
		if len(объявления) == 0 {
			b.WriteString("- объявления не найдены (метод платформы или нет модулей под фильтром)\n")
		}
		for _, о := range объявления {
			fmt.Fprintf(&b, "- `%s` — `%s`:%d (%s)\n", о.Object, о.Path, о.Line, о.Kind)
		}
		if большеОбъявлений || len(объявления) < объявлено {
			подсказка := "увеличьте `limit` или уточните `object`/`module`"
			if фильтрЗадан {
				подсказка = "увеличьте `limit` или `full=true`"
			}
			fmt.Fprintf(&b, "> total=%d, shown=%d, truncated=true — %s.\n",
				объявлено, len(объявления), подсказка)
		}
	}

	// Из каких модулей вызывается метод: компактно, владелец и число мест.
	var вызовы []struct {
		Object string `json:"object"`
		Path   string `json:"path"`
		N      int    `json:"n"`
	}
	лимитВызовов := 10
	if сводка {
		лимитВызовов = limit
		if лимитВызовов > 50 {
			лимитВызовов = 50
		}
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT module.owner.key AS object, module.path AS path, count() AS n "+
			"FROM cfg_call WHERE out = %s%s AND module.owner != NONE "+
			"GROUP BY object, path ORDER BY n DESC LIMIT %d",
		куда, допМодуль, лимитВызовов), &вызовы); err == nil && len(вызовы) > 0 {
		fmt.Fprintf(&b, "\n### Вызывается из модулей (показано %d)\n", len(вызовы))
		for _, в := range вызовы {
			fmt.Fprintf(&b, "- `%s` — `%s`: %d\n", в.Object, в.Path, в.N)
		}
		if len(вызовы) >= лимитВызовов {
			fmt.Fprintf(&b, "> shown=%d (limit=%d), возможно truncated=true — `cfg_method_usage name=%s`.\n", len(вызовы), лимитВызовов, name)
		}
	}
	return mcp.TextResult(strings.TrimSpace(b.String())), nil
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
// разные таблицы, а соединения SurrealQL не различают поля, и колонка приходит
// пустой.
//
// Места вызова сворачиваются по «объект, модуль, строка, вызывающий метод»,
// чтобы в ответе был caller, а не только безымянная строка модуля.
func (г *Граф) cfgMethodUsage(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	сырое, err := mcp.Args(args).String("name", "")
	if err != nil || сырое == "" {
		return mcp.ErrorResult("name обязателен: имя метода, можно с квалификатором"), nil
	}
	объект, _ := mcp.Args(args).String("object", "")
	модуль, _ := mcp.Args(args).String("module", "")
	имя, объект, модуль := разобратьИмяМетода(сырое, объект, модуль)
	полный := mcp.Args(args).Bool("full", false)
	limit, _ := mcp.Args(args).Int("limit", 100, 1, 2000)
	if _, задан := args["limit"]; !задан && полный {
		limit = 2000
	}
	_, лимитЗадан := args["limit"]
	фильтрЗадан := объект != "" || модуль != ""
	пути, err := г.фильтрМодулей(ctx, объект, модуль)
	if err != nil {
		return mcp.ErrorResult("использование метода: %v", err), nil
	}
	if фильтрЗадан && len(пути) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"модули по фильтру object=%q module=%q не найдены", объект, модуль)), nil
	}
	условиеМодулей := условиеМодулейПути(пути)
	допМодуль := ""
	if условиеМодулей != "" {
		допМодуль = " AND " + условиеМодулей
	}
	куда := запись("cfg_method", имя)

	var методы []struct {
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Builtin  bool   `json:"builtin"`
		Calls    int    `json:"calls"`
		Declared int    `json:"declared"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT name, kind, builtin, calls, declared FROM cfg_method WHERE name = %s",
		кавычка(имя)), &методы); err != nil {
		return mcp.ErrorResult("использование метода: %v", err), nil
	}

	var объявления []struct {
		Object string `json:"object"`
		Path   string `json:"path"`
		Line   int    `json:"line"`
		Kind   string `json:"kind"`
	}
	лимитОбъявлений := 200
	if полный || лимитЗадан {
		лимитОбъявлений = limit
		if лимитОбъявлений < 30 {
			лимитОбъявлений = 30
		}
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT module.owner.key AS object, module.path AS path, line, kind "+
			"FROM cfg_declaration WHERE method = %s%s ORDER BY path, line LIMIT %d",
		куда, допМодуль, лимитОбъявлений+1), &объявления); err != nil {
		return mcp.ErrorResult("использование метода: %v", err), nil
	}
	большеОбъявлений := len(объявления) > лимитОбъявлений
	if большеОбъявлений {
		объявления = объявления[:лимитОбъявлений]
	}

	var владельцы []struct {
		Object string `json:"object"`
		N      int    `json:"n"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT module.owner.key AS object, count() AS n FROM cfg_declaration "+
			"WHERE method = %s%s GROUP BY object ORDER BY n DESC, object LIMIT 50",
		куда, допМодуль), &владельцы); err != nil {
		return mcp.ErrorResult("использование метода: %v", err), nil
	}

	объявлено := 0
	вид := ""
	вызовов := 0
	builtin := false
	if len(методы) > 0 {
		объявлено = методы[0].Declared
		вид = методы[0].Kind
		вызовов = методы[0].Calls
		builtin = методы[0].Builtin
	}
	if фильтрЗадан {
		// При фильтре и объявления, и места вызова считаем в выбранных
		// модулях: глобальные declared/calls узла метода к ним не относятся.
		var итогОбъявлений []struct {
			N int `json:"n"`
		}
		if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
			"SELECT count() AS n FROM cfg_declaration WHERE method = %s%s GROUP ALL",
			куда, допМодуль), &итогОбъявлений); err == nil {
			объявлено = 0
			if len(итогОбъявлений) > 0 {
				объявлено = итогОбъявлений[0].N
			}
		}
		var итогВызовов []struct {
			N int `json:"n"`
		}
		if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
			"SELECT count() AS n FROM cfg_call WHERE out = %s%s AND module.owner != NONE GROUP ALL",
			куда, допМодуль), &итогВызовов); err == nil {
			вызовов = 0
			if len(итогВызовов) > 0 {
				вызовов = итогВызовов[0].N
			}
		}
	}
	if объявлено == 0 {
		объявлено = len(объявления)
	}
	показыватьПолностью := фильтрЗадан || полный || лимитЗадан || объявлено <= 1

	var b strings.Builder
	мета := []string{}
	if вид != "" {
		мета = append(мета, "вид: "+вид)
	}
	if builtin {
		мета = append(мета, "метод платформы")
	}
	мета = append(мета, fmt.Sprintf("вызовов: %d", вызовов))
	мета = append(мета, fmt.Sprintf("объявлений: %d", объявлено))
	мета = append(мета, fmt.Sprintf("объектов-владельцев: %d", len(владельцы)))
	fmt.Fprintf(&b, "## Использование `%s`\n%s\n", имя, strings.Join(мета, " | "))
	if фильтрЗадан {
		fmt.Fprintf(&b, "Фильтр: `%s`\n", strings.TrimSpace(strings.Join([]string{объект, модуль}, " ")))
	}

	if !показыватьПолностью {
		показатьВладельцев := len(владельцы)
		if показатьВладельцев > 10 {
			показатьВладельцев = 10
		}
		fmt.Fprintf(&b, "\n### Владельцы (показано %d из %d)\n", показатьВладельцев, len(владельцы))
		for i := 0; i < показатьВладельцев; i++ {
			fmt.Fprintf(&b, "- `%s` — %d\n", владельцы[i].Object, владельцы[i].N)
		}
		if len(владельцы) > показатьВладельцев {
			fmt.Fprintf(&b, "- … ещё %d объектов\n", len(владельцы)-показатьВладельцев)
		}
		примеров := len(объявления)
		if примеров > 5 {
			примеров = 5
		}
		if примеров > 0 {
			fmt.Fprintf(&b, "\n### Примеры объявлений (%d)\n", примеров)
			for i := 0; i < примеров; i++ {
				о := объявления[i]
				fmt.Fprintf(&b, "- `%s` — `%s`:%d (%s)\n", о.Object, о.Path, о.Line, о.Kind)
			}
		}
		fmt.Fprintf(&b, "\n> total=%d, shown=%d, truncated=true — уточните `object=...` или `module=...`; полный список — `full=true`.\n",
			объявлено, примеров)
	} else {
		fmt.Fprintf(&b, "\n### Где объявлено (показано %d из %d)\n", len(объявления), объявлено)
		if len(объявления) == 0 {
			b.WriteString("- объявления не найдены (метод платформы или нет модулей под фильтром)\n")
		}
		for _, о := range объявления {
			fmt.Fprintf(&b, "- `%s` — `%s`:%d (%s)\n", о.Object, о.Path, о.Line, о.Kind)
		}
		if большеОбъявлений || len(объявления) < объявлено {
			подсказка := "увеличьте `limit` или уточните `object`/`module`"
			if фильтрЗадан {
				подсказка = "увеличьте `limit` или `full=true`"
			}
			fmt.Fprintf(&b, "> total=%d, shown=%d, truncated=true — %s.\n",
				объявлено, len(объявления), подсказка)
		}
	}

	// Места вызова: объект, модуль, строка, вызывающий метод и число вызовов.
	var вызовы []struct {
		Object string `json:"object"`
		Path   string `json:"path"`
		Line   int    `json:"line"`
		Caller string `json:"caller"`
		N      int    `json:"n"`
	}
	лимитМест := limit
	if лимитМест > 100 && !полный {
		лимитМест = 100
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT module.owner.key AS object, module.path AS path, line, in.name AS caller, count() AS n "+
			"FROM cfg_call WHERE out = %s%s AND module.owner != NONE "+
			"GROUP BY object, path, line, caller ORDER BY n DESC, path, line LIMIT %d",
		куда, допМодуль, лимитМест+1), &вызовы); err != nil {
		return mcp.ErrorResult("использование метода: %v", err), nil
	}
	большеМест := len(вызовы) > лимитМест
	if большеМест {
		вызовы = вызовы[:лимитМест]
	}
	if len(вызовы) > 0 {
		fmt.Fprintf(&b, "\n### Где вызывается (показано %d, всего вызовов: %d)\n", len(вызовы), вызовов)
		for _, в := range вызовы {
			метка := ""
			if в.Caller != "" {
				метка = " ← `" + в.Caller + "`"
			}
			fmt.Fprintf(&b, "- `%s` — `%s`:%d%s (%d)\n", в.Object, в.Path, в.Line, метка, в.N)
		}
		if большеМест {
			fmt.Fprintf(&b, "> total=%d, shown=%d, truncated=true — `limit=%d`", вызовов, len(вызовы), лимитМест)
			if !фильтрЗадан {
				fmt.Fprintf(&b, " или уточните `object`/`module`")
			}
			b.WriteString(".\n")
		}
	}

	// Привязка к событиям и командам форм.
	var события []struct {
		Object  string `json:"object"`
		Form    string `json:"form"`
		Kind    string `json:"kind"`
		Element string `json:"element"`
		Event   string `json:"event"`
		Module  string `json:"module"`
	}
	запросСобытий := fmt.Sprintf(
		"SELECT object.key AS object, form, kind, element, event, module "+
			"FROM cfg_form_event WHERE handler = %s", кавычка(имя))
	if объект != "" {
		запросСобытий += " AND object = " + запись("cfg_object", объект)
	}
	запросСобытий += fmt.Sprintf(" ORDER BY object, form, element LIMIT %d", limit)
	if err := г.к.ЗначениеКонтекст(ctx, запросСобытий, &события); err == nil && len(события) > 0 {
		fmt.Fprintf(&b, "\n### Привязано к событиям и командам форм (%d)\n", len(события))
		for _, с := range события {
			эв := с.Event
			if эв == "" {
				эв = с.Kind
			}
			fmt.Fprintf(&b, "- `%s`: %s.%s → `%s`\n", с.Object, с.Form, с.Element, эв)
		}
	}
	return mcp.TextResult(strings.TrimSpace(b.String())), nil
}

// методПоиска — строка cfg_method для поиска по коду.
type методПоиска struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Builtin  bool   `json:"builtin"`
	Calls    int    `json:"calls"`
	Declared int    `json:"declared"`
	Body     string `json:"body"`
}

// найтиМетоды выполняет выборку методов по готовому условию с учётом фильтра
// разрешённых имён (модули объекта) и отбрасывает методы платформы.
func (г *Граф) найтиМетоды(ctx context.Context, условие string, разрешены map[string]bool, limit int) ([]методПоиска, error) {
	if разрешены != nil && len(разрешены) == 0 {
		return nil, nil
	}
	if limit < 1 {
		limit = 1
	}
	лимитЗапроса := limit
	вSQL := ""
	нуженФильтрВGo := false
	if разрешены != nil {
		if len(разрешены) <= 300 {
			имена := make([]string, 0, len(разрешены))
			for имя := range разрешены {
				имена = append(имена, кавычка(имя))
			}
			вSQL = " AND name IN [" + strings.Join(имена, ",") + "]"
		} else {
			нуженФильтрВGo = true
			лимитЗапроса = 1000
		}
	}
	запрос := fmt.Sprintf(
		"SELECT name, kind, builtin, calls, declared, body FROM cfg_method "+
			"WHERE builtin = false AND (%s)%s ORDER BY calls DESC, name LIMIT %d",
		условие, вSQL, лимитЗапроса)
	var строки []методПоиска
	if err := г.к.ЗначениеКонтекст(ctx, запрос, &строки); err != nil {
		return nil, err
	}
	if нуженФильтрВGo {
		отфильтровано := строки[:0]
		for _, м := range строки {
			if разрешены[м.Name] {
				отфильтровано = append(отфильтровано, м)
				if len(отфильтровано) >= limit {
					break
				}
			}
		}
		строки = отфильтровано
	}
	return строки, nil
}

// условияЧастей требует присутствия всех подслов идентификатора в поле.
func условияЧастей(поле string, части []string) string {
	if len(части) == 0 {
		return ""
	}
	куски := make([]string, 0, len(части))
	for _, ч := range части {
		куски = append(куски, fmt.Sprintf(
			"string::contains(string::lowercase(%s), %s)", поле, кавычка(strings.ToLower(ч))))
	}
	return "(" + strings.Join(куски, " AND ") + ")"
}

// нормализоватьИдентификатор оставляет буквы и цифры в нижнем регистре:
// «Срез Последних» → «срезпоследних».
func нормализоватьИдентификатор(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// подсловаИдентификатора разбивает запрос по CamelCase и отбрасывает
// однобуквенные хвосты. Полное слово тоже входит в список.
func подсловаИдентификатора(q string) []string {
	видел := map[string]bool{}
	var части []string
	for _, поле := range strings.Fields(textproc.SplitCamel(q)) {
		if len([]rune(поле)) < 2 || видел[поле] {
			continue
		}
		видел[поле] = true
		части = append(части, поле)
	}
	if len(части) == 0 {
		if норм := нормализоватьИдентификатор(q); норм != "" {
			части = append(части, норм)
		}
	}
	return части
}

// именаМетодовИзКомментариев ищет объявления, у которых комментарий-шапка
// содержит запрос (или все подслова идентификатора).
func (г *Граф) именаМетодовИзКомментариев(ctx context.Context, q string, части []string, пути []string) ([]string, error) {
	условия := []string{}
	низ := strings.ToLower(strings.TrimSpace(q))
	if низ != "" {
		условия = append(условия, fmt.Sprintf(
			"string::contains(string::lowercase(doc_comment), %s)", кавычка(низ)))
	}
	if len(части) > 1 {
		условия = append(условия, условияЧастей("doc_comment", части))
	}
	if len(условия) == 0 {
		return nil, nil
	}
	где := "(" + strings.Join(условия, " OR ") + ") AND doc_comment != ''"
	if len(пути) > 0 {
		где += " AND " + условиеМодулейПути(пути)
	}
	var строки []struct {
		Name string `json:"name"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT method.name AS name FROM cfg_declaration WHERE %s LIMIT 200", где), &строки); err != nil {
		return nil, err
	}
	видел := map[string]bool{}
	итог := make([]string, 0, len(строки))
	for _, с := range строки {
		if с.Name != "" && !видел[с.Name] {
			видел[с.Name] = true
			итог = append(итог, с.Name)
		}
	}
	return итог, nil
}

// строкаСодержитСовпадение проверяет строку исходника на совпадение с
// запросом или со всеми подсловами идентификатора.
func строкаСодержитСовпадение(строка, запрос string, части []string) bool {
	низ := strings.ToLower(строка)
	if запрос != "" && strings.Contains(низ, strings.ToLower(запрос)) {
		return true
	}
	if len(части) > 1 {
		for _, ч := range части {
			if !strings.Contains(низ, strings.ToLower(ч)) {
				return false
			}
		}
		return true
	}
	return false
}

// сниппетВокругСовпадения возвращает номер строки совпадения и окрестность
// ±context строк. Читает исходник модуля с диска, если он доступен; иначе
// работает с очищенным телом из базы.
func (г *Граф) сниппетВокругСовпадения(путь string, объявлениеLine, endLine int, body, запрос string, части []string, context int) (int, string) {
	if context < 0 {
		context = 0
	}
	var строки []string
	база := объявлениеLine
	if г.корень != "" && путь != "" {
		if исх, err := cfgdump.ПрочитатьИсходникМодуля(filepath.Join(г.корень, filepath.FromSlash(путь))); err == nil && исх != "" {
			норм := strings.ReplaceAll(исх, "\r\n", "\n")
			строки = strings.Split(норм, "\n")
			база = объявлениеLine
		}
	}
	еслиИзБазы := строки == nil
	if еслиИзБазы {
		норм := strings.ReplaceAll(body, "\r\n", "\n")
		строки = strings.Split(норм, "\n")
	}
	if len(строки) == 0 {
		return база, ""
	}

	начало := база - 1
	if начало < 0 {
		начало = 0
	}
	if начало >= len(строки) {
		начало = len(строки) - 1
	}
	конец := len(строки)
	if !еслиИзБазы && endLine >= объявлениеLine && endLine <= len(строки) {
		конец = endLine
	}
	найдено := -1
	for i := начало; i < конец; i++ {
		if строкаСодержитСовпадение(строки[i], запрос, части) {
			найдено = i
			break
		}
	}
	if найдено < 0 {
		найдено = начало
	}
	номерСовпадения := найдено + 1
	if еслиИзБазы {
		номерСовпадения = объявлениеLine + найдено
	}
	от := найдено - context
	if от < 0 {
		от = 0
	}
	до := найдено + context + 1
	if до > len(строки) {
		до = len(строки)
	}
	var b strings.Builder
	for i := от; i < до; i++ {
		маркер := " "
		if i == найдено {
			маркер = "→"
		}
		текст := strings.TrimRight(строки[i], " \t\r")
		текст = strings.Map(func(r rune) rune {
			if r == '\t' {
				return ' '
			}
			return r
		}, текст)
		текст = обрезатьРуны(текст, 110)
		fmt.Fprintf(&b, "%s%5d| %s\n", маркер, i+1, текст)
	}
	return номерСовпадения, strings.TrimRight(b.String(), "\n")
}

// cfgMethodSearch ищет методы по имени, телу и комментариям.
//
// Режимы: word — полнотекстовый по body; substring — подстрока; identifier —
// разбиение CamelCase на подслова и поиск по имени/телу/комментариям/сигнатурам.
// При пустой выдаче word автоматически переключается на substring и сообщает
// об этом. В каждом результате — владелец, модуль, строка совпадения и сниппет.
func (г *Граф) cfgMethodSearch(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, err := mcp.Args(args).String("q", "")
	if err != nil || strings.TrimSpace(q) == "" {
		return mcp.ErrorResult("q обязателен: слово или идентификатор для поиска в коде методов"), nil
	}
	q = strings.TrimSpace(q)
	режим, _ := mcp.Args(args).String("mode", "word")
	режим = strings.ToLower(strings.TrimSpace(режим))
	if режим != "substring" && режим != "identifier" {
		режим = "word"
	}
	объект, _ := mcp.Args(args).String("object", "")
	модуль, _ := mcp.Args(args).String("module", "")
	limit, _ := mcp.Args(args).Int("limit", 20, 1, 100)
	contextLines, _ := mcp.Args(args).Int("context_lines", 3, 0, 10)
	максСимволов, _ := mcp.Args(args).Int("max_chars", 5000, 500, 20000)
	фильтрЗадан := strings.TrimSpace(объект) != "" || strings.TrimSpace(модуль) != ""
	пути, err := г.фильтрМодулей(ctx, объект, модуль)
	if err != nil {
		return mcp.ErrorResult("поиск методов: %v", err), nil
	}
	if фильтрЗадан && len(пути) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"модули по фильтру object=%q module=%q не найдены", объект, модуль)), nil
	}
	var разрешены map[string]bool
	if фильтрЗадан {
		разрешены, err = г.именаМетодовВМодулях(ctx, пути)
		if err != nil {
			return mcp.ErrorResult("поиск методов: %v", err), nil
		}
		if len(разрешены) == 0 {
			return mcp.TextResult(fmt.Sprintf(
				"в модулях по фильтру object=%q module=%q нет объявлений методов", объект, модуль)), nil
		}
	}

	запросНиз := strings.ToLower(q)
	нормИдент := нормализоватьИдентификатор(q)
	частиИдент := подсловаИдентификатора(q)
	лимитВыборки := limit * 5
	if лимитВыборки < 50 {
		лимитВыборки = 50
	}
	if лимитВыборки > 300 {
		лимитВыборки = 300
	}

	найдено := map[string]методПоиска{}
	fetchLimitExceeded := false
	добавить := func(список []методПоиска) {
		for _, м := range список {
			if _, ок := найдено[м.Name]; !ок {
				найдено[м.Name] = м
			}
		}
		if len(список) >= лимитВыборки {
			fetchLimitExceeded = true
		}
	}

	режимСработал := режим
	switch режим {
	case "word":
		ftsУсловие := "body @@ " + кавычка(q)
		fts, errFTS := г.найтиМетоды(ctx, ftsУсловие, разрешены, лимитВыборки)
		if errFTS != nil {
			fts = nil
		}
		названиеУсловие := fmt.Sprintf(
			"string::contains(string::lowercase(name), %s)", кавычка(запросНиз))
		поИмени, errИмени := г.найтиМетоды(ctx, названиеУсловие, разрешены, лимитВыборки)
		if errИмени == nil {
			добавить(поИмени)
		}
		добавить(fts)
		if len(fts) == 0 {
			// FTS не нашёл (например, идентификатор без пробелов считается одним
			// токеном) — переходим на подстроку по имени и телу.
			режимСработал = "substring (fallback после word)"
			подстрока := fmt.Sprintf(
				"string::contains(string::lowercase(name), %s) OR string::contains(string::lowercase(body), %s)",
				кавычка(запросНиз), кавычка(запросНиз))
			if список, e := г.найтиМетоды(ctx, подстрока, разрешены, лимитВыборки); e == nil {
				добавить(список)
			}
		}
	case "substring":
		условие := fmt.Sprintf(
			"string::contains(string::lowercase(name), %s) OR string::contains(string::lowercase(body), %s)",
			кавычка(запросНиз), кавычка(запросНиз))
		if список, e := г.найтиМетоды(ctx, условие, разрешены, лимитВыборки); e == nil {
			добавить(список)
		} else {
			return mcp.ErrorResult("поиск методов: %v", e), nil
		}
	case "identifier":
		условия := []string{
			fmt.Sprintf("string::contains(string::lowercase(name), %s)", кавычка(нормИдент)),
			fmt.Sprintf("string::contains(string::lowercase(body), %s)", кавычка(нормИдент)),
		}
		if len(частиИдент) > 1 {
			условия = append(условия,
				условияЧастей("name", частиИдент),
				условияЧастей("body", частиИдент),
			)
		}
		if список, e := г.найтиМетоды(ctx, strings.Join(условия, " OR "), разрешены, лимитВыборки); e == nil {
			добавить(список)
		} else {
			return mcp.ErrorResult("поиск методов: %v", e), nil
		}
	}

	// Комментарии-шапки методов лежат отдельно от тела (в cfg_declaration).
	if имена, e := г.именаМетодовИзКомментариев(ctx, q, частиИдент, пути); e == nil && len(имена) > 0 {
		части := make([]string, 0, len(имена))
		for _, имя := range имена {
			if _, уже := найдено[имя]; уже {
				continue
			}
			части = append(части, "name = "+кавычка(имя))
		}
		if len(части) > 0 {
			if список, e2 := г.найтиМетоды(ctx, strings.Join(части, " OR "), разрешены, лимитВыборки); e2 == nil {
				добавить(список)
			}
		}
	}

	if len(найдено) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"методы по запросу %q не найдены (режим: %s; попробуйте mode=identifier или mode=substring)",
			q, режимСработал)), nil
	}

	// Объявления кандидатов: владелец, путь, строка, вид.
	кандидаты := make([]методПоиска, 0, len(найдено))
	for _, м := range найдено {
		кандидаты = append(кандидаты, м)
	}
	ранг := func(м методПоиска) int {
		имяНиз := strings.ToLower(м.Name)
		тело := strings.ToLower(м.Body)
		р := 0
		switch {
		case имяНиз == запросНиз || нормализоватьИдентификатор(м.Name) == нормИдент:
			р += 100
		case strings.Contains(имяНиз, запросНиз) || strings.Contains(нормализоватьИдентификатор(м.Name), нормИдент):
			р += 70
		}
		if len(частиИдент) > 1 {
			всеВИмени := true
			for _, ч := range частиИдент {
				if !strings.Contains(имяНиз, strings.ToLower(ч)) {
					всеВИмени = false
					break
				}
			}
			if всеВИмени {
				р += 40
			}
		}
		if strings.Contains(тело, запросНиз) || (нормИдент != "" && strings.Contains(нормализоватьИдентификатор(м.Body), нормИдент)) {
			р += 30
		}
		if р == 0 && режим == "word" && len(найдено) > 0 {
			р += 10 // совпадение полнотекстового индекса
		}
		р += м.Calls / 20
		return р
	}
	sort.SliceStable(кандидаты, func(i, j int) bool {
		ri, rj := ранг(кандидаты[i]), ранг(кандидаты[j])
		if ri != rj {
			return ri > rj
		}
		if кандидаты[i].Calls != кандидаты[j].Calls {
			return кандидаты[i].Calls > кандидаты[j].Calls
		}
		return кандидаты[i].Name < кандидаты[j].Name
	})
	максКандидатов := limit * 2
	if максКандидатов > 60 {
		максКандидатов = 60
	}
	if максКандидатов > len(кандидаты) {
		максКандидатов = len(кандидаты)
	}
	кандидаты = кандидаты[:максКандидатов]

	type объявлениеПоиска struct {
		Object  string `json:"object"`
		Path    string `json:"path"`
		Line    int    `json:"line"`
		EndLine int    `json:"end_line"`
		Kind    string `json:"kind"`
	}
	объявления := map[string][]объявлениеПоиска{}
	if len(кандидаты) > 0 {
		части := make([]string, 0, len(кандидаты))
		for _, м := range кандидаты {
			части = append(части, "method = "+запись("cfg_method", м.Name))
		}
		где := "(" + strings.Join(части, " OR ") + ")"
		if len(пути) > 0 {
			где += " AND " + условиеМодулейПути(пути)
		}
		var строки []struct {
			Name    string `json:"name"`
			Object  string `json:"object"`
			Path    string `json:"path"`
			Line    int    `json:"line"`
			EndLine int    `json:"end_line"`
			Kind    string `json:"kind"`
		}
		if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
			"SELECT method.name AS name, module.owner.key AS object, module.path AS path, "+
				"line, end_line, kind FROM cfg_declaration WHERE %s ORDER BY path, line LIMIT 400", где), &строки); err == nil {
			for _, с := range строки {
				объявления[с.Name] = append(объявления[с.Name], объявлениеПоиска{
					Object: с.Object, Path: с.Path, Line: с.Line, EndLine: с.EndLine, Kind: с.Kind,
				})
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "## Поиск по методам: `%s`\nРежим: `%s` | найдено: %d\n", q, режимСработал, len(найдено))
	показано := 0
	всегоПоказаноВозможно := максКандидатов
	рунВВыводе := len([]rune(b.String()))
	// Под финальную сноску об усечении оставляем место, иначе она сама
	// выведет ответ за max_chars.
	резерв := 220
	if резерв > максСимволов/4 {
		резерв = максСимволов / 4
	}
	for _, м := range кандидаты {
		объявл := объявления[м.Name]
		if len(объявл) == 0 {
			continue
		}
		о := объявл[0]
		номерСовп, сниппет := г.сниппетВокругСовпадения(о.Path, о.Line, о.EndLine, м.Body, запросНиз, частиИдент, contextLines)
		if режим == "identifier" {
			номерСовп, сниппет = г.сниппетВокругСовпадения(о.Path, о.Line, о.EndLine, м.Body, нормИдент, частиИдент, contextLines)
		}
		блок := fmt.Sprintf("### `%s` — `%s`\n`%s`:%d (%s, вызовов: %d, объявлений: %d) · строка совпадения: %d\n```bsl\n%s\n```\n",
			м.Name, о.Object, о.Path, о.Line, о.Kind, м.Calls, len(объявл), номерСовп, сниппет)
		if len(объявл) > 1 {
			блок += fmt.Sprintf("> объявление показано первое из %d — уточните `object`/`module`.\n", len(объявл))
		}
		длинаБлока := len([]rune(блок))
		if рунВВыводе+длинаБлока+2 > максСимволов-резерв {
			break
		}
		b.WriteString("\n" + блок)
		рунВВыводе += длинаБлока + 1
		показано++
	}
	if показано == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"методы по запросу %q найдены (%d), но объявления в модулях не обнаружены; попробуйте object/module", q, len(найдено))), nil
	}
	if показано < len(найдено) || len(найдено) > всегоПоказаноВозможно || fetchLimitExceeded {
		fmt.Fprintf(&b, "\n> total=%d, shown=%d, truncated=true — увеличьте `limit`/`max_chars` или уточните `object`/`module`.\n",
			len(найдено), показано)
	}
	итог := strings.TrimSpace(b.String())
	if len([]rune(итог)) > максСимволов {
		итог = обрезатьРуны(итог, максСимволов-45) + "\n> Ответ сокращён по max_chars."
	}
	return mcp.TextResult(итог), nil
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

// местоисточника — одно объявление метода для чтения исходника.
type местоисточника struct {
	Object     string   `json:"object"`
	Path       string   `json:"path"`
	Line       int      `json:"line"`
	EndLine    int      `json:"end_line"`
	Lines      int      `json:"lines"`
	Kind       string   `json:"kind"`
	Export     bool     `json:"export"`
	Directive  string   `json:"directive"`
	DocComment string   `json:"doc_comment"`
	Tasks      []string `json:"tasks"`
}

// конецМетода ищет строку КонецПроцедуры/КонецФункции начиная с объявления.
func конецМетода(строки []string, строка int) int {
	if строка < 1 || строка > len(строки) {
		return 0
	}
	for i := строка; i < len(строки); i++ {
		тримм := strings.ToLower(strings.TrimSpace(строки[i]))
		if тримм == "конецпроцедуры" || тримм == "конецфункции" ||
			strings.HasPrefix(тримм, "конецпроцедуры ") ||
			strings.HasPrefix(тримм, "конецфункции ") ||
			strings.HasPrefix(тримм, "конецпроцедуры;") ||
			strings.HasPrefix(тримм, "конецфункции;") ||
			strings.HasPrefix(тримм, "конецпроцедуры/") ||
			strings.HasPrefix(тримм, "конецфункции/") {
			return i + 1
		}
	}
	return 0
}

// cfgMethodSource достаёт текст метода.
//
// В заголовке всегда видны line_start, line_end, total_lines и truncated.
// Короткий метод (≤120 строк и ≤10 тыс. символов) отдаётся целиком; длинный —
// фрагментом с явным truncated и подсказкой from/to/full=true/view=outline.
// При нескольких одноимённых объявлениях без object/module возвращается
// компактный список объявлений и подсказка уточнить владельца.
func (г *Граф) cfgMethodSource(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	сырое, err := mcp.Args(args).String("name", "")
	if err != nil || сырое == "" {
		return mcp.ErrorResult("name обязателен: имя метода"), nil
	}
	объект, _ := mcp.Args(args).String("object", "")
	модуль, _ := mcp.Args(args).String("module", "")
	name, объект, модуль := разобратьИмяМетода(сырое, объект, модуль)
	полный := mcp.Args(args).Bool("full", false)
	view, _ := mcp.Args(args).String("view", "body")
	view = strings.ToLower(strings.TrimSpace(view))
	if view != "outline" {
		view = "body"
	}
	from, _ := mcp.Args(args).Int("from", 0, 0, 1000000)
	to, _ := mcp.Args(args).Int("to", 0, 0, 1000000)
	// around поддерживается для совместимости: 0 — авто-порог.
	around, _ := mcp.Args(args).Int("around", 0, 0, 400)
	_ = around

	фильтрЗадан := объект != "" || модуль != ""
	пути, err := г.фильтрМодулей(ctx, объект, модуль)
	if err != nil {
		return mcp.ErrorResult("исходник метода: %v", err), nil
	}
	if фильтрЗадан && len(пути) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"модули по фильтру object=%q module=%q не найдены", объект, модуль)), nil
	}
	условия := []string{"method = " + запись("cfg_method", name)}
	if условие := условиеМодулейПути(пути); условие != "" {
		условия = append(условия, условие)
	}
	var места []местоисточника
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT module.owner.key AS object, module.path AS path, line, end_line, lines, "+
			"kind, export, directive, doc_comment, tasks "+
			"FROM cfg_declaration WHERE %s ORDER BY path, line LIMIT 500",
		strings.Join(условия, " AND ")), &места); err != nil {
		return mcp.ErrorResult("запрос не выполнен: %v", err), nil
	}
	if len(места) == 0 {
		if фильтрЗадан {
			return mcp.TextResult(fmt.Sprintf(
				"Метод %s не объявлен в указанном объекте/модуле.", name)), nil
		}
		return mcp.TextResult(fmt.Sprintf(
			"Метод %s не объявлен ни в одном модуле конфигурации — "+
				"похоже, это метод платформы, тела у него нет.", name)), nil
	}
	if len(места) > 1 {
		// Одноимённые объявления: сначала компактный список, а не километры кода.
		показано := len(места)
		if показано > 15 {
			показано = 15
		}
		var b strings.Builder
		fmt.Fprintf(&b, "## Метод `%s` — несколько объявлений\n", name)
		fmt.Fprintf(&b, "total=%d, shown=%d, truncated=%v\n\n### Объявления\n", len(места), показано, показано < len(места))
		for i := 0; i < показано; i++ {
			м := места[i]
			эксп := ""
			if м.Export {
				эксп = ", Экспорт"
			}
			fmt.Fprintf(&b, "- `%s` — `%s`:%d (%s%s)\n", м.Object, м.Path, м.Line, м.Kind, эксп)
		}
		if показано < len(места) {
			fmt.Fprintf(&b, "- … ещё %d объявлений\n", len(места)-показано)
		}
		fmt.Fprintf(&b, "\n> Уточните `object=...` или `module=...`, чтобы прочитать нужное тело; полный список — `cfg_method_card name=%s`.\n", name)
		return mcp.TextResult(strings.TrimSpace(b.String())), nil
	}
	м := места[0]
	метка := "## Метод `" + name + "` — `" + м.Object + "`\n" +
		fmt.Sprintf("`%s`:%d (%s", м.Path, м.Line, м.Kind)
	if м.Export {
		метка += ", Экспорт"
	}
	метка += ")\n"

	// Читаем исходник с диска, если задан -cfg; иначе — очищенное тело из базы.
	var контент []string
	перваяСтрока := 1
	изДиска := false
	if г.корень != "" && м.Path != "" {
		if исх, err := cfgdump.ПрочитатьИсходникМодуля(filepath.Join(г.корень, filepath.FromSlash(м.Path))); err == nil && исх != "" {
			норм := strings.ReplaceAll(исх, "\r\n", "\n")
			контент = strings.Split(норм, "\n")
			перваяСтрока = 1
			изДиска = true
		}
	}
	примечаниеИсточника := ""
	if !изДиска {
		var строки []struct {
			Body string `json:"body"`
		}
		if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
			"SELECT body FROM cfg_method WHERE id = %s", запись("cfg_method", name)), &строки); err != nil {
			return mcp.ErrorResult("чтение тела метода: %v", err), nil
		}
		if len(строки) == 0 || строки[0].Body == "" {
			return mcp.ErrorResult(
				"Тело метода %s недоступно: сервер запущен без -cfg, а в базе поле body пустое.", name), nil
		}
		контент = strings.Split(strings.ReplaceAll(строки[0].Body, "\r\n", "\n"), "\n")
		перваяСтрока = м.Line
		примечаниеИсточника = "> Источник: очищенное тело из базы (без комментариев и литералов); для точного исходника нужен `-cfg`.\n"
	}

	началоМетода := м.Line
	конец := м.EndLine
	if изДиска {
		if найден := конецМетода(контент, началоМетода); найден > 0 {
			конец = найден
		} else if конец < началоМетода {
			конец = len(контент)
		}
	}
	totalLines := 0
	if изДиска || м.Lines <= 0 {
		totalLines = конец - началоМетода + 1
	} else {
		totalLines = м.Lines
	}
	if totalLines < 1 {
		totalLines = len(контент)
	}
	if изДиска && totalLines > len(контент)-началоМетода+1 {
		totalLines = len(контент) - началоМетода + 1
	}
	if конец < началоМетода {
		конец = началоМетода + totalLines - 1
	}
	if !изДиска && totalLines > len(контент) {
		totalLines = len(контент)
		конец = началоМетода + totalLines - 1
	}

	строкаАбс := func(абс int) (string, bool) {
		i := абс - перваяСтрока
		if i < 0 || i >= len(контент) {
			return "", false
		}
		return контент[i], true
	}
	текстМетода := func(от, до int) string {
		var b strings.Builder
		for абс := от; абс <= до; абс++ {
			строка, ок := строкаАбс(абс)
			if !ок {
				break
			}
			b.WriteString(строка)
			b.WriteByte('\n')
		}
		return b.String()
	}

	// Сигнатура, шапка и задачи доступны и для outline, и для body.
	директива, сигнатура, экспорт := м.Directive, "", м.Export
	if изДиска {
		д, с, э := разобратьСигнатуру(контент, м.Line)
		if д != "" {
			директива = д
		}
		сигнатура = с
		экспорт = э || м.Export
	} else if len(контент) > 0 {
		д, с, э := разобратьСигнатуру(контент, 1)
		if д != "" {
			директива = д
		}
		сигнатура = с
		экспорт = э || м.Export
	}
	if сигнатура == "" {
		сигнатура = м.Kind + " " + name + "(…)"
	}

	if view == "outline" {
		var b strings.Builder
		b.WriteString(метка)
		fmt.Fprintf(&b, "line_start=%d, line_end=%d, total_lines=%d, truncated=false, view=outline\n",
			началоМетода, началоМетода+totalLines-1, totalLines)
		b.WriteString(примечаниеИсточника)
		b.WriteString("\n### Паспорт метода\n")
		fmt.Fprintf(&b, "- сигнатура: `%s`\n", сигнатура)
		if директива != "" {
			fmt.Fprintf(&b, "- директива: `%s`\n", директива)
		}
		fmt.Fprintf(&b, "- вид: %s, экспорт: %v, строк: %d\n", м.Kind, экспорт, totalLines)
		if м.DocComment != "" {
			fmt.Fprintf(&b, "- комментарий: %s\n", обрезатьРуны(strings.ReplaceAll(м.DocComment, "\n", " "), 200))
		}
		if len(м.Tasks) > 0 {
			fmt.Fprintf(&b, "- задачи: %s\n", strings.Join(м.Tasks, ", "))
		}
		b.WriteString("\n### Вызовы\n")
		var вызовы []struct {
			Callee string `json:"callee"`
			Full   string `json:"full"`
		}
		if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
			"SELECT out.name AS callee, full FROM cfg_call WHERE in = %s AND module = %s LIMIT 500",
			запись("cfg_method", name), запись("cfg_module", м.Path)), &вызовы); err != nil {
			fmt.Fprintf(&b, "> вызовы не прочитаны: %v\n", err)
		} else {
			внутр := map[string]bool{}
			внеш := map[string]bool{}
			for _, в := range вызовы {
				if в.Callee == "" {
					continue
				}
				if strings.Contains(в.Full, ".") {
					метка := в.Full
					if метка == "" {
						метка = в.Callee
					}
					внеш[метка] = true
				} else {
					внутр[в.Callee] = true
				}
			}
			вывести := func(заголовок string, мн map[string]bool) {
				if len(мн) == 0 {
					fmt.Fprintf(&b, "- %s: нет\n", заголовок)
					return
				}
				список := make([]string, 0, len(мн))
				for к := range мн {
					список = append(список, к)
				}
				sort.Strings(список)
				показано := len(список)
				if показано > 30 {
					показано = 30
				}
				fmt.Fprintf(&b, "- %s (%d): %s", заголовок, len(список), strings.Join(список[:показано], ", "))
				if показано < len(список) {
					fmt.Fprintf(&b, " … ещё %d", len(список)-показано)
				}
				b.WriteString("\n")
			}
			вывести("внутренние вызовы", внутр)
			вывести("внешние вызовы", внеш)
		}
		fmt.Fprintf(&b, "\n> Текст метода — `view=body`; для длинного — `from=...&to=...` или `full=true`.\n")
		return mcp.TextResult(strings.TrimSpace(b.String())), nil
	}

	// Диапазон body: явный from/to, полный (full=true) или умный порог.
	от, до := началоМетода, конец
	truncated := false
	явныйДиапазон := from > 0 || to > 0
	if полный && !явныйДиапазон {
		// Полный текст по явному запросу; защитный потолок — 1000 строк / 50 тыс. символов.
		if totalLines > 1000 {
			до = от + 999
			truncated = до < конец
		}
		if текст := текстМетода(от, до); len(текст) > 50000 && len(текст) > 0 {
			// Урежем по строкам до 50 тыс. символов.
			var накоплено int
			новыйДо := от
			for абс := от; абс <= до; абс++ {
				с, ок := строкаАбс(абс)
				if !ок {
					break
				}
				if накоплено+len(с)+1 > 50000 && абс > от {
					break
				}
				накоплено += len(с) + 1
				новыйДо = абс
			}
			до = новыйДо
			truncated = до < конец
		}
	} else if явныйДиапазон {
		if from > 0 {
			от = from
		}
		if to > 0 {
			до = to
		} else if from > 0 {
			до = от + 119
		} else {
			до = конец
		}
		if от < началоМетода {
			от = началоМетода
		}
		if до > конец {
			до = конец
		}
		if от > до {
			return mcp.ErrorResult(
				"диапазон from=%d..to=%d вне метода %s (строки %d–%d)", from, to, name, началоМетода, конец), nil
		}
		truncated = от > началоМетода || до < конец
	} else {
		полныйТекст := текстМетода(началоМетода, конец)
		if totalLines > 120 || len(полныйТекст) > 10000 {
			до = началоМетода + 119
			if до > конец {
				до = конец
			}
			// Ограничение по символам: 10 тыс. символов на фрагмент.
			var накоплено int
			новыйДо := началоМетода
			for абс := началоМетода; абс <= до; абс++ {
				с, ок := строкаАбс(абс)
				if !ок {
					break
				}
				if накоплено+len(с)+1 > 10000 && абс > началоМетода {
					break
				}
				накоплено += len(с) + 1
				новыйДо = абс
			}
			до = новыйДо
			truncated = до < конец
		}
	}

	var b strings.Builder
	b.WriteString(метка)
	fmt.Fprintf(&b, "line_start=%d, line_end=%d, total_lines=%d, truncated=%v, view=body\n",
		от, до, totalLines, truncated)
	b.WriteString(примечаниеИсточника)
	if truncated {
		fmt.Fprintf(&b, "\n")
	}
	for абс := от; абс <= до; абс++ {
		строка, ок := строкаАбс(абс)
		if !ок {
			break
		}
		маркер := " "
		if абс == м.Line {
			маркер = "→"
		}
		fmt.Fprintf(&b, "%s%5d| %s\n", маркер, абс, strings.TrimRight(строка, " \t\r"))
	}
	if truncated {
		fmt.Fprintf(&b, "\n> truncated=true: показаны строки %d–%d из метода %d–%d (total_lines=%d, строк метода %d). "+
			"Полный текст — `full=true`, диапазон — `from=%d&to=%d`, структура — `view=outline`.\n",
			от, до, началоМетода, конец, totalLines, totalLines, до+1, minInt(конец, до+120))
	}
	return mcp.TextResult(strings.TrimRight(b.String(), "\n")), nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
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

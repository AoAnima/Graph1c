// Package tools — инструменты графа конфигурации 1С для ИИ-агента.
//
// Что агент ищет чаще всего: с кем связан объект и кто вызывает метод.
//
// Что важно помнить про SurrealQL 3.3.0, иначе запросы ломаются молча:
//   - выражения пишутся с голыми именами полей: WHERE key = '…' работает,
//     а WHERE cfg_object.key = '…' возвращает пусто без всякой ошибки;
//   - префикс таблицы нужен только в сравнении присоединяемой таблицы с её id;
//   - соединения из двух таблиц бесполезны: поля разных таблиц не различаются,
//     и колонка приходит null. Поэтому связи собираются в Go, а не в SurrealQL;
//   - в идентификаторах нет кириллицы, псевдонимы колонок — только латиницей;
//   - GROUP BY по полю записи возвращает id вида cfg_module:`путь`, из которого
//     убирается обёртка;
//   - в ответе приходит массив объектов [{колонка: значение}], а не голое число.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"graph1c/internal/mcp"
	"graph1c/internal/store"
)

// Граф — обёртка над клиентом SurrealDB с готовыми запросами.
type Граф struct {
	к *store.Клиент
	// корень — каталог XML-выгрузки. Нужен инструменту чтения текста:
	// текста модулей в базе нет, в cfg_module лежит только хеш и путь.
	корень string
}

// Новый собирает инструменты поверх клиента. корень выгрузки может быть пустым:
// без него чтение исходников метода работать не будет, остальное — да.
func Новый(к *store.Клиент, корень string) *Граф {
	return &Граф{к: к, корень: корень}
}

// Инструменты возвращает весь набор для регистрации в MCP-сервере.
func (г *Граф) Инструменты() []*mcp.Tool {
	return []*mcp.Tool{
		{
			Name:  "cfg_object_find",
			Title: "Найти объект метаданных",
			Description: "Ищет объект конфигурации по имени, синониму или виду. " +
				"Возвращает вид, имя, ключ и счётчики. Начинать с этого, когда " +
				"название объекта известно лишь примерно.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"q":     {Type: "string", Description: "Подстрока имени или синонима"},
					"kind":  {Type: "string", Description: "Вид объекта: Документ, Справочник, РегистрСведений…"},
					"limit": {Type: "integer", Description: "Сколько вернуть", Default: 20, Minimum: f(1), Maximum: f(200)},
				},
				Required: []string{"q"},
			},
			Handler: г.cfgObjectFind,
		},
		{
			Name:  "cfg_object_card",
			Title: "Карточка объекта со связями",
			Description: "Возвращает объект по ключу «Вид.Имя» вместе со входящими и " +
				"исходящими связями cfg_ref: кто ссылается на него, через какой реквизит " +
				"или табличную часть, и на кого ссылается он сам.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":   {Type: "string", Description: "Ключ вида: Документ.ЗаказПокупателя"},
					"via":   {Type: "string", Description: "Ограничить вид связи: Реквизит, Измерение, Ресурс, ТабличнаяЧасть"},
					"limit": {Type: "integer", Description: "Сколько связей с каждой стороны", Default: 40, Minimum: f(1), Maximum: f(500)},
				},
				Required: []string{"key"},
			},
			Handler: г.cfgObjectCard,
		},
		{
			Name:  "cfg_method_find",
			Title: "Найти метод",
			Description: "Ищет процедуру или функцию по имени. Сортирует по числу мест " +
				"вызова, поэтому сверху оказываются самые используемые.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"q":     {Type: "string", Description: "Подстрока имени метода"},
					"limit": {Type: "integer", Description: "Сколько вернуть", Default: 20, Minimum: f(1), Maximum: f(200)},
				},
				Required: []string{"q"},
			},
			Handler: г.cfgMethodFind,
		},
		{
			Name:  "cfg_method_card",
			Title: "Карточка метода",
			Description: "Возвращает метод по имени: число мест вызова, где он объявлен " +
				"(модуль, вид модуля, строка) и из каких модулей вызывается. Это то, " +
				"что нужно, чтобы понять, где менять метод и кто сломается.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name":  {Type: "string", Description: "Имя процедуры или функции"},
					"limit": {Type: "integer", Description: "Сколько объявлений и модулей показать", Default: 30, Minimum: f(1), Maximum: f(500)},
				},
				Required: []string{"name"},
			},
			Handler: г.cfgMethodCard,
		},
		{
			Name:  "cfg_method_neighbors",
			Title: "Соседи метода по вызовам",
			Description: "Кто вызывает метод и кого вызывает он сам, с числом рёбер. " +
				"Нужен, чтобы оценить blast radius правки или найти цепочку обработчиков.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name":  {Type: "string", Description: "Имя метода"},
					"limit": {Type: "integer", Description: "Сколько с каждой стороны", Default: 30, Minimum: f(1), Maximum: f(500)},
				},
				Required: []string{"name"},
			},
			Handler: г.cfgMethodNeighbors,
		},
		{
			Name:  "cfg_object_modules",
			Title: "Модули объекта",
			Description: "Возвращает модули объекта: модуль объекта, модули форм, " +
				"командные модули — с путями в выгрузке и числом объявленных методов. " +
				"Путь, чтобы понять, где физически лежит код.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key": {Type: "string", Description: "Ключ вида: Документ.ЗаказПокупателя"},
				},
				Required: []string{"key"},
			},
			Handler: г.cfgObjectModules,
		},
		{
			Name:  "cfg_method_source",
			Title: "Исходный текст метода",
			Description: "Возвращает фрагмент модуля с объявлением метода и несколько " +
				"строк вокруг. Нужен, чтобы прочитать тело, а не только карточку.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name":   {Type: "string", Description: "Имя метода"},
					"around": {Type: "integer", Description: "Сколько строк вокруг показать", Default: 40, Minimum: f(0), Maximum: f(400)},
				},
				Required: []string{"name"},
			},
			Handler: г.cfgMethodSource,
		},
		{
			Name:  "cfg_method_usage",
			Title: "Где объявлен метод и где вызывается",
			Description: "Первый вопрос при разборе вызова: где процедура или функция " +
				"объявлена (объект, модуль, строка) и все места, где она вызывается, " +
				"с объектом, модулем и номером строки. Имя можно дать с квалификатором, " +
				"как пишут в коде: МаркетплейсыАПИ.СформироватьЗадания… — префикс " +
				"отбрасывается, метод ищется по имени. Отвечает на вопрос «что " +
				"сломается, если я это поменяю».",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name":  {Type: "string", Description: "Имя метода, можно с квалификатором модуля"},
					"limit": {Type: "integer", Description: "Сколько мест вызова показать", Default: 100, Minimum: f(1), Maximum: f(2000)},
				},
				Required: []string{"name"},
			},
			Handler: г.cfgMethodUsage,
		},
		{
			Name:  "cfg_object_graph",
			Title: "Полный граф зависимостей объекта",
			Description: "Обходит граф от объекта на заданную глубину и возвращает узлы " +
				"и рёбра. В отличие от cfg_object_card, который даёт один уровень, здесь " +
				"можно пройти на 2–3 шага и увидеть всю цепочку: кто ссылается на объект, " +
				"на кого ссылается он, кого вызывает и кто вызывает его. Нужен, чтобы понять " +
				"последствия правки объекта, а не только его ближайшие связи.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":       {Type: "string", Description: "Ключ объекта: Документ.ЗаказПокупателя"},
					"depth":     {Type: "integer", Description: "На сколько шагов отойти от объекта", Default: 2, Minimum: f(1), Maximum: f(3)},
					"direction": {Type: "string", Description: "both — обе стороны, in — кто ссылается, out — на кого ссылается", Default: "both"},
					"kind":      {Type: "string", Description: "ref — только связи по реквизитам, use — только вызовы, пусто — все", Default: ""},
				},
				Required: []string{"key"},
			},
			Handler: г.cfgObjectGraph,
		},
		{
			Name:  "cfg_help",
			Title: "Описание метода из справки платформы",
			Description: "Возвращает описание метода или события из справки платформы 1С. " +
				"Имя можно дать с квалификатором, как пишут в коде. Если описаний " +
				"несколько (например, ПриОткрытии есть и у Формы, и у " +
				"ФормыКлиентскогоПриложения) — вернёт все с указанием хозяина.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name": {Type: "string", Description: "Имя метода или события"},
				},
				Required: []string{"name"},
			},
			Handler: г.cfgHelp,
		},
	}
}

func f(v float64) *float64 { return &v }

// шаг — именованный запрос. Имена нужны в ответе: без них агент получает
// безымянные списки и не понимает, что есть что.
type шаг struct {
	имя   string
	текст string
}

// выполнить отправляет все шаги одним запросом и собирает ответ в один текст.
//
// Отдельные вызовы Выполнить здесь были бы неверны: он возвращает ответы по
// операторам, и если взять только первый, все остальные данные просто
// теряются — карточка объекта возвращала одно поле вместо связей.
func (г *Граф) выполнить(шаги ...шаг) *mcp.ToolResult {
	var части []string
	for _, ш := range шаги {
		части = append(части, ш.текст)
	}
	ответы, err := г.к.Выполнить(strings.Join(части, ";\n"))
	if err != nil {
		return mcp.ErrorResult("запрос не выполнен: %v", err)
	}

	var куски []string
	нашлось := false
	for i, ш := range шаги {
		if i >= len(ответы) {
			break
		}
		var данные any
		if err := json.Unmarshal(ответы[i].Result, &данные); err != nil {
			continue
		}
		if !пусто(данные) {
			нашлось = true
		}
		pretty, err := json.MarshalIndent(данные, "", "  ")
		if err != nil {
			continue
		}
		куски = append(куски, fmt.Sprintf("### %s\n%s", ш.имя, pretty))
	}
	if !нашлось || len(куски) == 0 {
		return mcp.TextResult(fmt.Sprintf("ничего не найдено (%s)",
			strings.Join(имена(шаги), ", ")))
	}
	return mcp.TextResult(strings.Join(куски, "\n\n"))
}

// пусто сообщает, что в ответе нет ни одной записи.
func пусто(данные any) bool {
	switch v := данные.(type) {
	case nil:
		return true
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	default:
		return false
	}
}

func имена(шаги []шаг) []string {
	out := make([]string, 0, len(шаги))
	for _, ш := range шаги {
		out = append(out, ш.имя)
	}
	return out
}

// кавычка экранирует значение для SurrealQL. Раньше слэши экранировались, а
// одинарная кавычка — нет: имя метода с кавычкой давало «неожиданный
// идентификатор» посреди запроса.
func кавычка(s string) string {
	return store.Кавычка(s)
}

// запись — type::record('таблица', 'Ключ').
func запись(таблица, ключ string) string {
	return fmt.Sprintf("type::record(%s, %s)", кавычка(таблица), кавычка(ключ))
}

// cfgObjectFind ищет объект по подстроке имени или синонима.
func (г *Граф) cfgObjectFind(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, err := mcp.Args(args).String("q", "")
	if err != nil || q == "" {
		return mcp.ErrorResult("q обязателен: подстрока имени или синонима"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 20, 1, 200)
	вид, _ := mcp.Args(args).String("kind", "")

	условие := fmt.Sprintf("(name CONTAINS %s OR syn CONTAINS %s OR key CONTAINS %s)",
		кавычка(q), кавычка(q), кавычка(q))
	if вид != "" {
		условие += " AND type = " + кавычка(вид)
	}
	return г.выполнить(шаг{"объекты", fmt.Sprintf(
		"SELECT key, type, name, syn, in_count, out_count, modules, defined, calls "+
			"FROM cfg_object WHERE %s ORDER BY calls DESC, name LIMIT %d", условие, limit)}), nil
}

// cfgObjectCard отдаёт объект и его связи в обе стороны.
func (г *Граф) cfgObjectCard(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Документ.ЗаказПокупателя"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 40, 1, 500)
	через, _ := mcp.Args(args).String("via", "")

	отбор := ""
	if через != "" {
		отбор = " AND via = " + кавычка(через)
	}
	куда := запись("cfg_object", key)

	return г.выполнить(
		шаг{"объект", fmt.Sprintf(
			"SELECT key, type, name, syn, in_count, out_count, defined, calls "+
				"FROM cfg_object WHERE key = %s", кавычка(key))},
		шаг{"кто ссылается на объект", fmt.Sprintf(
			"SELECT in.key AS owner, via, name AS member FROM cfg_ref "+
				"WHERE out = %s%s ORDER BY owner, via LIMIT %d", куда, отбор, limit)},
		шаг{"на кого ссылается объект", fmt.Sprintf(
			"SELECT out.key AS target, via, name AS member FROM cfg_ref "+
				"WHERE in = %s%s ORDER BY target, via LIMIT %d", куда, отбор, limit)},
	), nil
}

// cfgMethodFind ищет метод по подстроке имени.
func (г *Граф) cfgMethodFind(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, err := mcp.Args(args).String("q", "")
	if err != nil || q == "" {
		return mcp.ErrorResult("q обязателен: подстрока имени метода"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 20, 1, 200)
	return г.выполнить(шаг{"методы", fmt.Sprintf(
		"SELECT name, kind, builtin, calls, declared FROM cfg_method "+
			"WHERE name CONTAINS %s ORDER BY calls DESC, name LIMIT %d", кавычка(q), limit)}), nil
}

// cfgMethodCard отдаёт объявления метода и модули, из которых его вызывают.
func (г *Граф) cfgMethodCard(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	name, err := mcp.Args(args).String("name", "")
	if err != nil || name == "" {
		return mcp.ErrorResult("name обязателен: имя процедуры или функции"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 30, 1, 500)
	куда := запись("cfg_method", name)

	return г.выполнить(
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

// cfgMethodNeighbors отдаёт вызывающих и вызываемых.
func (г *Граф) cfgMethodNeighbors(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	name, err := mcp.Args(args).String("name", "")
	if err != nil || name == "" {
		return mcp.ErrorResult("name обязателен: имя метода"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 30, 1, 500)
	куда := запись("cfg_method", name)

	return г.выполнить(
		шаг{"метод вызывает (исходящие рёбра)", fmt.Sprintf(
			"SELECT out.name AS peer, count() AS edges FROM cfg_call "+
				"WHERE in = %s GROUP BY peer ORDER BY edges DESC LIMIT %d", куда, limit)},
		шаг{"метод вызывается (входящие рёбра)", fmt.Sprintf(
			"SELECT in.name AS peer, count() AS edges FROM cfg_call "+
				"WHERE out = %s GROUP BY peer ORDER BY edges DESC LIMIT %d", куда, limit)},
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

	return г.выполнить(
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
		шаг{"это метод платформы или код конфигурации", fmt.Sprintf(
			"SELECT name, builtin, calls, declared FROM cfg_method WHERE name = %s",
			кавычка(имя))},
	), nil
}

// cfgObjectModules перечисляет модули объекта.
func (г *Граф) cfgObjectModules(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Документ.ЗаказПокупателя"), nil
	}
	куда := запись("cfg_object", key)
	return г.выполнить(шаг{"модули", fmt.Sprintf(
		"SELECT path, kind, name, hash FROM cfg_module WHERE owner = %s "+
			"ORDER BY kind, path", куда)}), nil
}

// ребро — одна связь в графе зависимостей.
type ребро struct {
	От    string `json:"from"`
	Куда  string `json:"to"`
	Через string `json:"via"`
	Вид   string `json:"kind"` // ref | use
}

// cfgObjectGraph обходит граф от объекта на заданную глубину.
//
// Обход в ширину, уровень за уровнем, а не рекурсивным запросом: в SurrealQL
// 3.3.0 рекурсия @.{N} берёт один путь, а здесь нужны сразу два вида рёбер —
// cfg_ref и cfg_use. Уровень целиком через IN [список]: по одному запросу на
// узел при 2905 объектах — это тысячи запросов на один обход.
//
// Направления считаются от объекта: out — на кого он ссылается и кого вызывает,
// in — кто ссылается на него и кто его вызывает.
func (г *Граф) cfgObjectGraph(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Документ.ЗаказПокупателя"), nil
	}
	глубина, _ := mcp.Args(args).Int("depth", 2, 1, 3)
	направление, _ := mcp.Args(args).String("direction", "both")
	вид, _ := mcp.Args(args).String("kind", "")

	посещено := map[string]bool{key: true}
	узлы := []string{key}
	var рёбра []ребро
	фронт := []string{key}

	for шаг := 0; шаг < глубина && len(фронт) > 0; шаг++ {
		список := make([]string, 0, len(фронт))
		for _, к := range фронт {
			список = append(список, запись("cfg_object", к))
		}
		куда := "[" + strings.Join(список, ", ") + "]"

		// Четыре запроса на уровень: два вида рёбер в две стороны. Соединять их
		// в один нельзя — поля разных таблиц в SurrealQL не различаются.
		var найдено []ребро
		if вид != "use" && (направление == "both" || направление == "out") {
			var строки []struct {
				От   string `json:"from"`
				Куда string `json:"to"`
				Через string `json:"via"`
			}
			if err := г.к.Значение(fmt.Sprintf(
				"SELECT in.key AS from, out.key AS to, via FROM cfg_ref WHERE in IN %s", куда), &строки); err != nil {
				return nil, err
			}
			for _, с := range строки {
				найдено = append(найдено, ребро{От: с.От, Куда: с.Куда, Через: с.Через, Вид: "ref"})
			}
		}
		if вид != "use" && (направление == "both" || направление == "in") {
			var строки []struct {
				От   string `json:"from"`
				Куда string `json:"to"`
				Через string `json:"via"`
			}
			if err := г.к.Значение(fmt.Sprintf(
				"SELECT in.key AS from, out.key AS to, via FROM cfg_ref WHERE out IN %s", куда), &строки); err != nil {
				return nil, err
			}
			for _, с := range строки {
				найдено = append(найдено, ребро{От: с.От, Куда: с.Куда, Через: с.Через, Вид: "ref"})
			}
		}
		if вид != "ref" && (направление == "both" || направление == "out") {
			var строки []struct {
				От   string `json:"from"`
				Куда string `json:"to"`
				Через string `json:"via"`
			}
			if err := г.к.Значение(fmt.Sprintf(
				"SELECT in.key AS from, out.key AS to, via FROM cfg_use WHERE in IN %s", куда), &строки); err != nil {
				return nil, err
			}
			for _, с := range строки {
				найдено = append(найдено, ребро{От: с.От, Куда: с.Куда, Через: с.Через, Вид: "use"})
			}
		}
		if вид != "ref" && (направление == "both" || направление == "in") {
			var строки []struct {
				От   string `json:"from"`
				Куда string `json:"to"`
				Через string `json:"via"`
			}
			if err := г.к.Значение(fmt.Sprintf(
				"SELECT in.key AS from, out.key AS to, via FROM cfg_use WHERE out IN %s", куда), &строки); err != nil {
				return nil, err
			}
			for _, с := range строки {
				найдено = append(найдено, ребро{От: с.От, Куда: с.Куда, Через: с.Через, Вид: "use"})
			}
		}

		рёбра = append(рёбра, найдено...)

		// Собираем новые узлы для следующего уровня.
		следующий := make([]string, 0, len(найдено))
		for _, р := range найдено {
			for _, конец := range []string{р.От, р.Куда} {
				if конец != "" && !посещено[конец] {
					посещено[конец] = true
					узлы = append(узлы, конец)
					следующий = append(следующий, конец)
				}
			}
		}
		фронт = следующий
	}

	// Ответ собирается здесь, а не через выполнить: рёбра уже в памяти, а
	// выполнить отправляет все шаги одним пакетом SurrealQL и не умеет
	// подставлять готовые данные.
	узлыJSON, err := json.MarshalIndent(узлы, "", "  ")
	if err != nil {
		return nil, err
	}
	рёбраJSON, err := json.MarshalIndent(рёбра, "", "  ")
	if err != nil {
		return nil, err
	}
	итог := fmt.Sprintf("### узлы (%d)\n%s\n\n### рёбра (%d)\n%s",
		len(узлы), узлыJSON, len(рёбра), рёбраJSON)
	return mcp.TextResult(итог), nil
}

// cfgHelp отдаёт описание метода или события из справки платформы.
func (г *Граф) cfgHelp(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	сырое, err := mcp.Args(args).String("name", "")
	if err != nil || сырое == "" {
		return mcp.ErrorResult("name обязателен: имя метода или события"), nil
	}
	имя := сырое
	if i := strings.LastIndex(имя, "."); i > 0 {
		имя = имя[i+1:]
	}
	return г.выполнить(
		шаг{"описания", fmt.Sprintf(
			"SELECT base, member, doc.since, doc.body FROM cfg_alias "+
				"WHERE member = %s AND space = 'platform' AND doc != NONE "+
				"ORDER BY base", кавычка(имя))},
	), nil
}

// cfgMethodSource достаёт текст модуля вокруг объявления метода.
//
// Текста модулей в базе нет: cfg_module хранит только путь, имя, вид и хеш.
// Поэтому файл читается с диска по пути из базы. Без каталога выгрузки,
// переданного при запуске сервера, инструмент честно отказывает, а не
// возвращает пустоту.
func (г *Граф) cfgMethodSource(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	name, err := mcp.Args(args).String("name", "")
	if err != nil || name == "" {
		return mcp.ErrorResult("name обязателен: имя метода"), nil
	}
	if г.корень == "" {
		return mcp.ErrorResult(
			"сервер запущен без каталога выгрузки, читать исходники нечем; " +
				"перезапустите его с -cfg <каталог выгрузки>"), nil
	}
	around, _ := mcp.Args(args).Int("around", 40, 0, 400)

	куда := запись("cfg_method", name)
	ответы, err := г.к.Выполнить(fmt.Sprintf(
		"SELECT module, line FROM cfg_declaration WHERE method = %s ORDER BY module, line", куда))
	if err != nil {
		return mcp.ErrorResult("запрос не выполнен: %v", err), nil
	}
	var места []struct {
		Module string `json:"module"`
		Line   int    `json:"line"`
	}
	if len(ответы) > 0 {
		_ = json.Unmarshal(ответы[0].Result, &места)
	}
	if len(места) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"Метод %s не объявлен ни в одном модуле конфигурации — "+
				"похоже, это метод платформы, тела у него нет.", name)), nil
	}

	var куски []string
	for _, м := range места {
		путь := путьМодуля(м.Module)
		данные, err := os.ReadFile(filepath.Join(г.корень, filepath.FromSlash(путь)))
		if err != nil {
			куски = append(куски, fmt.Sprintf("%s:%d — файл не прочитан: %v", путь, м.Line, err))
			continue
		}
		куски = append(куски, вырезать(string(данные), м.Line, around, путь))
	}
	return mcp.TextResult(strings.Join(куски, "\n\n---\n\n")), nil
}

// путьМодуля снимает обёртку записи с идентификатора модуля:
// cfg_module:`Catalogs/Номенклатура/Ext/ObjectModule.bsl` → путь.
func путьМодуля(ид string) string {
	ст := strings.TrimPrefix(ид, "cfg_module:")
	return strings.Trim(ст, "`")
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
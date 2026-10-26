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
	сортировка "sort"
	"strconv"
	"strings"
	"unicode/utf8"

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
			Description: "Возвращает тело метода. Сначала ищет в базе (поле body, " +
				"заполняется при ingest). Если нет — читает файл с диска. " +
				"Нужен, чтобы прочитать код метода.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name":   {Type: "string", Description: "Имя метода"},
					"around": {Type: "integer", Description: "Сколько строк вокруг показать (только при чтении с диска)", Default: 40, Minimum: f(0), Maximum: f(400)},
				},
				Required: []string{"name"},
			},
			Handler: г.cfgMethodSource,
		},
		{
			Name:  "cfg_method_search",
			Title: "Поиск по телам методов",
			Description: "Полнотекстовый поиск по телам методов (поле body). " +
				"Ищет по словам в коде методов. Возвращает имя метода, модуль и " +
				"фрагмент с совпадением. Нужен для поиска методов по логике, " +
				"а не по имени.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"q":     {Type: "string", Description: "Слово или фраза для поиска в коде методов"},
					"limit": {Type: "integer", Description: "Сколько методов вернуть", Default: 20, Minimum: f(1), Maximum: f(100)},
				},
				Required: []string{"q"},
			},
			Handler: г.cfgMethodSearch,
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
		{
			Name:  "query_guide",
			Title: "Методика работы с запросами",
			Description: "Справочник из главы «Работа с запросами» документации 1С " +
				"8.3.16: источники данных, классы таблиц, виртуальные и обычные поля, " +
				"работа с временными таблицами, пакетными запросами и результатом. " +
				"Нужен там, где справки нет: корпус платформы shquery_ru описывает " +
				"только грамматику и не содержит ни одного документа о виртуальных " +
				"таблицах. С section — точный раздел по номеру пункта, с q — поиск. " +
				"Поиск идёт точными словами: словоформы и подстановочный знак " +
				"анализатор не поддерживает.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"section": {Type: "string", Description: "Номер пункта главы: 8.2., 8.3., 8.4.9.1.2"},
					"q":       {Type: "string", Description: "Слово или фраза для поиска по методике"},
					"limit":   {Type: "integer", Description: "Сколько разделов вернуть", Default: 8, Minimum: f(1), Maximum: f(40)},
				},
			},
			Handler: г.queryGuide,
		},
		{
			Name:  "query_examples",
			Title: "Работающие примеры запросов из конфигурации",
			Description: "Отдаёт тексты запросов, которые уже написаны в этой " +
				"конфигурации и потому рабочие: их можно брать за образец. С table — " +
				"примеры по таблице-источнику (находит и базовую, и виртуальную " +
				"форму), с q — по словам в тексте. С feature — отобрать запросы " +
				"по конструкции: temp — временные таблицы, sub — вложенные запросы, " +
				"uni — объединения. Заранее показаны короткие тексты, длинные идут " +
				"последними. Запросы, собранные конкатенацией, скрыты: имена таблиц " +
				"в них потеряны, копировать их нельзя.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"table":             {Type: "string", Description: "Таблица-источник: РегистрНакопления.ТоварыНаСкладах или Справочник.Номенклатура"},
					"q":                 {Type: "string", Description: "Слово для поиска по тексту запроса"},
					"feature":           {Type: "string", Description: "temp — временные таблицы, sub — вложенные запросы, uni — объединения"},
					"include_assembled": {Type: "boolean", Description: "Показать и собранные конкатенацией тексты", Default: false},
					"limit":             {Type: "integer", Description: "Сколько примеров вернуть", Default: 5, Minimum: f(1), Maximum: f(30)},
				},
			},
			Handler: г.queryExamples,
		},
		{
			Name:  "cfg_object_members",
			Title: "Состав объекта и поиск по имени реквизита",
			Description: "Два вопроса в одном инструменте. С key — состав объекта: " +
				"реквизиты, измерения, ресурсы, табличные части, формы, значения " +
				"перечислений с типами и синонимами. С member — обратный поиск: " +
				"у каких объектов есть реквизит или измерение с таким именем. " +
				"Нужен для вопросов о метаданных, которых не решают связи: что у " +
				"объекта внутри и кто ещё такой же реквизит заводил.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":    {Type: "string", Description: "Ключ вида: Документ.ЗаказПокупателя"},
					"member": {Type: "string", Description: "Имя реквизита, измерения или ресурса — ищется по всей конфигурации"},
					"limit":  {Type: "integer", Description: "Сколько найденных объектов при поиске по member", Default: 50, Minimum: f(1), Maximum: f(500)},
				},
			},
			Handler: г.cfgObjectMembers,
		},
		{
			Name:  "help_search",
			Title: "Поиск по справке платформы",
			Description: "Полнотекстовый поиск по корпусу справки 1С с ранжированием. " +
				"Слова ищутся по отдельности, лишнее слово выдачу не обнуляет: " +
				"«соединение временных таблиц» найдёт и TempTablesManager. " +
				"Первыми идут совпадения по именам и подсловам идентификаторов, " +
				"затем по тексту. Корпус: shcntx_ru — объекты и методы, shquery_ru — " +
				"язык запросов, shlang_ru — встроенный язык, dcsui_ru — СКД, " +
				"1cv8_ru — платформа. Описание конкретного метода дешевле взять " +
				"из cfg_help по имени.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"q":     {Type: "string", Description: "Слова для поиска, через пробел"},
					"where": {Type: "string", Description: "Что искать: текст (по умолчанию), имена, заголовки или всё"},
					"src":   {Type: "string", Description: "Корпус: shcntx_ru, shquery_ru, shlang_ru, dcsui_ru, 1cv8_ru"},
					"limit": {Type: "integer", Description: "Сколько документов", Default: 20, Minimum: f(1), Maximum: f(100)},
				},
				Required: []string{"q"},
			},
			Handler: г.helpSearch,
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
// 3.3.0: -> / <- / <-> работают на TYPE RELATION (проверено). Оптимизация:
// вместо WHERE in IN [список] (полный скан) используем OR по индексу.
// 2-шаговый обход: 65 с → 0.5 с.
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
		// Формируем условие OR по записям фронта: SurrealDB плохо оптимизирует
		// IN [список], а OR по индексу in/out работает быстро (проверено:
		// 2-шаговый обход 65 с → 0.5 с).
		записи := make([]string, 0, len(фронт))
		for _, к := range фронт {
			записи = append(записи, запись("cfg_object", к))
		}
		условие := strings.Join(записи, " OR in = ")
		условиеIn := "in = " + условие
		условиеOut := "out = " + условие

		var найдено []ребро
		if вид != "use" && (направление == "both" || направление == "out") {
			var строки []struct {
				От    string `json:"from"`
				Куда  string `json:"to"`
				Через string `json:"via"`
			}
			if err := г.к.Значение(fmt.Sprintf(
				"SELECT in.key AS from, out.key AS to, via FROM cfg_ref WHERE %s", условиеIn), &строки); err != nil {
				return nil, err
			}
			for _, с := range строки {
				найдено = append(найдено, ребро{От: с.От, Куда: с.Куда, Через: с.Через, Вид: "ref"})
			}
		}
		if вид != "use" && (направление == "both" || направление == "in") {
			var строки []struct {
				От    string `json:"from"`
				Куда  string `json:"to"`
				Через string `json:"via"`
			}
			if err := г.к.Значение(fmt.Sprintf(
				"SELECT in.key AS from, out.key AS to, via FROM cfg_ref WHERE %s", условиеOut), &строки); err != nil {
				return nil, err
			}
			for _, с := range строки {
				найдено = append(найдено, ребро{От: с.От, Куда: с.Куда, Через: с.Через, Вид: "ref"})
			}
		}
		if вид != "ref" && (направление == "both" || направление == "out") {
			var строки []struct {
				От    string `json:"from"`
				Куда  string `json:"to"`
				Через string `json:"via"`
			}
			if err := г.к.Значение(fmt.Sprintf(
				"SELECT in.key AS from, out.key AS to, via FROM cfg_use WHERE %s", условиеIn), &строки); err != nil {
				return nil, err
			}
			for _, с := range строки {
				найдено = append(найдено, ребро{От: с.От, Куда: с.Куда, Через: с.Через, Вид: "use"})
			}
		}
		if вид != "ref" && (направление == "both" || направление == "in") {
			var строки []struct {
				От    string `json:"from"`
				Куда  string `json:"to"`
				Через string `json:"via"`
			}
			if err := г.к.Значение(fmt.Sprintf(
				"SELECT in.key AS from, out.key AS to, via FROM cfg_use WHERE %s", условиеOut), &строки); err != nil {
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

// cfgObjectMembers отвечает на два вопроса о метаданных: что внутри объекта и
// у кого ещё есть такой же реквизит.
//
// Состав лежит в cfg_member и был в базе с самого начала, но инструмента, который
// его отдаёт, не было: одиннадцать прежних закрывают связи, объявления и вызовы,
// а вопрос «какие у Заказа реквизиты» оставался без ответа — и агент выдумывал
// его по памяти или лез в XML-выгрузку.
func (г *Граф) cfgObjectMembers(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	ключ, _ := mcp.Args(args).String("key", "")
	член, _ := mcp.Args(args).String("member", "")
	лимит, _ := mcp.Args(args).Int("limit", 50, 1, 500)

	switch {
	case ключ != "" && член != "":
		return mcp.ErrorResult(
			"key и member вместе не задаются: либо состав объекта, либо поиск по имени"), nil

	case ключ != "":
		запись := запись("cfg_object", ключ)
		return г.выполнить(
			шаг{"объект", "SELECT name, syn, type, modules, defined, calls " +
				"FROM cfg_object WHERE id = " + запись},
			шаг{"состав — реквизиты, измерения, ресурсы, табличные части, формы, " +
				"значения перечислений", fmt.Sprintf(
				"SELECT kind, name, syn, type, comment FROM cfg_member "+
					"WHERE object = %s ORDER BY kind, name", запись)},
			шаг{"кто ссылается на объект", fmt.Sprintf(
				"SELECT owner.key AS owner, member, via FROM cfg_ref WHERE out = %s LIMIT %d",
				запись, лимит)},
		), nil

	case член != "":
		// Поиск по имени идёт по индексу cfg_member_name, поэтому дешёвый.
		// Совпадение точное, а не по подстроке: иначе «Сумма» находит
		// «СуммаНДС» и молча путает разные реквизиты.
		return г.выполнить(
			шаг{"у каких объектов есть такой член", fmt.Sprintf(
				"SELECT object.key AS object, kind, name, type FROM cfg_member "+
					"WHERE name = %s ORDER BY object LIMIT %d", кавычка(член), лимит)},
			шаг{"сколько всего объектов с таким именем", fmt.Sprintf(
				"SELECT count() AS n FROM cfg_member WHERE name = %s", кавычка(член))},
		), nil
	}
	return mcp.ErrorResult(
		"нужен key (состав объекта) или member (поиск по имени реквизита)"), nil
}

// helpSearch ищет по корпусу справки полнотекстом, с ранжированием.
//
// Номера индексов в операторе @N@ — не украшение: у SurrealDB индекс полнотекста
// адресуется номером в порядке определения на таблице. На help_doc их восемь,
// из них полнотекстовые — 5 (name), 6 (title), 7 (kw), 8 (body). Порядок взят
// из schema.surql, и при добавлении индекса посередине номера поедут —
// тогда и схему, и эти константы.
//
// Ранжирование суммарное: сортировка по одному индексу хоронила совпадения по
// другому — документ, попавший и в подслова, и в текст, обязан быть первым.
// Подсветку через search::highlight пришлось оставить: она требует литерального
// индекса подсветки, отдельного от индекса поля, и в 3.3.0 с HIGHLIGHTS это
// не работает. Вместо неё сниппет собирается здесь.
func (г *Граф) helpSearch(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, err := mcp.Args(args).String("q", "")
	if err != nil || strings.TrimSpace(q) == "" {
		return mcp.ErrorResult("q обязателен: слова для поиска"), nil
	}
	где, _ := mcp.Args(args).String("where", "текст")
	корпус, _ := mcp.Args(args).String("src", "")
	лимит, _ := mcp.Args(args).Int("limit", 20, 1, 100)

	var строки []struct {
		Корпус    string         `json:"src"`
		Путь      string         `json:"path"`
		Имя       string         `json:"name"`
		Заголовок string         `json:"title"`
		Версия    string         `json:"since"`
		Раздел    string         `json:"section"`
		Вид       string         `json:"kind"`
		Размер    int            `json:"size"`
		Балл      float64        `json:"score"`
		Смещения1 смещенияДвижка `json:"off1"`
		Смещения2 смещенияДвижка `json:"off2"`
		Тело      string         `json:"body"`
	}
	if err := г.к.Значение(запросПоиска(q, где, корпус, лимит), &строки); err != nil {
		return mcp.ErrorResult("поиск по справке: %v", err), nil
	}
	if len(строки) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"по справке ничего не найдено на «%s»%s", q,
			подсказкаКорпуса(корпус))), nil
	}

	var отчёт strings.Builder
	fmt.Fprintf(&отчёт, "### найдено %d\n", len(строки))
	for i, с := range строки {
		fmt.Fprintf(&отчёт, "\n%d. %s#%s — %s\n", i+1, с.Корпус, с.Путь, с.Имя)
		if с.Заголовок != "" {
			fmt.Fprintf(&отчёт, "   заголовок: %s\n", с.Заголовок)
		}
		мета := []string{}
		if с.Версия != "" {
			мета = append(мета, "с "+с.Версия)
		}
		if с.Раздел != "" {
			мета = append(мета, с.Раздел)
		}
		if с.Вид != "" {
			мета = append(мета, с.Вид)
		}
		if len(мета) > 0 {
			fmt.Fprintf(&отчёт, "   %s\n", strings.Join(мета, " · "))
		}
		// Смещения — только по телу (условие 2). По подсловам они указывают
		// в другое поле, и применённые к телу уезжают за его конец.
		fmt.Fprintf(&отчёт, "   %s\n", сниппет(с.Тело, с.Смещения2, 320))
	}
	return mcp.TextResult(отчёт.String()), nil
}

// запросПоиска собирает запрос полнотекстового поиска.
//
// Вынесено отдельно от обработчика, чтобы текст запроса можно было проверить
// тестом.
//
// Номера в @N@ — НЕ номера индексов, а номера условий MATCHES в самом запросе.
// По ним различаются условия, когда их несколько, и по тому же номеру берётся
// свой балл через search::score(N) и свои смещения через search::offsets(N).
// Номера произвольные — важно лишь, чтобы в WHERE и в функциях стояли
// одинаковые.
//
// Здесь стояли номера индексов help_doc (7 и 8) и это работало, но случайно:
// номера совпадали с номерами условий, и проверить их различие было нечем.
// Проверка показала, что search::score(9) при восьми индексах на help_doc
// балл возвращает и не ругается — то есть номер не проверяется и подставляет
// балл того условия, которое сработало. Ошибка в таком месте выглядит как
// «ранжирование не работает», а не как ошибка.
const (
	условиеПодслова = 1
	условиеТело     = 2
)

func запросПоиска(q, где, корпус string, лимит int) string {
	// Оператор полнотекста требует ровно поля, у которого есть такой индекс:
	// один индекс — одно поле, смешивать нельзя. Поэтому набор полей выбирается
	// заранее, а не собирается одной строкой.
	поля := []string{"kw", "body"}
	switch strings.ToLower(strings.TrimSpace(где)) {
	case "имена", "имя", "name":
		// Именно name, а не kw. В kw лежат подслова идентификаторов на русском,
		// и латинского кода конструкции там нет: поиск «LEFTJOIN» по kw даёт
		// пусто, хотя документ shquery_ru#LEFTJOIN лежит в корпусе и находится
		// по полю name. Это был единственный путь к конструкциям языка запросов
		// по их кодовому имени — латынь в русском корпусе больше нигде не ищется.
		поля = []string{"name"}
	case "заголовки", "заголовок", "title":
		поля = []string{"title"}
	case "всё", "all":
		// уже полный набор
	case "текст", "body", "":
		// по умолчанию ищем и там, и там
	}

	// Каждое слово ищется отдельно, условия соединяются через ИЛИ.
	//
	// Смысл: оператор требует, чтобы все слова запроса нашлись в одном поле.
	// Спросишь «соединение временных таблиц» — и не получишь ничего, потому
	// что слова «временных» в корпусе нет, хотя справка про временные таблицы
	// есть и называется TempTablesManager. С ИЛИ лишнее слово расширяет выдачу,
	// а не обнуляет её, и документы с несколькими совпавшими словами всё равно
	// идут выше: BM25 складывает баллы по словам.
	слова := strings.Fields(strings.ToLower(q))
	if len(слова) > 8 {
		// Больше восьми слов запрос раздувается быстрее, чем становится точнее.
		слова = слова[:8]
	}
	условие := make([]string, 0, len(слова)*len(поля))
	for _, слово := range слова {
		дляСлова := make([]string, 0, len(поля))
		for i, поле := range поля {
			дляСлова = append(дляСлова,
				поле+" @"+strconv.Itoa(i+1)+"@ "+кавычка(слово))
		}
		условие = append(условие, "("+strings.Join(дляСлова, " OR ")+")")
	}
	// Вся цепочка ИЛИ оборачивается в скобки обязательно. Без них «AND src = …»
	// цепляется только к последнему члену цепочки — AND в SurrealQL связывается
	// крепче OR, — и фильтр корпуса молча перестаёт работать: запрос с
	// src = 'shquery_ru' отдавал документы из shcntx_ru. Ошибки не было, просто
	// в выдаче оказывалось не то, что просили.
	гдеУсловие := "(" + strings.Join(условие, " OR ") + ")"
	if корпус != "" {
		гдеУсловие += " AND src = " + кавычка(корпус)
	}

	// Подслова весят втрое: в kw лежат подслова идентификаторов, и это самый
	// точный сигнал. С равными весами первым выходило Поле.ЗначениеЗаполнения
	// вместо ЗначениеЗаполнено.
	баллы := make([]string, 0, len(поля))
	дополнительно := make([]string, 0, len(поля))
	for i, поле := range поля {
		балл := "search::score(" + strconv.Itoa(i+1) + ")"
		if поле == "kw" {
			балл += " * 3"
		}
		баллы = append(баллы, балл)
		// Смещения считает сам движок: ими же помечаются совпадения в
		// сниппете, вместо поиска подстроки в Go. У условия, по которому
		// документ не найден, смещений нет — это норма, не ошибка.
		//
		// Псевдонимы латиницей: кириллица в идентификаторах SurrealQL не
		// разбирается, и запрос падает на разборе, а не на данных.
		дополнительно = append(дополнительно,
			"search::offsets("+strconv.Itoa(i+1)+") AS off"+strconv.Itoa(i+1))
	}

	// Тело тянуть целиком нельзя: документы доходят до 80 тысяч символов, и
	// двадцать таких в ответе съедают контекст агента целиком. В отчёт
	// попадает только короткий кусок вокруг совпадения.
	return fmt.Sprintf(
		"SELECT src, path, name, title, since, section, kind, string::len(body) AS size, "+
			"%s AS score, %s, body FROM help_doc WHERE %s ORDER BY score DESC LIMIT %d",
		strings.Join(баллы, " + "), strings.Join(дополнительно, ", "),
		гдеУсловие, лимит)
}

// подсказкаКорпуса напоминает имена корпусов, когда фильтр ничего не дал.
// Без неё пустой ответ выглядит так, будто в справке нет такого слова.
func подсказкаКорпуса(корпус string) string {
	if корпус == "" {
		return ""
	}
	return " (корпус " + корпус + " — имена: shcntx_ru, shquery_ru, shlang_ru, shcntx_ru, dcsui_ru, 1cv8_ru)"
}

// смещение — границы одного совпадения, посчитанные движком.
type смещение struct {
	Начало int `json:"s"`
	Конец  int `json:"e"`
}

// смещенияДвижка — то, что вернул search::offsets: ключ по номеру искомого
// слова, значение — его вхождения. Ключ приходит строкой, поэтому в ответе
// это карта.
type смещенияДвижка map[string][]смещение

// сниппет собирает кусок текста вокруг совпадений, отмеченных движком.
//
// Позиции берутся из search::offsets, а не ищутся подстрокой в Go: анализатор
// режет текст на слова своими правилами, и наш поиск подстроки с ними не
// совпадал — находил не то место. Совпадения помечаются двумя вертикальными
// чертами, они читаются и в тексте, и в разметке.
//
// Два правила, без которых выдержка выходит мусором, оба проверены на живом
// теле.
//
// Первое: смещения измеряются в СИМВОЛАХ, а не в байтах. «соединение» — это
// 10 символов и 20 байт, и движок отдаёт 10. При нарезке байтами маркер
// попадал внутрь многобайтового символа, и в ответе выходило «Внутр||ннее»
// с битым символом. Поэтому номера символов переводятся в номера байтов.
//
// Второе: смещения передаются только того поля, по которому строится выдержка.
// search::offsets(N) считает позиции в поле условия N, а не в help_doc.body:
// смещения из условия по подсловам, применённые к телу, уезжают за его конец.
func сниппет(тело string, набор смещенияДвижка, длина int) string {
	if тело == "" {
		return ""
	}
	символыВБайтах := картаСимволов(тело)
	байт := func(номерСимвола int) int {
		if номерСимвола < 0 {
			return 0
		}
		if номерСимвола >= len(символыВБайтах) {
			return len(тело)
		}
		return символыВБайтах[номерСимвола]
	}

	все := make([]смещение, 0, 8)
	for _, вхождения := range набор {
		for _, с := range вхождения {
			с.Начало = байт(с.Начало)
			с.Конец = байт(с.Конец)
			// Границы проверяются и на всякий случай: смещения приходят извне,
			// и падать на них нельзя.
			if с.Начало < 0 {
				с.Начало = 0
			}
			if с.Конец > len(тело) {
				с.Конец = len(тело)
			}
			if с.Конец > с.Начало {
				все = append(все, с)
			}
		}
	}
	if len(все) == 0 {
		// Совпадений нет: показываем начало, а не пустоту.
		конец := длина
		if конец > len(тело) {
			конец = len(тело)
		}
		кусок := однострочное(тело[:конец])
		if конец < len(тело) {
			кусок += " …"
		}
		return кусок
	}

	// Первое совпадение задаёт, где показывать. Порядок вхождений движок не
	// гарантирует, поэтому сортируем.
	сортировка.Slice(все, func(i, j int) bool { return все[i].Начало < все[j].Начало })
	где := все[0].Начало
	// Начинаем с начала строки: обрыв посреди слова читается хуже.
	for где > 0 && где > 1 && тело[где-1] != '\n' {
		где--
	}
	начало := где - 60
	if начало < 0 {
		начало = 0
	}
	конец := где + длина
	if конец > len(тело) {
		конец = len(тело)
	}
	// Конец среза не должен резать многобайтовый символ пополам: в ответе
	// тогда появляется битый символ на границе.
	for конец > 0 && конец < len(тело) && !utf8.RuneStart(тело[конец]) {
		конец--
	}

	var кусок strings.Builder
	курсор := начало
	for _, с := range все {
		if с.Конец <= начало || с.Начало >= конец {
			continue
		}
		от := с.Начало
		if от < начало {
			от = начало
		}
		if от > курсор {
			кусок.WriteString(однострочное(тело[курсор:от]))
		}
		кусок.WriteString("||")
		кусок.WriteString(однострочное(тело[от:с.Конец]))
		кусок.WriteString("||")
		курсор = с.Конец
	}
	if курсор < конец {
		кусок.WriteString(однострочное(тело[курсор:конец]))
	}
	итог := кусок.String()
	if начало > 0 {
		итог = "… " + итог
	}
	if конец < len(тело) {
		итог += " …"
	}
	return итог
}

// картаСимволов даёт номер байта для каждого номера символа в тексте.
func картаСимволов(текст string) []int {
	карта := make([]int, 0, len(текст))
	for байт := range текст {
		карта = append(карта, байт)
	}
	return карта
}

// однострочное схлопывает переводы строк: сниппет читают в одну строку.
func однострочное(текст string) string {
	кусок := strings.ReplaceAll(текст, "\n", " ")
	кусок = strings.ReplaceAll(кусок, "\r", " ")
	return кусок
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

// cfgMethodSearch ищет методы по полнотексту тела.
func (г *Граф) cfgMethodSearch(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, err := mcp.Args(args).String("q", "")
	if err != nil || q == "" {
		return mcp.ErrorResult("q обязателен: слово для поиска в коде методов"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 20, 1, 100)

	условие := fmt.Sprintf(
		"SELECT name, body FROM cfg_method WHERE body @@ %s LIMIT %d", кавычка(q), limit)

	ответы, err := г.к.Выполнить(условие)
	if err != nil {
		// Fallback: если полнотекстовый поиск не работает, используем CONTAINS
		условие = fmt.Sprintf(
			"SELECT name, body FROM cfg_method WHERE body CONTAINS %s LIMIT %d", кавычка(q), limit)
		ответы, err = г.к.Выполнить(условие)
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

	var куски []string
	for _, м := range методы {
		фрагмент := м.Body
		if len(фрагмент) > 300 {
			фрагмент = фрагмент[:300] + "..."
		}
		куски = append(куски, fmt.Sprintf("### %s\n%s", м.Name, фрагмент))
	}
	return mcp.TextResult(strings.Join(куски, "\n\n")), nil
}

// cfgMethodSource достаёт текст метода.
//
// Сначала ищет тело в базе (поле body в cfg_method, заполняется при ingest).
// Если тело есть — возвращает его без обращения к файловой системе.
// Если нет (база старая или метод не загружен) — читает файл с диска.
func (г *Граф) cfgMethodSource(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	name, err := mcp.Args(args).String("name", "")
	if err != nil || name == "" {
		return mcp.ErrorResult("name обязателен: имя метода"), nil
	}

	// Попытка 1: тело из базы.
	куда := запись("cfg_method", name)
	ответы, err := г.к.Выполнить(fmt.Sprintf(
		"SELECT body FROM cfg_method WHERE id = %s", куда))
	if err == nil && len(ответы) > 0 {
		var строки []struct {
			Body string `json:"body"`
		}
		if json.Unmarshal(ответы[0].Result, &строки) == nil && len(строки) > 0 && строки[0].Body != "" {
			return mcp.TextResult(fmt.Sprintf("### %s\n\n%s", name, строки[0].Body)), nil
		}
	}

	// Попытка 2: чтение с диска (старый путь).
	if г.корень == "" {
		return mcp.ErrorResult(
			"Тело метода %s не найдено в базе, а сервер запущен без каталога " +
				"выгрузки. Перезапустите с -cfg <каталог> или перезагрузите базу (ingest).", name), nil
	}
	around, _ := mcp.Args(args).Int("around", 40, 0, 400)

	ответы2, err := г.к.Выполнить(fmt.Sprintf(
		"SELECT module, line FROM cfg_declaration WHERE method = %s ORDER BY module, line", куда))
	if err != nil {
		return mcp.ErrorResult("запрос не выполнен: %v", err), nil
	}
	var места []struct {
		Module string `json:"module"`
		Line   int    `json:"line"`
	}
	if len(ответы2) > 0 {
		_ = json.Unmarshal(ответы2[0].Result, &места)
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

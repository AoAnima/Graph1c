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
			Description: "Ищет объект конфигурации по имени, синониму или виду (без учёта регистра). " +
				"Возвращает вид, имя, ключ и счётчики. Если указан kind, q можно не задавать — " +
				"вернутся все объекты этого вида.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"q":     {Type: "string", Description: "Подстрока имени или синонима (необязательна при указанном kind)"},
					"kind":  {Type: "string", Description: "Вид объекта: Документ, Справочник, РегистрСведений…"},
					"limit": {Type: "integer", Description: "Сколько вернуть", Default: 20, Minimum: f(1), Maximum: f(200)},
				},
			},
			Handler: г.cfgObjectFind,
		},
		{
			Name:  "cfg_object_card",
			Title: "Карточка объекта со связями",
			Description: "Возвращает объект по ключу «Вид.Имя» вместе со входящими и " +
				"исходящими связями cfg_ref (реквизиты, ТЧ, движения), связями по вызовам cfg_use, " +
				"а также что сам объект читает запросами и кто читает его.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":   {Type: "string", Description: "Ключ вида: Документ.ЗаказПокупателя"},
					"via":   {Type: "string", Description: "Фильтр вида связи: Реквизит, РеквизитТЧ, Измерение, Ресурс, ТабличнаяЧасть, Движение или вызов"},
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
				"вызова, поэтому сверху оказываются самые используемые. Имя можно дать " +
				"с квалификатором (Документ.ЗаказНаРаскрой.ОбработкаЗаполнения, " +
				"ОбщийМодуль.Имя.Метод или Модуль.Метод): префикс становится фильтром " +
				"object/module, а поиск идёт по короткому имени.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"q":      {Type: "string", Description: "Имя метода или его часть; можно с квалификатором"},
					"object": {Type: "string", Description: "Фильтр по объекту-владельцу модулей: Документ.ЗаказПокупателя"},
					"module": {Type: "string", Description: "Фильтр по пути/имени модуля: Documents/ЗаказПокупателя/Ext/ObjectModule.bsl"},
					"limit":  {Type: "integer", Description: "Сколько вернуть", Default: 20, Minimum: f(1), Maximum: f(200)},
				},
				Required: []string{"q"},
			},
			Handler: г.cfgMethodFind,
		},
		{
			Name:  "cfg_method_card",
			Title: "Карточка метода",
			Description: "Возвращает метод по имени: число мест вызова, где он объявлен " +
				"(объект, модуль, строка, вид), кто его вызывает и к каким событиям/командам " +
				"форм он привязан. Если одноимённых объявлений несколько и не задан " +
				"object/module, по умолчанию отдаётся компактная сводка владельцев, " +
				"примеров и подсказка; полный список — full=true или явный limit.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name":   {Type: "string", Description: "Имя метода; можно с квалификатором вида Документ.ЗаказПокупателя.ОбработкаЗаполнения"},
					"object": {Type: "string", Description: "Фильтр по объекту-владельцу модулей"},
					"module": {Type: "string", Description: "Фильтр по пути/имени модуля"},
					"full":   {Type: "boolean", Description: "Показать полный список объявлений без сводки", Default: false},
					"limit":  {Type: "integer", Description: "Сколько объявлений и вызывающих модулей показать", Default: 30, Minimum: f(1), Maximum: f(500)},
				},
				Required: []string{"name"},
			},
			Handler: г.cfgMethodCard,
		},
		{
			Name:  "cfg_method_neighbors",
			Title: "Соседи метода по вызовам",
			Description: "Кто вызывает метод и кого вызывает он сам, с числом рёбер. " +
				"Можно ограничить по object или module, чтобы не смешивать одноимённые " +
				"методы разных объектов (например, ОбработкаПроведения).",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name":   {Type: "string", Description: "Имя метода"},
					"object": {Type: "string", Description: "Фильтр по объекту-владельцу модуля: Документ.ЗаказПокупателя"},
					"module": {Type: "string", Description: "Фильтр по пути модуля: Documents/ЗаказПокупателя/Ext/ObjectModule.bsl"},
					"limit":  {Type: "integer", Description: "Сколько с каждой стороны", Default: 30, Minimum: f(1), Maximum: f(500)},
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
			Name:  "cfg_object_code",
			Title: "Методы, шапки и вызовы объекта",
			Description: "Возвращает объявленные процедуры и функции объекта (или одного модуля) " +
				"компактно, по модулям: имя, вид, диапазон строк, Экспорт, метки #задача, " +
				"привязку к форме и комментарий-шапку. full=true — прежний JSON с сигнатурами " +
				"и списками внутренних/внешних вызовов. Ответ ограничен limit (total/shown/truncated).",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":         {Type: "string", Description: "Ключ вида: Документ.ЗаказПокупателя или ОбщийМодуль.ОбщегоНазначения"},
					"module":      {Type: "string", Description: "Опциональный фильтр по пути/имени модуля: ObjectModule.bsl"},
					"export_only": {Type: "boolean", Description: "Показывать только экспортные методы", Default: false},
					"full":        {Type: "boolean", Description: "Вернуть JSON с сигнатурами, комментариями и вызовами", Default: false},
					"limit":       {Type: "integer", Description: "Сколько методов вернуть", Default: 200, Minimum: f(1), Maximum: f(1000)},
				},
				Required: []string{"key"},
			},
			Handler: г.cfgObjectCode,
		},
		{
			Name:  "cfg_object_queries",
			Title: "Запросы и схемы СКД объекта",
			Description: "Возвращает все запросы объекта из модулей (.bsl) и макетов СКД (Template.xml): " +
				"таблицы-источники, параметры/поля/ресурсы СКД и текст запросов (с предпросмотром или целиком при full=true).",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":    {Type: "string", Description: "Ключ объекта: Отчет.АнализДоступностиТоваровНаСкладах или Отчеты.ДиаграммаСостоянияЭДО"},
					"source": {Type: "string", Description: "Фильтр источника: bsl или skd (по умолчанию все)"},
					"full":   {Type: "boolean", Description: "Вернуть полный текст SQL без обрезки", Default: false},
					"limit":  {Type: "integer", Description: "Сколько запросов вернуть", Default: 20, Minimum: f(1), Maximum: f(100)},
				},
				Required: []string{"key"},
			},
			Handler: г.cfgObjectQueries,
		},
		{
			Name:  "cfg_object_summary",
			Title: "Сводный паспорт работы объекта (за 1 вызов)",
			Description: "Компактный паспорт объекта (Отчёт, Обработка, Документ, Справочник, " +
				"Регистр, ОбщийМодуль): назначение, состав (реквизиты, ТЧ, измерения, ресурсы, формы, " +
				"значения перечислений), движения и ввод на основании из cfg_ref, доработки #задача, " +
				"запросы/читателей и карту методов. По умолчанию mode=brief с бюджетом 6000 символов; " +
				"mode=full — до 30000 и включает права/RLS, события форм и виртуальные таблицы. " +
				"Секции выбираются через sections. Состав полный по видам (total/shown/truncated, Kinds); " +
				"источник истины состава — cfg_object_members. format=json отдаёт отфильтрованные секции без бюджета.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":       {Type: "string", Description: "Ключ объекта: Отчеты.АнализДоступностиТоваровНаСкладах, Обработка.АРМ_Логист, Документ.ЗаказПокупателя"},
					"mode":      {Type: "string", Enum: []string{"brief", "full"}, Description: "brief — компактный бюджет 6000 символов; full — до 30000 и все секции", Default: "brief"},
					"sections":  {Type: "string", Description: "Список секций через запятую/пробел: object, movements, movers, based_on, special, members, refs, use, queries, readers, modules, tasks, methods, std_attrs, virt_tables, form_events, rights"},
					"limit":     {Type: "integer", Description: "Ограничение строк/элементов в секциях связей, состава и методов", Default: 40, Minimum: f(1), Maximum: f(500)},
					"max_chars": {Type: "integer", Description: "Бюджет ответа в символах (0 — 6000 для brief, 30000 для full)", Minimum: f(0), Maximum: f(200000)},
					"format":    {Type: "string", Enum: []string{"md", "json"}, Description: "md — Markdown с бюджетом; json — структура с выбранными секциями без обрезки", Default: "md"},
				},
				Required: []string{"key"},
			},
			Handler: г.cfgObjectSummary,
		},
		{
			Name:  "cfg_module_source",
			Title: "Фрагмент файла модуля .bsl",
			Description: "Читает произвольный диапазон строк из файла .bsl в выгрузке (-cfg). " +
				"Нужен, чтобы посмотреть место вызова по path и line из cfg_method_usage " +
				"или код в теле модуля вне процедур.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"path":   {Type: "string", Description: "Путь модуля относительно выгрузки: Documents/ЗаказПокупателя/Ext/ObjectModule.bsl"},
					"line":   {Type: "integer", Description: "Центральная строка (если задан диапазон around)", Minimum: f(1)},
					"around": {Type: "integer", Description: "Строк до и после line", Default: 25, Minimum: f(0), Maximum: f(200)},
					"from":   {Type: "integer", Description: "Начальная строка (вместо line/around)", Minimum: f(1)},
					"to":     {Type: "integer", Description: "Конечная строка (макс. 400 строк за вызов)", Minimum: f(1)},
				},
				Required: []string{"path"},
			},
			Handler: г.cfgModuleSource,
		},
		{
			Name:  "cfg_doc_flow",
			Title: "Паспорт документа или регистра",
			Description: "Сводная картина документа или регистра за один вызов: движения по регистрам " +
				"и регистраторы (из cfg_ref, без XML), ввод на основании, состав (реквизиты, ТЧ, " +
				"измерения, ресурсы, формы), ссылки, кто читает запросами, доработки #задача и методы. " +
				"По умолчанию mode=brief (бюджет 6000) с секциями movements и movers; mode=full — до 30000 " +
				"и права/RLS, события форм, виртуальные таблицы. Секции — через sections; " +
				"format=json отдаёт выбранные секции без бюджета.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":       {Type: "string", Description: "Ключ объекта: Документ.ЗаказПокупателя или РегистрНакопления.ТоварыНаСкладах"},
					"mode":      {Type: "string", Enum: []string{"brief", "full"}, Description: "brief — компактный бюджет 6000 символов; full — до 30000 и все секции", Default: "brief"},
					"sections":  {Type: "string", Description: "Список секций через запятую/пробел: object, movements, movers, based_on, special, members, refs, use, queries, readers, modules, tasks, methods, std_attrs, virt_tables, form_events, rights"},
					"limit":     {Type: "integer", Description: "Ограничение строк в секциях связей, состава и методов", Default: 40, Minimum: f(1), Maximum: f(500)},
					"max_chars": {Type: "integer", Description: "Бюджет ответа в символах (0 — 6000 для brief, 30000 для full)", Minimum: f(0), Maximum: f(200000)},
					"format":    {Type: "string", Enum: []string{"md", "json"}, Description: "md — Markdown с бюджетом; json — структура с выбранными секциями без обрезки", Default: "md"},
				},
				Required: []string{"key"},
			},
			Handler: г.cfgDocFlow,
		},
		{
			Name:  "cfg_method_source",
			Title: "Исходный текст метода",
			Description: "Возвращает исходный текст метода с номерами строк из файла выгрузки (-cfg) " +
				"или очищенное тело из базы без -cfg. В заголовке всегда line_start, line_end, " +
				"total_lines, truncated и view. Короткий метод (≤120 строк и ≤10 тыс. символов) " +
				"отдаётся целиком; длинный — первыми 120 строками/10 тыс. символов с явным truncated " +
				"и подсказками full=true, from/to или view=outline (сигнатура, директива, комментарий, " +
				"задачи, внутренние/внешние вызовы). При нескольких одноимённых объявлениях без " +
				"object/module — компактный список объявлений. Для точного исходника с комментариями " +
				"и литералами нужен -cfg.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name":   {Type: "string", Description: "Имя метода; можно с квалификатором Документ.ЗаказПокупателя.ОбработкаЗаполнения"},
					"object": {Type: "string", Description: "Фильтр по объекту-владельцу модуля: Документ.ЗаказПокупателя"},
					"module": {Type: "string", Description: "Фильтр по пути модуля: Documents/ЗаказПокупателя/Ext/ObjectModule.bsl"},
					"view":   {Type: "string", Enum: []string{"body", "outline"}, Description: "body — текст метода; outline — паспорт: сигнатура, директива, комментарий, задачи, вызовы", Default: "body"},
					"from":   {Type: "integer", Description: "Начальная строка метода (вместе с to); для длинных методов — окно", Minimum: f(0)},
					"to":     {Type: "integer", Description: "Конечная строка метода", Minimum: f(0)},
					"full":   {Type: "boolean", Description: "Полный текст метода (защитный потолок 1000 строк / 50 тыс. символов)", Default: false},
					"around": {Type: "integer", Description: "Устаревшее, оставлено для совместимости; диапазон задавайте from/to", Default: 0, Minimum: f(0), Maximum: f(400)},
				},
				Required: []string{"name"},
			},
			Handler: г.cfgMethodSource,
		},
		{
			Name:  "cfg_method_search",
			Title: "Поиск по телам методов",
			Description: "Поиск методов по коду, имени и комментариям-шапкам. mode=word (по умолчанию) — " +
				"полнотекстовый по body плюс поиск по имени; если FTS ничего не нашёл, автоматически " +
				"переключается на substring и сообщает режим. mode=substring — подстрока по имени/телу. " +
				"mode=identifier — разбивает идентификатор по CamelCase (СрезПоследних → срез, последних) " +
				"и ищет по имени, телу, комментариям и сигнатурам. Возвращает владельца, модуль, строку " +
				"совпадения и сниппет ±context_lines; ответ ограничен max_chars и limit (total/shown/truncated).",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"q":             {Type: "string", Description: "Слово, подстрока или идентификатор для поиска в коде методов"},
					"mode":          {Type: "string", Enum: []string{"word", "substring", "identifier"}, Description: "word — FTS по телу с fallback на substring; substring — подстрока; identifier — подслова CamelCase", Default: "word"},
					"object":        {Type: "string", Description: "Фильтр по объекту-владельцу модулей"},
					"module":        {Type: "string", Description: "Фильтр по пути/имени модуля"},
					"context_lines": {Type: "integer", Description: "Строк контекста до и после совпадения в сниппете", Default: 3, Minimum: f(0), Maximum: f(10)},
					"max_chars":     {Type: "integer", Description: "Бюджет Markdown-ответа в символах", Default: 5000, Minimum: f(500), Maximum: f(20000)},
					"limit":         {Type: "integer", Description: "Сколько методов вернуть", Default: 20, Minimum: f(1), Maximum: f(100)},
				},
				Required: []string{"q"},
			},
			Handler: г.cfgMethodSearch,
		},
		{
			Name:  "cfg_method_usage",
			Title: "Где объявлен метод и где вызывается",
			Description: "Первый вопрос при разборе вызова: где процедура или функция объявлена " +
				"(объект, модуль, строка) и все места, где она вызывается, с объектом, модулем, " +
				"строкой и вызывающим методом (caller), плюс привязка к событиям/командам форм. " +
				"Имя можно дать с квалификатором вида Документ.ЗаказПокупателя.ОбработкаЗаполнения " +
				"или ОбщийМодуль.Имя.Метод: он становится фильтром object/module. При нескольких " +
				"одноимённых объявлениях без фильтра и явного limit — компактная сводка владельцев " +
				"и примеров; full=true или явный limit — полный список.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name":   {Type: "string", Description: "Имя метода; можно с квалификатором"},
					"object": {Type: "string", Description: "Фильтр по объекту-владельцу модулей"},
					"module": {Type: "string", Description: "Фильтр по пути/имени модуля"},
					"full":   {Type: "boolean", Description: "Показать полный список объявлений и мест вызова", Default: false},
					"limit":  {Type: "integer", Description: "Сколько мест вызова показать", Default: 100, Minimum: f(1), Maximum: f(2000)},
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
				"на кого ссылается он, кого вызывает и кто вызывает его. Ограничивается max_edges.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":       {Type: "string", Description: "Ключ объекта: Документ.ЗаказПокупателя"},
					"depth":     {Type: "integer", Description: "На сколько шагов отойти от объекта", Default: 2, Minimum: f(1), Maximum: f(3)},
					"direction": {Type: "string", Description: "both — обе стороны, in — кто ссылается, out — на кого ссылается", Default: "both"},
					"kind":      {Type: "string", Description: "ref — только связи по реквизитам, use — только вызовы, пусто — все", Default: ""},
					"max_edges": {Type: "integer", Description: "Максимум рёбер в ответе (защита от переполнения на объектах-хабах)", Default: 200, Minimum: f(1), Maximum: f(1000)},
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
				"реквизиты, реквизиты ТЧ, измерения, ресурсы, табличные части, формы, значения " +
				"перечислений с типами и синонимами, сгруппированно по видам и компактно; " +
				"total/shown/truncated показываются явно, full=true — JSON object/members/referenced_by. " +
				"Это источник истины по составу для cfg_object_summary. С member — обратный поиск: " +
				"у каких объектов есть реквизит или измерение с таким именем.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":    {Type: "string", Description: "Ключ вида: Документ.ЗаказПокупателя"},
					"member": {Type: "string", Description: "Имя реквизита, измерения или ресурса — ищется по всей конфигурации"},
					"full":   {Type: "boolean", Description: "Вернуть JSON object/members/referenced_by без группировки (при key)", Default: false},
					"limit":  {Type: "integer", Description: "Сколько членов показать на вид при key (по умолчанию 500) или объектов при member (50)", Default: 500, Minimum: f(1), Maximum: f(500)},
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
		{
			Name:  "cfg_role_rights",
			Title: "Права ролей и RLS по объекту или роли",
			Description: "Возвращает права (Read, Insert, Update, Delete, Posting и др.) и ограничения доступа " +
				"на уровне записей (RLS / restrictionByCondition) из Rights.xml. " +
				"Можно искать по объекту (какие роли и как к нему пускают), по роли (к каким объектам есть доступ) " +
				"или отобрать все записи с RLS (only_rls=true).",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"object":   {Type: "string", Description: "Ключ объекта: Документ.ПеремещениеТоваров или Справочник.Контрагенты"},
					"role":     {Type: "string", Description: "Имя или ключ роли: АдресноеХранение или Роль.АдресноеХранение"},
					"right":    {Type: "string", Description: "Фильтр по разрешённому праву: Read, Update, Delete, Posting…"},
					"only_rls": {Type: "boolean", Description: "Показать только объекты/роли с условиями RLS", Default: false},
					"limit":    {Type: "integer", Description: "Сколько записей вернуть", Default: 60, Minimum: f(1), Maximum: f(500)},
				},
			},
			Handler: г.cfgRoleRights,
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
func (г *Граф) выполнить(ctx context.Context, шаги ...шаг) *mcp.ToolResult {
	var части []string
	for _, ш := range шаги {
		части = append(части, ш.текст)
	}
	ответы, err := г.к.ВыполнитьКонтекст(ctx, strings.Join(части, ";\n"))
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
	return store.Запись(таблица, ключ)
}

var синонимыВида = map[string]string{
	"отчет":                   "Отчёт",
	"отчёт":                   "Отчёт",
	"отчеты":                  "Отчёт",
	"отчёты":                  "Отчёт",
	"документ":                "Документ",
	"документы":               "Документ",
	"справочник":              "Справочник",
	"справочники":             "Справочник",
	"перечисление":            "Перечисление",
	"перечисления":            "Перечисление",
	"обработка":               "Обработка",
	"обработки":               "Обработка",
	"регистрнакопления":       "РегистрНакопления",
	"регистрынакопления":      "РегистрНакопления",
	"регистрсведений":         "РегистрСведений",
	"регистрысведений":        "РегистрСведений",
	"регистррасчета":          "РегистрРасчёта",
	"регистррасчёта":          "РегистрРасчёта",
	"регистрырасчета":         "РегистрРасчёта",
	"регистрырасчёта":         "РегистрРасчёта",
	"регистрбухгалтерии":      "РегистрБухгалтерии",
	"регистрыбухгалтерии":     "РегистрБухгалтерии",
	"общиймодуль":             "ОбщийМодуль",
	"общиемодули":             "ОбщийМодуль",
	"подсистема":              "Подсистема",
	"подсистемы":              "Подсистема",
	"роль":                    "Роль",
	"роли":                    "Роль",
	"константа":               "Константа",
	"константы":               "Константа",
	"подписканасобытие":       "ПодпискаНаСобытие",
	"подпискинасобытие":       "ПодпискаНаСобытие",
	"регламентноезадание":     "РегламентноеЗадание",
	"регламентныезадания":     "РегламентноеЗадание",
	"журналдокументов":        "ЖурналДокументов",
	"журналыдокументов":       "ЖурналДокументов",
	"бизнеспроцесс":           "БизнесПроцесс",
	"бизнеспроцессы":          "БизнесПроцесс",
	"задача":                  "Задача",
	"задачи":                  "Задача",
	"плановидовхарактеристик": "ПланВидовХарактеристик",
	"планывидовхарактеристик": "ПланВидовХарактеристик",
	"плансчетов":              "ПланСчетов",
	"планысчетов":             "ПланСчетов",
	"планобмена":              "ПланОбмена",
	"планыобмена":             "ПланОбмена",
	"определяемыйтип":         "ОпределяемыйТип",
	"определяемыетипы":        "ОпределяемыйТип",
	"общийреквизит":           "ОбщийРеквизит",
	"общиереквизиты":          "ОбщийРеквизит",
	"функциональнаяопция":     "ФункциональнаяОпция",
	"функциональныеопции":     "ФункциональнаяОпция",
}

// нормализоватьВид приводит вид объекта к каноническому виду в базе
// (например: «Отчет» / «Отчеты» → «Отчёт», «Документы» → «Документ»).
func нормализоватьВид(вид string) string {
	v := strings.TrimSpace(вид)
	if v == "" {
		return ""
	}
	if канон, ок := синонимыВида[strings.ToLower(v)]; ок {
		return канон
	}
	return v
}

// нормализоватьКлюч приводит префикс ключа «Вид.Имя» к каноническому виду
// (например: «Отчеты.АнализДоступностиТоваровНаСкладах» → «Отчёт.АнализДоступностиТоваровНаСкладах»).
func нормализоватьКлюч(ключ string) string {
	k := strings.TrimSpace(ключ)
	вид, остаток, ок := strings.Cut(k, ".")
	if !ок {
		return k
	}
	return нормализоватьВид(вид) + "." + остаток
}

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
	"path/filepath"
	сортировка "sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"graph1c/internal/cfgdump"
	"graph1c/internal/mcp"
	"graph1c/internal/store"
	"graph1c/internal/textproc"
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
			Description: "Возвращает объявленные процедуры и функции объекта (или одного модуля): " +
				"имя, вид, диапазон строк (line..end_line, размер lines), Экспорт, директиву, " +
				"комментарий-шапку, метки #задача, сигнатуру и вызываемые методы (внутренние и внешние).",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":         {Type: "string", Description: "Ключ вида: Документ.ЗаказПокупателя или ОбщийМодуль.ОбщегоНазначения"},
					"module":      {Type: "string", Description: "Опциональный фильтр по пути/имени модуля: ObjectModule.bsl"},
					"export_only": {Type: "boolean", Description: "Показывать только экспортные методы", Default: false},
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
			Description: "Объясняющий паспорт для любого объекта (Отчёт, Обработка, Документ, Справочник, " +
				"Регистр, ОбщийМодуль): назначение и подсистемы, реквизиты/ТЧ/измерения/формы/СКД, " +
				"читаемые запросами и СКД таблицы (без полного SQL), доработки #задача, связи cfg_ref/cfg_use " +
				"и компактная карта методов (размеры, шапки, Экспорт, кто кого вызывает).",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":   {Type: "string", Description: "Ключ объекта: Отчеты.АнализДоступностиТоваровНаСкладах, Обработка.АРМ_Логист, Документ.ЗаказПокупателя"},
					"limit": {Type: "integer", Description: "Ограничение строк в секциях связей и методов", Default: 40, Minimum: f(1), Maximum: f(200)},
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
			Description: "Сводная картина за один вызов: движения документа по регистрам " +
				"(или какие документы двигают регистр), табличные части/измерения/ресурсы, " +
				"ссылки, ввод на основании (BasedOn из XML), доработки с #задача, кто читает " +
				"объект запросами и ключевые обработчики.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"key":   {Type: "string", Description: "Ключ объекта: Документ.ЗаказПокупателя или РегистрНакопления.ТоварыНаСкладах"},
					"limit": {Type: "integer", Description: "Ограничение строк в секциях связей", Default: 40, Minimum: f(1), Maximum: f(200)},
				},
				Required: []string{"key"},
			},
			Handler: г.cfgDocFlow,
		},
		{
			Name:  "cfg_method_source",
			Title: "Исходный текст метода",
			Description: "Возвращает исходный текст метода с номерами строк, комментариями и " +
				"литералами из файла выгрузки (-cfg). Для одноимённых методов можно уточнить " +
				"object или module. Если сервер запущен без -cfg — берёт очищенное тело из базы.",
			InputSchema: &mcp.Schema{
				Type: "object",
				Properties: map[string]*mcp.Prop{
					"name":   {Type: "string", Description: "Имя метода"},
					"object": {Type: "string", Description: "Ключ объекта: Документ.ЗаказПокупателя"},
					"module": {Type: "string", Description: "Путь модуля: Documents/ЗаказПокупателя/Ext/ObjectModule.bsl"},
					"around": {Type: "integer", Description: "Ограничение строк (0 — метод целиком при чтении с диска)", Default: 40, Minimum: f(0), Maximum: f(400)},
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
	return fmt.Sprintf("type::record(%s, %s)", кавычка(таблица), кавычка(ключ))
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

// cfgObjectFind ищет объект по подстроке имени или синонима (без учёта регистра).
// При заданном kind подстрока q может быть пустой — вернутся все объекты вида.
func (г *Граф) cfgObjectFind(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, _ := mcp.Args(args).String("q", "")
	вид, _ := mcp.Args(args).String("kind", "")
	вид = нормализоватьВид(вид)
	if q == "" && вид == "" {
		return mcp.ErrorResult("нужен q (подстрока имени/синонима) или kind (вид объекта)"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 20, 1, 200)

	if q == "" {
		return г.выполнить(ctx, шаг{"объекты", fmt.Sprintf(
			"SELECT key, type, name, syn, in_count, out_count, modules, defined, calls "+
				"FROM cfg_object WHERE type = %s ORDER BY calls DESC, name LIMIT %d",
			кавычка(вид), limit)}), nil
	}

	var где string
	if вид != "" {
		где = " WHERE type = " + кавычка(вид)
	}
	var все []struct {
		Key      string `json:"key"`
		Type     string `json:"type"`
		Name     string `json:"name"`
		Syn      string `json:"syn"`
		InCount  int    `json:"in_count"`
		OutCount int    `json:"out_count"`
		Modules  int    `json:"modules"`
		Defined  int    `json:"defined"`
		Calls    int    `json:"calls"`
	}
	if err := г.к.ЗначениеКонтекст(ctx,
		"SELECT key, type, name, syn, in_count, out_count, modules, defined, calls FROM cfg_object"+где,
		&все); err != nil {
		return mcp.ErrorResult("поиск объектов: %v", err), nil
	}
	type совпадение struct {
		Score    int    `json:"score"`
		Key      string `json:"key"`
		Type     string `json:"type"`
		Name     string `json:"name"`
		Syn      string `json:"syn,omitempty"`
		InCount  int    `json:"in_count"`
		OutCount int    `json:"out_count"`
		Modules  int    `json:"modules"`
		Defined  int    `json:"defined"`
		Calls    int    `json:"calls"`
	}
	найдено := make([]совпадение, 0, limit)
	for _, о := range все {
		sc := textproc.ОценкаСовпадения(q, о.Key, о.Name, о.Syn)
		if sc <= 0 {
			continue
		}
		найдено = append(найдено, совпадение{
			Score: sc, Key: о.Key, Type: о.Type, Name: о.Name, Syn: о.Syn,
			InCount: о.InCount, OutCount: о.OutCount, Modules: о.Modules,
			Defined: о.Defined, Calls: о.Calls,
		})
	}
	сортировка.Slice(найдено, func(i, j int) bool {
		if найдено[i].Score != найдено[j].Score {
			return найдено[i].Score > найдено[j].Score
		}
		if найдено[i].Calls != найдено[j].Calls {
			return найдено[i].Calls > найдено[j].Calls
		}
		return найдено[i].Name < найдено[j].Name
	})
	if len(найдено) > limit {
		найдено = найдено[:limit]
	}
	b, _ := json.MarshalIndent(найдено, "", "  ")
	return mcp.TextResult(fmt.Sprintf("### объекты (%d)\n%s", len(найдено), b)), nil
}

// cfgObjectCard отдаёт объект и его связи в обе стороны (cfg_ref, cfg_use и запросы).
func (г *Граф) cfgObjectCard(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Документ.ЗаказПокупателя"), nil
	}
	key = нормализоватьКлюч(key)
	limit, _ := mcp.Args(args).Int("limit", 40, 1, 500)
	через, _ := mcp.Args(args).String("via", "")
	куда := запись("cfg_object", key)

	шаги := []шаг{
		{"объект", fmt.Sprintf(
			"SELECT key, type, name, syn, in_count, out_count, defined, calls "+
				"FROM cfg_object WHERE key = %s", кавычка(key))},
	}

	нижVia := strings.ToLower(strings.TrimSpace(через))
	толькоВызовы := нижVia == "вызов" || нижVia == "use"

	if !толькоВызовы {
		отбор := ""
		if через != "" {
			отбор = " AND via = " + кавычка(через)
		}
		шаги = append(шаги,
			шаг{"кто ссылается на объект (cfg_ref)", fmt.Sprintf(
				"SELECT in.key AS owner, via, name AS member FROM cfg_ref "+
					"WHERE out = %s%s ORDER BY owner, via LIMIT %d", куда, отбор, limit)},
			шаг{"на кого ссылается объект (cfg_ref)", fmt.Sprintf(
				"SELECT out.key AS target, via, name AS member FROM cfg_ref "+
					"WHERE in = %s%s ORDER BY target, via LIMIT %d", куда, отбор, limit)},
		)
	}

	if через == "" || толькоВызовы {
		шаги = append(шаги,
			шаг{"кто вызывает код объекта (cfg_use)", fmt.Sprintf(
				"SELECT in.key AS caller, via, places FROM cfg_use "+
					"WHERE out = %s ORDER BY places DESC, caller LIMIT %d", куда, limit)},
			шаг{"кого вызывает объект (cfg_use)", fmt.Sprintf(
				"SELECT out.key AS callee, via, places FROM cfg_use "+
					"WHERE in = %s ORDER BY places DESC, callee LIMIT %d", куда, limit)},
		)
	}

	рез := г.выполнить(ctx, шаги...)
	if через != "" || рез.IsError || len(рез.Content) == 0 {
		return рез, nil
	}
	var доп []string
	var предупреждения []string
	читает, сбой := г.чтоЧитаетОбъектЗапросами(ctx, key, limit)
	if len(читает) > 0 {
		b, _ := json.MarshalIndent(читает, "", "  ")
		доп = append(доп, fmt.Sprintf("### что читает объект запросами (cfg_query_text)\n%s", b))
	}
	предупреждения = append(предупреждения, строкиОшибки(сбой)...)
	читатели, сбой := г.ктоЧитаетОбъектЗапросами(ctx, key, limit)
	if len(читатели) > 0 {
		b, _ := json.MarshalIndent(читатели, "", "  ")
		доп = append(доп, fmt.Sprintf("### кто читает объект запросами (cfg_query_text)\n%s", b))
	}
	предупреждения = append(предупреждения, строкиОшибки(сбой)...)
	if блок := секцияПредупреждений(предупреждения); блок != "" {
		доп = append(доп, блок)
	}
	if len(доп) > 0 {
		рез.Content[0].Text = рез.Content[0].Text + "\n\n" + strings.Join(доп, "\n\n")
	}
	return рез, nil
}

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

// cfgObjectModules перечисляет модули объекта.
func (г *Граф) cfgObjectModules(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Документ.ЗаказПокупателя"), nil
	}
	key = нормализоватьКлюч(key)
	куда := запись("cfg_object", key)
	return г.выполнить(ctx, шаг{"модули", fmt.Sprintf(
		"SELECT path, kind, name, hash FROM cfg_module WHERE owner = %s "+
			"ORDER BY kind, path", куда)}), nil
}

// ребро — одна связь в графе зависимостей.
type ребро struct {
	От    string `json:"from"`
	Куда  string `json:"to"`
	Через string `json:"via"`
	Имя   string `json:"name,omitempty"`
	Места int    `json:"places,omitempty"`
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
	key = нормализоватьКлюч(key)
	глубина, _ := mcp.Args(args).Int("depth", 2, 1, 3)
	направление, _ := mcp.Args(args).String("direction", "both")
	вид, _ := mcp.Args(args).String("kind", "")
	максРёбер, _ := mcp.Args(args).Int("max_edges", 200, 1, 1000)

	посещено := map[string]bool{key: true}
	узлы := []string{key}
	var рёбра []ребро
	фронт := []string{key}
	обрезан := false

	добавитьРёбра := func(кандидаты []ребро) {
		for _, р := range кандидаты {
			if len(рёбра) >= максРёбер {
				обрезан = true
				return
			}
			рёбра = append(рёбра, р)
		}
	}

	for шаг := 0; шаг < глубина && len(фронт) > 0 && !обрезан; шаг++ {
		// Формируем условие OR по записям фронта: SurrealDB плохо оптимизирует
		// IN [список], а OR по индексу in/out работает быстро (проверено:
		// 2-шаговый обход 65 с → 0.5 с).
		условияIn := make([]string, 0, len(фронт))
		условияOut := make([]string, 0, len(фронт))
		for _, к := range фронт {
			rec := запись("cfg_object", к)
			условияIn = append(условияIn, "in = "+rec)
			условияOut = append(условияOut, "out = "+rec)
		}
		условиеIn := strings.Join(условияIn, " OR ")
		условиеOut := strings.Join(условияOut, " OR ")

		до := len(рёбра)

		// Все выборки уровня независимы, поэтому идут одним пакетом: одно
		// обращение к базе вместо четырёх. Порядок операторов сохраняется —
		// от него зависит порядок рёбер в ответе.
		type выборка struct {
			таблица     string
			направление string
			вид         string
			запрос      string
		}
		var выборки []выборка
		if вид != "use" && (направление == "both" || направление == "out") {
			выборки = append(выборки, выборка{
				таблица: "cfg_ref", направление: "out", вид: "ref",
				запрос: fmt.Sprintf(
					"SELECT in.key AS from, out.key AS to, via, name FROM cfg_ref WHERE %s LIMIT %d",
					условиеIn, максРёбер),
			})
		}
		if вид != "use" && (направление == "both" || направление == "in") {
			выборки = append(выборки, выборка{
				таблица: "cfg_ref", направление: "in", вид: "ref",
				запрос: fmt.Sprintf(
					"SELECT in.key AS from, out.key AS to, via, name FROM cfg_ref WHERE %s LIMIT %d",
					условиеOut, максРёбер),
			})
		}
		if вид != "ref" && (направление == "both" || направление == "out") {
			выборки = append(выборки, выборка{
				таблица: "cfg_use", направление: "out", вид: "use",
				запрос: fmt.Sprintf(
					"SELECT in.key AS from, out.key AS to, via, places FROM cfg_use WHERE %s LIMIT %d",
					условиеIn, максРёбер),
			})
		}
		if вид != "ref" && (направление == "both" || направление == "in") {
			выборки = append(выборки, выборка{
				таблица: "cfg_use", направление: "in", вид: "use",
				запрос: fmt.Sprintf(
					"SELECT in.key AS from, out.key AS to, via, places FROM cfg_use WHERE %s LIMIT %d",
					условиеOut, максРёбер),
			})
		}
		if len(выборки) == 0 {
			break
		}
		запросы := make([]string, 0, len(выборки))
		for _, в := range выборки {
			запросы = append(запросы, в.запрос)
		}
		ответы, ошибкаОбхода := г.к.ВыполнитьКонтекст(ctx, strings.Join(запросы, ";\n"))
		if ошибкаОбхода != nil {
			return mcp.ErrorResult("обход графа: %v", ошибкаОбхода), nil
		}
		if len(ответы) < len(выборки) {
			return mcp.ErrorResult("обход графа: база вернула %d ответов вместо %d",
				len(ответы), len(выборки)), nil
		}
		for i, в := range выборки {
			if обрезан {
				break
			}
			var строки []struct {
				От    string `json:"from"`
				Куда  string `json:"to"`
				Через string `json:"via"`
				Имя   string `json:"name"`
				Места int    `json:"places"`
			}
			if err := json.Unmarshal(ответы[i].Result, &строки); err != nil {
				return mcp.ErrorResult("обход %s (%s): %v", в.таблица, в.направление, err), nil
			}
			буф := make([]ребро, 0, len(строки))
			for _, с := range строки {
				буф = append(буф, ребро{
					От: с.От, Куда: с.Куда, Через: с.Через,
					Имя: с.Имя, Места: с.Места, Вид: в.вид,
				})
			}
			добавитьРёбра(буф)
		}

		// Собираем новые узлы для следующего уровня из добавленных рёбер.
		следующий := make([]string, 0, len(рёбра)-до)
		for _, р := range рёбра[до:] {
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
		return mcp.ErrorResult("сериализация узлов: %v", err), nil
	}
	рёбраJSON, err := json.MarshalIndent(рёбра, "", "  ")
	if err != nil {
		return mcp.ErrorResult("сериализация рёбер: %v", err), nil
	}
	пометка := ""
	if обрезан {
		пометка = fmt.Sprintf(", обрезано по max_edges=%d", максРёбер)
	}
	итог := fmt.Sprintf("### узлы (%d)\n%s\n\n### рёбра (%d%s)\n%s",
		len(узлы), узлыJSON, len(рёбра), пометка, рёбраJSON)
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
	ключ = нормализоватьКлюч(ключ)
	член, _ := mcp.Args(args).String("member", "")
	лимит, _ := mcp.Args(args).Int("limit", 50, 1, 500)

	switch {
	case ключ != "" && член != "":
		return mcp.ErrorResult(
			"key и member вместе не задаются: либо состав объекта, либо поиск по имени"), nil

	case ключ != "":
		запись := запись("cfg_object", ключ)
		рез := г.выполнить(ctx,
			шаг{"объект", "SELECT name, syn, type, modules, defined, calls " +
				"FROM cfg_object WHERE id = " + запись},
			шаг{"состав — реквизиты, измерения, ресурсы, табличные части, формы, " +
				"значения перечислений", fmt.Sprintf(
				"SELECT kind, name, syn, type, comment FROM cfg_member "+
					"WHERE object = %s ORDER BY kind, name", запись)},
			шаг{"кто ссылается на объект", fmt.Sprintf(
				"SELECT in.key AS owner, name AS member, via FROM cfg_ref WHERE out = %s ORDER BY owner, via LIMIT %d",
				запись, лимит)},
		)
		if !рез.IsError && len(рез.Content) > 0 {
			доп, сбой := г.форматироватьСтандартИВирт(ctx, ключ)
			if len(доп) > 0 {
				рез.Content[0].Text += "\n\n" + strings.Join(доп, "\n\n")
			}
			if блок := секцияПредупреждений(строкиОшибки(сбой)); блок != "" {
				рез.Content[0].Text += "\n\n" + блок
			}
		}
		return рез, nil

	case член != "":
		// Поиск по имени идёт по индексу cfg_member_name, поэтому дешёвый.
		// Совпадение точное, а не по подстроке: иначе «Сумма» находит
		// «СуммаНДС» и молча путает разные реквизиты.
		return г.выполнить(ctx,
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
	if err := г.к.ЗначениеКонтекст(ctx, запросПоиска(q, где, корпус, лимит), &строки); err != nil {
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
	сырыеСлова := strings.Fields(strings.ToLower(q))
	if len(сырыеСлова) > 8 {
		сырыеСлова = сырыеСлова[:8]
	}
	слова := расширитьСловаПоиска(сырыеСлова, 12)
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

	// Карта символов — отдельный проход по всему телу и память на каждый
	// символ. Сначала проверяем, есть ли вообще совпадения и до какого места
	// они доходят: без совпадений карта не нужна, а сверх последнего смещения
	// её можно не строить.
	макс := -1
	for _, вхождения := range набор {
		for _, с := range вхождения {
			if с.Конец <= с.Начало {
				continue
			}
			if с.Конец > макс {
				макс = с.Конец
			}
			if с.Начало > макс {
				макс = с.Начало
			}
		}
	}
	if макс < 0 {
		// Совпадений нет: показываем начало, а не пустоту.
		return безСовпадений(тело, длина)
	}

	символыВБайтах := картаСимволов(тело, макс)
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
		return безСовпадений(тело, длина)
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

// безСовпадений показывает начало тела, когда движок не отметил ни одного
// места: пустой сниппет хуже, чем первые символы текста.
func безСовпадений(тело string, длина int) string {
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

// картаСимволов даёт номер байта для каждого номера символа в тексте, но не
// дальше номера до: сниппету нужны только смещения совпадений, а не весь текст.
func картаСимволов(текст string, до int) []int {
	// до приходит из движка, поэтому ёмкость ограничивается длиной текста:
	// иначе огромное смещение заказало бы гигабайты памяти.
	ёмкость := до + 1
	if ёмкость < 1 || ёмкость > len(текст)+1 {
		ёмкость = len(текст) + 1
	}
	карта := make([]int, 0, ёмкость)
	for байт := range текст {
		if len(карта) > до {
			break
		}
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
	return г.выполнить(ctx,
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

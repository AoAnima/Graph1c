// Package cfgdump читает XML-выгрузку конфигурации 1С и превращает её в
// структуру объектов метаданных.
//
// Что здесь ценного: объект хранит измерения, ресурсы, реквизиты и табличные
// части не текстом, а отдельными полями. Поэтому вопрос «какие измерения у
// регистра ВзаиморасчетыСКонтрагентами» — это SELECT, а не поиск по тексту.
// Справочник платформы такого не умеет: там описаны обобщённые «<Имя измерения>»,
// а не реальные имена ваших объектов.
//
// Устройство выгрузки, проверенное на УТ 10.3 (3 796 объектов):
//
//	<ТипОбъектов>/<Имя>.xml        метаданные
//	<ТипОбъектов>/<Имя>/…          модули и макеты объекта
//
// Метаданные обёрнуты в MetaDataObject, а сам объект — элемент с АНГЛИЙСКИМ
// именем типа внутри обёртки. Искать Properties у корня бессмысленно: корневой
// элемент документа не является объектом.
//
// Разбор сделан одним плоским циклом по токенам, без рекурсивного
// UnmarshalXML. Рекурсия с ручным вызовом UnmarshalXML ломает стек
// xml.Decoder: соседние элементы становятся детьми предыдущего
// (Properties/Name начинает содержать Properties/Hierarchical и Properties/
// ChildObjects), и весь объект молча теряет содержимое.
package cfgdump

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// Member — один дочерний объект: измерение, ресурс, реквизит, табличная часть
// или значение перечисления.
type Member struct {
	Name    string `json:"name"`
	Syn     string `json:"syn,omitempty"`
	Type    string `json:"type,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// Object — объект метаданных конфигурации.
type Object struct {
	Kind    string `json:"kind"` // РегистрНакопления, Справочник, Документ…
	Name    string `json:"name"`
	Syn     string `json:"syn,omitempty"`
	Path    string `json:"path"` // путь файла относительно корня выгрузки
	Variant string `json:"variant,omitempty"`
	Comment string `json:"comment,omitempty"`

	Dimensions []Member `json:"dimensions"`
	Resources  []Member `json:"resources"`
	Attributes []Member `json:"attributes"`
	TableParts []Member `json:"table_parts"`
	EnumValues []Member `json:"enum_values,omitempty"`
	Forms      []Member `json:"forms,omitempty"`

	// RegisterRecords — регистры, по которым документ проводит движения.
	RegisterRecords []string `json:"register_records,omitempty"`
	// TablePartAttributes — реквизиты табличных частей: ключ — имя ТЧ,
	// значение — список реквизитов.
	TablePartAttributes map[string][]Member `json:"table_part_attributes,omitempty"`

	// Body — читаемая сводка для полнотекстового поиска.
	Body string `json:"body"`
}

// Config — разобранная конфигурация.
type Config struct {
	Objects []Object
	// Stats — счётчики по видам объектов.
	Stats map[string]int
	// Errors — файлы, которые не разобрались. Молчать о них нельзя: агент
	// решит, что объекта не существует, и станет выдумывать его содержимое.
	Errors []string
}

// узел — элемент разобранного XML. Общий узел вместо жёстких структур
// оправдан тем, что набор свойств у каждого типа объекта свой и меняется от
// версии к версии.
type узел struct {
	Имя      string
	Атрибуты []xml.Attr
	Дети     []*узел
	Текст    string
}

// потомок возвращает первого ребёнка с указанным именем.
func (n *узел) потомок(имя string) *узел {
	if n == nil {
		return nil
	}
	for _, c := range n.Дети {
		if c.Имя == имя {
			return c
		}
	}
	return nil
}

// потомки возвращает всех детей с указанным именем.
func (n *узел) потомки(имя string) []*узел {
	if n == nil {
		return nil
	}
	var out []*узел
	for _, c := range n.Дети {
		if c.Имя == имя {
			out = append(out, c)
		}
	}
	return out
}

// текст возвращает собственный текст первого ребёнка с именем.
func (n *узел) текст(имя string) string {
	c := n.потомок(имя)
	if c == nil {
		return ""
	}
	return c.Текст
}

// синоним достаёт русский синоним: Synonym/item[lang=ru]/content.
func (n *узел) синоним() string {
	syn := n.потомок("Synonym")
	if syn == nil {
		return ""
	}
	for _, item := range syn.потомки("item") {
		content := item.текст("content")
		if content == "" {
			continue
		}
		if lang := item.текст("lang"); lang == "ru" || lang == "" {
			return content
		}
	}
	return ""
}

// тип достаёт строку типа: Type/Type.
func (n *узел) тип() string {
	t := n.потомок("Type")
	if t == nil {
		return ""
	}
	if v := t.текст("Type"); v != "" {
		return v
	}
	if len(t.Дети) > 0 {
		return t.Дети[0].Текст
	}
	return ""
}

// разобрать читает XML в дерево одним проходом по токенам.
func разобрать(источник io.Reader) (*узел, error) {
	декодер := xml.NewDecoder(источник)
	var корень *узел
	var стек []*узел

	for {
		токен, err := декодер.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := токен.(type) {
		case xml.StartElement:
			н := &узел{Имя: t.Name.Local, Атрибуты: t.Attr}
			if корень == nil {
				корень = н
			}
			if n := len(стек); n > 0 {
				стек[n-1].Дети = append(стек[n-1].Дети, н)
			}
			стек = append(стек, н)
		case xml.EndElement:
			if len(стек) > 0 {
				стек = стек[:len(стек)-1]
			}
		case xml.CharData:
			if len(стек) == 0 {
				continue
			}
			уз := стек[len(стек)-1]
			уз.Текст += string(t)
		}
	}
	if корень == nil {
		return nil, fmt.Errorf("документ пуст")
	}
	// Текст элемента должен быть только его собственный: текст вложенных
	// элементов собирается в их узлы.
	for _, n := range обход(корень) {
		n.Текст = strings.TrimSpace(n.Текст)
	}
	return корень, nil
}

// обход возвращает все узлы дерева в глубину.
func обход(n *узел) []*узел {
	out := []*узел{n}
	for _, c := range n.Дети {
		out = append(out, обход(c)...)
	}
	return out
}

// kindDirs — каталог выгрузки, русский тип объекта и английский элемент XML.
// Порядок элементов внутри каталога обязателен: он определяет имя элемента
// в файле, и искать объект по русскому типу бессмысленно.
type видОбъекта struct {
	Каталог string
	Русский string
	Элемент string
}

var видыОбъектов = []видОбъекта{
	{"AccumulationRegisters", "РегистрНакопления", "AccumulationRegister"},
	{"InformationRegisters", "РегистрСведений", "InformationRegister"},
	{"CalculationRegisters", "РегистрРасчёта", "CalculationRegister"},
	{"Catalogs", "Справочник", "Catalog"},
	{"Documents", "Документ", "Document"},
	{"Enums", "Перечисление", "Enum"},
	{"Reports", "Отчёт", "Report"},
	{"DataProcessors", "Обработка", "DataProcessor"},
	{"CommonModules", "ОбщийМодуль", "CommonModule"},
	{"CommonAttributes", "ОбщийРеквизит", "CommonAttribute"},
	{"CommonCommands", "ОбщаяКоманда", "CommonCommand"},
	{"CommonForms", "ОбщаяФорма", "CommonForm"},
	{"CommonTemplates", "ОбщийМакет", "CommonTemplate"},
	{"Constants", "Константа", "Constant"},
	{"Sequences", "Последовательность", "Sequence"},
	{"DocumentJournals", "ЖурналДокументов", "DocumentJournal"},
	{"BusinessProcesses", "БизнесПроцесс", "BusinessProcess"},
	{"Tasks", "Задача", "Task"},
	{"ChartsOfCharacteristicTypes", "ПланВидовХарактеристик", "ChartOfCharacteristicType"},
	{"ChartsOfAccounts", "ПланСчетов", "ChartOfAccounts"},
	{"XDTOPackages", "ПакетXDTO", "XDTOPackage"},
	{"ExchangePlans", "ПланОбмена", "ExchangePlan"},
	{"HTTPServices", "HTTPСервис", "HTTPService"},
	{"WebServices", "WebСервис", "WebService"},
	{"ScheduledJobs", "РегламентноеЗадание", "ScheduledJob"},
	{"Subsystems", "Подсистема", "Subsystem"},
	{"FilterCriteria", "КритерийОтбора", "FilterCriterion"},
	{"SettingsStorages", "ХранилищеНастроек", "SettingsStorage"},
	{"StyleItems", "ЭлементСтиля", "StyleItem"},
	{"SessionParameters", "ПараметрСеанса", "SessionParameter"},
	{"FunctionalOptions", "ФункциональнаяОпция", "FunctionalOption"},
	{"EventSubscriptions", "ПодпискаНаСобытие", "EventSubscription"},
	{"CommandGroups", "ГруппаКоманд", "CommandGroup"},
	{"Interfaces", "Интерфейс", "Interface"},
	{"Roles", "Роль", "Role"},
	// Определяемый тип — объект конфигурации наравне с остальными. Без него
	// реквизиты, объявленные через «определяемый тип», выглядят потерянными
	// ссылками: в выгрузке они записаны как DefinedType.Имя.
	{"DefinedTypes", "ОпределяемыйТип", "DefinedType"},
}

// Load читает выгрузку конфигурации.
func Load(root string) (*Config, error) {
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("выгрузка конфигурации не найдена: %s", root)
	}
	cfg := &Config{Stats: map[string]int{}}

	for _, вид := range видыОбъектов {
		каталог := filepath.Join(root, вид.Каталог)
		entries, err := os.ReadDir(каталог)
		if err != nil {
			continue // каталога нет — нормально, не все типы есть в любой конфигурации
		}
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".xml") {
				continue
			}
			file := filepath.Join(каталог, e.Name())
			obj, err := разобратьОбъект(file, вид)
			if err != nil {
				cfg.Errors = append(cfg.Errors,
					fmt.Sprintf("%s/%s: %v", вид.Каталог, e.Name(), err))
				continue
			}
			cfg.Objects = append(cfg.Objects, *obj)
			cfg.Stats[вид.Русский]++
		}
	}

	sort.Slice(cfg.Objects, func(i, j int) bool {
		if cfg.Objects[i].Kind != cfg.Objects[j].Kind {
			return cfg.Objects[i].Kind < cfg.Objects[j].Kind
		}
		return cfg.Objects[i].Name < cfg.Objects[j].Name
	})
	if len(cfg.Objects) == 0 {
		return nil, fmt.Errorf("в %s не найдено ни одного объекта метаданных: "+
			"проверьте путь и наличие *.xml рядом с каталогами объектов", root)
	}
	return cfg, nil
}

// разобратьОбъект разбирает один файл метаданных.
func разобратьОбъект(file string, вид видОбъекта) (*Object, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	корень, err := разобрать(f)
	if err != nil {
		return nil, err
	}
	if корень.Имя != "MetaDataObject" {
		return nil, fmt.Errorf("неожиданный корень %q, ожидался MetaDataObject", корень.Имя)
	}

	объект := корень.потомок(вид.Элемент)
	if объект == nil {
		// Запасной путь: первый значимый потомок обёртки. Нужен, потому что
		// имя элемента может отличаться от каталога в будущих версиях.
		for _, c := range корень.Дети {
			if c.Имя != "InternalInfo" && c.Имя != "Ext" {
				объект = c
				break
			}
		}
	}
	if объект == nil {
		return nil, fmt.Errorf("внутри MetaDataObject нет объекта")
	}
	props := объект.потомок("Properties")
	if props == nil {
		return nil, fmt.Errorf("у объекта нет Properties")
	}

	o := &Object{
		Kind:                вид.Русский,
		Name:                props.текст("Name"),
		Syn:                 props.синоним(),
		Path:                filepath.ToSlash(filepath.Join(вид.Каталог, filepath.Base(file))),
		Comment:             props.текст("Comment"),
		Dimensions:          []Member{},
		Resources:           []Member{},
		Attributes:          []Member{},
		TableParts:          []Member{},
		TablePartAttributes: make(map[string][]Member),
	}
	if o.Name == "" {
		o.Name = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	}

	for _, имя := range []string{"RegisterType", "InformationRegisterPeriodicity",
		"WriteMode", "EditType"} {
		if v := props.текст(имя); v != "" {
			o.Variant = v
			break
		}
	}

	if дети := объект.потомок("ChildObjects"); дети != nil {
		for _, c := range дети.Дети {
			switch c.Имя {
			case "Dimension":
				o.Dimensions = append(o.Dimensions, член(c))
			case "Resource":
				o.Resources = append(o.Resources, член(c))
			case "Attribute":
				o.Attributes = append(o.Attributes, член(c))
			case "TabularSection":
				tp := член(c)
				o.TableParts = append(o.TableParts, tp)
				// Парсим реквизиты внутри ТЧ
				tsProps := c.потомок("Properties")
				if tsProps != nil {
					// Реквизиты ТЧ лежат в ChildObjects внутри TabularSection
					if tsChildren := c.потомок("ChildObjects"); tsChildren != nil {
						var attrs []Member
						for _, attr := range tsChildren.Дети {
							if attr.Имя == "Attribute" {
								attrs = append(attrs, член(attr))
							}
						}
						if len(attrs) > 0 {
							o.TablePartAttributes[tp.Name] = attrs
						}
					}
				}
			case "EnumValue":
				o.EnumValues = append(o.EnumValues, член(c))
			case "Form":
				// Форма объявлена не как Properties, а одним именем:
				// <Form>ФормаЭлемента</Form>. Поэтому член() здесь не годится —
				// он ищет Properties и вернул бы пустую запись.
				if имя := strings.TrimSpace(c.Текст); имя != "" {
					o.Forms = append(o.Forms, Member{
						Name: имя,
						Type: видФормы(file, имя),
					})
				}
			}
		}
	}

	// RegisterRecords — регистры, по которым документ проводит движения.
	// Лежат в Properties/RegisterRecords/xr:Item
	if rr := props.потомок("RegisterRecords"); rr != nil {
		for _, item := range rr.Дети {
			if имя := strings.TrimSpace(item.Текст); имя != "" {
				o.RegisterRecords = append(o.RegisterRecords, имя)
			}
		}
	}

	o.Body = сводка(o)
	return o, nil
}

// член собирает описание дочернего объекта.
//
// Тип переводится в русский вид сразу здесь, а не при выдаче: значение уходит
// и в колонку JSON, и в полнотекстовый индекс, и в тело объекта, и переводить
// его в трёх местах — значит рано или поздно забыть одно.
func член(el *узел) Member {
	props := el.потомок("Properties")
	if props == nil {
		return Member{}
	}
	return Member{
		Name:    props.текст("Name"),
		Syn:     props.синоним(),
		Type:    русскийТип(props.тип()),
		Comment: props.текст("Comment"),
	}
}

// видФормы читает тип формы из её собственного XML.
//
// Форма — не реквизит: у неё отдельный файл рядом с объектом,
// <Вид>/<Объект>/Forms/<ИмяФормы>.xml, и тип объявлен там же:
// <FormType>Managed</FormType> или Ordinary.
//
// Цена вопроса — 853 маленьких файла на всю конфигурацию, но ответ того стоит:
// «управляемая» и «обычная» в этой конфигурации ведут себя по-разному, а по
// имени формы это не угадать. Значение «ФормаСписка» у документов и справочников
// одно и то же, а тип может различаться.
//
// Если файла нет или тип не прочитан, возвращается пустая строка: неизвестное
// значение честнее выдуманного.
func видФормы(файлОбъекта, имяФормы string) string {
	каталог := filepath.Dir(файлОбъекта)
	основа := strings.TrimSuffix(filepath.Base(файлОбъекта), filepath.Ext(файлОбъекта))
	путь := filepath.Join(каталог, основа, "Forms", имяФормы+".xml")

	f, err := os.Open(путь)
	if err != nil {
		return ""
	}
	defer f.Close()
	корень, err := разобрать(f)
	if err != nil || корень == nil {
		return ""
	}
	for _, n := range обход(корень) {
		if n.Имя == "FormType" {
			switch strings.TrimSpace(n.Текст) {
			case "Managed":
				return "Управляемая"
			case "Ordinary":
				return "Обычная"
			}
		}
	}
	return ""
}

// сводка собирает читаемый текст объекта: он идёт в полнотекстовый индекс и
// в колонку body таблицы cfg_object.
func сводка(o *Object) string {
	var b strings.Builder
	заголовок := o.Kind + " " + o.Name
	if o.Syn != "" && o.Syn != o.Name {
		заголовок += " (" + o.Syn + ")"
	}
	b.WriteString(заголовок + "\n")
	if o.Variant != "" {
		b.WriteString("Вид: " + o.Variant + "\n")
	}
	if o.Comment != "" {
		b.WriteString("Комментарий: " + o.Comment + "\n")
	}
	разделы := []struct {
		заголовок string
		список    []Member
	}{
		{"Измерения", o.Dimensions},
		{"Ресурсы", o.Resources},
		{"Реквизиты", o.Attributes},
		{"Табличные части", o.TableParts},
		{"Значения перечисления", o.EnumValues},
	}
	for _, р := range разделы {
		if len(р.список) == 0 {
			continue
		}
		b.WriteString(р.заголовок + ":\n")
		for _, m := range р.список {
			строка := "- " + m.Name
			if m.Syn != "" && m.Syn != m.Name {
				строка += " (" + m.Syn + ")"
			}
			if m.Type != "" {
				строка += " [" + m.Type + "]"
			}
			b.WriteString(строка + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// типыПлатформы переводит английские имена типов 1С в русские. Агент мыслит
// по-русски, и «cfg:CatalogRef.ДоговорыКонтрагентов» ему бесполезно.
var типыПлатформы = map[string]string{
	"xs:string":   "Строка",
	"xs:decimal":  "Число",
	"xs:integer":  "Число",
	"xs:boolean":  "Булево",
	"xs:date":     "Дата",
	"xs:datetime": "Дата",
	"xs:number":   "Число",
	"xs:anyType":  "Произвольный",
}

// ссылкиПлатформы переводит префиксы ссылочных типов конфигурации.
var ссылкиПлатформы = map[string]string{
	"CatalogRef":                    "СправочникСсылка",
	"DocumentRef":                   "ДокументСсылка",
	"EnumRef":                       "ПеречислениеСсылка",
	"ChartOfAccountsRef":            "ПланСчетовСсылка",
	"ChartOfCharacteristicTypesRef": "ПланВидовХарактеристикСсылка",
	"BusinessProcessRef":            "БизнесПроцессСсылка",
	"TaskRef":                       "ЗадачаСсылка",
	"DocumentJournalRef":            "ЖурналДокументовСсылка",
}

// русскийТип приводит строку типа к русскому виду.
func русскийТип(t string) string {
	i := strings.Index(t, ":")
	if i < 0 {
		return t
	}
	префикс, остаток := t[:i], t[i+1:]
	// Составные имена вида CatalogRef.ДоговорыКонтрагентов
	if точка := strings.Index(остаток, "."); точка > 0 {
		вид, имя := остаток[:точка], остаток[точка+1:]
		if рус, есть := ссылкиПлатформы[вид]; есть {
			return рус + "." + имя
		}
		if рус, есть := типыПлатформы["xs:"+вид]; есть {
			return рус + " " + имя
		}
	}
	if префикс == "xs" {
		if рус, есть := типыПлатформы[t]; есть {
			return рус
		}
		return "Произвольный"
	}
	return остаток
}

// первыйБукваПрописная нужна для проверок в тестах.
func первыйБукваПрописная(s string) rune {
	for _, r := range s {
		return unicode.ToUpper(r)
	}
	return 0
}

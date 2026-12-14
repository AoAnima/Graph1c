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
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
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
	Kind    string         `json:"kind"` // РегистрНакопления, Справочник, Документ…
	Name    string         `json:"name"`
	Syn     string         `json:"syn,omitempty"`
	Path    string         `json:"path"` // путь файла относительно корня выгрузки
	Variant string         `json:"variant,omitempty"`
	Comment string         `json:"comment,omitempty"`
	Props   map[string]any `json:"props,omitempty"` // ключевые свойства метаданных для виртуальных таблиц и стандартных реквизитов

	Dimensions []Member `json:"dimensions"`
	Resources  []Member `json:"resources"`
	Attributes []Member `json:"attributes"`
	TableParts []Member `json:"table_parts"`
	EnumValues []Member `json:"enum_values,omitempty"`
	Forms      []Member `json:"forms,omitempty"`

	// RegisterRecords — регистры, по которым документ проводит движения.
	RegisterRecords []string `json:"register_records,omitempty"`
	// BasedOn — объекты, на основании которых вводится документ.
	BasedOn []string `json:"based_on,omitempty"`
	// SubsystemContent — объекты, входящие в подсистему.
	SubsystemContent []string `json:"subsystem_content,omitempty"`
	// EventSources, EventName, Handler — параметры подписки на событие.
	EventSources []string `json:"event_sources,omitempty"`
	EventName    string   `json:"event_name,omitempty"`
	Handler      string   `json:"handler,omitempty"`
	// MethodName — метод регламентного задания.
	MethodName string `json:"method_name,omitempty"`
	// DefinedTypes — состав определяемого типа (все v8:Type).
	DefinedTypes []string `json:"defined_types,omitempty"`
	// CommonAttrTargets — объекты, к которым привязан общий реквизит.
	CommonAttrTargets []string `json:"common_attr_targets,omitempty"`
	// JournalDocs — документы, входящие в журнал документов.
	JournalDocs []string `json:"journal_docs,omitempty"`
	// TablePartAttributes — реквизиты табличных частей: ключ — имя ТЧ,
	// значение — список реквизитов.
	TablePartAttributes map[string][]Member `json:"table_part_attributes,omitempty"`
	// DCSSchemas — разобранные схемы компоновки данных (макеты СКД).
	DCSSchemas []СхемаСКД `json:"dcs_schemas,omitempty"`
	// FormEvents — события, команды и реквизиты форм (Form.xml / Form.bin).
	FormEvents []FormEvent `json:"form_events,omitempty"`
	// RoleRights — права и ограничения RLS из Roles/*/Ext/Rights.xml.
	RoleRights []RoleRight `json:"role_rights,omitempty"`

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
	// Warnings — виды объектов, которых не было в таблице, но которые удалось
	// разобрать по имени элемента XML. Они попали в граф, но их стоит знать:
	// русское имя могло остаться английским, а новый вид — не покрытым
	// специальными правилами разбора.
	Warnings []string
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

// типы достаёт все строки <Type> внутри контейнера (для DefinedType и Source).
func (n *узел) типы(контейнер string) []string {
	t := n.потомок(контейнер)
	if t == nil {
		return nil
	}
	var out []string
	for _, c := range t.потомки("Type") {
		if v := strings.TrimSpace(c.Текст); v != "" {
			out = append(out, v)
		}
	}
	return out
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
		case xml.CharData:
			if len(стек) == 0 {
				continue
			}
			уз := стек[len(стек)-1]
			уз.Текст += string(t)
		case xml.EndElement:
			if n := len(стек); n > 0 {
				// Текст элемента полностью собран к его закрытию: CharData
				// вложенных элементов ушла в их узлы. Обрезаем здесь, чтобы
				// не проходить всё дерево вторым обходом после разбора.
				уз := стек[n-1]
				уз.Текст = strings.TrimSpace(уз.Текст)
				стек = стек[:n-1]
			}
		}
	}
	if корень == nil {
		return nil, fmt.Errorf("документ пуст")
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
	{"AccountingRegisters", "РегистрБухгалтерии", "AccountingRegister"},
	{"InformationRegisters", "РегистрСведений", "InformationRegister"},
	{"CalculationRegisters", "РегистрРасчёта", "CalculationRegister"},
	{"Catalogs", "Справочник", "Catalog"},
	{"Documents", "Документ", "Document"},
	{"Enums", "Перечисление", "Enum"},
	{"Reports", "Отчёт", "Report"},
	{"DataProcessors", "Обработка", "DataProcessor"},
	{"CommonModules", "ОбщийМодуль", "CommonModule"},
	{"CommonPictures", "ОбщаяКартинка", "CommonPicture"},
	{"CommonAttributes", "ОбщийРеквизит", "CommonAttribute"},
	{"CommonCommands", "ОбщаяКоманда", "CommonCommand"},
	{"CommonForms", "ОбщаяФорма", "CommonForm"},
	{"CommonTemplates", "ОбщийМакет", "CommonTemplate"},
	{"Constants", "Константа", "Constant"},
	{"Sequences", "Последовательность", "Sequence"},
	{"DocumentJournals", "ЖурналДокументов", "DocumentJournal"},
	{"DocumentNumerators", "НумераторДокументов", "DocumentNumerator"},
	{"BusinessProcesses", "БизнесПроцесс", "BusinessProcess"},
	{"Tasks", "Задача", "Task"},
	{"ChartsOfCharacteristicTypes", "ПланВидовХарактеристик", "ChartOfCharacteristicType"},
	{"ChartsOfAccounts", "ПланСчетов", "ChartOfAccounts"},
	{"ChartsOfCalculationTypes", "ПланВидовРасчёта", "ChartOfCalculationTypes"},
	{"XDTOPackages", "ПакетXDTO", "XDTOPackage"},
	{"ExchangePlans", "ПланОбмена", "ExchangePlan"},
	{"HTTPServices", "HTTPСервис", "HTTPService"},
	{"WebServices", "WebСервис", "WebService"},
	{"WSReferences", "WSСсылка", "WSReference"},
	{"ScheduledJobs", "РегламентноеЗадание", "ScheduledJob"},
	{"Subsystems", "Подсистема", "Subsystem"},
	{"Languages", "Язык", "Language"},
	{"Styles", "Стиль", "Style"},
	{"ExternalDataSources", "ВнешнийИсточникДанных", "ExternalDataSource"},
	{"IntegrationServices", "СервисИнтеграции", "IntegrationService"},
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

	// Файлы сначала перечисляются в детерминированном порядке, а разбираются
	// параллельно. XML-разбор — чистая CPU-работа: разобратьОбъект читает
	// только свой файл и соседние макеты, общих изменяемых структур нет.
	задания, предупреждения := собратьЗаданияРазбора(root)
	результаты := разобратьЗадания(задания, runtime.NumCPU())

	cfg := &Config{Stats: map[string]int{}, Warnings: предупреждения}
	for i, р := range результаты {
		задание := задания[i]
		if р.ошибка != nil {
			cfg.Errors = append(cfg.Errors,
				fmt.Sprintf("%s/%s: %v",
					задание.вид.Каталог, filepath.Base(задание.файл), р.ошибка))
			continue
		}
		cfg.Objects = append(cfg.Objects, *р.объект)
		cfg.Stats[задание.вид.Русский]++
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
		Props:               извлечьСвойства(props),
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
					основа := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
					o.FormEvents = append(o.FormEvents, РазобратьФормуОбъекта(file, вид.Каталог, основа, имя)...)
				}
			case "Template":
				if имя := strings.TrimSpace(c.Текст); имя != "" {
					каталог := filepath.Dir(file)
					основа := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
					путьМакет := filepath.ToSlash(filepath.Join(вид.Каталог, основа, "Templates", имя, "Ext", "Template.xml"))
					файлМакет := filepath.Join(каталог, основа, "Templates", имя, "Ext", "Template.xml")
					if скд, err := РазборСКДФайл(файлМакет, имя, путьМакет); err == nil && скд != nil {
						o.DCSSchemas = append(o.DCSSchemas, *скд)
					}
				}
			}
		}
	}

	if вид.Русский == "ОбщийМакет" {
		каталог := filepath.Dir(file)
		основа := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		путьМакет := filepath.ToSlash(filepath.Join(вид.Каталог, основа, "Ext", "Template.xml"))
		файлМакет := filepath.Join(каталог, основа, "Ext", "Template.xml")
		if скд, err := РазборСКДФайл(файлМакет, o.Name, путьМакет); err == nil && скд != nil {
			o.DCSSchemas = append(o.DCSSchemas, *скд)
		}
	}
	if вид.Русский == "ОбщаяФорма" {
		основа := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		o.FormEvents = append(o.FormEvents, РазобратьФормуОбъекта(file, вид.Каталог, основа, "")...)
	}
	if вид.Русский == "Роль" {
		основа := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		o.RoleRights = РазобратьПраваРоли(file, основа)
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

	// BasedOn — ввод на основании (документ/справочник → документ).
	if bo := props.потомок("BasedOn"); bo != nil {
		for _, item := range bo.Дети {
			if имя := strings.TrimSpace(item.Текст); имя != "" {
				o.BasedOn = append(o.BasedOn, имя)
			}
		}
	}

	// Состав подсистем и общих реквизитов (Properties/Content).
	if cnt := props.потомок("Content"); cnt != nil {
		for _, item := range cnt.Дети {
			if вид.Русский == "Подсистема" {
				if имя := strings.TrimSpace(item.Текст); имя != "" {
					o.SubsystemContent = append(o.SubsystemContent, имя)
				}
			} else if вид.Русский == "ОбщийРеквизит" {
				мет := strings.TrimSpace(item.текст("Metadata"))
				исп := strings.TrimSpace(item.текст("Use"))
				if мет != "" && (исп == "" || исп == "Use") {
					o.CommonAttrTargets = append(o.CommonAttrTargets, мет)
				}
			}
		}
	}

	// Подписки на события: Source, Event, Handler.
	if вид.Русский == "ПодпискаНаСобытие" {
		o.EventSources = props.типы("Source")
		o.EventName = props.текст("Event")
		o.Handler = props.текст("Handler")
	}

	// Регламентные задания: MethodName.
	if вид.Русский == "РегламентноеЗадание" {
		o.MethodName = props.текст("MethodName")
	}

	// Определяемый тип: список всех типов в Properties/Type.
	if вид.Русский == "ОпределяемыйТип" {
		o.DefinedTypes = props.типы("Type")
	}

	// Общий реквизит: сам тип реквизита тоже может быть ссылочным.
	if вид.Русский == "ОбщийРеквизит" {
		o.DefinedTypes = props.типы("Type")
	}

	// Журнал документов: RegisteredDocuments.
	if rd := props.потомок("RegisteredDocuments"); rd != nil {
		for _, item := range rd.Дети {
			if имя := strings.TrimSpace(item.Текст); имя != "" {
				o.JournalDocs = append(o.JournalDocs, имя)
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

// СвойстваОбъектаИзФайла читает ключевые свойства метаданных из Properties файла XML.
func СвойстваОбъектаИзФайла(file string) (map[string]any, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	корень, err := разобрать(f)
	if err != nil {
		return nil, err
	}
	for _, n := range обход(корень) {
		if n.Имя == "Properties" {
			return извлечьСвойства(n), nil
		}
	}
	return nil, nil
}

// РусскийКлюч переводит английскую пару «Type.Name» в «РусскийВид.Name».
func РусскийКлюч(сырой string) string {
	префикс, имя, ок := strings.Cut(сырой, ".")
	if !ок {
		return сырой
	}
	for _, в := range видыОбъектов {
		if в.Элемент == префикс {
			return в.Русский + "." + имя
		}
	}
	if рус, есть := ссылкиПлатформы[префикс]; есть {
		return strings.TrimSuffix(рус, "Ссылка") + "." + имя
	}
	switch префикс {
	case "ChartOfCharacteristicTypes":
		return "ПланВидовХарактеристик." + имя
	case "AccountingRegister":
		return "РегистрБухгалтерии." + имя
	case "CalculationRegister":
		return "РегистрРасчёта." + имя
	}
	return сырой
}

// извлечьСвойства собирает ключевые флаги объекта из Properties для виртуальных таблиц и стандартных реквизитов.
func извлечьСвойства(props *узел) map[string]any {
	if props == nil {
		return nil
	}
	m := make(map[string]any)
	for _, b := range []string{"Hierarchical", "Correspondence", "ActionPeriod", "BasePeriod"} {
		if strings.EqualFold(props.текст(b), "true") {
			m[b] = true
		}
	}
	for _, s := range []string{
		"HierarchyType", "CodeType", "NumberType",
		"RegisterType", "InformationRegisterPeriodicity", "WriteMode", "EditType",
	} {
		if v := props.текст(s); v != "" {
			m[s] = v
		}
	}
	for _, n := range []string{"CodeLength", "DescriptionLength", "NumberLength"} {
		if v := props.текст(n); v != "" {
			if num, err := strconv.Atoi(v); err == nil {
				m[n] = num
			}
		}
	}
	for _, ref := range []string{"ChartOfAccounts", "ChartOfCalculationTypes"} {
		if v := props.текст(ref); v != "" {
			m[ref] = РусскийКлюч(v)
		}
	}
	if ow := props.потомок("Owners"); ow != nil {
		var owners []string
		for _, item := range ow.Дети {
			if t := strings.TrimSpace(item.Текст); t != "" {
				owners = append(owners, РусскийКлюч(t))
			}
		}
		if len(owners) > 0 {
			m["Owners"] = owners
		}
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

// КодироватьСвойства сериализует карту свойств в компактную JSON-строку.
func КодироватьСвойства(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

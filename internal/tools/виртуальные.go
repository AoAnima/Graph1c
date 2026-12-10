package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"graph1c/internal/cfgdump"
)

// стандартныйРеквизит описывает встроенный реквизит объекта/табличной части 1С.
type стандартныйРеквизит struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Note string `json:"note,omitempty"`
}

// виртуальнаяТаблица описывает виртуальную таблицу регистра для языка запросов 1С.
type виртуальнаяТаблица struct {
	Table  string   `json:"table"`
	Params []string `json:"params"`
	Fields []string `json:"fields"`
	Note   string   `json:"note,omitempty"`
}

// паспортСвойств собирает метаданные объекта для вычисления стандартных реквизитов и ВТ.
type паспортСвойств struct {
	Key        string
	Type       string
	Name       string
	Kind       string
	Path       string
	Props      map[string]any
	Dims       []string
	Resources  []string
	Attrs      []string
	TableParts []string
	HasRecs    bool
}

func (г *Граф) загрузитьПаспортСвойств(ctx context.Context, ключ string) (*паспортСвойств, error) {
	var objs []struct {
		Key   string `json:"key"`
		Type  string `json:"type"`
		Name  string `json:"name"`
		Kind  string `json:"kind"`
		Path  string `json:"path"`
		Props string `json:"props"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT key, type, name, kind, path, props FROM cfg_object WHERE key = %s", кавычка(ключ)), &objs); err != nil {
		return nil, fmt.Errorf("свойства объекта %s: %w", ключ, err)
	}
	if len(objs) == 0 {
		return nil, nil
	}
	var сбои []error
	о := objs[0]
	п := &паспортСвойств{
		Key:   о.Key,
		Type:  о.Type,
		Name:  о.Name,
		Kind:  о.Kind,
		Path:  о.Path,
		Props: make(map[string]any),
	}
	if strings.TrimSpace(о.Props) != "" {
		if err := json.Unmarshal([]byte(о.Props), &п.Props); err != nil {
			сбои = append(сбои, fmt.Errorf("разбор свойств %s: %w", ключ, err))
		}
	} else if г.корень != "" && о.Path != "" {
		if xmlProps, err := cfgdump.СвойстваОбъектаИзФайла(filepath.Join(г.корень, filepath.FromSlash(о.Path))); err == nil && len(xmlProps) > 0 {
			п.Props = xmlProps
		}
	}

	var члены []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT kind, name FROM cfg_member WHERE object = %s AND kind IN ['Измерение', 'Ресурс', 'Реквизит', 'ТабличнаяЧасть'] ORDER BY kind, name",
		запись("cfg_object", ключ)), &члены); err != nil {
		сбои = append(сбои, fmt.Errorf("состав объекта %s: %w", ключ, err))
	} else {
		for _, ч := range члены {
			switch ч.Kind {
			case "Измерение":
				п.Dims = append(п.Dims, ч.Name)
			case "Ресурс":
				п.Resources = append(п.Resources, ч.Name)
			case "Реквизит":
				п.Attrs = append(п.Attrs, ч.Name)
			case "ТабличнаяЧасть":
				п.TableParts = append(п.TableParts, ч.Name)
			}
		}
	}

	if о.Type == "РегистрСведений" {
		var движ []struct {
			ID string `json:"id"`
		}
		if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
			"SELECT id FROM cfg_ref WHERE out = %s AND via = 'Движение' LIMIT 1",
			запись("cfg_object", ключ)), &движ); err != nil {
			сбои = append(сбои, fmt.Errorf("признак записей %s: %w", ключ, err))
		} else if len(движ) > 0 {
			п.HasRecs = true
		}
	}
	return п, errors.Join(сбои...)
}

func (п *паспортСвойств) boolProp(name string) bool {
	if п == nil || п.Props == nil {
		return false
	}
	v, ok := п.Props[name]
	if !ok {
		return false
	}
	b, ok := v.(bool)
	return ok && b
}

func (п *паспортСвойств) strProp(name string) string {
	if п == nil || п.Props == nil {
		return ""
	}
	v, ok := п.Props[name]
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

func (п *паспортСвойств) intProp(name string, def int) int {
	if п == nil || п.Props == nil {
		return def
	}
	v, ok := п.Props[name]
	if !ok {
		return def
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case string:
		if n, err := strconv.Atoi(t); err == nil {
			return n
		}
	}
	return def
}

func (п *паспортСвойств) strSliceProp(name string) []string {
	if п == nil || п.Props == nil {
		return nil
	}
	v, ok := п.Props[name]
	if !ok {
		return nil
	}
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		res := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok && str != "" {
				res = append(res, str)
			}
		}
		return res
	}
	return nil
}

func форматТипаКодаНомера(baseType string, length int) string {
	switch strings.ToLower(baseType) {
	case "number", "число":
		if length > 0 {
			return fmt.Sprintf("Число(%d)", length)
		}
		return "Число"
	default:
		if length > 0 {
			return fmt.Sprintf("Строка(%d)", length)
		}
		return "Строка"
	}
}

// СтандартныеРеквизиты вычисляет стандартные реквизиты объекта по его типу и свойствам.
func СтандартныеРеквизиты(п *паспортСвойств) []стандартныйРеквизит {
	if п == nil {
		return nil
	}
	var out []стандартныйРеквизит
	refType := п.Type + "Ссылка." + п.Name

	switch п.Type {
	case "Справочник":
		out = append(out, стандартныйРеквизит{Name: "Ссылка", Type: refType})
		if n := п.intProp("CodeLength", -1); n != 0 {
			out = append(out, стандартныйРеквизит{
				Name: "Код",
				Type: форматТипаКодаНомера(п.strProp("CodeType"), n),
			})
		}
		if n := п.intProp("DescriptionLength", -1); n != 0 {
			out = append(out, стандартныйРеквизит{
				Name: "Наименование",
				Type: форматТипаКодаНомера("String", n),
			})
		}
		if owners := п.strSliceProp("Owners"); len(owners) > 0 {
			out = append(out, стандартныйРеквизит{
				Name: "Владелец",
				Type: strings.Join(owners, " | "),
			})
		}
		if п.boolProp("Hierarchical") {
			out = append(out, стандартныйРеквизит{Name: "Родитель", Type: refType})
			if п.strProp("HierarchyType") != "HierarchyItemsOnly" {
				out = append(out, стандартныйРеквизит{Name: "ЭтоГруппа", Type: "Булево"})
			}
		}
		out = append(out,
			стандартныйРеквизит{Name: "ПометкаУдаления", Type: "Булево"},
			стандартныйРеквизит{Name: "Предопределенный", Type: "Булево"},
		)
	case "Документ":
		numType := форматТипаКодаНомера(п.strProp("NumberType"), п.intProp("NumberLength", -1))
		out = append(out,
			стандартныйРеквизит{Name: "Ссылка", Type: refType},
			стандартныйРеквизит{Name: "Дата", Type: "Дата"},
			стандартныйРеквизит{Name: "Номер", Type: numType},
			стандартныйРеквизит{Name: "Проведен", Type: "Булево"},
			стандартныйРеквизит{Name: "ПометкаУдаления", Type: "Булево"},
			стандартныйРеквизит{Name: "МоментВремени", Type: "МоментВремени"},
		)
	case "ЖурналДокументов":
		out = append(out,
			стандартныйРеквизит{Name: "Ссылка", Type: "ДокументСсылка"},
			стандартныйРеквизит{Name: "Дата", Type: "Дата"},
			стандартныйРеквизит{Name: "Номер", Type: "Строка"},
			стандартныйРеквизит{Name: "Проведен", Type: "Булево"},
			стандартныйРеквизит{Name: "ПометкаУдаления", Type: "Булево"},
			стандартныйРеквизит{Name: "Тип", Type: "Тип"},
		)
	case "ПланВидовХарактеристик":
		out = append(out, стандартныйРеквизит{Name: "Ссылка", Type: refType})
		if n := п.intProp("CodeLength", -1); n != 0 {
			out = append(out, стандартныйРеквизит{
				Name: "Код",
				Type: форматТипаКодаНомера("String", n),
			})
		}
		if n := п.intProp("DescriptionLength", -1); n != 0 {
			out = append(out, стандартныйРеквизит{
				Name: "Наименование",
				Type: форматТипаКодаНомера("String", n),
			})
		}
		if п.boolProp("Hierarchical") {
			out = append(out,
				стандартныйРеквизит{Name: "Родитель", Type: refType},
				стандартныйРеквизит{Name: "ЭтоГруппа", Type: "Булево"},
			)
		}
		out = append(out,
			стандартныйРеквизит{Name: "ТипЗначения", Type: "ОписаниеТипов"},
			стандартныйРеквизит{Name: "ПометкаУдаления", Type: "Булево"},
			стандартныйРеквизит{Name: "Предопределенный", Type: "Булево"},
		)
	case "ПланСчетов":
		out = append(out,
			стандартныйРеквизит{Name: "Ссылка", Type: refType},
			стандартныйРеквизит{Name: "Код", Type: форматТипаКодаНомера("String", п.intProp("CodeLength", -1))},
			стандартныйРеквизит{Name: "Наименование", Type: форматТипаКодаНомера("String", п.intProp("DescriptionLength", -1))},
			стандартныйРеквизит{Name: "Порядок", Type: "Строка"},
			стандартныйРеквизит{Name: "Родитель", Type: refType},
			стандартныйРеквизит{Name: "Забалансовый", Type: "Булево"},
			стандартныйРеквизит{Name: "ТолькоОбороты", Type: "Булево"},
			стандартныйРеквизит{Name: "ПометкаУдаления", Type: "Булево"},
			стандартныйРеквизит{Name: "Предопределенный", Type: "Булево"},
		)
	case "ПланОбмена":
		out = append(out,
			стандартныйРеквизит{Name: "Ссылка", Type: refType},
			стандартныйРеквизит{Name: "Код", Type: форматТипаКодаНомера("String", п.intProp("CodeLength", -1))},
			стандартныйРеквизит{Name: "Наименование", Type: форматТипаКодаНомера("String", п.intProp("DescriptionLength", -1))},
			стандартныйРеквизит{Name: "НомерОтправленного", Type: "Число"},
			стандартныйРеквизит{Name: "НомерПринятого", Type: "Число"},
			стандартныйРеквизит{Name: "ПометкаУдаления", Type: "Булево"},
			стандартныйРеквизит{Name: "Предопределенный", Type: "Булево"},
		)
	case "БизнесПроцесс":
		out = append(out,
			стандартныйРеквизит{Name: "Ссылка", Type: refType},
			стандартныйРеквизит{Name: "Дата", Type: "Дата"},
			стандартныйРеквизит{Name: "Номер", Type: форматТипаКодаНомера(п.strProp("NumberType"), п.intProp("NumberLength", -1))},
			стандартныйРеквизит{Name: "Стартован", Type: "Булево"},
			стандартныйРеквизит{Name: "Завершен", Type: "Булево"},
			стандартныйРеквизит{Name: "ВедущаяЗадача", Type: "ЗадачаСсылка"},
			стандартныйРеквизит{Name: "ПометкаУдаления", Type: "Булево"},
		)
	case "Задача":
		out = append(out,
			стандартныйРеквизит{Name: "Ссылка", Type: refType},
			стандартныйРеквизит{Name: "Дата", Type: "Дата"},
			стандартныйРеквизит{Name: "Номер", Type: форматТипаКодаНомера(п.strProp("NumberType"), п.intProp("NumberLength", -1))},
			стандартныйРеквизит{Name: "Наименование", Type: форматТипаКодаНомера("String", п.intProp("DescriptionLength", -1))},
			стандартныйРеквизит{Name: "БизнесПроцесс", Type: "БизнесПроцессСсылка"},
			стандартныйРеквизит{Name: "ТочкаМаршрута", Type: "ТочкаМаршрутаБизнесПроцесса"},
			стандартныйРеквизит{Name: "Выполнена", Type: "Булево"},
			стандартныйРеквизит{Name: "ДатаИсполнения", Type: "Дата"},
			стандартныйРеквизит{Name: "ПометкаУдаления", Type: "Булево"},
		)
	case "РегистрНакопления":
		regType := п.strProp("RegisterType")
		if regType == "" {
			regType = п.Kind
		}
		out = append(out,
			стандартныйРеквизит{Name: "Регистратор", Type: "ДокументСсылка"},
			стандартныйРеквизит{Name: "Период", Type: "Дата"},
			стандартныйРеквизит{Name: "НомерСтроки", Type: "Число"},
			стандартныйРеквизит{Name: "Активность", Type: "Булево"},
		)
		if regType != "Turnovers" {
			out = append(out, стандартныйРеквизит{
				Name: "ВидДвижения",
				Type: "ВидДвиженияНакопления",
				Note: "Приход | Расход (только регистр остатков)",
			})
		}
	case "РегистрСведений":
		per := п.strProp("InformationRegisterPeriodicity")
		if per == "" {
			per = п.Kind
		}
		if per != "" && per != "Nonperiodical" {
			out = append(out, стандартныйРеквизит{Name: "Период", Type: "Дата", Note: "Периодичность: " + per})
		}
		wm := п.strProp("WriteMode")
		if wm == "RecorderSubordinate" || per == "RecorderPosition" || п.HasRecs {
			out = append(out,
				стандартныйРеквизит{Name: "Регистратор", Type: "ДокументСсылка"},
				стандартныйРеквизит{Name: "НомерСтроки", Type: "Число"},
				стандартныйРеквизит{Name: "Активность", Type: "Булево"},
			)
		}
	case "РегистрБухгалтерии":
		out = append(out,
			стандартныйРеквизит{Name: "Регистратор", Type: "ДокументСсылка"},
			стандартныйРеквизит{Name: "Период", Type: "Дата"},
			стандартныйРеквизит{Name: "НомерСтроки", Type: "Число"},
			стандартныйРеквизит{Name: "Активность", Type: "Булево"},
		)
		if п.boolProp("Correspondence") {
			out = append(out,
				стандартныйРеквизит{Name: "СчетДт", Type: "ПланСчетовСсылка"},
				стандартныйРеквизит{Name: "СчетКт", Type: "ПланСчетовСсылка"},
			)
		} else {
			out = append(out, стандартныйРеквизит{Name: "Счет", Type: "ПланСчетовСсылка"})
		}
	case "РегистрРасчёта", "РегистрРасчета":
		out = append(out,
			стандартныйРеквизит{Name: "Регистратор", Type: "ДокументСсылка"},
			стандартныйРеквизит{Name: "НомерСтроки", Type: "Число"},
			стандартныйРеквизит{Name: "Активность", Type: "Булево"},
			стандартныйРеквизит{Name: "ВидРасчета", Type: "ПланВидовРасчетаСсылка"},
			стандартныйРеквизит{Name: "ПериодРегистрации", Type: "Дата"},
			стандартныйРеквизит{Name: "Сторно", Type: "Булево"},
		)
		if п.boolProp("ActionPeriod") {
			out = append(out,
				стандартныйРеквизит{Name: "ПериодДействияНачало", Type: "Дата"},
				стандартныйРеквизит{Name: "ПериодДействияКонец", Type: "Дата"},
			)
		}
		if п.boolProp("BasePeriod") {
			out = append(out,
				стандартныйРеквизит{Name: "БазовыйПериодНачало", Type: "Дата"},
				стандартныйРеквизит{Name: "БазовыйПериодКонец", Type: "Дата"},
			)
		}
	}

	// Табличные части имеют стандартные реквизиты Ссылка и НомерСтроки.
	if len(п.TableParts) > 0 {
		for _, тч := range п.TableParts {
			out = append(out,
				стандартныйРеквизит{Name: тч + ".Ссылка", Type: refType},
				стандартныйРеквизит{Name: тч + ".НомерСтроки", Type: "Число"},
			)
		}
	}
	return out
}

// ВиртуальныеТаблицы вычисляет доступные виртуальные таблицы регистра и их поля.
func ВиртуальныеТаблицы(п *паспортСвойств) []виртуальнаяТаблица {
	if п == nil {
		return nil
	}
	dims := append([]string{}, п.Dims...)
	res := append([]string{}, п.Resources...)
	attrs := append([]string{}, п.Attrs...)

	построитьПоля := func(суффиксы ...string) []string {
		поля := make([]string, 0, len(dims)+len(res)*len(суффиксы))
		поля = append(поля, dims...)
		for _, r := range res {
			for _, с := range суффиксы {
				поля = append(поля, r+с)
			}
		}
		return поля
	}

	switch п.Type {
	case "РегистрНакопления":
		regType := п.strProp("RegisterType")
		if regType == "" {
			regType = п.Kind
		}
		if regType == "Turnovers" {
			return []виртуальнаяТаблица{
				{
					Table:  п.Key + ".Обороты",
					Params: []string{"НачалоПериода", "КонецПериода", "Периодичность", "Условие"},
					Fields: построитьПоля("Оборот"),
					Note:   "Оборотный регистр: .Остатки и .ОстаткиИОбороты отсутствуют; полей Приход/Расход нет (только Оборот).",
				},
			}
		}
		return []виртуальнаяТаблица{
			{
				Table:  п.Key + ".Остатки",
				Params: []string{"Период", "Условие"},
				Fields: построитьПоля("Остаток"),
				Note:   "Регистр остатков: &Период — на начало указанного момента/дня (для конца дня — Граница(Дата, ВидГраницы.Включая)).",
			},
			{
				Table:  п.Key + ".Обороты",
				Params: []string{"НачалоПериода", "КонецПериода", "Периодичность", "Условие"},
				Fields: построитьПоля("Оборот", "Приход", "Расход"),
			},
			{
				Table:  п.Key + ".ОстаткиИОбороты",
				Params: []string{"НачалоПериода", "КонецПериода", "Периодичность", "СпособДополнения", "Условие"},
				Fields: построитьПоля("НачальныйОстаток", "Приход", "Расход", "Оборот", "КонечныйОстаток"),
			},
		}

	case "РегистрСведений":
		per := п.strProp("InformationRegisterPeriodicity")
		if per == "" {
			per = п.Kind
		}
		if per == "" || per == "Nonperiodical" {
			return nil
		}
		поля := []string{"Период"}
		wm := п.strProp("WriteMode")
		if wm == "RecorderSubordinate" || per == "RecorderPosition" || п.HasRecs {
			поля = append(поля, "Регистратор", "НомерСтроки")
		}
		поля = append(поля, dims...)
		поля = append(поля, res...)
		поля = append(поля, attrs...)
		return []виртуальнаяТаблица{
			{
				Table:  п.Key + ".СрезПоследних",
				Params: []string{"Период", "Условие"},
				Fields: поля,
				Note:   "Периодичность: " + per + ". Условия по измерениям передавайте в параметр Условие, а не в ГДЕ.",
			},
			{
				Table:  п.Key + ".СрезПервых",
				Params: []string{"Период", "Условие"},
				Fields: поля,
				Note:   "Периодичность: " + per,
			},
		}

	case "РегистрБухгалтерии":
		return []виртуальнаяТаблица{
			{
				Table:  п.Key + ".Остатки",
				Params: []string{"Период", "УсловиеСчета", "ВидыСубконто", "Условие"},
				Fields: append([]string{"Счет", "Субконто1..3", "СуммаОстаток", "СуммаОстатокДт", "СуммаОстатокКт"}, dims...),
			},
			{
				Table:  п.Key + ".Обороты",
				Params: []string{"НачалоПериода", "КонецПериода", "Периодичность", "УсловиеСчета", "ВидыСубконто", "Условие", "УсловиеКоррСчета", "ВидыКоррСубконто"},
				Fields: append([]string{"Счет", "Субконто1..3", "СуммаОборот", "СуммаОборотДт", "СуммаОборотКт"}, dims...),
			},
			{
				Table:  п.Key + ".ОстаткиИОбороты",
				Params: []string{"НачалоПериода", "КонецПериода", "Периодичность", "УсловиеСчета", "ВидыСубконто", "СпособДополнения", "Условие"},
				Fields: append([]string{"Счет", "Субконто1..3", "СуммаНачальныйОстатокДт", "СуммаНачальныйОстатокКт", "СуммаОборотДт", "СуммаОборотКт", "СуммаКонечныйОстатокДт", "СуммаКонечныйОстатокКт"}, dims...),
			},
			{
				Table:  п.Key + ".ДвиженияССубконто",
				Params: []string{"НачалоПериода", "КонецПериода", "Условие", "Порядок"},
				Fields: append([]string{"Регистратор", "Период", "НомерСтроки", "СчетДт", "СчетКт", "Сумма"}, dims...),
			},
		}

	case "РегистрРасчёта", "РегистрРасчета":
		return []виртуальнаяТаблица{
			{
				Table:  п.Key + ".ДанныеГрафика",
				Params: []string{"Условие"},
				Fields: []string{"Регистратор", "НомерСтроки", "ПериодДействия", "Значение"},
			},
			{
				Table:  п.Key + ".База" + п.Name,
				Params: []string{"Измерения", "Разрезы", "Условие"},
				Fields: append([]string{"Регистратор", "НомерСтроки", "ВидРасчета"}, res...),
				Note:   "Имя базового регистра подставляется по используемому базовому регистру расчёта.",
			},
		}
	}
	return nil
}

// форматироватьСтандартИВирт возвращает секции текста со стандартными реквизитами
// и виртуальными таблицами. Частичный сбой возвращается вместе с секциями.
func (г *Граф) форматироватьСтандартИВирт(ctx context.Context, ключ string) ([]string, error) {
	п, сбой := г.загрузитьПаспортСвойств(ctx, ключ)
	if п == nil {
		return nil, сбой
	}
	var секции []string
	if ст := СтандартныеРеквизиты(п); len(ст) > 0 {
		b, _ := json.MarshalIndent(ст, "", "  ")
		секции = append(секции, fmt.Sprintf("### стандартные реквизиты (%d)\n%s", len(ст), b))
	}
	if вт := ВиртуальныеТаблицы(п); len(вт) > 0 {
		b, _ := json.MarshalIndent(вт, "", "  ")
		секции = append(секции, fmt.Sprintf("### виртуальные таблицы (для запросов, %d)\n%s", len(вт), b))
	}
	return секции, сбой
}

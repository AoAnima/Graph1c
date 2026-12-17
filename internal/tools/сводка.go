package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"graph1c/internal/cfgdump"
	"graph1c/internal/mcp"
	"graph1c/internal/qindex"
)

// краткийЗапрос — сводка одного запроса объекта без полного SQL.
type краткийЗапрос struct {
	Source    string   `json:"source"`
	Module    string   `json:"module"`
	Line      int      `json:"line"`
	Lines     int      `json:"lines"`
	Tables    []string `json:"tables,omitempty"`
	Assembled bool     `json:"assembled,omitempty"`
}

// читательОбъекта — кто читает объект запросами.
type читательОбъекта struct {
	Object string `json:"object"`
	Source string `json:"source,omitempty"`
	Module string `json:"module"`
	Line   int    `json:"line"`
	Lines  int    `json:"lines,omitempty"`
}

// полныйЗапрос — запрос объекта с текстом (для cfg_object_queries).
type полныйЗапрос struct {
	Source    string   `json:"source"`
	Module    string   `json:"module"`
	Line      int      `json:"line"`
	Lines     int      `json:"lines"`
	HasTemp   bool     `json:"has_temp,omitempty"`
	HasSub    bool     `json:"has_sub,omitempty"`
	HasUni    bool     `json:"has_uni,omitempty"`
	Assembled bool     `json:"assembled,omitempty"`
	Tables    []string `json:"tables,omitempty"`
	Text      string   `json:"text"`
}

// префиксПутиОбъекта возвращает каталог объекта в выгрузке без суффикса .xml,
// например Reports/АнализДоступностиТоваровНаСкладах. Пустой путь без ошибки
// означает, что у объекта нет файла в выгрузке, а не что база не ответила.
func (г *Граф) префиксПутиОбъекта(ctx context.Context, key string) (string, error) {
	var строки []struct {
		Path string `json:"path"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT path FROM cfg_object WHERE key = %s", кавычка(key)), &строки); err != nil {
		return "", fmt.Errorf("путь объекта %s: %w", key, err)
	}
	if len(строки) == 0 {
		return "", nil
	}
	return strings.TrimSuffix(строки[0].Path, ".xml"), nil
}

// чтоЧитаетОбъектЗапросами возвращает компактный список запросов объекта (.bsl и СКД).
func (г *Граф) чтоЧитаетОбъектЗапросами(ctx context.Context, key string, limit int) ([]краткийЗапрос, error) {
	запросы, _, err := г.загрузитьЗапросыОбъекта(ctx, key, "", limit)
	итог := make([]краткийЗапрос, 0, len(запросы))
	for _, з := range запросы {
		итог = append(итог, краткийЗапрос{
			Source:    з.Source,
			Module:    з.Module,
			Line:      з.Line,
			Lines:     з.Lines,
			Tables:    з.Tables,
			Assembled: з.Assembled,
		})
	}
	return итог, err
}

// ктоЧитаетОбъектЗапросами возвращает объекты/модули/СКД, читающие данный объект в cfg_query_text.
func (г *Граф) ктоЧитаетОбъектЗапросами(ctx context.Context, key string, limit int) ([]читательОбъекта, error) {
	var сырые []struct {
		OwnerObj string `json:"owner_obj"`
		ModObj   string `json:"mod_obj"`
		Source   string `json:"source"`
		Module   string `json:"module"`
		Line     int    `json:"line"`
		Lines    int    `json:"lines"`
	}
	запрос := fmt.Sprintf(
		"SELECT owner.key AS owner_obj, mod.owner.key AS mod_obj, source, module, line, lines "+
			"FROM cfg_query_text WHERE assembled = false AND tables CONTAINS %s "+
			"ORDER BY module, line LIMIT %d",
		кавычка(key), limit)
	if err := г.к.ЗначениеКонтекст(ctx, запрос, &сырые); err != nil {
		return nil, fmt.Errorf("читатели объекта %s: %w", key, err)
	}
	итог := make([]читательОбъекта, 0, len(сырые))
	for _, с := range сырые {
		объект := с.OwnerObj
		if объект == "" {
			объект = с.ModObj
		}
		итог = append(итог, читательОбъекта{
			Object: объект,
			Source: с.Source,
			Module: с.Module,
			Line:   с.Line,
			Lines:  с.Lines,
		})
	}
	return итог, nil
}

// загрузитьЗапросыОбъекта собирает запросы объекта из cfg_query_text (и при отсутствии SKD
// в базе — дополняет разбором локальных Template.xml, если сервер запущен с -cfg).
// Ошибки не прерывают сборку: возвращаются вместе с найденными данными, чтобы
// вызывающий показал и результат, и причину неполноты.
func (г *Граф) загрузитьЗапросыОбъекта(ctx context.Context, key, source string, limit int) ([]полныйЗапрос, []cfgdump.СхемаСКД, error) {
	if limit <= 0 {
		limit = 20
	}
	var сбои []error
	условия := []string{"owner = " + запись("cfg_object", key)}

	var модули []struct {
		Path string `json:"path"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT path FROM cfg_module WHERE owner = %s", запись("cfg_object", key)), &модули); err != nil {
		сбои = append(сбои, fmt.Errorf("модули объекта %s: %w", key, err))
	} else {
		for _, м := range модули {
			условия = append(условия, "module = "+кавычка(м.Path))
		}
	}
	префикс, err := г.префиксПутиОбъекта(ctx, key)
	if err != nil {
		сбои = append(сбои, err)
	}
	if префикс != "" {
		условия = append(условия, "string::starts_with(module, "+кавычка(префикс+"/")+")")
	}

	где := "(" + strings.Join(условия, " OR ") + ")"
	if source != "" {
		где += " AND source = " + кавычка(source)
	}

	var сырые []struct {
		Source    string   `json:"source"`
		Module    string   `json:"module"`
		Line      int      `json:"line"`
		Lines     int      `json:"lines"`
		HasTemp   bool     `json:"has_temp"`
		HasSub    bool     `json:"has_sub"`
		HasUni    bool     `json:"has_uni"`
		Assembled bool     `json:"assembled"`
		Tables    []string `json:"tables"`
		Text      string   `json:"text"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT source, module, line, lines, has_temp, has_sub, has_uni, assembled, tables, text "+
			"FROM cfg_query_text WHERE %s ORDER BY module, line LIMIT %d",
		где, limit), &сырые); err != nil {
		сбои = append(сбои, fmt.Errorf("запросы объекта %s: %w", key, err))
		сырые = nil
	}

	итог := make([]полныйЗапрос, 0, len(сырые))
	естьSKDВБазе := false
	for _, с := range сырые {
		ист := с.Source
		if ист == "" {
			if strings.HasSuffix(с.Module, ".xml") {
				ист = "skd"
			} else {
				ист = "bsl"
			}
		}
		if ист == "skd" {
			естьSKDВБазе = true
		}
		if source != "" && ист != source {
			continue
		}
		итог = append(итог, полныйЗапрос{
			Source:    ист,
			Module:    с.Module,
			Line:      с.Line,
			Lines:     с.Lines,
			HasTemp:   с.HasTemp,
			HasSub:    с.HasSub,
			HasUni:    с.HasUni,
			Assembled: с.Assembled,
			Tables:    с.Tables,
			Text:      с.Text,
		})
	}

	var локальныеСКД []cfgdump.СхемаСКД
	if г.корень != "" && префикс != "" && (source == "" || source == "skd") && !естьSKDВБазе {
		var ошибкиСКД []error
		локальныеСКД, ошибкиСКД = г.прочитатьЛокальныеСКД(префикс)
		сбои = append(сбои, ошибкиСКД...)
		for _, скд := range локальныеСКД {
			for _, з := range скд.Запросы {
				if len(итог) >= limit {
					break
				}
				вр, вл, об, таблицы := qindex.Разметить(з.Текст)
				итог = append(итог, полныйЗапрос{
					Source:  "skd",
					Module:  скд.Путь,
					Line:    з.Строка,
					Lines:   len(strings.Split(з.Текст, "\n")),
					HasTemp: вр,
					HasSub:  вл,
					HasUni:  об,
					Tables:  таблицы,
					Text:    з.Текст,
				})
			}
		}
	}

	return итог, локальныеСКД, errors.Join(сбои...)
}

// прочитатьЛокальныеСКД читает схемы СКД из выгрузки. Битые макеты пропускаются
// с ошибкой в списке: один сломанный Template.xml не должен скрывать остальные.
func (г *Граф) прочитатьЛокальныеСКД(префикс string) ([]cfgdump.СхемаСКД, []error) {
	if г.корень == "" || префикс == "" {
		return nil, nil
	}
	var схемы []cfgdump.СхемаСКД
	var сбои []error
	проверитьМакет := func(файл, макет, путь string) {
		скд, err := cfgdump.РазборСКДФайл(файл, макет, путь)
		if err != nil {
			сбои = append(сбои, fmt.Errorf("макет %s: %w", путь, err))
			return
		}
		if скд != nil {
			схемы = append(схемы, *скд)
		}
	}

	// 1. CommonTemplates/<Name>/Ext/Template.xml
	общийФайл := filepath.Join(г.корень, filepath.FromSlash(префикс), "Ext", "Template.xml")
	if _, err := os.Stat(общийФайл); err == nil {
		проверитьМакет(общийФайл, filepath.Base(префикс), filepath.ToSlash(префикс+"/Ext/Template.xml"))
	} else if !os.IsNotExist(err) {
		сбои = append(сбои, fmt.Errorf("проверка макета %s: %w", общийФайл, err))
	}

	// 2. <Kind>/<Name>/Templates/<Tpl>/Ext/Template.xml
	шаблоныДир := filepath.Join(г.корень, filepath.FromSlash(префикс), "Templates")
	if записи, err := os.ReadDir(шаблоныДир); err == nil {
		for _, з := range записи {
			if !з.IsDir() {
				continue
			}
			файл := filepath.Join(шаблоныДир, з.Name(), "Ext", "Template.xml")
			отн := filepath.ToSlash(префикс + "/Templates/" + з.Name() + "/Ext/Template.xml")
			проверитьМакет(файл, з.Name(), отн)
		}
	} else if !os.IsNotExist(err) {
		сбои = append(сбои, fmt.Errorf("каталог макетов %s: %w", шаблоныДир, err))
	}
	return схемы, сбои
}

type элементСКД struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Syn     string `json:"syn,omitempty"`
	Type    string `json:"type,omitempty"`
	Comment string `json:"comment,omitempty"`
}

func (г *Граф) собратьЭлементыСКД(ctx context.Context, key string, локальные []cfgdump.СхемаСКД, limit int) ([]элементСКД, error) {
	var сбои []error
	var вБазе []элементСКД
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT kind, name, syn, type, comment FROM cfg_member WHERE object = %s "+
			"AND kind IN ['МакетСКД', 'ПолеСКД', 'РесурсСКД', 'ПараметрСКД'] "+
			"ORDER BY kind, name LIMIT %d",
		запись("cfg_object", key), limit), &вБазе); err != nil {
		сбои = append(сбои, fmt.Errorf("элементы СКД %s: %w", key, err))
	}
	if len(вБазе) > 0 {
		return вБазе, errors.Join(сбои...)
	}
	if len(локальные) == 0 && г.корень != "" {
		префикс, err := г.префиксПутиОбъекта(ctx, key)
		if err != nil {
			сбои = append(сбои, err)
		}
		if префикс != "" {
			var ошибкиСКД []error
			локальные, ошибкиСКД = г.прочитатьЛокальныеСКД(префикс)
			сбои = append(сбои, ошибкиСКД...)
		}
	}
	var итог []элементСКД
	for _, скд := range локальные {
		итог = append(итог, элементСКД{Kind: "МакетСКД", Name: скд.Макет, Type: скд.Путь})
		for _, блок := range []struct {
			вид    string
			список []cfgdump.Member
		}{
			{"ПолеСКД", скд.Поля},
			{"РесурсСКД", скд.Ресурсы},
			{"ПараметрСКД", скд.Параметры},
		} {
			for _, м := range блок.список {
				итог = append(итог, элементСКД{
					Kind:    блок.вид,
					Name:    скд.Макет + "." + м.Name,
					Syn:     м.Syn,
					Type:    м.Type,
					Comment: м.Comment,
				})
				if len(итог) >= limit {
					return итог, errors.Join(сбои...)
				}
			}
		}
	}
	return итог, errors.Join(сбои...)
}

// cfgObjectQueries возвращает все запросы объекта (.bsl + СКД) и структуру СКД.
func (г *Граф) cfgObjectQueries(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Отчет.АнализДоступностиТоваровНаСкладах"), nil
	}
	key = нормализоватьКлюч(key)
	source, _ := mcp.Args(args).String("source", "")
	full := mcp.Args(args).Bool("full", false)
	limit, _ := mcp.Args(args).Int("limit", 20, 1, 100)

	запросы, локальныеСКД, сбойЗапросов := г.загрузитьЗапросыОбъекта(ctx, key, source, limit)
	элементыСКД, сбойСКД := г.собратьЭлементыСКД(ctx, key, локальныеСКД, 80)
	сбой := errors.Join(сбойЗапросов, сбойСКД)

	if len(запросы) == 0 && len(элементыСКД) == 0 {
		if сбой != nil {
			return mcp.ErrorResult("не удалось прочитать запросы и СКД объекта %s: %v", key, сбой), nil
		}
		return mcp.TextResult(fmt.Sprintf("у объекта %s не найдено запросов и схем СКД", key)), nil
	}

	maxSQL := 1000
	if full {
		maxSQL = 12000
	}
	for i := range запросы {
		запросы[i].Text = обрезатьРуны(запросы[i].Text, maxSQL)
	}

	var секции []string
	if len(запросы) > 0 {
		b, _ := json.MarshalIndent(запросы, "", "  ")
		секции = append(секции, fmt.Sprintf("### запросы объекта %s (%d)\n%s", key, len(запросы), b))
	}
	if len(элементыСКД) > 0 {
		b, _ := json.MarshalIndent(элементыСКД, "", "  ")
		секции = append(секции, fmt.Sprintf("### структура СКД (%d)\n%s", len(элементыСКД), b))
	}
	if блок := секцияПредупреждений(строкиОшибки(сбой)); блок != "" {
		секции = append(секции, блок)
	}
	return mcp.TextResult(strings.Join(секции, "\n\n")), nil
}

type событиеФормыСводка struct {
	Form    string `json:"form"`
	Kind    string `json:"kind"`
	Element string `json:"element"`
	Event   string `json:"event,omitempty"`
	Handler string `json:"handler,omitempty"`
}

func (г *Граф) собратьСобытияФормОбъекта(ctx context.Context, key string, limit int) ([]событиеФормыСводка, error) {
	var rows []событиеФормыСводка
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT form, kind, element, event, handler FROM cfg_form_event "+
			"WHERE object = %s ORDER BY form, kind, element, event LIMIT %d",
		запись("cfg_object", key), limit), &rows); err != nil {
		return nil, fmt.Errorf("события форм %s: %w", key, err)
	}
	return rows, nil
}

// cfgObjectSummary возвращает единую сводную картину работы любого объекта за 1 вызов.
//
// Состав выдаётся целиком в пределах бюджета: из SQL убран фильтр видов, поэтому
// обычные реквизиты и реквизиты ТЧ больше не теряются. Полнота состава — по
// счётчикам видов и мета total/shown/truncated; источник истины для состава —
// cfg_object_members.
func (г *Граф) cfgObjectSummary(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Отчеты.АнализДоступностиТоваровНаСкладах"), nil
	}
	key = нормализоватьКлюч(key)
	опц := разобратьОпцииПаспорта(args, 40)
	limit := опц.Лимит
	куда := запись("cfg_object", key)

	запросы := []string{
		fmt.Sprintf("SELECT key, type, name, syn, kind, path, in_count, out_count, modules, defined, calls FROM cfg_object WHERE key = %s", кавычка(key)),
	}
	добавить := func(запрос string) int {
		запросы = append(запросы, запрос)
		return len(запросы) - 1
	}
	iЧлены, iОсобые, iСсылкиИсх, iСсылкиВх, iВызовыВх, iВызовыИсх := -1, -1, -1, -1, -1, -1
	if опц.Секции["members"] {
		// Без фильтра видов: Реквизит и РеквизитТЧ — такие же члены состава.
		// Без LIMIT: состав сверяется с cfg_object_members; бюджет режет рендер.
		iЧлены = добавить(fmt.Sprintf(
			"SELECT kind, name, syn, type, comment FROM cfg_member WHERE object = %s ORDER BY kind, name", куда))
	}
	if опц.Секции["based_on"] || опц.Секции["movements"] || опц.Секции["movers"] {
		iОсобые = добавить(fmt.Sprintf("SELECT in.key AS from_obj, out.key AS to_obj, via, name FROM cfg_ref WHERE (in = %s OR out = %s) AND via IN ['Движение', 'НаОсновании', 'Подписка', 'Подсистема', 'Обработчик', 'РегламентноеЗадание'] ORDER BY via, from_obj, to_obj LIMIT %d", куда, куда, limit))
	}
	if опц.Секции["refs"] {
		iСсылкиИсх = добавить(fmt.Sprintf("SELECT out.key AS target, via, name AS member FROM cfg_ref WHERE in = %s AND via NOT IN ['Движение', 'НаОсновании', 'Подписка', 'Подсистема'] ORDER BY target, via LIMIT %d", куда, limit))
		iСсылкиВх = добавить(fmt.Sprintf("SELECT in.key AS owner, via, name AS member FROM cfg_ref WHERE out = %s AND via NOT IN ['Движение', 'НаОсновании', 'Подписка', 'Подсистема'] ORDER BY owner, via LIMIT %d", куда, limit))
	}
	if опц.Секции["use"] {
		iВызовыВх = добавить(fmt.Sprintf("SELECT in.key AS caller, via, places FROM cfg_use WHERE out = %s ORDER BY places DESC, caller LIMIT %d", куда, limit))
		iВызовыИсх = добавить(fmt.Sprintf("SELECT out.key AS callee, via, places FROM cfg_use WHERE in = %s ORDER BY places DESC, callee LIMIT %d", куда, limit))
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
	если(iЧлены, "состав", &п.Members)
	если(iОсобые, "особые связи", &п.SpecialRef)
	если(iСсылкиИсх, "исходящие ссылки", &п.RefOut)
	если(iСсылкиВх, "входящие ссылки", &п.RefIn)
	если(iВызовыВх, "кто использует объект", &п.UseIn)
	если(iВызовыИсх, "что использует объект", &п.UseOut)
	разложитьОсобые(п)

	if опц.Секции["queries"] {
		п.Queries, err = г.чтоЧитаетОбъектЗапросами(ctx, key, limit)
		п.предупредить("запросы объекта", err)
	}
	if опц.Секции["readers"] {
		п.Readers, err = г.ктоЧитаетОбъектЗапросами(ctx, key, limit)
		п.предупредить("читатели объекта", err)
	}

	if опц.Секции["methods"] || опц.Секции["tasks"] {
		методы, _, сбойМетодов := г.собратьМетодыОбъекта(ctx, key, "", false, limit)
		п.Methods = методы
		п.предупредить("методы", сбойМетодов)
		виделЗадачу := map[string]bool{}
		for _, м := range п.Methods {
			for _, з := range м.Tasks {
				if !виделЗадачу[з] {
					виделЗадачу[з] = true
					п.Tasks = append(п.Tasks, з)
				}
			}
		}
		sort.Strings(п.Tasks)
	}

	if опц.Секции["std_attrs"] || опц.Секции["virt_tables"] {
		пас, сбойСвойств := г.загрузитьПаспортСвойств(ctx, key)
		п.предупредить("свойства объекта", сбойСвойств)
		if пас != nil {
			п.StdAttrs = СтандартныеРеквизиты(пас)
			п.VirtTables = ВиртуальныеТаблицы(пас)
		}
	}
	// Права/RLS и события форм — тяжёлые и не всегда нужны: только явно или в full.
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

// проставитьМету заполняет total/shown/truncated для секций, у которых нет
// собственного счётчика. Состав считается по видам: total — все члены объекта.
func проставитьМету(п *паспортСекции, опц опцииПаспорта) {
	if len(п.Members) > 0 {
		виды := map[string]int{}
		for _, м := range п.Members {
			виды[м.Kind]++
		}
		показано := 0
		группы := map[string]int{}
		for _, м := range п.Members {
			группы[м.Kind]++
		}
		for _, n := range группы {
			if n > опц.Лимит {
				показано += опц.Лимит
			} else {
				показано += n
			}
		}
		п.задатьМета("members", len(п.Members), показано, виды)
	}
	if len(п.Methods) > 0 {
		показано := len(п.Methods)
		if показано > опц.Лимит {
			показано = опц.Лимит
		}
		п.задатьМета("methods", len(п.Methods), показано, nil)
	}
}

// разложитьОсобые раскладывает связи «Движение» на движения и регистраторы,
// чтобы секции движений и регистраторов не дублировали особые связи.
func разложитьОсобые(п *паспортСекции) {
	вРегистры := map[string]bool{}
	регистраторы := map[string]bool{}
	for _, с := range п.SpecialRef {
		if с.Via != "Движение" {
			continue
		}
		switch п.Key {
		case с.From:
			if !вРегистры[с.To] {
				вРегистры[с.To] = true
				п.Movements = append(п.Movements, с.To)
			}
		case с.To:
			if !регистраторы[с.From] {
				регистраторы[с.From] = true
				п.Movers = append(п.Movers, с.From)
			}
		default:
			// Связь не с этим объектом — не должна попадать в его паспорт.
		}
	}
	sort.Strings(п.Movements)
	sort.Strings(п.Movers)
}

func проставитьСвязиМету(п *паспортСекции) {
	if len(п.RefOut) > 0 || len(п.RefIn) > 0 {
		п.задатьМета("refs", len(п.RefOut)+len(п.RefIn), len(п.RefOut)+len(п.RefIn), nil)
	}
	if len(п.UseIn) > 0 || len(п.UseOut) > 0 {
		п.задатьМета("use", len(п.UseIn)+len(п.UseOut), len(п.UseIn)+len(п.UseOut), nil)
	}
	if len(п.Queries) > 0 {
		п.задатьМета("queries", len(п.Queries), len(п.Queries), nil)
	}
	if len(п.Readers) > 0 {
		п.задатьМета("readers", len(п.Readers), len(п.Readers), nil)
	}
}

type правоРолиЗапись struct {
	RoleName  string   `json:"role"`
	Object    string   `json:"object"`
	SetForNew bool     `json:"set_for_new,omitempty"`
	Rights    []string `json:"rights,omitempty"`
	Denied    []string `json:"denied,omitempty"`
	RLS       []string `json:"rls,omitempty"`
}

func (г *Граф) праваОбъекта(ctx context.Context, key string, limit int) ([]правоРолиЗапись, error) {
	var rows []правоРолиЗапись
	if err := г.к.ЗначениеКонтекст(ctx, fmt.Sprintf(
		"SELECT role_name AS role, object, set_for_new, rights, denied, rls FROM cfg_right "+
			"WHERE object_key = %s ORDER BY role, object LIMIT %d",
		кавычка(key), limit), &rows); err != nil {
		return nil, fmt.Errorf("права объекта %s: %w", key, err)
	}
	return rows, nil
}

// cfgRoleRights отвечает на вопросы о правах ролей и RLS (по объекту, по роли или по наличию RLS).
func (г *Граф) cfgRoleRights(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	объект, _ := mcp.Args(args).String("object", "")
	роль, _ := mcp.Args(args).String("role", "")
	право, _ := mcp.Args(args).String("right", "")
	толькоRLS := mcp.Args(args).Bool("only_rls", false)
	лимит, _ := mcp.Args(args).Int("limit", 60, 1, 500)

	var где []string
	if объект != "" {
		объект = нормализоватьКлюч(объект)
		где = append(где, "object_key = "+кавычка(объект))
	}
	if роль != "" {
		имяРоли := strings.TrimPrefix(роль, "Роль.")
		где = append(где, "role_name = "+кавычка(имяРоли))
	}
	if право != "" {
		где = append(где, "rights CONTAINS "+кавычка(право))
	}
	if толькоRLS {
		где = append(где, "array::len(rls) > 0")
	}
	if len(где) == 0 {
		return mcp.ErrorResult("укажите object, role, right или only_rls=true"), nil
	}

	var rows []правоРолиЗапись
	запрос := fmt.Sprintf(
		"SELECT role_name AS role, object, set_for_new, rights, denied, rls FROM cfg_right WHERE %s ORDER BY role, object LIMIT %d",
		strings.Join(где, " AND "), лимит)
	if err := г.к.ЗначениеКонтекст(ctx, запрос, &rows); err != nil {
		return mcp.ErrorResult("поиск прав ролей: %v", err), nil
	}
	if len(rows) == 0 {
		return mcp.TextResult("подходящих записей в cfg_right не найдено"), nil
	}
	b, _ := json.MarshalIndent(rows, "", "  ")
	return mcp.TextResult(fmt.Sprintf("### права ролей (%d)\n%s", len(rows), b)), nil
}

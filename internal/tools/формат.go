package tools

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"graph1c/internal/mcp"
)

// паспортСтрока — данные для компактного Markdown-рендера паспорта объекта.
type паспортСекции struct {
	Key        string                `json:"key"`
	ObjRows    []паспортОбъект       `json:"object,omitempty"`
	Movements  []string              `json:"movements,omitempty"`
	Movers     []string              `json:"movers,omitempty"`
	SpecialRef []связьНаправление    `json:"special_refs,omitempty"`
	Members    []членСтрока          `json:"members,omitempty"`
	RefOut     []связьПоле           `json:"refs_out,omitempty"`
	RefIn      []связьПоле           `json:"refs_in,omitempty"`
	UseIn      []вызовСвязь          `json:"use_in,omitempty"`
	UseOut     []вызовСвязь          `json:"use_out,omitempty"`
	Modules    []модульСтрока        `json:"modules,omitempty"`
	Queries    []краткийЗапрос       `json:"queries,omitempty"`
	Readers    []читательОбъекта     `json:"readers,omitempty"`
	BasedOn    []string              `json:"based_on,omitempty"`
	Tasks      []string              `json:"tasks,omitempty"`
	Methods    []методОбъекта        `json:"methods,omitempty"`
	StdAttrs   []стандартныйРеквизит `json:"std_attrs,omitempty"`
	VirtTables []виртуальнаяТаблица  `json:"virt_tables,omitempty"`
	FormEvents []событиеФормыСводка  `json:"form_events,omitempty"`
	Rights     []правоРолиЗапись     `json:"rights,omitempty"`
	// Мета — total/shown/truncated по разделам. Без неё обрезанная секция
	// выглядит полной, и агент делает вывод по неполным данным.
	Мета map[string]паспортМета `json:"meta,omitempty"`
	// Предупреждения — разделы, которые не удалось собрать. Ошибка базы не
	// должна выглядеть как «данных нет»: агент обязан увидеть причину.
	Предупреждения []string `json:"warnings,omitempty"`
}

// паспортМета показывает, сколько записей в разделе всего и сколько попало
// в ответ. Виды — счётчики по kind для состава объекта.
type паспортМета struct {
	Total     int            `json:"total"`
	Shown     int            `json:"shown"`
	Truncated bool           `json:"truncated"`
	Kinds     map[string]int `json:"kinds,omitempty"`
}

func (п *паспортСекции) мета(раздел string) паспортМета {
	if п.Мета == nil {
		return паспортМета{}
	}
	return п.Мета[раздел]
}

func (п *паспортСекции) задатьМета(раздел string, всего, показано int, виды map[string]int) {
	if п.Мета == nil {
		п.Мета = map[string]паспортМета{}
	}
	if показано > всего {
		всего = показано
	}
	п.Мета[раздел] = паспортМета{
		Total: всего, Shown: показано, Truncated: всего > показано, Kinds: виды,
	}
}

// опцииПаспорта — единые параметры паспортных инструментов.
type опцииПаспорта struct {
	Режим        string
	Секции       map[string]bool
	Лимит        int
	МаксСимволов int
	Формат       string
	Полный       bool
}

var разделыПаспорта = map[string]string{
	"object": "object", "объект": "object",
	"movements": "movements", "движения": "movements",
	"movers": "movers", "регистраторы": "movers",
	"based_on": "based_on", "основание": "based_on", "на_основании": "based_on",
	"special": "special", "особые": "special",
	"members": "members", "состав": "members",
	"refs": "refs", "ссылки": "refs",
	"use": "use", "вызовы": "use",
	"queries": "queries", "запросы": "queries",
	"readers": "readers", "читатели": "readers",
	"modules": "modules", "модули": "modules",
	"tasks": "tasks", "задачи": "tasks",
	"methods": "methods", "методы": "methods",
	"std_attrs": "std_attrs", "стандартные": "std_attrs",
	"virt_tables": "virt_tables", "виртуальные": "virt_tables",
	"form_events": "form_events", "формы": "form_events",
	"rights": "rights", "права": "rights",
}

// разобратьОпцииПаспорта читает mode/sections/limit/max_chars/format.
//
// В brief действует общий бюджет: лучше показать меньше разделов и честно
// сказать, что осталось, чем вернуть 20 тысяч символов и потерять контекст.
func разобратьОпцииПаспорта(args map[string]any, лимитПоУмолчанию int) опцииПаспорта {
	режим, _ := mcp.Args(args).String("mode", "brief")
	режим = strings.ToLower(strings.TrimSpace(режим))
	if режим != "full" {
		режим = "brief"
	}
	лимит, _ := mcp.Args(args).Int("limit", лимитПоУмолчанию, 1, 500)
	макс, _ := mcp.Args(args).Int("max_chars", 0, 0, 200000)
	if макс == 0 {
		if режим == "full" {
			макс = 30000
		} else {
			макс = 6000
		}
	}
	формат, _ := mcp.Args(args).String("format", "md")
	формат = strings.ToLower(strings.TrimSpace(формат))
	if формат != "json" {
		формат = "md"
	}
	опц := опцииПаспорта{
		Режим: режим, Лимит: лимит, МаксСимволов: макс, Формат: формат,
		Полный: режим == "full", Секции: map[string]bool{},
	}
	if сырые, _ := mcp.Args(args).String("sections", ""); strings.TrimSpace(сырые) != "" {
		for _, часть := range strings.FieldsFunc(сырые, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t'
		}) {
			if канон, ок := разделыПаспорта[strings.ToLower(strings.TrimSpace(часть))]; ок {
				опц.Секции[канон] = true
			}
		}
	}
	if len(опц.Секции) == 0 {
		for _, имя := range []string{
			"object", "movements", "based_on", "members", "refs", "use",
			"methods", "tasks", "queries", "readers", "std_attrs", "modules",
		} {
			опц.Секции[имя] = true
		}
		if режим == "full" {
			for _, имя := range []string{"movers", "special", "virt_tables", "form_events", "rights"} {
				опц.Секции[имя] = true
			}
		}
	}
	return опц
}

// предупредить запоминает сбой раздела, не прерывая сборку остальных.
// errors.Join склеивает несколько сбоев через перевод строки, поэтому каждый
// сбой становится отдельным пунктом, а не ломает разметку списка.
func (п *паспортСекции) предупредить(раздел string, err error) {
	for _, строка := range строкиОшибки(err) {
		п.Предупреждения = append(п.Предупреждения, раздел+": "+строка)
	}
}

// строкиОшибки разбивает ошибку на непустые строки: так несколько сбоев из
// errors.Join попадают в ответ отдельными пунктами и не теряются.
func строкиОшибки(err error) []string {
	if err == nil {
		return nil
	}
	var итог []string
	for _, строка := range strings.Split(err.Error(), "\n") {
		if строка = strings.TrimSpace(строка); строка != "" {
			итог = append(итог, строка)
		}
	}
	return итог
}

// секцияПредупреждений рендерит сбои разделов, чтобы частичный ответ был
// вместе с причиной, а не выглядел как полный и пустой.
func секцияПредупреждений(предупреждения []string) string {
	if len(предупреждения) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("### Предупреждения\n")
	for _, п := range предупреждения {
		b.WriteString("- " + п + "\n")
	}
	return strings.TrimSpace(b.String())
}

type паспортОбъект struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Syn      string `json:"syn"`
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	InCount  int    `json:"in_count"`
	OutCount int    `json:"out_count"`
	Modules  int    `json:"modules"`
	Defined  int    `json:"defined"`
	Calls    int    `json:"calls"`
}

type связьНаправление struct {
	From string `json:"from_obj"`
	To   string `json:"to_obj"`
	Via  string `json:"via"`
	Name string `json:"name"`
}

type членСтрока struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Syn     string `json:"syn"`
	Type    string `json:"type"`
	Comment string `json:"comment"`
}

type связьПоле struct {
	Target string `json:"target"`
	Owner  string `json:"owner"`
	Via    string `json:"via"`
	Member string `json:"member"`
}

type вызовСвязь struct {
	Caller string `json:"caller"`
	Callee string `json:"callee"`
	Via    string `json:"via"`
	Places int    `json:"places"`
}

type модульСтрока struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// декор разбирает результат одного оператора. Ошибка разбора — это не «данных
// нет»: вызывающий обязан показать её как предупреждение.
func декор(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("разбор результата: %w", err)
	}
	return nil
}

// рендерПаспортаMarkdown собирает компактный, читаемый Markdown вместо многострочного JSON.
// Сокращает объём ответа в ~8–10 раз при сохранении всех фактов.
func рендерПаспортаMarkdown(п *паспортСекции) string {
	var b strings.Builder

	if len(п.ObjRows) == 0 {
		итог := fmt.Sprintf("ничего не найдено по объекту `%s`", п.Key)
		if блок := секцияПредупреждений(п.Предупреждения); блок != "" {
			итог += "\n\n" + блок
		}
		return итог
	}
	о := п.ObjRows[0]
	заг := "**" + о.Key + "**"
	if о.Syn != "" && о.Syn != о.Name {
		заг += " («" + о.Syn + "»)"
	}
	var meta []string
	if о.Kind != "" {
		meta = append(meta, "вид: "+о.Kind)
	}
	if о.Path != "" {
		meta = append(meta, "файл: `"+о.Path+"`")
	}
	meta = append(meta, fmt.Sprintf("модулей: %d, методов: %d, вызовов: %d, вх: %d, исх: %d",
		о.Modules, о.Defined, о.Calls, о.InCount, о.OutCount))
	fmt.Fprintf(&b, "## Объект\n%s — %s\n", заг, strings.Join(meta, " | "))

	if len(п.Movements) > 0 {
		fmt.Fprintf(&b, "\n### Движения по регистрам (%d)\n- %s\n",
			len(п.Movements), strings.Join(обернутьБэктики(п.Movements), ", "))
	}
	if len(п.Movers) > 0 {
		fmt.Fprintf(&b, "\n### Документы, двигающие регистр (%d)\n- %s\n",
			len(п.Movers), strings.Join(обернутьБэктики(п.Movers), ", "))
	}

	if len(п.BasedOn) > 0 || len(п.SpecialRef) > 0 {
		var наОснВх, наОснИсх, подписки, прочее []string
		виделНаОсн := map[string]bool{}
		for _, бо := range п.BasedOn {
			виделНаОсн[бо] = true
			наОснИсх = append(наОснИсх, "`"+бо+"`")
		}
		for _, с := range п.SpecialRef {
			switch с.Via {
			case "НаОсновании":
				if с.To == п.Key {
					наОснВх = append(наОснВх, "`"+с.From+"`")
				} else if с.From == п.Key && !виделНаОсн[с.To] {
					виделНаОсн[с.To] = true
					наОснИсх = append(наОснИсх, "`"+с.To+"`")
				}
			case "Подписка":
				подписки = append(подписки, fmt.Sprintf("- Подписка `%s`: `%s`", с.Name, с.From))
			default:
				прочее = append(прочее, fmt.Sprintf("- %s: `%s` → `%s` (%s)", с.Via, с.From, с.To, с.Name))
			}
		}
		if len(наОснВх) > 0 || len(наОснИсх) > 0 || len(подписки) > 0 || len(прочее) > 0 {
			b.WriteString("\n### Ввод на основании, подписки и подсистемы\n")
			if len(наОснИсх) > 0 {
				fmt.Fprintf(&b, "- **Вводится на основании →** %s\n", strings.Join(наОснИсх, ", "))
			}
			if len(наОснВх) > 0 {
				fmt.Fprintf(&b, "- **На основании объекта создаются ←** %s\n", strings.Join(наОснВх, ", "))
			}
			for _, p := range подписки {
				b.WriteString(p + "\n")
			}
			for _, p := range прочее {
				b.WriteString(p + "\n")
			}
		}
	}

	if len(п.Members) > 0 {
		fmt.Fprintf(&b, "\n### Состав и доработки (%d)\n", len(п.Members))
		for _, м := range п.Members {
			line := fmt.Sprintf("- %s `%s`", м.Kind, м.Name)
			if м.Type != "" {
				line += " [" + м.Type + "]"
			}
			if м.Comment != "" {
				line += " — " + обрезатьРуны(strings.ReplaceAll(м.Comment, "\n", " "), 120)
			}
			b.WriteString(line + "\n")
		}
	}

	if len(п.RefOut) > 0 {
		группы := сгруппироватьСсылки(п.RefOut, false)
		fmt.Fprintf(&b, "\n### Исходящие ссылки cfg_ref (%d)\n", len(п.RefOut))
		for _, g := range группы {
			b.WriteString("- `" + g.obj + "` ← " + g.fields + "\n")
		}
	}
	if len(п.RefIn) > 0 {
		группы := сгруппироватьСсылки(п.RefIn, true)
		fmt.Fprintf(&b, "\n### Входящие ссылки cfg_ref (%d)\n", len(п.RefIn))
		for _, g := range группы {
			b.WriteString("- `" + g.obj + "` → " + g.fields + "\n")
		}
	}

	if len(п.UseIn) > 0 {
		fmt.Fprintf(&b, "\n### Кто вызывает код объекта cfg_use (%d)\n", len(п.UseIn))
		for _, u := range п.UseIn {
			fmt.Fprintf(&b, "- `%s` (%d: %s)\n", u.Caller, u.Places, u.Via)
		}
	}
	if len(п.UseOut) > 0 {
		fmt.Fprintf(&b, "\n### Кого вызывает объект cfg_use (%d)\n", len(п.UseOut))
		for _, u := range п.UseOut {
			fmt.Fprintf(&b, "- `%s` (%d: %s)\n", u.Callee, u.Places, u.Via)
		}
	}

	if len(п.Queries) > 0 {
		fmt.Fprintf(&b, "\n### Что читает запросами / СКД (%d)\n", len(п.Queries))
		for _, q := range п.Queries {
			тег := q.Source
			if тег == "" {
				тег = "bsl"
			}
			табл := strings.Join(q.Tables, ", ")
			if табл == "" {
				табл = "(таблицы не распознаны)"
			}
			fmt.Fprintf(&b, "- [%s] `%s`:%d (%d стр.) → %s\n", тег, q.Module, q.Line, q.Lines, табл)
		}
	}
	if len(п.Readers) > 0 {
		fmt.Fprintf(&b, "\n### Кто читает объект запросами (%d)\n", len(п.Readers))
		for _, r := range п.Readers {
			ист := r.Source
			if ист == "" {
				ист = "bsl"
			}
			fmt.Fprintf(&b, "- [%s] `%s` (`%s`:%d, %d стр.)\n", ист, r.Object, r.Module, r.Line, r.Lines)
		}
	}

	if len(п.Modules) > 0 {
		fmt.Fprintf(&b, "\n### Модули (%d)\n", len(п.Modules))
		for _, м := range п.Modules {
			fmt.Fprintf(&b, "- %s: `%s`\n", м.Kind, м.Path)
		}
	}

	if len(п.Tasks) > 0 {
		fmt.Fprintf(&b, "\n### Метки #задача в коде (%d)\n%s\n", len(п.Tasks), strings.Join(п.Tasks, ", "))
	}

	if len(п.Methods) > 0 {
		fmt.Fprintf(&b, "\n### Методы объекта (%d)\n", len(п.Methods))
		for _, м := range п.Methods {
			baseMod := filepath.Base(м.Path)
			экспорт := ""
			if м.Export {
				экспорт = " Экспорт"
			}
			диапазон := fmt.Sprintf("стр. %d", м.Line)
			if м.EndLine > м.Line {
				диапазон = fmt.Sprintf("стр. %d–%d (%d стр.)", м.Line, м.EndLine, м.Lines)
			}
			line := fmt.Sprintf("- `%s` (%s%s, `%s`, %s)", м.Name, м.Kind, экспорт, baseMod, диапазон)
			if len(м.Tasks) > 0 {
				line += " [" + strings.Join(м.Tasks, ",") + "]"
			}
			if len(м.BoundToForm) > 0 {
				line += " | форма: " + strings.Join(м.BoundToForm, "; ")
			}
			if м.DocComment != "" {
				line += " — " + обрезатьРуны(strings.ReplaceAll(м.DocComment, "\n", " "), 100)
			}
			b.WriteString(line + "\n")
		}
	}

	if len(п.StdAttrs) > 0 {
		части := make([]string, 0, len(п.StdAttrs))
		for _, r := range п.StdAttrs {
			item := r.Name + " (`" + r.Type + "`)"
			if r.Note != "" {
				item += " [" + r.Note + "]"
			}
			части = append(части, item)
		}
		fmt.Fprintf(&b, "\n### Стандартные реквизиты (%d)\n%s\n", len(п.StdAttrs), strings.Join(части, ", "))
	}
	if len(п.VirtTables) > 0 {
		fmt.Fprintf(&b, "\n### Виртуальные таблицы (%d)\n", len(п.VirtTables))
		for _, вт := range п.VirtTables {
			line := fmt.Sprintf("- `%s(%s)` → %s", вт.Table, strings.Join(вт.Params, ", "), strings.Join(вт.Fields, ", "))
			if вт.Note != "" {
				line += " — *" + вт.Note + "*"
			}
			b.WriteString(line + "\n")
		}
	}

	if len(п.FormEvents) > 0 {
		fmt.Fprintf(&b, "\n### События, команды и реквизиты форм (%d)\n", len(п.FormEvents))
		for _, f := range п.FormEvents {
			if f.Handler != "" {
				fmt.Fprintf(&b, "- `%s`: %s.%s → `%s`\n", f.Form, f.Element, f.Event, f.Handler)
			} else {
				fmt.Fprintf(&b, "- `%s`: реквизит `%s` [%s]\n", f.Form, f.Element, f.Event)
			}
		}
	}

	if len(п.Rights) > 0 {
		fmt.Fprintf(&b, "\n### Права ролей и RLS (%d)\n", len(п.Rights))
		for _, r := range п.Rights {
			line := fmt.Sprintf("- **%s** (`%s`): %s", r.RoleName, r.Object, strings.Join(r.Rights, ", "))
			if len(r.Denied) > 0 {
				line += " | запрещено: " + strings.Join(r.Denied, ", ")
			}
			if len(r.RLS) > 0 {
				line += " | RLS: " + strings.Join(r.RLS, "; ")
			}
			b.WriteString(line + "\n")
		}
	}

	if блок := секцияПредупреждений(п.Предупреждения); блок != "" {
		b.WriteString("\n" + блок + "\n")
	}

	return strings.TrimSpace(b.String())
}

type ссылкаГруппа struct {
	obj    string
	fields string
	count  int
}

func сгруппироватьСсылки(rows []связьПоле, byOwner bool) []ссылкаГруппа {
	order := []string{}
	byObj := map[string][]string{}
	for _, r := range rows {
		obj := r.Target
		if byOwner {
			obj = r.Owner
		}
		if _, ok := byObj[obj]; !ok {
			order = append(order, obj)
		}
		label := r.Member
		if label == "" {
			label = r.Via
		}
		byObj[obj] = append(byObj[obj], label)
	}
	out := make([]ссылкаГруппа, 0, len(order))
	for _, obj := range order {
		out = append(out, ссылкаГруппа{obj: obj, fields: strings.Join(byObj[obj], ", "), count: len(byObj[obj])})
	}
	return out
}

func обернутьБэктики(items []string) []string {
	sort.Strings(items)
	res := make([]string, 0, len(items))
	for _, s := range items {
		res = append(res, "`"+s+"`")
	}
	return res
}

// отфильтроватьСекции убирает из паспорта данные секций, которые не запрошены:
// JSON не должен содержать лишние тяжёлые разделы, выключенные sections/mode.
func отфильтроватьСекции(п *паспортСекции, опц опцииПаспорта) паспортСекции {
	res := *п
	if !опц.Секции["movements"] {
		res.Movements = nil
	}
	if !опц.Секции["movers"] {
		res.Movers = nil
	}
	if !опц.Секции["based_on"] {
		res.BasedOn = nil
		res.SpecialRef = nil
	}
	if !опц.Секции["members"] {
		res.Members = nil
	}
	if !опц.Секции["refs"] {
		res.RefOut = nil
		res.RefIn = nil
	}
	if !опц.Секции["use"] {
		res.UseIn = nil
		res.UseOut = nil
	}
	if !опц.Секции["queries"] {
		res.Queries = nil
	}
	if !опц.Секции["readers"] {
		res.Readers = nil
	}
	if !опц.Секции["modules"] {
		res.Modules = nil
	}
	if !опц.Секции["tasks"] {
		res.Tasks = nil
	}
	if !опц.Секции["methods"] {
		res.Methods = nil
	}
	if !опц.Секции["std_attrs"] {
		res.StdAttrs = nil
	}
	if !опц.Секции["virt_tables"] {
		res.VirtTables = nil
	}
	if !опц.Секции["form_events"] {
		res.FormEvents = nil
	}
	if !опц.Секции["rights"] {
		res.Rights = nil
	}
	return res
}

// рендерПаспорта — единая точка вывода паспорта: Markdown с бюджетом либо JSON.
func рендерПаспорта(п *паспортСекции, опц опцииПаспорта) string {
	if опц.Формат == "json" {
		вид := отфильтроватьСекции(п, опц)
		if вид.Мета == nil {
			вид.Мета = map[string]паспортМета{}
		}
		// В JSON отдаются собранные массивы целиком: счётчик показанного равен total.
		for раздел, м := range вид.Мета {
			м.Shown = м.Total
			м.Truncated = false
			вид.Мета[раздел] = м
		}
		данные, err := json.MarshalIndent(&вид, "", "  ")
		if err != nil {
			return fmt.Sprintf("ошибка сериализации паспорта: %v", err)
		}
		return string(данные)
	}
	if len(п.ObjRows) == 0 {
		итог := fmt.Sprintf("ничего не найдено по объекту `%s`", п.Key)
		if блок := секцияПредупреждений(п.Предупреждения); блок != "" {
			итог += "\n\n" + блок
		}
		return итог
	}

	var b strings.Builder
	b.WriteString(разделОбъект(п))
	было := b.Len()

	положить := func(имя, текст string, всего int) {
		if !опц.Секции[имя] || strings.TrimSpace(текст) == "" {
			return
		}
		// Заголовок раздела уже содержит total/shown. Если он не влезает,
		// заменяем раздел одной строкой: обрезать список посредине нельзя.
		if b.Len()+len(текст)+2 > опц.МаксСимволов {
			строка := fmt.Sprintf(
				"- **%s**: total=%d, shown=0, truncated=true — не показан, чтобы уложиться в бюджет; %s\n",
				имя, всего, подсказкаРаздела(имя, п.Key))
			if b.Len()+len(строка) <= опц.МаксСимволов {
				b.WriteString("\n" + строка)
			}
			return
		}
		b.WriteString("\n" + текст)
	}

	положить("movements", разделДвижения(п), len(п.Movements))
	положить("movers", разделРегистраторы(п), len(п.Movers))
	положить("based_on", разделОсобые(п), len(п.BasedOn)+len(п.SpecialRef))
	положить("members", разделСостав(п, опц.Лимит), метаВсего(п, "members", len(п.Members)))
	положить("refs", разделСсылки(п, опц.Лимит), len(п.RefOut)+len(п.RefIn))
	положить("use", разделВызовы(п), len(п.UseIn)+len(п.UseOut))
	положить("methods", разделМетоды(п, опц.Лимит), метаВсего(п, "methods", len(п.Methods)))
	положить("tasks", разделЗадачи(п), len(п.Tasks))
	положить("queries", разделЗапросы(п), len(п.Queries))
	положить("readers", разделЧитатели(п), len(п.Readers))
	положить("std_attrs", разделСтандартные(п), len(п.StdAttrs))
	положить("virt_tables", разделВиртуальные(п), len(п.VirtTables))
	положить("modules", разделМодули(п), len(п.Modules))
	положить("form_events", разделСобытияФорм(п), len(п.FormEvents))
	положить("rights", разделПрава(п), len(п.Rights))

	if блок := секцияПредупреждений(п.Предупреждения); блок != "" {
		b.WriteString("\n\n" + блок)
	}
	итог := strings.TrimSpace(b.String())
	if опц.Режим == "brief" && b.Len() > было && len(итог) < 200 {
		// Пустой ответ без причины хуже, чем явное «данных нет».
		итог += "\n\n> В режиме brief секции не найдены; полный паспорт — mode=full."
	}
	if len(итог) > опц.МаксСимволов {
		// Последняя страховка: бюджет важнее хвоста, но факт усечения виден.
		итог = обрезатьРуны(итог, опц.МаксСимволов-40) + "\n> Ответ сокращён по max_chars."
	}
	return итог
}

func метаВсего(п *паспортСекции, раздел string, поУмолчанию int) int {
	if м := п.мета(раздел); м.Total > 0 {
		return м.Total
	}
	return поУмолчанию
}

func подсказкаРаздела(раздел, key string) string {
	switch раздел {
	case "members":
		return "`cfg_object_members key=" + key + " limit=500`"
	case "refs":
		return "`cfg_object_card key=" + key + "`"
	case "use":
		return "`cfg_object_graph key=" + key + " depth=1`"
	case "methods":
		return "`cfg_object_code key=" + key + "`"
	case "queries":
		return "`cfg_object_queries key=" + key + "`"
	case "readers":
		return "`cfg_object_queries key=" + key + "` (читатели)"
	case "rights":
		return "`cfg_role_rights object=" + key + "`"
	case "form_events":
		return "`cfg_object_summary key=" + key + " mode=full sections=form_events`"
	case "modules":
		return "`cfg_object_modules key=" + key + "`"
	default:
		return "`cfg_object_summary key=" + key + " mode=full sections=" + раздел + "`"
	}
}

func разделОбъект(п *паспортСекции) string {
	if len(п.ObjRows) == 0 {
		return fmt.Sprintf("## Объект\nничего не найдено по `%s`", п.Key)
	}
	о := п.ObjRows[0]
	заг := "**" + о.Key + "**"
	if о.Syn != "" && о.Syn != о.Name {
		заг += " («" + о.Syn + "»)"
	}
	var meta []string
	if о.Kind != "" {
		meta = append(meta, "вид: "+о.Kind)
	}
	if о.Path != "" {
		meta = append(meta, "файл: `"+о.Path+"`")
	}
	meta = append(meta, fmt.Sprintf("модулей: %d, методов: %d, вызовов: %d, вх: %d, исх: %d",
		о.Modules, о.Defined, о.Calls, о.InCount, о.OutCount))
	return fmt.Sprintf("## Объект\n%s — %s\n", заг, strings.Join(meta, " | "))
}

func разделДвижения(п *паспортСекции) string {
	if len(п.Movements) == 0 {
		return ""
	}
	return fmt.Sprintf("### Движения по регистрам (%d)\n- %s\n",
		len(п.Movements), strings.Join(обернутьБэктики(п.Movements), ", "))
}

func разделРегистраторы(п *паспортСекции) string {
	if len(п.Movers) == 0 {
		return ""
	}
	return fmt.Sprintf("### Документы, двигающие регистр (%d)\n- %s\n",
		len(п.Movers), strings.Join(обернутьБэктики(п.Movers), ", "))
}

func разделОсобые(п *паспортСекции) string {
	if len(п.BasedOn) == 0 && len(п.SpecialRef) == 0 {
		return ""
	}
	var наОснВх, наОснИсх, подписки, прочее []string
	виделНаОсн := map[string]bool{}
	for _, бо := range п.BasedOn {
		виделНаОсн[бо] = true
		наОснИсх = append(наОснИсх, "`"+бо+"`")
	}
	for _, с := range п.SpecialRef {
		switch с.Via {
		case "НаОсновании":
			if с.To == п.Key {
				наОснВх = append(наОснВх, "`"+с.From+"`")
			} else if с.From == п.Key && !виделНаОсн[с.To] {
				виделНаОсн[с.To] = true
				наОснИсх = append(наОснИсх, "`"+с.To+"`")
			}
		case "Подписка":
			подписки = append(подписки, fmt.Sprintf("- Подписка `%s`: `%s`", с.Name, с.From))
		case "Движение":
			// Движения и регистраторы показываются отдельными секциями.
		default:
			прочее = append(прочее, fmt.Sprintf("- %s: `%s` → `%s` (%s)", с.Via, с.From, с.To, с.Name))
		}
	}
	if len(наОснВх)+len(наОснИсх)+len(подписки)+len(прочее) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### Ввод на основании, подписки и подсистемы (%d)\n",
		len(наОснВх)+len(наОснИсх)+len(подписки)+len(прочее))
	if len(наОснИсх) > 0 {
		fmt.Fprintf(&b, "- **Вводится на основании →** %s\n", strings.Join(наОснИсх, ", "))
	}
	if len(наОснВх) > 0 {
		fmt.Fprintf(&b, "- **На основании объекта создаются ←** %s\n", strings.Join(наОснВх, ", "))
	}
	for _, p := range подписки {
		b.WriteString(p + "\n")
	}
	for _, p := range прочее {
		b.WriteString(p + "\n")
	}
	return b.String()
}

var порядокВидов = []string{
	"Реквизит", "РеквизитТЧ", "ТабличнаяЧасть", "Измерение", "Ресурс",
	"Форма", "Движение", "ЗначениеПеречисления", "Команда", "Макет",
	"МакетСКД", "ПолеСКД", "РесурсСКД", "ПараметрСКД",
}

func видИндекс(вид string) int {
	for i, в := range порядокВидов {
		if в == вид {
			return i
		}
	}
	return len(порядокВидов)
}

func разделСостав(п *паспортСекции, лимит int) string {
	if len(п.Members) == 0 {
		return ""
	}
	м := п.мета("members")
	всего := м.Total
	if всего == 0 {
		всего = len(п.Members)
	}
	показано := м.Shown
	if показано == 0 {
		показано = len(п.Members)
	}
	группы := map[string][]членСтрока{}
	порядок := make([]string, 0, 8)
	for _, член := range п.Members {
		if _, ок := группы[член.Kind]; !ок {
			порядок = append(порядок, член.Kind)
		}
		группы[член.Kind] = append(группы[член.Kind], член)
	}
	sort.SliceStable(порядок, func(i, j int) bool {
		if видИндекс(порядок[i]) != видИндекс(порядок[j]) {
			return видИндекс(порядок[i]) < видИндекс(порядок[j])
		}
		return порядок[i] < порядок[j]
	})
	var b strings.Builder
	if показано < всего {
		fmt.Fprintf(&b, "### Состав и доработки (показано %d из %d)\n", показано, всего)
	} else {
		fmt.Fprintf(&b, "### Состав и доработки (%d)\n", всего)
	}
	for _, вид := range порядок {
		члены := группы[вид]
		всегоВида := len(члены)
		if м.Kinds != nil && м.Kinds[вид] > 0 {
			всегоВида = м.Kinds[вид]
		}
		части := make([]string, 0, len(члены))
		for i, член := range члены {
			if i >= лимит {
				break
			}
			кусок := "`" + член.Name + "`"
			if член.Type != "" {
				кусок += " [" + обрезатьРуны(член.Type, 70) + "]"
			}
			if член.Comment != "" {
				кусок += " — " + обрезатьРуны(strings.ReplaceAll(член.Comment, "\n", " "), 100)
			}
			части = append(части, кусок)
		}
		строка := fmt.Sprintf("- **%s (%d):** %s", вид, всегоВида, strings.Join(части, ", "))
		if len(члены) > лимит {
			строка += fmt.Sprintf(" … ещё %d", len(члены)-лимит)
		}
		b.WriteString(строка + "\n")
	}
	if показано < всего {
		fmt.Fprintf(&b, "> total=%d, shown=%d, truncated=true — показано %d из %d. Остальное — `cfg_object_members key=%s limit=500` или `mode=full`.\n",
			всего, показано, показано, всего, п.Key)
	}
	return b.String()
}

func разделСсылки(п *паспортСекции, лимит int) string {
	if len(п.RefOut) == 0 && len(п.RefIn) == 0 {
		return ""
	}
	var b strings.Builder
	if len(п.RefOut) > 0 {
		группы := сгруппироватьСсылки(п.RefOut, false)
		показано := 0
		fmt.Fprintf(&b, "### Исходящие ссылки cfg_ref (total=%d)\n", len(п.RefOut))
		for i, g := range группы {
			if i >= лимит {
				break
			}
			показано += g.count
			b.WriteString("- `" + g.obj + "` ← " + g.fields + "\n")
		}
		if показано < len(п.RefOut) {
			fmt.Fprintf(&b, "> total=%d, shown=%d, truncated=true — ещё %d связей: `cfg_object_card key=%s limit=500`.\n",
				len(п.RefOut), показано, len(п.RefOut)-показано, п.Key)
		}
	}
	if len(п.RefIn) > 0 {
		группы := сгруппироватьСсылки(п.RefIn, true)
		показано := 0
		fmt.Fprintf(&b, "### Входящие ссылки cfg_ref (total=%d)\n", len(п.RefIn))
		for i, g := range группы {
			if i >= лимит {
				break
			}
			показано += g.count
			b.WriteString("- `" + g.obj + "` → " + g.fields + "\n")
		}
		if показано < len(п.RefIn) {
			fmt.Fprintf(&b, "> total=%d, shown=%d, truncated=true — ещё %d связей: `cfg_object_card key=%s limit=500`.\n",
				len(п.RefIn), показано, len(п.RefIn)-показано, п.Key)
		}
	}
	return b.String()
}

func разделВызовы(п *паспортСекции) string {
	if len(п.UseIn) == 0 && len(п.UseOut) == 0 {
		return ""
	}
	var b strings.Builder
	if len(п.UseIn) > 0 {
		fmt.Fprintf(&b, "### Кто вызывает код объекта cfg_use (%d)\n", len(п.UseIn))
		for _, u := range п.UseIn {
			fmt.Fprintf(&b, "- `%s` (%d: %s)\n", u.Caller, u.Places, u.Via)
		}
	}
	if len(п.UseOut) > 0 {
		fmt.Fprintf(&b, "### Кого вызывает объект cfg_use (%d)\n", len(п.UseOut))
		for _, u := range п.UseOut {
			fmt.Fprintf(&b, "- `%s` (%d: %s)\n", u.Callee, u.Places, u.Via)
		}
	}
	return b.String()
}

func разделМетоды(п *паспортСекции, лимит int) string {
	if len(п.Methods) == 0 {
		return ""
	}
	м := п.мета("methods")
	всего := м.Total
	if всего == 0 {
		всего = len(п.Methods)
	}
	показано := м.Shown
	if показано == 0 {
		показано = len(п.Methods)
	}
	var b strings.Builder
	if показано < всего {
		fmt.Fprintf(&b, "### Методы объекта (показано %d из %d)\n", показано, всего)
	} else {
		fmt.Fprintf(&b, "### Методы объекта (%d)\n", всего)
	}
	for i, метод := range п.Methods {
		if i >= лимит {
			break
		}
		baseMod := filepath.Base(метод.Path)
		экспорт := ""
		if метод.Export {
			экспорт = " Экспорт"
		}
		диапазон := fmt.Sprintf("стр. %d", метод.Line)
		if метод.EndLine > метод.Line {
			диапазон = fmt.Sprintf("стр. %d–%d (%d стр.)", метод.Line, метод.EndLine, метод.Lines)
		}
		line := fmt.Sprintf("- `%s` (%s%s, `%s`, %s)", метод.Name, метод.Kind, экспорт, baseMod, диапазон)
		if len(метод.Tasks) > 0 {
			line += " [" + strings.Join(метод.Tasks, ",") + "]"
		}
		if len(метод.BoundToForm) > 0 {
			line += " | форма: " + strings.Join(метод.BoundToForm, "; ")
		}
		if метод.DocComment != "" {
			line += " — " + обрезатьРуны(strings.ReplaceAll(метод.DocComment, "\n", " "), 100)
		}
		b.WriteString(line + "\n")
	}
	if len(п.Methods) > лимит {
		fmt.Fprintf(&b, "- … ещё %d методов\n", len(п.Methods)-лимит)
	}
	if показано < всего || len(п.Methods) > лимит {
		фактПоказано := len(п.Methods)
		if фактПоказано > лимит {
			фактПоказано = лимит
		}
		if фактПоказано < всего {
			fmt.Fprintf(&b, "> total=%d, shown=%d, truncated=true — остальное: `cfg_object_code key=%s`.\n",
				всего, фактПоказано, п.Key)
		}
	}
	return b.String()
}

func разделЗадачи(п *паспортСекции) string {
	if len(п.Tasks) == 0 {
		return ""
	}
	return fmt.Sprintf("### Метки #задача в коде (%d)\n%s\n", len(п.Tasks), strings.Join(п.Tasks, ", "))
}

func разделЗапросы(п *паспортСекции) string {
	if len(п.Queries) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### Что читает запросами / СКД (%d)\n", len(п.Queries))
	for _, q := range п.Queries {
		тег := q.Source
		if тег == "" {
			тег = "bsl"
		}
		табл := strings.Join(q.Tables, ", ")
		if табл == "" {
			табл = "(таблицы не распознаны)"
		}
		fmt.Fprintf(&b, "- [%s] `%s`:%d (%d стр.) → %s\n", тег, q.Module, q.Line, q.Lines, табл)
	}
	return b.String()
}

func разделЧитатели(п *паспортСекции) string {
	if len(п.Readers) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### Кто читает объект запросами (%d)\n", len(п.Readers))
	for _, r := range п.Readers {
		ист := r.Source
		if ист == "" {
			ист = "bsl"
		}
		fmt.Fprintf(&b, "- [%s] `%s` (`%s`:%d, %d стр.)\n", ист, r.Object, r.Module, r.Line, r.Lines)
	}
	return b.String()
}

func разделМодули(п *паспортСекции) string {
	if len(п.Modules) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### Модули (%d)\n", len(п.Modules))
	for _, м := range п.Modules {
		fmt.Fprintf(&b, "- %s: `%s`\n", м.Kind, м.Path)
	}
	return b.String()
}

func разделСтандартные(п *паспортСекции) string {
	if len(п.StdAttrs) == 0 {
		return ""
	}
	части := make([]string, 0, len(п.StdAttrs))
	for _, r := range п.StdAttrs {
		item := r.Name + " (`" + r.Type + "`)"
		if r.Note != "" {
			item += " [" + r.Note + "]"
		}
		части = append(части, item)
	}
	return fmt.Sprintf("### Стандартные реквизиты (%d)\n%s\n", len(п.StdAttrs), strings.Join(части, ", "))
}

func разделВиртуальные(п *паспортСекции) string {
	if len(п.VirtTables) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### Виртуальные таблицы (%d)\n", len(п.VirtTables))
	for _, вт := range п.VirtTables {
		line := fmt.Sprintf("- `%s(%s)` → %s", вт.Table, strings.Join(вт.Params, ", "), strings.Join(вт.Fields, ", "))
		if вт.Note != "" {
			line += " — *" + вт.Note + "*"
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func разделСобытияФорм(п *паспортСекции) string {
	if len(п.FormEvents) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### События, команды и реквизиты форм (%d)\n", len(п.FormEvents))
	for _, f := range п.FormEvents {
		if f.Handler != "" {
			fmt.Fprintf(&b, "- `%s`: %s.%s → `%s`\n", f.Form, f.Element, f.Event, f.Handler)
		} else {
			fmt.Fprintf(&b, "- `%s`: реквизит `%s` [%s]\n", f.Form, f.Element, f.Event)
		}
	}
	return b.String()
}

func разделПрава(п *паспортСекции) string {
	if len(п.Rights) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### Права ролей и RLS (%d)\n", len(п.Rights))
	for _, r := range п.Rights {
		line := fmt.Sprintf("- **%s** (`%s`): %s", r.RoleName, r.Object, strings.Join(r.Rights, ", "))
		if len(r.Denied) > 0 {
			line += " | запрещено: " + strings.Join(r.Denied, ", ")
		}
		if len(r.RLS) > 0 {
			line += " | RLS: " + strings.Join(r.RLS, "; ")
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

package tools

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// паспортСтрока — данные для компактного Markdown-рендера паспорта объекта.
type паспортСекции struct {
	Key        string
	ObjRows    []паспортОбъект
	Movements  []string
	Movers     []string
	SpecialRef []связьНаправление
	Members    []членСтрока
	RefOut     []связьПоле
	RefIn      []связьПоле
	UseIn      []вызовСвязь
	UseOut     []вызовСвязь
	Modules    []модульСтрока
	Queries    []краткийЗапрос
	Readers    []читательОбъекта
	BasedOn    []string
	Tasks      []string
	Methods    []методОбъекта
	StdAttrs   []стандартныйРеквизит
	VirtTables []виртуальнаяТаблица
	FormEvents []событиеФормыСводка
	Rights     []правоРолиЗапись
	// Предупреждения — разделы, которые не удалось собрать. Ошибка базы не
	// должна выглядеть как «данных нет»: агент обязан увидеть причину.
	Предупреждения []string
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
		out = append(out, ссылкаГруппа{obj: obj, fields: strings.Join(byObj[obj], ", ")})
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

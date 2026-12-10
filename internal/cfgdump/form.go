package cfgdump

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// FormEvent описывает привязку события, команды или реквизит формы 1С.
type FormEvent struct {
	Form    string `json:"form"`
	Module  string `json:"module,omitempty"`
	Kind    string `json:"kind"` // СобытиеФормы | СобытиеЭлемента | КомандаФормы | РеквизитФормы
	Element string `json:"element"`
	Event   string `json:"event"`
	Handler string `json:"handler"`
}

var (
	reBinHandler = regexp.MustCompile(`e1692cc2-605b-4535-84dd-28440238746c,\s*\{3,"([^"]+)"`)
	reBinAttr    = regexp.MustCompile(`\{0\},0,0,1,"([^"]+)",\s*\{"Pattern"`)
)

var formLevelHandlers = map[string]string{
	"ПередОткрытием":        "ПередОткрытием",
	"ПриОткрытии":           "ПриОткрытии",
	"ПриПовторномОткрытии":  "ПриПовторномОткрытии",
	"ПередЗакрытием":        "ПередЗакрытием",
	"ПриЗакрытии":           "ПриЗакрытии",
	"ПередЗаписью":          "ПередЗаписью",
	"ПриЗаписи":             "ПриЗаписи",
	"ПослеЗаписи":           "ПослеЗаписи",
	"ОбработкаВыбора":       "ОбработкаВыбора",
	"ОбработкаОповещения":   "ОбработкаОповещения",
	"ОбновлениеОтображения": "ОбновлениеОтображения",
	"ВнешнееСобытие":        "ВнешнееСобытие",
	"ВыборЗначения":         "ВыборЗначения",
}

var elementEventSuffixes = []string{
	"НачалоВыбораИзСписка",
	"НачалоВыбора",
	"ОбработкаВыбора",
	"ОкончаниеВводаТекста",
	"ПриИзменении",
	"Очистка",
	"Открытие",
	"Регулирование",
	"ПередНачаломДобавления",
	"ПередНачаломИзменения",
	"ПередУдалением",
	"ПослеУдаления",
	"ПриНачалеРедактирования",
	"ПриОкончанииРедактирования",
	"ПриАктивизацииСтроки",
	"ПриАктивизацииЯчейки",
	"ПриАктивизацииКолонки",
	"ПриВыводеСтроки",
	"ПриПолученииДанных",
	"ПриСменеСтраницы",
	"ПроверкаПеретаскивания",
	"Перетаскивание",
	"Выбор",
	"Нажатие",
}

// РазобратьФормуОбъекта читает Form.xml (управляемая) или Form.bin (обычная)
// и возвращает привязки событий/команд и реквизиты формы без лишнего UI-шума.
func РазобратьФормуОбъекта(файлОбъекта, каталогВида, основаОбъекта, имяФормы string) []FormEvent {
	каталог := filepath.Dir(файлОбъекта)
	var базаДир, отнПрефикс string
	if имяФормы == "" {
		// CommonForms/<Имя>.xml -> CommonForms/<Имя>/Ext/...
		имяФормы = основаОбъекта
		базаДир = filepath.Join(каталог, основаОбъекта, "Ext")
		отнПрефикс = filepath.ToSlash(filepath.Join(каталогВида, основаОбъекта, "Ext"))
	} else {
		базаДир = filepath.Join(каталог, основаОбъекта, "Forms", имяФормы, "Ext")
		отнПрефикс = filepath.ToSlash(filepath.Join(каталогВида, основаОбъекта, "Forms", имяФормы, "Ext"))
	}

	formXML := filepath.Join(базаДир, "Form.xml")
	if данные, err := os.ReadFile(formXML); err == nil {
		модуль := отнПрефикс + "/Form/Module.bsl"
		return разобратьManagedFormXML(данные, имяФормы, модуль)
	}

	formBin := filepath.Join(базаДир, "Form.bin")
	if данные, err := os.ReadFile(formBin); err == nil {
		поток, err := распаковатьФормуИзBin(данные)
		if err != nil {
			return nil
		}
		модуль := отнПрефикс + "/Form.bin"
		return разобратьOrdinaryFormText(string(поток), имяФормы, модуль)
	}
	return nil
}

func разобратьOrdinaryFormText(text, имяФормы, модуль string) []FormEvent {
	seen := map[string]bool{}
	var out []FormEvent

	добавить := func(ev FormEvent) {
		k := ev.Kind + "|" + ev.Element + "|" + ev.Event + "|" + ev.Handler
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, ev)
	}

	for _, m := range reBinHandler.FindAllStringSubmatch(text, -1) {
		handler := strings.TrimSpace(m[1])
		if handler == "" {
			continue
		}
		if evName, ok := formLevelHandlers[handler]; ok {
			добавить(FormEvent{
				Form:    имяФормы,
				Module:  модуль,
				Kind:    "СобытиеФормы",
				Element: "Форма",
				Event:   evName,
				Handler: handler,
			})
			continue
		}
		el, ev := разбитьИмяОбработчика(handler)
		добавить(FormEvent{
			Form:    имяФормы,
			Module:  модуль,
			Kind:    "СобытиеЭлемента",
			Element: el,
			Event:   ev,
			Handler: handler,
		})
	}

	for _, m := range reBinAttr.FindAllStringSubmatch(text, -1) {
		attr := strings.TrimSpace(m[1])
		if attr == "" {
			continue
		}
		добавить(FormEvent{
			Form:    имяФормы,
			Module:  модуль,
			Kind:    "РеквизитФормы",
			Element: attr,
		})
	}
	return out
}

func разбитьИмяОбработчика(handler string) (element, event string) {
	for _, suf := range elementEventSuffixes {
		if strings.HasSuffix(handler, suf) && len(handler) > len(suf) {
			return strings.TrimSuffix(handler, suf), suf
		}
	}
	if strings.Contains(handler, "Действие") {
		return handler, "Нажатие"
	}
	return handler, "Обработчик"
}

func разобратьManagedFormXML(data []byte, имяФормы, модуль string) []FormEvent {
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	type nodeCtx struct {
		tag     string
		name    string
		event   string
		types   []string
		inEvent bool
		inAct   bool
		inType  bool
		text    strings.Builder
	}

	var stack []*nodeCtx
	seen := map[string]bool{}
	var out []FormEvent

	добавить := func(ev FormEvent) {
		k := ev.Kind + "|" + ev.Element + "|" + ev.Event + "|" + ev.Handler
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, ev)
	}

	nearestNamedParent := func(skip int) (tag, name string) {
		for i := len(stack) - 1 - skip; i >= 0; i-- {
			if stack[i].name != "" {
				return stack[i].tag, stack[i].name
			}
		}
		return "", ""
	}

	hasAncestor := func(tag string) bool {
		for _, s := range stack {
			if s.tag == tag {
				return true
			}
		}
		return false
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF || err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			ctx := &nodeCtx{tag: t.Name.Local}
			for _, a := range t.Attr {
				if a.Name.Local == "name" {
					ctx.name = a.Value
				}
			}
			if ctx.tag == "Event" {
				ctx.event = ctx.name
				ctx.inEvent = true
			}
			if ctx.tag == "Action" && hasAncestor("Command") {
				ctx.inAct = true
			}
			if ctx.tag == "Type" && hasAncestor("Attribute") && hasAncestor("Type") {
				ctx.inType = true
			}
			stack = append(stack, ctx)

		case xml.CharData:
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				if top.inEvent || top.inAct || top.inType {
					top.text.Write(t)
				}
			}

		case xml.EndElement:
			if len(stack) == 0 {
				continue
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]

			txt := strings.TrimSpace(top.text.String())
			switch {
			case top.inEvent && txt != "":
				ptag, pname := nearestNamedParent(1)
				kind := "СобытиеЭлемента"
				el := pname
				if ptag == "" || ptag == "Form" {
					kind = "СобытиеФормы"
					el = "Форма"
				}
				добавить(FormEvent{
					Form:    имяФормы,
					Module:  модуль,
					Kind:    kind,
					Element: el,
					Event:   top.event,
					Handler: txt,
				})
			case top.inAct && txt != "":
				_, cmdName := nearestNamedParent(0)
				if cmdName == "" {
					cmdName = "Команда"
				}
				добавить(FormEvent{
					Form:    имяФормы,
					Module:  модуль,
					Kind:    "КомандаФормы",
					Element: cmdName,
					Event:   "Action",
					Handler: txt,
				})
			case top.tag == "Type" && txt != "":
				for i := len(stack) - 1; i >= 0; i-- {
					if stack[i].tag == "Attribute" {
						stack[i].types = append(stack[i].types, русскийТип(txt))
						break
					}
				}
			case top.tag == "Attribute" && top.name != "":
				добавить(FormEvent{
					Form:    имяФормы,
					Module:  модуль,
					Kind:    "РеквизитФормы",
					Element: top.name,
					Event:   strings.Join(top.types, " | "),
				})
			}
		}
	}
	return out
}

package cfgdump

import (
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"strings"
)

// СхемаСКД хранит извлечённые данные макета схемы компоновки данных (СКД).
type СхемаСКД struct {
	Макет     string      `json:"template"`
	Путь      string      `json:"path"`
	Запросы   []ЗапросСКД `json:"queries,omitempty"`
	Поля      []Member    `json:"fields,omitempty"`
	Ресурсы   []Member    `json:"resources,omitempty"`
	Параметры []Member    `json:"parameters,omitempty"`
}

// ЗапросСКД — один запрос набора данных DataSetQuery в схеме СКД.
type ЗапросСКД struct {
	Набор  string `json:"dataset"`
	Строка int    `json:"line"`
	Текст  string `json:"text"`
}

// РазборСКДФайл читает Template.xml; если это не DataCompositionSchema, возвращает (nil, nil).
func РазборСКДФайл(файл, макет, относительныйПуть string) (*СхемаСКД, error) {
	данные, err := os.ReadFile(файл)
	if err != nil {
		return nil, err
	}
	return РазборСКДБайт(данные, макет, относительныйПуть)
}

// РазборСКДБайт разбирает XML схемы компоновки данных из байтов.
func РазборСКДБайт(данные []byte, макет, путь string) (*СхемаСКД, error) {
	// Быстрая проверка до запуска XML-декодера: подавляющее большинство макетов — MXL/HTML.
	if !bytes.Contains(данные, []byte("DataCompositionSchema")) {
		return nil, nil
	}

	декодер := xml.NewDecoder(bytes.NewReader(данные))
	var корень *узел
	var стек []*узел
	строкиЗапросов := map[*узел]int{}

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
				if н.Имя != "DataCompositionSchema" {
					return nil, nil
				}
				корень = н
			}
			if н.Имя == "query" {
				смещ := декодер.InputOffset()
				if смещ > int64(len(данные)) {
					смещ = int64(len(данные))
				}
				строкиЗапросов[н] = 1 + bytes.Count(данные[:смещ], []byte{'\n'})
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
	if корень == nil || корень.Имя != "DataCompositionSchema" {
		return nil, nil
	}
	for _, n := range обход(корень) {
		n.Текст = strings.TrimSpace(n.Текст)
	}

	схема := &СхемаСКД{
		Макет: макет,
		Путь:  путь,
	}

	виделиПоля := map[string]bool{}
	виделиРесурсы := map[string]bool{}
	виделиПараметры := map[string]bool{}

	добавитьПоляИзНабора := func(узелНабора *узел, имяНабора string) {
		if q := узелНабора.потомок("query"); q != nil && q.Текст != "" {
			схема.Запросы = append(схема.Запросы, ЗапросСКД{
				Набор:  имяНабора,
				Строка: строкиЗапросов[q],
				Текст:  q.Текст,
			})
		}
		for _, f := range узелНабора.потомки("field") {
			dp := f.текст("dataPath")
			if dp == "" || виделиПоля[dp] {
				continue
			}
			виделиПоля[dp] = true
			схема.Поля = append(схема.Поля, Member{
				Name: dp,
				Syn:  синонимСКД(f),
				Type: типПоляСКД(f),
			})
		}
	}

	var обойтиНабор func(узелНабора *узел)
	обойтиНабор = func(узелНабора *узел) {
		имяНабора := узелНабора.текст("name")
		добавитьПоляИзНабора(узелНабора, имяНабора)
		for _, sub := range узелНабора.потомки("item") {
			обойтиНабор(sub)
		}
	}

	for _, ds := range корень.потомки("dataSet") {
		обойтиНабор(ds)
	}
	for _, cf := range корень.потомки("calculatedField") {
		dp := cf.текст("dataPath")
		if dp == "" || виделиПоля[dp] {
			continue
		}
		виделиПоля[dp] = true
		выраж := cf.текст("expression")
		if выраж == "" {
			выраж = типПоляСКД(cf)
		}
		схема.Поля = append(схема.Поля, Member{
			Name:    dp,
			Syn:     синонимСКД(cf),
			Type:    выраж,
			Comment: "вычисляемое",
		})
	}
	for _, tf := range корень.потомки("totalField") {
		dp := tf.текст("dataPath")
		if dp == "" || виделиРесурсы[dp] {
			continue
		}
		виделиРесурсы[dp] = true
		var группы []string
		for _, g := range tf.потомки("group") {
			if g.Текст != "" {
				группы = append(группы, g.Текст)
			}
		}
		схема.Ресурсы = append(схема.Ресурсы, Member{
			Name:    dp,
			Type:    tf.текст("expression"),
			Comment: strings.Join(группы, ", "),
		})
	}
	for _, p := range корень.потомки("parameter") {
		имя := p.текст("name")
		if имя == "" || виделиПараметры[имя] {
			continue
		}
		виделиПараметры[имя] = true
		тип := типПоляСКД(p)
		if выраж := p.текст("expression"); выраж != "" {
			if тип != "" {
				тип += " = " + выраж
			} else {
				тип = выраж
			}
		}
		схема.Параметры = append(схема.Параметры, Member{
			Name: имя,
			Syn:  синонимСКД(p),
			Type: тип,
		})
	}

	return схема, nil
}

func синонимСКД(n *узел) string {
	t := n.потомок("title")
	if t == nil {
		return ""
	}
	for _, item := range t.потомки("item") {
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

func типПоляСКД(n *узел) string {
	vt := n.потомок("valueType")
	if vt == nil {
		return ""
	}
	if t := vt.текст("Type"); t != "" {
		return русскийТип(t)
	}
	if t := vt.текст("TypeSet"); t != "" {
		return русскийТип(t)
	}
	return ""
}

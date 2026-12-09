package tools

import (
	"strings"
	"testing"
)

func TestСтандартныеРеквизиты_СправочникИДокумент(t *testing.T) {
	cat := &паспортСвойств{
		Key:        "Справочник.ДоговорыКонтрагентов",
		Type:       "Справочник",
		Name:       "ДоговорыКонтрагентов",
		TableParts: []string{"ДополнительныеУсловия"},
		Props: map[string]any{
			"Hierarchical":      true,
			"HierarchyType":     "HierarchyFoldersAndItems",
			"Owners":            []string{"Справочник.Контрагенты"},
			"CodeLength":        9,
			"CodeType":          "String",
			"DescriptionLength": 100,
		},
	}
	ст := СтандартныеРеквизиты(cat)
	имена := map[string]string{}
	for _, r := range ст {
		имена[r.Name] = r.Type
	}
	for _, want := range []string{"Ссылка", "Код", "Наименование", "Владелец", "Родитель", "ЭтоГруппа", "ПометкаУдаления", "Предопределенный", "ДополнительныеУсловия.НомерСтроки"} {
		if _, ok := имена[want]; !ok {
			t.Fatalf("не найден стандартный реквизит справочника %q: %+v", want, ст)
		}
	}
	if !strings.Contains(имена["Владелец"], "Справочник.Контрагенты") {
		t.Fatalf("неожиданный тип Владелец: %q", имена["Владелец"])
	}

	doc := &паспортСвойств{
		Key:        "Документ.ЗаказПокупателя",
		Type:       "Документ",
		Name:       "ЗаказПокупателя",
		TableParts: []string{"Товары"},
		Props: map[string]any{
			"NumberType":   "String",
			"NumberLength": 11,
		},
	}
	docStd := СтандартныеРеквизиты(doc)
	docMap := map[string]string{}
	for _, r := range docStd {
		docMap[r.Name] = r.Type
	}
	if docMap["Номер"] != "Строка(11)" {
		t.Fatalf("ожидали Номер=Строка(11), получили %q", docMap["Номер"])
	}
	if _, ok := docMap["Товары.НомерСтроки"]; !ok {
		t.Fatalf("ожидали Товары.НомерСтроки у документа")
	}
}

func TestВиртуальныеТаблицы_Регистры(t *testing.T) {
	bal := &паспортСвойств{
		Key:       "РегистрНакопления.ТоварыНаСкладах",
		Type:      "РегистрНакопления",
		Name:      "ТоварыНаСкладах",
		Kind:      "Balance",
		Dims:      []string{"Склад", "Номенклатура"},
		Resources: []string{"Количество"},
	}
	втBal := ВиртуальныеТаблицы(bal)
	if len(втBal) != 3 {
		t.Fatalf("для Balance ожидалось 3 ВТ, получено %d", len(втBal))
	}
	if втBal[0].Table != "РегистрНакопления.ТоварыНаСкладах.Остатки" || !containsStr(втBal[0].Fields, "КоличествоОстаток") {
		t.Fatalf("неверная таблица Остатки: %+v", втBal[0])
	}

	turn := &паспортСвойств{
		Key:       "РегистрНакопления.Продажи",
		Type:      "РегистрНакопления",
		Name:      "Продажи",
		Kind:      "Turnovers",
		Dims:      []string{"Номенклатура"},
		Resources: []string{"Стоимость", "Количество"},
	}
	втTurn := ВиртуальныеТаблицы(turn)
	if len(втTurn) != 1 || втTurn[0].Table != "РегистрНакопления.Продажи.Обороты" {
		t.Fatalf("для Turnovers ожидалась 1 ВТ Обороты, получено %+v", втTurn)
	}
	if containsStr(втTurn[0].Fields, "СтоимостьПриход") {
		t.Fatalf("у оборотного регистра не должно быть Приход: %+v", втTurn[0].Fields)
	}

	inf := &паспортСвойств{
		Key:     "РегистрСведений.ЦеныНоменклатуры",
		Type:    "РегистрСведений",
		Name:    "ЦеныНоменклатуры",
		Kind:    "Second",
		HasRecs: true,
		Dims:    []string{"ТипЦен", "Номенклатура"},
		Resources: []string{
			"Цена",
		},
	}
	втInf := ВиртуальныеТаблицы(inf)
	if len(втInf) != 2 || втInf[0].Table != "РегистрСведений.ЦеныНоменклатуры.СрезПоследних" {
		t.Fatalf("ожидали СрезПоследних/СрезПервых, получено %+v", втInf)
	}
	if !containsStr(втInf[0].Fields, "Регистратор") {
		t.Fatalf("у подчинённого регистратора должно быть поле Регистратор: %+v", втInf[0].Fields)
	}

	nonPer := &паспортСвойств{
		Key:  "РегистрСведений.Штрихкоды",
		Type: "РегистрСведений",
		Name: "Штрихкоды",
		Kind: "Nonperiodical",
	}
	if got := ВиртуальныеТаблицы(nonPer); len(got) != 0 {
		t.Fatalf("у непериодического регистра не должно быть ВТ, получено %+v", got)
	}
}

func containsStr(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

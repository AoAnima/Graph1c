package tools

import (
	"strings"
	"testing"
)

func TestРендерПаспортаMarkdown_Компактный(t *testing.T) {
	p := &паспортСекции{
		Key: "Документ.ЗаказПокупателя",
		ObjRows: []паспортОбъект{{
			Key: "Документ.ЗаказПокупателя", Type: "Документ", Name: "ЗаказПокупателя",
			Syn: "Заказ покупателя", Modules: 2, Defined: 10, Calls: 50,
		}},
		Movements: []string{"РегистрНакопления.ЗаказыПокупателей"},
		RefOut: []связьПоле{
			{Target: "Справочник.Контрагенты", Via: "Реквизит", Member: "Контрагент"},
			{Target: "Справочник.Контрагенты", Via: "Реквизит", Member: "Грузополучатель"},
		},
		Rights: []правоРолиЗапись{{
			RoleName: "Менеджер", Object: "Документ.ЗаказПокупателя",
			Rights: []string{"Read", "Insert"}, RLS: []string{"Read: #ПоОрганизации"},
		}},
	}
	txt := рендерПаспортаMarkdown(p)
	if !strings.Contains(txt, "**Документ.ЗаказПокупателя**") {
		t.Fatalf("нет заголовка объекта:\n%s", txt)
	}
	if !strings.Contains(txt, "`Справочник.Контрагенты` ← Контрагент, Грузополучатель") {
		t.Fatalf("ссылки на один объект должны группироваться в 1 строку:\n%s", txt)
	}
	if !strings.Contains(txt, "**Менеджер**") || !strings.Contains(txt, "RLS: Read: #ПоОрганизации") {
		t.Fatalf("нет строки прав/RLS:\n%s", txt)
	}
}

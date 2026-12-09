package cfgdump

import (
	"os"
	"path/filepath"
	"testing"
)

func TestРазобратьManagedFormXML(t *testing.T) {
	xmlData := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<Form xmlns="http://v8.1c.ru/8.3/xcf/logform" xmlns:v8="http://v8.1c.ru/8.1/data/core">
	<Events>
		<Event name="OnOpen">ПриОткрытии</Event>
	</Events>
	<ChildItems>
		<InputField name="Контрагент">
			<Events>
				<Event name="OnChange">КонтрагентПриИзменении</Event>
			</Events>
		</InputField>
	</ChildItems>
	<Attributes>
		<Attribute name="Объект">
			<Type><v8:Type>cfg:DocumentObject.ЗаказПокупателя</v8:Type></Type>
		</Attribute>
		<Attribute name="Флаг">
			<Type><v8:Type>xs:boolean</v8:Type></Type>
		</Attribute>
	</Attributes>
	<Commands>
		<Command name="ЗаполнитьЦены">
			<Action>ЗаполнитьЦеныОбработка</Action>
		</Command>
	</Commands>
</Form>`)

	evs := разобратьManagedFormXML(xmlData, "ФормаДокументаУФ", "Documents/ЗаказПокупателя/Forms/ФормаДокументаУФ/Ext/Form/Module.bsl")
	if len(evs) != 5 {
		t.Fatalf("ожидалось 5 записей, получено %d: %+v", len(evs), evs)
	}
	foundOpen := false
	foundCtrl := false
	foundCmd := false
	foundAttr := false
	for _, e := range evs {
		switch {
		case e.Kind == "СобытиеФормы" && e.Event == "OnOpen" && e.Handler == "ПриОткрытии":
			foundOpen = true
		case e.Kind == "СобытиеЭлемента" && e.Element == "Контрагент" && e.Handler == "КонтрагентПриИзменении":
			foundCtrl = true
		case e.Kind == "КомандаФормы" && e.Element == "ЗаполнитьЦены" && e.Handler == "ЗаполнитьЦеныОбработка":
			foundCmd = true
		case e.Kind == "РеквизитФормы" && e.Element == "Флаг" && e.Event == "Булево":
			foundAttr = true
		}
	}
	if !foundOpen || !foundCtrl || !foundCmd || !foundAttr {
		t.Fatalf("не все ожидания сошлись: open=%v ctrl=%v cmd=%v attr=%v (%+v)", foundOpen, foundCtrl, foundCmd, foundAttr, evs)
	}
}

func TestРазобратьOrdinaryFormText(t *testing.T) {
	stream := `{70002,e1692cc2-605b-4535-84dd-28440238746c,
{3,"ПриОткрытии",{1,"ПриОткрытии"}}},
{2147483647,e1692cc2-605b-4535-84dd-28440238746c,
{3,"ДатаПриИзменении",{1,"ДатаПриИзменении"}}},
{0},0,0,1,"ДокументОбъект",{"Pattern",{"#",uuid}}`

	evs := разобратьOrdinaryFormText(stream, "ФормаДокумента", "Documents/ЗаказПокупателя/Forms/ФормаДокумента/Ext/Form.bin")
	if len(evs) != 3 {
		t.Fatalf("ожидалось 3 записи, получено %d: %+v", len(evs), evs)
	}
	if evs[0].Kind != "СобытиеФормы" || evs[0].Handler != "ПриОткрытии" {
		t.Fatalf("неверное событие формы: %+v", evs[0])
	}
	if evs[1].Kind != "СобытиеЭлемента" || evs[1].Element != "Дата" || evs[1].Event != "ПриИзменении" {
		t.Fatalf("неверное событие элемента: %+v", evs[1])
	}
	if evs[2].Kind != "РеквизитФормы" || evs[2].Element != "ДокументОбъект" {
		t.Fatalf("неверный реквизит формы: %+v", evs[2])
	}
}

func TestПрочитатьИсходникМодуля_BSLWithBOM(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "ObjectModule.bsl")
	if err := os.WriteFile(f, []byte("\uFEFFПроцедура Тест()\nКонецПроцедуры\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ПрочитатьИсходникМодуля(f)
	if err != nil {
		t.Fatal(err)
	}
	if got != "Процедура Тест()\nКонецПроцедуры\n" {
		t.Fatalf("BOM не снят или текст искажён: %q", got)
	}
}

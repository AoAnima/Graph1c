package cfgdump

import "testing"

func TestРазобратьRightsXML(t *testing.T) {
	xmlData := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<Rights xmlns="http://v8.1c.ru/8.2/roles">
	<setForNewObjects>false</setForNewObjects>
	<object>
		<name>Document.ПеремещениеТоваров</name>
		<right>
			<name>Read</name>
			<value>true</value>
			<restrictionByCondition>
				<condition>#ОрганизацияВШапке("Организация")</condition>
			</restrictionByCondition>
		</right>
		<right>
			<name>Delete</name>
			<value>false</value>
		</right>
		<right>
			<name>Posting</name>
			<value>true</value>
		</right>
	</object>
	<object>
		<name>Catalog.Контрагенты</name>
		<right>
			<name>Update</name>
			<value>true</value>
		</right>
	</object>
</Rights>`)

	rights := РазобратьRightsXML(xmlData)
	if len(rights) != 2 {
		t.Fatalf("ожидалось 2 объекта прав, получено %d: %+v", len(rights), rights)
	}
	r0 := rights[0]
	if r0.Object != "Документ.ПеремещениеТоваров" {
		t.Fatalf("ожидался Документ.ПеремещениеТоваров, получили %q", r0.Object)
	}
	if len(r0.Rights) != 2 || len(r0.Denied) != 1 || r0.Denied[0] != "Delete" {
		t.Fatalf("неверные списки прав: allow=%v deny=%v", r0.Rights, r0.Denied)
	}
	if len(r0.RLS) != 1 || r0.RLS[0] != `Read: #ОрганизацияВШапке("Организация")` {
		t.Fatalf("неверный RLS: %+v", r0.RLS)
	}
	if rights[1].Object != "Справочник.Контрагенты" {
		t.Fatalf("ожидался Справочник.Контрагенты, получили %q", rights[1].Object)
	}
}

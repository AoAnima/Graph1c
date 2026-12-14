package cfgdump

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// сборкаМинимума создаёт выгрузку с одним регистром накопления, одним
// справочником и одним перечислением — ровно та форма, которую 1С пишет на
// диск. Проверять разбор имеет смысл только на ней самой.
func сборкаМинимума(t *testing.T) string {
	t.Helper()
	корень := t.TempDir()

	регистр := `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses" xmlns:v8="http://v8.1c.ru/8.1/data/core">
	<AccumulationRegister uuid="a24b508c-0ef0-476c-ab2a-bc076d31dd8d">
		<InternalInfo><xr:GeneratedType name="AccumulationRegisterRecord.Р" xmlns:xr="http://v8.1c.ru/8.3/xcf/readable"/></InternalInfo>
		<Properties>
			<Name>ВзаиморасчетыСКонтрагентами</Name>
			<Synonym><v8:item><v8:lang>ru</v8:lang><v8:content>Взаиморасчеты с контрагентами</v8:content></v8:item></Synonym>
			<Comment>(Упр)</Comment>
			<RegisterType>Balance</RegisterType>
		</Properties>
		<ChildObjects>
			<Dimension uuid="f4a3dcbd">
				<Properties>
					<Name>ДоговорКонтрагента</Name>
					<Synonym><v8:item><v8:lang>ru</v8:lang><v8:content>Договор контрагента</v8:content></v8:item></Synonym>
					<Type><v8:Type>cfg:CatalogRef.ДоговорыКонтрагентов</v8:Type></Type>
				</Properties>
			</Dimension>
			<Dimension uuid="aaaa">
				<Properties><Name>Организация</Name>
					<Type><v8:Type>cfg:DocumentRef.Организация</v8:Type></Type></Properties>
			</Dimension>
			<Resource uuid="536d4b16">
				<Properties>
					<Name>СуммаВзаиморасчетов</Name>
					<Type><v8:Type>xs:decimal</v8:Type></Type>
				</Properties>
			</Resource>
			<Attribute uuid="777">
				<Properties><Name>Валюта</Name>
					<Type><v8:Type>cfg:EnumRef.Валюты</v8:Type></Type></Properties>
			</Attribute>
		</ChildObjects>
	</AccumulationRegister>
</MetaDataObject>`

	справочник := `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses" xmlns:v8="http://v8.1c.ru/8.1/data/core">
	<Catalog uuid="c1">
		<Properties><Name>Контрагенты</Name><Hierarchical>true</Hierarchical></Properties>
		<ChildObjects>
			<Attribute uuid="a1"><Properties><Name>ИНН</Name>
				<Type><v8:Type>xs:string</v8:Type></Type></Properties></Attribute>
			<TabularSection uuid="t1"><Properties><Name>КонтактнаяИнформация</Name></Properties></TabularSection>
		</ChildObjects>
	</Catalog>
</MetaDataObject>`

	перечисление := `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses" xmlns:v8="http://v8.1c.ru/8.1/data/core">
	<Enum uuid="e1">
		<Properties><Name>ТипыДоговоров</Name></Properties>
		<ChildObjects>
			<EnumValue uuid="v1"><Properties><Name>Основной</Name></Properties></EnumValue>
			<EnumValue uuid="v2"><Properties><Name>Дополнительный</Name></Properties></EnumValue>
		</ChildObjects>
	</Enum>
</MetaDataObject>`

	записать := func(подкаталог, имя, содержимое string) {
		t.Helper()
		каталог := filepath.Join(корень, подкаталог)
		if err := os.MkdirAll(каталог, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(каталог, имя+".xml"),
			[]byte(содержимое), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	записать("AccumulationRegisters", "ВзаиморасчетыСКонтрагентами", регистр)
	записать("Catalogs", "Контрагенты", справочник)
	записать("Enums", "ТипыДоговоров", перечисление)
	return корень
}

func TestLoad(t *testing.T) {
	cfg, err := Load(сборкаМинимума(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Errors) != 0 {
		t.Errorf("ошибки разбора: %v", cfg.Errors)
	}
	if len(cfg.Objects) != 3 {
		t.Fatalf("объектов %d, ожидалось 3", len(cfg.Objects))
	}
	if cfg.Stats["РегистрНакопления"] != 1 || cfg.Stats["Справочник"] != 1 ||
		cfg.Stats["Перечисление"] != 1 {
		t.Errorf("счётчики по видам неверны: %v", cfg.Stats)
	}
}

// TestИзмеренияРесурсыРеквизиты — то, ради чего вся выгрузка и нужна.
func TestИзмеренияРесурсыРеквизиты(t *testing.T) {
	cfg, _ := Load(сборкаМинимума(t))

	var рег *Object
	for i := range cfg.Objects {
		if cfg.Objects[i].Kind == "РегистрНакопления" {
			рег = &cfg.Objects[i]
		}
	}
	if рег == nil {
		t.Fatal("регистр не найден")
	}
	if рег.Name != "ВзаиморасчетыСКонтрагентами" {
		t.Errorf("имя = %q", рег.Name)
	}
	if рег.Syn != "Взаиморасчеты с контрагентами" {
		t.Errorf("синоним = %q", рег.Syn)
	}
	if рег.Variant != "Balance" {
		t.Errorf("вид регистра = %q", рег.Variant)
	}
	if len(рег.Dimensions) != 2 {
		t.Fatalf("измерений %d, ожидалось 2", len(рег.Dimensions))
	}
	if рег.Dimensions[0].Name != "ДоговорКонтрагента" {
		t.Errorf("первое измерение = %q", рег.Dimensions[0].Name)
	}
	if рег.Dimensions[0].Syn != "Договор контрагента" {
		t.Errorf("синоним измерения = %q", рег.Dimensions[0].Syn)
	}
	if рег.Dimensions[0].Type != "СправочникСсылка.ДоговорыКонтрагентов" {
		t.Errorf("тип измерения = %q, ожидался русский вид без префиксов пространств имён",
			рег.Dimensions[0].Type)
	}
	if len(рег.Resources) != 1 || рег.Resources[0].Name != "СуммаВзаиморасчетов" {
		t.Errorf("ресурсы разобраны неверно: %+v", рег.Resources)
	}
	if len(рег.Attributes) != 1 || рег.Attributes[0].Name != "Валюта" {
		t.Errorf("реквизиты разобраны неверно: %+v", рег.Attributes)
	}
	if !strings.Contains(рег.Body, "Измерения:") ||
		!strings.Contains(рег.Body, "ДоговорКонтрагента") ||
		!strings.Contains(рег.Body, "СуммаВзаиморасчетов") {
		t.Errorf("сводка неполна:\n%s", рег.Body)
	}
}

// TestТабличныеЧастиИЗначения — у справочника и перечисления своя структура.
func TestТабличныеЧастиИЗначения(t *testing.T) {
	cfg, _ := Load(сборкаМинимума(t))
	поВиду := map[string]*Object{}
	for i := range cfg.Objects {
		поВиду[cfg.Objects[i].Kind] = &cfg.Objects[i]
	}

	спр := поВиду["Справочник"]
	if спр == nil {
		t.Fatal("справочник не найден")
	}
	if len(спр.Attributes) != 1 || спр.Attributes[0].Name != "ИНН" {
		t.Errorf("реквизиты справочника: %+v", спр.Attributes)
	}
	if len(спр.TableParts) != 1 || спр.TableParts[0].Name != "КонтактнаяИнформация" {
		t.Errorf("табличные части: %+v", спр.TableParts)
	}

	переч := поВиду["Перечисление"]
	if переч == nil {
		t.Fatal("перечисление не найдено")
	}
	if len(переч.EnumValues) != 2 {
		t.Fatalf("значений перечисления %d, ожидалось 2", len(переч.EnumValues))
	}
	if переч.EnumValues[0].Name != "Основной" || переч.EnumValues[1].Name != "Дополнительный" {
		t.Errorf("значения: %+v", переч.EnumValues)
	}
}

// TestКореньНеMetaDataObject — защита от молчаливой потери содержимого.
//
// Нулевое число объектов само по себе ошибка входных данных, и Load обязан
// сказать об этом, а не вернуть пустую конфигурацию: агент решил бы, что
// объектов нет, и начал выдумывать их содержимое.
func TestКореньНеMetaDataObject(t *testing.T) {
	корень := t.TempDir()
	каталог := filepath.Join(корень, "Catalogs")
	if err := os.MkdirAll(каталог, 0o755); err != nil {
		t.Fatal(err)
	}
	плохой := `<?xml version="1.0"?><Catalog><Properties><Name>Плохой</Name></Properties></Catalog>`
	if err := os.WriteFile(filepath.Join(каталог, "Плохой.xml"),
		[]byte(плохой), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(корень)
	if err == nil {
		t.Fatalf("Load должен вернуть ошибку при отсутствии объектов, вернул %+v", cfg)
	}
	if !strings.Contains(err.Error(), "не найдено ни одного объекта") {
		t.Errorf("ошибка неинформативна: %v", err)
	}
}

// TestОшибкиРазбораНеТеряются — файл без обёртки не должен тихо исчезнуть,
// пока другие файлы разбираются нормально.
func TestОшибкиРазбораНеТеряются(t *testing.T) {
	корень := сборкаМинимума(t)
	каталог := filepath.Join(корень, "Catalogs")
	if err := os.WriteFile(filepath.Join(каталог, "Плохой.xml"),
		[]byte(`<?xml version="1.0"?><Catalog><Properties><Name>Плохой</Name></Properties></Catalog>`),
		0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(корень)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Objects) != 3 {
		t.Errorf("объектов %d, ожидалось 3: сломанный файл не должен ломать остальные", len(cfg.Objects))
	}
	if len(cfg.Errors) != 1 {
		t.Fatalf("ошибок разбора %d, ожидалась 1: %v", len(cfg.Errors), cfg.Errors)
	}
	if !strings.Contains(cfg.Errors[0], "Плохой.xml") ||
		!strings.Contains(cfg.Errors[0], "MetaDataObject") {
		t.Errorf("ошибка должна называть файл и причину: %s", cfg.Errors[0])
	}
}

func TestРусскийТип(t *testing.T) {
	cases := map[string]string{
		"cfg:CatalogRef.ДоговорыКонтрагентов": "СправочникСсылка.ДоговорыКонтрагентов",
		"cfg:EnumRef.Валюты":                  "ПеречислениеСсылка.Валюты",
		"xs:decimal":                          "Число",
		"Строка":                              "Строка",
	}
	for вход, ожидаемое := range cases {
		if got := русскийТип(вход); got != ожидаемое {
			t.Errorf("русскийТип(%q) = %q, ожидалось %q", вход, got, ожидаемое)
		}
	}
}

func TestPhase3_ПодсистемыПодпискиЗаданияИОпределяемыеТипы(t *testing.T) {
	корень := t.TempDir()
	записать := func(подкаталог, имя, содержимое string) {
		t.Helper()
		каталог := filepath.Join(корень, подкаталог)
		if err := os.MkdirAll(каталог, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(каталог, имя+".xml"), []byte(содержимое), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	записать("Subsystems", "Продажи", `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses" xmlns:xr="http://v8.1c.ru/8.3/xcf/readable">
	<Subsystem><Properties><Name>Продажи</Name>
		<Content><xr:Item>Document.Реализация</xr:Item></Content>
	</Properties></Subsystem>
</MetaDataObject>`)

	записать("Documents", "Реализация", `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses" xmlns:xr="http://v8.1c.ru/8.3/xcf/readable">
	<Document><Properties><Name>Реализация</Name>
		<BasedOn><xr:Item>Document.ЗаказПокупателя</xr:Item></BasedOn>
	</Properties></Document>
</MetaDataObject>`)

	записать("EventSubscriptions", "ПередЗаписьюДок", `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses" xmlns:v8="http://v8.1c.ru/8.1/data/core">
	<EventSubscription><Properties><Name>ПередЗаписьюДок</Name>
		<Source><v8:Type>cfg:DocumentObject.Реализация</v8:Type></Source>
		<Event>BeforeWrite</Event>
		<Handler>CommonModule.ОбщийМодуль1.Обработчик</Handler>
	</Properties></EventSubscription>
</MetaDataObject>`)

	записать("ScheduledJobs", "Обмен", `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses">
	<ScheduledJob><Properties><Name>Обмен</Name>
		<MethodName>CommonModule.ОбщийМодуль1.ВыполнитьОбмен</MethodName>
	</Properties></ScheduledJob>
</MetaDataObject>`)

	записать("DefinedTypes", "ЛюбойОбъект", `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses" xmlns:v8="http://v8.1c.ru/8.1/data/core">
	<DefinedType><Properties><Name>ЛюбойОбъект</Name>
		<Type><v8:Type>cfg:DocumentRef.Реализация</v8:Type><v8:Type>xs:string</v8:Type></Type>
	</Properties></DefinedType>
</MetaDataObject>`)

	cfg, err := Load(корень)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	поКлючу := map[string]Object{}
	for _, о := range cfg.Objects {
		поКлючу[о.Kind+"."+о.Name] = о
	}
	if len(поКлючу["Подсистема.Продажи"].SubsystemContent) != 1 {
		t.Errorf("SubsystemContent = %v", поКлючу["Подсистема.Продажи"].SubsystemContent)
	}
	if len(поКлючу["Документ.Реализация"].BasedOn) != 1 {
		t.Errorf("BasedOn = %v", поКлючу["Документ.Реализация"].BasedOn)
	}
	подп := поКлючу["ПодпискаНаСобытие.ПередЗаписьюДок"]
	if подп.EventName != "BeforeWrite" || подп.Handler == "" || len(подп.EventSources) != 1 {
		t.Errorf("подписка разобрана неполно: %+v", подп)
	}
	if поКлючу["РегламентноеЗадание.Обмен"].MethodName == "" {
		t.Errorf("MethodName пуст")
	}
	if len(поКлючу["ОпределяемыйТип.ЛюбойОбъект"].DefinedTypes) != 2 {
		t.Errorf("DefinedTypes = %v", поКлючу["ОпределяемыйТип.ЛюбойОбъект"].DefinedTypes)
	}
}

func TestРазборСКДБайт(t *testing.T) {
	xmlСКД := `<?xml version="1.0" encoding="UTF-8"?>
<DataCompositionSchema xmlns="http://v8.1c.ru/8.1/data-composition-system/schema"
 xmlns:v8="http://v8.1c.ru/8.1/data/core" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
	<dataSet xsi:type="DataSetQuery">
		<name>НаборДанных1</name>
		<field xsi:type="DataSetFieldField">
			<dataPath>Номенклатура</dataPath>
			<field>Номенклатура</field>
			<title xsi:type="v8:LocalStringType"><v8:item><v8:lang>ru</v8:lang><v8:content>Товар</v8:content></v8:item></title>
		</field>
		<query>ВЫБРАТЬ
	Т.Номенклатура
ИЗ
	РегистрНакопления.ТоварыНаСкладах КАК Т</query>
	</dataSet>
	<calculatedField>
		<dataPath>Наценка</dataPath>
		<expression>СуммаПродажи - Себестоимость</expression>
	</calculatedField>
	<totalField>
		<dataPath>СуммаПродажи</dataPath>
		<expression>Сумма(СуммаПродажи)</expression>
		<group>ОбщийИтог</group>
	</totalField>
	<parameter>
		<name>Период</name>
		<valueType><v8:Type>v8:StandardPeriod</v8:Type></valueType>
	</parameter>
</DataCompositionSchema>`

	скд, err := РазборСКДБайт([]byte(xmlСКД), "ОсновнаяСхемаКомпоновкиДанных", "Reports/Тест/Templates/ОсновнаяСхемаКомпоновкиДанных/Ext/Template.xml")
	if err != nil {
		t.Fatalf("РазборСКДБайт: %v", err)
	}
	if скд == nil {
		t.Fatal("ожидалась разобранная схема СКД")
	}
	if len(скд.Запросы) != 1 || скд.Запросы[0].Строка != 11 || !strings.Contains(скд.Запросы[0].Текст, "ТоварыНаСкладах") {
		t.Errorf("Запросы = %+v", скд.Запросы)
	}
	if len(скд.Поля) != 2 || скд.Поля[0].Syn != "Товар" || скд.Поля[1].Comment != "вычисляемое" {
		t.Errorf("Поля = %+v", скд.Поля)
	}
	if len(скд.Ресурсы) != 1 || скд.Ресурсы[0].Name != "СуммаПродажи" {
		t.Errorf("Ресурсы = %+v", скд.Ресурсы)
	}
	if len(скд.Параметры) != 1 || скд.Параметры[0].Name != "Период" {
		t.Errorf("Параметры = %+v", скд.Параметры)
	}
}

// TestРазобратьОбрезаетТекстПриЗакрытии закрепляет P-11: текст обрезается в
// момент закрытия элемента, поэтому второго обхода дерева больше нет.
// Проверка нарочно смешивает отступы, многострочный текст и сущность XML:
// если тримминг поедет, значения изменятся не в отступах, а по смыслу.
func TestРазобратьОбрезаетТекстПриЗакрытии(t *testing.T) {
	вход := `<Корень>
	<Значение>  Справочник  </Значение>
	<Многострочный>первая
вторая</Многострочный>
	<Пустой>
	</Пустой>
	<ССущностью>А&amp;Б</ССущностью>
</Корень>`
	корень, ошибка := разобрать(strings.NewReader(вход))
	if ошибка != nil {
		t.Fatalf("разобрать: %v", ошибка)
	}
	if корень.Текст != "" {
		t.Errorf("текст корня: %q, ждали пусто", корень.Текст)
	}
	проверки := map[string]string{
		"Значение":      "Справочник",
		"Многострочный": "первая\nвторая",
		"Пустой":        "",
		"ССущностью":    "А&Б",
	}
	for имя, ждали := range проверки {
		узел := корень.потомок(имя)
		if узел == nil {
			t.Errorf("не найден узел %s", имя)
			continue
		}
		if узел.Текст != ждали {
			t.Errorf("%s: текст %q, ждали %q", имя, узел.Текст, ждали)
		}
	}
}

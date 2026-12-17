package tools

// T-01: регрессия оптимизации P0.
//
// Проверяется то, что раньше ломалось незаметно: состав объекта в паспорте
// не теряет реквизиты и реквизиты ТЧ; одноимённые методы дают компактную
// сводку и разводятся object/module; поиск по идентификатору находит
// CamelCase-подслова и показывает сниппет; ответы укладываются в бюджет
// и явно сообщают об усечении; памятки перечисляют все инструменты MCP.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// ответJSON маршалит значение в строку для фейкового результата SurrealDB.
func ответJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// серверБазы поднимает фейковый SurrealDB, который принимает и одиночные
// запросы, и пакеты «оператор;\nоператор» и отдаёт по ответу на оператор.
func серверБазы(t *testing.T, обработчик func(запрос string) string) (*Граф, func() []string) {
	t.Helper()
	return серверОбхода(t, func(запрос string) string {
		части := strings.Split(запрос, ";\n")
		ответы := make([]string, 0, len(части))
		for _, часть := range части {
			результат := обработчик(часть)
			if результат == "" {
				результат = "[]"
			}
			ответы = append(ответы, `{"status":"OK","result":`+результат+`}`)
		}
		return "[" + strings.Join(ответы, ",") + "]"
	})
}

// обёртка над ToolResult: проверяет отсутствие IsError и достаёт текст.
func текстИзРезультата(t *testing.T, текст string, isError bool) string {
	t.Helper()
	if isError {
		t.Fatalf("инструмент вернул ошибку: %s", текст)
	}
	return текст
}

// TestCfgObjectSummary_СоставСовпадаетСMembersПоВидам: cfg_object_summary
// обязан отдавать полный состав по всем видам (включая Реквизит и
// РеквизитТЧ) и совпадать с источником истины cfg_object_members.
func TestCfgObjectSummary_СоставСовпадаетСMembersПоВидам(t *testing.T) {
	виды := []struct {
		key, typ, name string
		members        []членСтрока
	}{
		{
			"Документ.ЗаказПокупателя", "Документ", "ЗаказПокупателя",
			[]членСтрока{
				{Kind: "Реквизит", Name: "Контрагент", Syn: "Контрагент", Type: "Справочник.Контрагенты"},
				{Kind: "Реквизит", Name: "Сумма", Syn: "Сумма", Type: "Число(15, 2)"},
				{Kind: "РеквизитТЧ", Name: "Товары.Номенклатура", Syn: "Номенклатура", Type: "Справочник.Номенклатура"},
				{Kind: "ТабличнаяЧасть", Name: "Товары", Syn: "Товары"},
				{Kind: "Форма", Name: "ФормаДокумента", Syn: "Форма документа"},
			},
		},
		{
			"Справочник.Номенклатура", "Справочник", "Номенклатура",
			[]членСтрока{
				{Kind: "Реквизит", Name: "Артикул", Syn: "Артикул", Type: "Строка(30)"},
				{Kind: "РеквизитТЧ", Name: "Штрихкоды.Штрихкод", Syn: "Штрихкод", Type: "Строка(20)"},
				{Kind: "ТабличнаяЧасть", Name: "Штрихкоды", Syn: "Штрихкоды"},
			},
		},
		{
			"РегистрНакопления.ТоварыНаСкладах", "РегистрНакопления", "ТоварыНаСкладах",
			[]членСтрока{
				{Kind: "Измерение", Name: "Склад", Syn: "Склад", Type: "Справочник.Склады"},
				{Kind: "Измерение", Name: "Номенклатура", Syn: "Номенклатура", Type: "Справочник.Номенклатура"},
				{Kind: "Ресурс", Name: "Количество", Syn: "Количество", Type: "Число(15, 3)"},
				{Kind: "Реквизит", Name: "Комментарий", Syn: "Комментарий", Type: "Строка"},
			},
		},
		{
			"РегистрСведений.РаботающиеБлокиКода", "РегистрСведений", "РаботающиеБлокиКода",
			[]членСтрока{
				{Kind: "Измерение", Name: "Ключ", Syn: "Ключ", Type: "Строка(100)"},
				{Kind: "Ресурс", Name: "Код", Syn: "Код", Type: "Строка"},
				{Kind: "Реквизит", Name: "Комментарий", Syn: "Комментарий", Type: "Строка"},
			},
		},
		{
			"Отчет.АнализДоступностиТоваровНаСкладах", "Отчет", "АнализДоступностиТоваровНаСкладах",
			[]членСтрока{
				{Kind: "Форма", Name: "ОсновнаяФорма", Syn: "Основная форма"},
				{Kind: "МакетСКД", Name: "ОсновнаяСхемаКомпоновкиДанных", Syn: "Основная СКД"},
				{Kind: "ПараметрСКД", Name: "Организация", Syn: "Организация", Type: "Справочник.Организации"},
			},
		},
		{
			"Обработка.АРМ_Логист", "Обработка", "АРМ_Логист",
			[]членСтрока{
				{Kind: "Реквизит", Name: "Склад", Syn: "Склад", Type: "Справочник.Склады"},
				{Kind: "Форма", Name: "Форма", Syn: "Форма"},
				{Kind: "Команда", Name: "Обновить", Syn: "Обновить"},
			},
		},
		{
			"ОбщийМодуль.ОбщегоНазначения", "ОбщийМодуль", "ОбщегоНазначения",
			[]членСтрока{
				{Kind: "Реквизит", Name: "ВерсияБСП", Syn: "Версия БСП", Type: "Строка"},
			},
		},
		{
			"Перечисление.Статусы", "Перечисление", "Статусы",
			[]членСтрока{
				{Kind: "ЗначениеПеречисления", Name: "Активен", Syn: "Активен"},
				{Kind: "ЗначениеПеречисления", Name: "Закрыт", Syn: "Закрыт"},
			},
		},
	}

	for _, вид := range виды {
		t.Run(вид.key, func(t *testing.T) {
			объект := map[string]any{
				"key": вид.key, "type": вид.typ, "name": вид.name, "syn": вид.name,
				"kind": "", "path": "", "props": "{}", "in_count": 0, "out_count": 0,
				"modules": 1, "defined": 3, "calls": 5,
			}
			г, журнал := серверБазы(t, func(запрос string) string {
				switch {
				case strings.Contains(запрос, "FROM cfg_object WHERE key ="):
					return ответJSON([]any{объект})
				case strings.Contains(запрос, "FROM cfg_member WHERE object ="):
					члены := вид.members
					if i := strings.Index(запрос, "kind IN ["); i >= 0 {
						if j := strings.Index(запрос[i:], "]"); j >= 0 {
							список := запрос[i+len("kind IN [") : i+j]
							разрешено := map[string]bool{}
							for _, ч := range strings.Split(список, ",") {
								имя := strings.Trim(strings.TrimSpace(ч), "'\"")
								if имя != "" {
									разрешено[имя] = true
								}
							}
							var фильтр []членСтрока
							for _, м := range члены {
								if разрешено[м.Kind] {
									фильтр = append(фильтр, м)
								}
							}
							члены = фильтр
						}
					}
					return ответJSON(члены)
				case strings.Contains(запрос, "FROM cfg_ref WHERE out ="):
					return "[]"
				default:
					t.Errorf("неожиданный запрос: %s", запрос)
					return "[]"
				}
			})

			// 1. Паспорт: JSON с секцией members, без бюджета и без усечения.
			рез, err := г.cfgObjectSummary(context.Background(), map[string]any{
				"key": вид.key, "sections": "members", "format": "json",
			})
			if err != nil {
				t.Fatalf("cfg_object_summary: %v", err)
			}
			jsonТекст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
			var паспорт паспортСекции
			if err := json.Unmarshal([]byte(jsonТекст), &паспорт); err != nil {
				t.Fatalf("ответ паспорта не JSON: %v\n%s", err, jsonТекст)
			}
			if len(паспорт.Members) != len(вид.members) {
				t.Fatalf("паспорт вернул %d членов, ждали %d: %+v",
					len(паспорт.Members), len(вид.members), паспорт.Members)
			}
			if получили, ждали := ключиЧленов(паспорт.Members), ключиЧленов(вид.members); !равныСтроки(получили, ждали) {
				t.Fatalf("состав паспорта отличается от cfg_object_members:\nполучили: %v\nждали:   %v", получили, ждали)
			}
			м := паспорт.Мета["members"]
			if м.Total != len(вид.members) {
				t.Errorf("meta.total=%d, ждали %d", м.Total, len(вид.members))
			}
			if м.Shown != len(вид.members) {
				t.Errorf("meta.shown=%d, ждали %d", м.Shown, len(вид.members))
			}
			if м.Truncated {
				t.Errorf("полный JSON помечен truncated=true")
			}
			ждалиВиды := map[string]int{}
			for _, член := range вид.members {
				ждалиВиды[член.Kind]++
			}
			for k, n := range ждалиВиды {
				if м.Kinds[k] != n {
					t.Errorf("meta.kinds[%q]=%d, ждали %d", k, м.Kinds[k], n)
				}
			}

			// 2. Источник истины cfg_object_members: JSON (до секций стандартных реквизитов).
			рез2, err := г.cfgObjectMembers(context.Background(), map[string]any{
				"key": вид.key, "full": true, "limit": 500,
			})
			if err != nil {
				t.Fatalf("cfg_object_members: %v", err)
			}
			текст2 := текстИзРезультата(t, рез2.Content[0].Text, рез2.IsError)
			if i := strings.Index(текст2, "\n\n### "); i >= 0 {
				текст2 = текст2[:i]
			}
			var полный struct {
				Members []членСтрока `json:"members"`
			}
			if err := json.Unmarshal([]byte(текст2), &полный); err != nil {
				t.Fatalf("JSON cfg_object_members не разобран: %v\n%s", err, текст2)
			}
			if получили, ждали := ключиЧленов(полный.Members), ключиЧленов(вид.members); !равныСтроки(получили, ждали) {
				t.Fatalf("cfg_object_members вернул не тот состав:\nполучили: %v\nждали:   %v", получили, ждали)
			}

			// 3. Запрос состава в паспорте не должен фильтровать виды и резаться LIMIT.
			for _, запрос := range журнал() {
				for _, оператор := range strings.Split(запрос, ";\n") {
					if !strings.Contains(оператор, "FROM cfg_member WHERE object =") {
						continue
					}
					if strings.Contains(оператор, "kind IN") && !strings.Contains(оператор, "std_attrs") {
						// Запрос паспорта (SELECT kind, name, syn, type, comment) не содержит kind IN.
						if strings.HasPrefix(strings.TrimSpace(оператор), "SELECT kind, name, syn, type, comment") {
							t.Errorf("в паспорте фильтр видов: %s", оператор)
						}
					}
					if strings.HasPrefix(strings.TrimSpace(оператор), "SELECT kind, name, syn, type, comment") &&
						strings.Contains(оператор, "LIMIT") {
						t.Errorf("в паспорте LIMIT на составе: %s", оператор)
					}
				}
			}
		})
	}
}

func ключиЧленов(члены []членСтрока) []string {
	итог := make([]string, 0, len(члены))
	for _, м := range члены {
		итог = append(итог, strings.Join([]string{м.Kind, м.Name, м.Syn, м.Type, м.Comment}, "|"))
	}
	sort.Strings(итог)
	return итог
}

func равныСтроки(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestРазобратьИмяМетода(t *testing.T) {
	случаи := []struct {
		название                string
		сырое, объект, модуль   string
		ждёмИмя, ждёмОбъ, ждМод string
	}{
		{
			"без квалификатора", "ОбработкаЗаполнения", "", "",
			"ОбработкаЗаполнения", "", "",
		},
		{
			"вид и объект", "Документ.ЗаказНаРаскрой.ОбработкаЗаполнения", "", "",
			"ОбработкаЗаполнения", "Документ.ЗаказНаРаскрой", "",
		},
		{
			"вид, объект и модуль", "Документ.ЗаказНаРаскрой.ObjectModule.ОбработкаЗаполнения", "", "",
			"ОбработкаЗаполнения", "Документ.ЗаказНаРаскрой", "ObjectModule",
		},
		{
			"общий модуль", "ОбщийМодуль.ОбщегоНазначения.СформироватьДокументы", "", "",
			"СформироватьДокументы", "ОбщийМодуль.ОбщегоНазначения", "",
		},
		{
			"модуль и метод без вида", "МодульОбъекта.ОбработкаЗаполнения", "", "",
			"ОбработкаЗаполнения", "", "МодульОбъекта",
		},
		{
			"явный object приоритетнее префикса",
			"Документ.ЗаказНаРаскрой.ОбработкаЗаполнения", "Справочник.Контрагенты", "",
			"ОбработкаЗаполнения", "Справочник.Контрагенты", "",
		},
		{
			"явный module приоритетнее префикса",
			"Документ.ЗаказНаРаскрой.ОбработкаЗаполнения", "", "Documents/Другой/Ext/ObjectModule.bsl",
			"ОбработкаЗаполнения", "Документ.ЗаказНаРаскрой", "Documents/Другой/Ext/ObjectModule.bsl",
		},
		{
			"нормализация вида и слэшей",
			"документ.ЗаказНаРаскрой.ОбработкаЗаполнения", "", `Documents\Заказ\Ext\ObjectModule.bsl`,
			"ОбработкаЗаполнения", "Документ.ЗаказНаРаскрой", "Documents/Заказ/Ext/ObjectModule.bsl",
		},
	}
	for _, с := range случаи {
		t.Run(с.название, func(t *testing.T) {
			имя, объект, модуль := разобратьИмяМетода(с.сырое, с.объект, с.модуль)
			if имя != с.ждёмИмя || объект != с.ждёмОбъ || модуль != с.ждМод {
				t.Fatalf("разобратьИмяМетода(%q, %q, %q) = (%q, %q, %q), ждали (%q, %q, %q)",
					с.сырое, с.объект, с.модуль, имя, объект, модуль, с.ждёмИмя, с.ждёмОбъ, с.ждМод)
			}
		})
	}
}

// фейкМетоды описывает ответы базы для одноимённых методов.
type фейкМетоды struct {
	методы       []map[string]any
	объявления   []map[string]any
	вызовы       []map[string]any
	события      []map[string]any
	модули       []map[string]any
	тело         string
	вызовыВнутри []map[string]any
}

func (ф *фейкМетоды) ответ(t *testing.T, запрос string) string {
	t.Helper()
	switch {
	case strings.Contains(запрос, "FROM cfg_module WHERE"):
		модули := ф.модули
		var фильтр []map[string]any
		for _, м := range модули {
			путь, _ := м["path"].(string)
			владелец, _ := м["owner"].(string)
			if объекты := значенияЗаписи(запрос, "owner"); len(объекты) > 0 && !содержитСтроку(владелец, объекты[0]) {
				continue
			}
			if qМодуль := фрагментМодуля(запрос); qМодуль != "" && !strings.Contains(strings.ToLower(путь), strings.ToLower(qМодуль)) {
				continue
			}
			фильтр = append(фильтр, map[string]any{"path": путь})
		}
		return ответJSON(фильтр)
	case strings.Contains(запрос, "FROM cfg_method WHERE name ="):
		return ответJSON(ф.методы)
	case strings.Contains(запрос, "FROM cfg_method WHERE id ="):
		return ответJSON([]map[string]any{{"body": ф.тело}})
	case strings.Contains(запрос, "FROM cfg_declaration") && strings.Contains(запрос, "GROUP BY object"):
		владельцы := map[string]int{}
		for _, о := range ф.объявления {
			if !подходитПоМодулю(запрос, о) {
				continue
			}
			об, _ := о["object"].(string)
			владельцы[об]++
		}
		var итог []map[string]any
		for об, n := range владельцы {
			итог = append(итог, map[string]any{"object": об, "n": n})
		}
		sort.Slice(итог, func(i, j int) bool {
			if итог[i]["n"].(int) != итог[j]["n"].(int) {
				return итог[i]["n"].(int) > итог[j]["n"].(int)
			}
			return итог[i]["object"].(string) < итог[j]["object"].(string)
		})
		return ответJSON(итог)
	case strings.Contains(запрос, "FROM cfg_declaration") && strings.Contains(запрос, "count() AS n") &&
		strings.Contains(запрос, "GROUP ALL"):
		сколько := 0
		for _, о := range ф.объявления {
			if подходитПоМодулю(запрос, о) {
				сколько++
			}
		}
		return ответJSON([]map[string]any{{"n": сколько}})
	case strings.Contains(запрос, "FROM cfg_declaration"):
		var итог []map[string]any
		for _, о := range ф.объявления {
			if подходитПоМодулю(запрос, о) {
				итог = append(итог, о)
			}
		}
		return ответJSON(итог)
	case strings.Contains(запрос, "FROM cfg_call") && strings.Contains(запрос, "count() AS n") &&
		strings.Contains(запрос, "GROUP ALL"):
		пути := значенияЗаписи(запрос, "module")
		всего := 0
		for _, в := range ф.вызовы {
			путь, _ := в["path"].(string)
			if len(пути) > 0 {
				подходит := false
				for _, п := range пути {
					if путь == п {
						подходит = true
					}
				}
				if !подходит {
					continue
				}
			}
			if n, ок := в["n"].(int); ок {
				всего += n
			} else {
				всего++
			}
		}
		return ответJSON([]map[string]any{{"n": всего}})
	case strings.Contains(запрос, "FROM cfg_call") && strings.Contains(запрос, "WHERE in ="):
		return ответJSON(ф.вызовыВнутри)
	case strings.Contains(запрос, "FROM cfg_call"):
		var итог []map[string]any
		for _, в := range ф.вызовы {
			if подходитПоМодулю(запрос, в) {
				итог = append(итог, в)
			}
		}
		return ответJSON(итог)
	case strings.Contains(запрос, "FROM cfg_form_event"):
		return ответJSON(ф.события)
	default:
		return "[]"
	}
}

func фрагментПосле(запрос, маркер string) string {
	i := strings.Index(запрос, маркер)
	if i < 0 {
		return ""
	}
	хвост := запрос[i+len(маркер):]
	if j := strings.IndexAny(хвост, " \n"); j >= 0 {
		хвост = хвост[:j]
	}
	return strings.Trim(хвост, "`'\"")
}

// значенияЗаписи достаёт значения из условий «поле = type::record('таблица', 'значение')».
func значенияЗаписи(запрос, поле string) []string {
	маркер := поле + " = type::record("
	var итог []string
	for {
		i := strings.Index(запрос, маркер)
		if i < 0 {
			break
		}
		запрос = запрос[i+len(маркер):]
		if k := strings.Index(запрос, ","); k >= 0 {
			запрос = strings.TrimSpace(запрос[k+1:])
		}
		if strings.HasPrefix(запрос, "'") {
			запрос = запрос[1:]
		}
		j := strings.Index(запрос, "'")
		if j < 0 {
			break
		}
		итог = append(итог, запрос[:j])
		запрос = запрос[j+1:]
	}
	return итог
}

func содержитСтроку(где, что string) bool {
	return strings.Contains(где, что)
}

func фрагментМодуля(запрос string) string {
	i := strings.Index(запрос, "string::lowercase(path), ")
	if i < 0 {
		return ""
	}
	хвост := запрос[i+len("string::lowercase(path), "):]
	if j := strings.Index(хвост, ")"); j >= 0 {
		хвост = хвост[:j]
	}
	return strings.Trim(strings.TrimSpace(хвост), "`'\"")
}

func подходитПоМодулю(запрос string, объявление map[string]any) bool {
	путь, _ := объявление["path"].(string)
	пути := значенияЗаписи(запрос, "module")
	if len(пути) == 0 {
		return true
	}
	for _, п := range пути {
		if путь == п {
			return true
		}
	}
	return false
}

func методыДляКарточки(объявления []map[string]any) *фейкМетоды {
	владельцы := map[string]bool{}
	for _, о := range объявления {
		владельцы[о["object"].(string)] = true
	}
	return &фейкМетоды{
		методы: []map[string]any{{
			"name": "ОбработкаЗаполнения", "kind": "Процедура",
			"builtin": false, "calls": 50, "declared": len(объявления),
		}},
		объявления: объявления,
	}
}

func TestCfgMethodCard_СводкаОдноимённыхИФильтр(t *testing.T) {
	объявления := []map[string]any{
		{"object": "Документ.ЗаказПокупателя", "path": "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl", "line": 120, "kind": "Процедура"},
		{"object": "Документ.РеализацияТоваровУслуг", "path": "Documents/РеализацияТоваровУслуг/Ext/ObjectModule.bsl", "line": 450, "kind": "Процедура"},
		{"object": "Справочник.Контрагенты", "path": "Catalogs/Контрагенты/Ext/ObjectModule.bsl", "line": 30, "kind": "Процедура"},
	}
	ф := методыДляКарточки(объявления)
	ф.модули = []map[string]any{
		{"path": "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl", "owner": "Документ.ЗаказПокупателя"},
		{"path": "Documents/РеализацияТоваровУслуг/Ext/ObjectModule.bsl", "owner": "Документ.РеализацияТоваровУслуг"},
		{"path": "Catalogs/Контрагенты/Ext/ObjectModule.bsl", "owner": "Справочник.Контрагенты"},
	}
	г, журнал := серверБазы(t, func(запрос string) string { return ф.ответ(t, запрос) })

	// Без фильтра и без full — компактная сводка владельцев, а не полный список.
	рез, err := г.cfgMethodCard(context.Background(), map[string]any{"name": "ОбработкаЗаполнения"})
	if err != nil {
		t.Fatal(err)
	}
	текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
	for _, ждём := range []string{
		"Владельцы", "Документ.ЗаказПокупателя", "total=3, shown=", "truncated=true",
		"object=", "full=true",
	} {
		if !strings.Contains(текст, ждём) {
			t.Errorf("в сводке нет %q:\n%s", ждём, текст)
		}
	}
	if strings.Contains(текст, "### Где объявлен") {
		t.Errorf("по умолчанию должен быть компактный список владельцев, а не полный:\n%s", текст)
	}
	if len([]rune(текст)) > 2500 {
		t.Errorf("сводка карточки %d символов > 2500", len([]rune(текст)))
	}

	// Квалифицированное имя задаёт фильтр object и раскрывает объявления.
	до := len(журнал())
	рез2, err := г.cfgMethodCard(context.Background(), map[string]any{
		"name": "Документ.ЗаказПокупателя.ОбработкаЗаполнения",
	})
	if err != nil {
		t.Fatal(err)
	}
	текст2 := текстИзРезультата(t, рез2.Content[0].Text, рез2.IsError)
	if !strings.Contains(текст2, "Фильтр:") || !strings.Contains(текст2, "### Где объявлен (показано 1 из 1)") ||
		!strings.Contains(текст2, "объявлений: 1") ||
		!strings.Contains(текст2, "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl") {
		t.Errorf("квалифицированное имя не сработало фильтром или счётчик не отфильтрован:\n%s", текст2)
	}
	if strings.Contains(текст2, "Catalogs/Контрагенты") {
		t.Errorf("в фильтр попал чужой модуль:\n%s", текст2)
	}
	if strings.Contains(текст2, "уточните `object`/`module`") {
		t.Errorf("при заданном фильтре подсказка снова просит уточнить object/module:\n%s", текст2)
	}
	новые := журнал()[до:]
	нашёлМодуль := false
	for _, з := range новые {
		if strings.Contains(з, "FROM cfg_module WHERE") && strings.Contains(з, "Документ.ЗаказПокупателя") {
			нашёлМодуль = true
		}
	}
	if !нашёлМодуль {
		t.Errorf("фильтр по объекту не дошёл до cfg_module: %v", новые)
	}

	// full=true снимает сводку.
	рез3, err := г.cfgMethodCard(context.Background(), map[string]any{
		"name": "ОбработкаЗаполнения", "full": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	текст3 := текстИзРезультата(t, рез3.Content[0].Text, рез3.IsError)
	if !strings.Contains(текст3, "### Где объявлен (показано 3 из 3)") {
		t.Errorf("full=true не показал все объявления:\n%s", текст3)
	}
}

func TestCfgMethodCard_ФильтрЛимитИСчётчики(t *testing.T) {
	объявления := []map[string]any{
		{"object": "Документ.ЗаказПокупателя", "path": "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl", "line": 120, "kind": "Процедура"},
		{"object": "Документ.ЗаказПокупателя", "path": "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl", "line": 220, "kind": "Процедура"},
		{"object": "Справочник.Контрагенты", "path": "Catalogs/Контрагенты/Ext/ObjectModule.bsl", "line": 30, "kind": "Процедура"},
	}
	ф := методыДляКарточки(объявления)
	ф.модули = []map[string]any{
		{"path": "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl", "owner": "Документ.ЗаказПокупателя"},
		{"path": "Catalogs/Контрагенты/Ext/ObjectModule.bsl", "owner": "Справочник.Контрагенты"},
	}
	ф.вызовы = []map[string]any{
		{"object": "Документ.ЗаказПокупателя", "path": "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl", "n": 3},
		{"object": "Справочник.Контрагенты", "path": "Catalogs/Контрагенты/Ext/ObjectModule.bsl", "n": 7},
	}
	г, журнал := серверБазы(t, func(запрос string) string { return ф.ответ(t, запрос) })

	рез, err := г.cfgMethodCard(context.Background(), map[string]any{
		"name": "ОбработкаЗаполнения", "object": "Документ.ЗаказПокупателя", "limit": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
	for _, ждём := range []string{
		"вызовов: 3", "объявлений: 2", "объектов-владельцев: 1",
		"### Где объявлен (показано 1 из 2)",
		"### Вызывается из модулей (показано 1)",
		"total=2, shown=1, truncated=true — увеличьте `limit` или `full=true`.",
	} {
		if !strings.Contains(текст, ждём) {
			t.Errorf("в отфильтрованной карточке нет %q:\n%s", ждём, текст)
		}
	}
	if strings.Contains(текст, "уточните `object`/`module`") {
		t.Errorf("при заданном object подсказка не должна просить уточнить фильтр:\n%s", текст)
	}
	if strings.Contains(текст, "Catalogs/Контрагенты") {
		t.Errorf("чужой объект попал в отфильтрованную карточку:\n%s", текст)
	}
	нашёлНаправление := false
	for _, з := range журнал() {
		if strings.Contains(з, "FROM cfg_call") && strings.Contains(з, "WHERE in =") {
			t.Errorf("карточка ищет не те вызовы (in вместо out): %s", з)
		}
		if strings.Contains(з, "FROM cfg_call") && strings.Contains(з, "WHERE out =") {
			нашёлНаправление = true
		}
	}
	if !нашёлНаправление {
		t.Errorf("карточка не искала места вызова по out: %v", журнал())
	}
}

// исправление опечатки в тесте выше (до объявлено в функции ниже как локальная переменная).
func TestCfgMethodUsage_СводкаИCaller(t *testing.T) {
	объявления := []map[string]any{
		{"object": "Документ.ЗаказПокупателя", "path": "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl", "line": 120, "kind": "Процедура"},
		{"object": "Документ.РеализацияТоваровУслуг", "path": "Documents/РеализацияТоваровУслуг/Ext/ObjectModule.bsl", "line": 450, "kind": "Процедура"},
	}
	ф := методыДляКарточки(объявления)
	ф.модули = []map[string]any{
		{"path": "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl", "owner": "Документ.ЗаказПокупателя"},
		{"path": "Documents/РеализацияТоваровУслуг/Ext/ObjectModule.bsl", "owner": "Документ.РеализацияТоваровУслуг"},
	}
	ф.вызовы = []map[string]any{
		{"object": "Документ.ЗаказПокупателя", "path": "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl",
			"line": 15, "caller": "ОбработкаПроведения", "n": 3},
	}
	ф.события = []map[string]any{
		{"object": "Документ.ЗаказПокупателя", "form": "ФормаДокумента", "kind": "Событие",
			"element": "Форма", "event": "ПриСозданииНаСервере", "module": "Documents/ЗаказПокупателя/Forms/ФормаДокумента.xml"},
	}
	г, журнал := серверБазы(t, func(запрос string) string { return ф.ответ(t, запрос) })

	рез, err := г.cfgMethodUsage(context.Background(), map[string]any{"name": "ОбработкаЗаполнения"})
	if err != nil {
		t.Fatal(err)
	}
	текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
	for _, ждём := range []string{
		"Владельцы", "total=2, shown=", "truncated=true", "full=true",
		"Где вызывается", "← `ОбработкаПроведения`", "ПриСозданииНаСервере",
	} {
		if !strings.Contains(текст, ждём) {
			t.Errorf("в ответе usage нет %q:\n%s", ждём, текст)
		}
	}
	if strings.Contains(текст, "### Где объявлен") {
		t.Errorf("без фильтра и full usage должен давать компактную сводку:\n%s", текст)
	}
	if len([]rune(текст)) > 4000 {
		t.Errorf("ответ usage %d символов > 4000", len([]rune(текст)))
	}

	рез2, err := г.cfgMethodUsage(context.Background(), map[string]any{
		"name": "Документ.ЗаказПокупателя.ОбработкаЗаполнения",
	})
	if err != nil {
		t.Fatal(err)
	}
	текст2 := текстИзРезультата(t, рез2.Content[0].Text, рез2.IsError)
	if !strings.Contains(текст2, "### Где объявлено (показано 1 из 1)") ||
		!strings.Contains(текст2, "объявлений: 1") ||
		!strings.Contains(текст2, "Documents/ЗаказПокупателя/Ext/ObjectModule.bsl") {
		t.Errorf("фильтр по квалифицированному имени не раскрыл объявления или счётчик не отфильтрован:\n%s", текст2)
	}
	if !strings.Contains(текст2, "всего вызовов: 3") {
		t.Errorf("при фильтре число вызовов должно считаться по выбранным модулям:\n%s", текст2)
	}
	if strings.Contains(текст2, "Documents/РеализацияТоваровУслуг") {
		t.Errorf("в filtered usage попал чужой модуль:\n%s", текст2)
	}
	if strings.Contains(текст2, "truncated=true") || strings.Contains(текст2, "уточните `object`/`module`") {
		t.Errorf("при заданном фильтре все данные помещаются — усечения и совета про фильтр быть не должно:\n%s", текст2)
	}
	нашёлУсловиеМодуля := false
	for _, з := range журнал() {
		if strings.Contains(з, "FROM cfg_call") && strings.Contains(з, "Documents/ЗаказПокупателя") {
			нашёлУсловиеМодуля = true
		}
	}
	if !нашёлУсловиеМодуля {
		t.Errorf("фильтр по модулю не применён к cfg_call")
	}
}

func TestCfgMethodSearch_ИдентификаторСниппетИБюджет(t *testing.T) {
	// Тело метода: совпадение по идентификатору должно указывать строку и сниппет.
	строки := []string{
		"Функция РаботающиеБлокиКода() Экспорт",
		"    // Возвращает ссылки на работающие блоки кода",
		"    Результат = Новый Массив;",
		"    Возврат Результат;",
		"КонецФункции",
	}
	тело := strings.Join(строки, "\n")
	г, журнал := серверБазы(t, func(запрос string) string {
		switch {
		case strings.Contains(запрос, "FROM cfg_method"):
			return ответJSON([]map[string]any{{
				"name": "РаботающиеБлокиКода", "kind": "Функция", "builtin": false,
				"calls": 12, "declared": 1, "body": тело,
			}})
		case strings.Contains(запрос, "FROM cfg_declaration") && strings.Contains(запрос, "doc_comment"):
			return "[]"
		case strings.Contains(запрос, "FROM cfg_declaration"):
			return ответJSON([]map[string]any{{
				"name": "РаботающиеБлокиКода", "object": "РегистрСведений.РаботающиеБлокиКода",
				"path": "InformationRegisters/РаботающиеБлокиКода/Ext/ObjectModule.bsl",
				"line": 1, "end_line": 5, "kind": "Функция",
			}})
		default:
			t.Errorf("неожиданный запрос: %s", запрос)
			return "[]"
		}
	})

	рез, err := г.cfgMethodSearch(context.Background(), map[string]any{
		"q": "РаботающиеБлокиКода", "mode": "identifier", "context_lines": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
	for _, ждём := range []string{
		"Режим: `identifier`", "РегистрСведений.РаботающиеБлокиКода",
		"строка совпадения: 1", "→    1| Функция РаботающиеБлокиКода()",
		"    2|", "Возвращает ссылки на работающие блоки кода",
	} {
		if !strings.Contains(текст, ждём) {
			t.Errorf("в выдаче поиска нет %q:\n%s", ждём, текст)
		}
	}
	if strings.Contains(текст, "    3|") {
		t.Errorf("context_lines=1 показал лишнюю строку:\n%s", текст)
	}
	if len([]rune(текст)) > 5000 {
		t.Errorf("ответ поиска %d символов > 5000", len([]rune(текст)))
	}

	// В SQL должны попасть подслова CamelCase, иначе identifier не отличается от substring.
	нашёлПодслова := false
	for _, з := range журнал() {
		if strings.Contains(з, "FROM cfg_method") && strings.Contains(з, `'работающие'`) &&
			strings.Contains(з, `'блоки'`) && strings.Contains(з, `'кода'`) {
			нашёлПодслова = true
		}
	}
	if !нашёлПодслова {
		t.Errorf("identifier не разбил CamelCase на подслова: %v", журнал())
	}
}

func TestCfgMethodSearch_FallbackИБюджетМногих(t *testing.T) {
	// FTS пустой, поиск по имени пустой, substring возвращает совпадение — режим должен
	// сообщить о fallback.
	строки := []string{
		"Функция НайтиБлок() Экспорт",
		"    Текст = \"работающие блоки кода\";",
		"КонецФункции",
	}
	г, _ := серверБазы(t, func(запрос string) string {
		switch {
		case strings.Contains(запрос, "FROM cfg_method") && strings.Contains(запрос, "body @@ "):
			return "[]"
		case strings.Contains(запрос, "FROM cfg_method") && strings.Contains(запрос, "OR string::contains"):
			return ответJSON([]map[string]any{{
				"name": "НайтиБлок", "kind": "Функция", "builtin": false,
				"calls": 3, "declared": 1, "body": strings.Join(строки, "\n"),
			}})
		case strings.Contains(запрос, "FROM cfg_method"):
			return "[]"
		case strings.Contains(запрос, "FROM cfg_declaration") && strings.Contains(запрос, "doc_comment"):
			return "[]"
		case strings.Contains(запрос, "FROM cfg_declaration"):
			return ответJSON([]map[string]any{{
				"name": "НайтиБлок", "object": "ОбщийМодуль.Тест",
				"path": "CommonModules/Тест/Ext/Module.bsl", "line": 1, "end_line": 3, "kind": "Функция",
			}})
		default:
			return "[]"
		}
	})
	рез, err := г.cfgMethodSearch(context.Background(), map[string]any{
		"q": "работающие блоки кода", "mode": "word",
	})
	if err != nil {
		t.Fatal(err)
	}
	текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
	if !strings.Contains(текст, "fallback после word") || !strings.Contains(текст, "ОбщийМодуль.Тест") {
		t.Errorf("fallback word→substring не сработал:\n%s", текст)
	}

	// Бюджет: много кандидатов с длинными телами не должны пробить max_chars=5000.
	много := make([]map[string]any, 0, 20)
	объявления := make([]map[string]any, 0, 20)
	длинныеСтроки := make([]string, 0, 12)
	длинныеСтроки = append(длинныеСтроки, "Функция Метод%d() Экспорт")
	for i := 0; i < 12; i++ {
		длинныеСтроки = append(длинныеСтроки, fmt.Sprintf("    Строка%d = \"%s\";", i, strings.Repeat("данные ", 12)))
	}
	длинныеСтроки = append(длинныеСтроки, "КонецФункции")
	шаблон := strings.Join(длинныеСтроки, "\n")
	for i := 0; i < 20; i++ {
		имя := fmt.Sprintf("Метод%d", i)
		много = append(много, map[string]any{
			"name": имя, "kind": "Функция", "builtin": false,
			"calls": 100 - i, "declared": 1, "body": fmt.Sprintf(шаблон, i),
		})
		объявления = append(объявления, map[string]any{
			"name": имя, "object": "ОбщийМодуль.Тест",
			"path": fmt.Sprintf("CommonModules/Тест/Ext/Модуль%d.bsl", i),
			"line": 1, "end_line": 14, "kind": "Функция",
		})
	}
	г2, _ := серверБазы(t, func(запрос string) string {
		switch {
		case strings.Contains(запрос, "FROM cfg_method"):
			return ответJSON(много)
		case strings.Contains(запрос, "FROM cfg_declaration") && strings.Contains(запрос, "doc_comment"):
			return "[]"
		case strings.Contains(запрос, "FROM cfg_declaration"):
			return ответJSON(объявления)
		default:
			return "[]"
		}
	})
	рез2, err := г2.cfgMethodSearch(context.Background(), map[string]any{"q": "Строка", "mode": "substring"})
	if err != nil {
		t.Fatal(err)
	}
	текст2 := текстИзРезультата(t, рез2.Content[0].Text, рез2.IsError)
	if len([]rune(текст2)) > 5000 {
		t.Errorf("ответ поиска %d символов > 5000 (max_chars=5000)", len([]rune(текст2)))
	}
	if !strings.Contains(текст2, "total=20") || !strings.Contains(текст2, "truncated=true") ||
		!strings.Contains(текст2, "max_chars") {
		t.Errorf("усечение поиска не показано явно:\n%s", текст2)
	}
}

func TestCfgMethodSource_ПорогиУсечениеИПаспорт(t *testing.T) {
	длинное := make([]string, 0, 200)
	длинное = append(длинное, "Процедура Длинный()")
	for i := 2; i < 200; i++ {
		длинное = append(длинное, fmt.Sprintf("    Строка%d = %d;", i, i))
	}
	длинное = append(длинное, "КонецПроцедуры")
	тело := strings.Join(длинное, "\n")
	короткое := "Процедура Короткий()\n    Результат = 1;\nКонецПроцедуры"

	t.Run("короткий метод целиком", func(t *testing.T) {
		г, _ := серверБазы(t, func(запрос string) string {
			switch {
			case strings.Contains(запрос, "FROM cfg_declaration"):
				return ответJSON([]map[string]any{{
					"object": "Обработка.Тест", "path": "DataProcessors/Тест/Ext/ObjectModule.bsl",
					"line": 1, "end_line": 3, "lines": 3, "kind": "Процедура", "export": false,
				}})
			case strings.Contains(запрос, "FROM cfg_method WHERE id ="):
				return ответJSON([]map[string]any{{"body": короткое}})
			default:
				return "[]"
			}
		})
		рез, err := г.cfgMethodSource(context.Background(), map[string]any{"name": "Короткий"})
		if err != nil {
			t.Fatal(err)
		}
		текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
		for _, ждём := range []string{
			"line_start=1, line_end=3, total_lines=3, truncated=false, view=body",
			"КонецПроцедуры", "Источник: очищенное тело из базы",
		} {
			if !strings.Contains(текст, ждём) {
				t.Errorf("в ответе нет %q:\n%s", ждём, текст)
			}
		}
		if strings.Contains(текст, "full=true") {
			t.Errorf("короткий метод не должен предлагать full=true:\n%s", текст)
		}
	})

	t.Run("длинный метод умный порог", func(t *testing.T) {
		г, _ := серверБазы(t, func(запрос string) string {
			switch {
			case strings.Contains(запрос, "FROM cfg_declaration"):
				return ответJSON([]map[string]any{{
					"object": "Обработка.Тест", "path": "DataProcessors/Тест/Ext/ObjectModule.bsl",
					"line": 1, "end_line": 200, "lines": 200, "kind": "Процедура", "export": false,
				}})
			case strings.Contains(запрос, "FROM cfg_method WHERE id ="):
				return ответJSON([]map[string]any{{"body": тело}})
			default:
				return "[]"
			}
		})
		рез, err := г.cfgMethodSource(context.Background(), map[string]any{"name": "Длинный"})
		if err != nil {
			t.Fatal(err)
		}
		текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
		for _, ждём := range []string{
			"line_start=1, line_end=120, total_lines=200, truncated=true, view=body",
			"full=true", "from=121", "view=outline",
		} {
			if !strings.Contains(текст, ждём) {
				t.Errorf("в ответе нет %q:\n%s", ждём, текст)
			}
		}
		if strings.Contains(текст, "  121|") {
			t.Errorf("длинный метод показал строки за порогом:\n%s", текст)
		}
		if len([]rune(текст)) > 10500 {
			t.Errorf("фрагмент длинного метода %d символов > 10500", len([]rune(текст)))
		}

		// Явный диапазон from/to.
		рез2, err := г.cfgMethodSource(context.Background(), map[string]any{
			"name": "Длинный", "from": 150, "to": 155,
		})
		if err != nil {
			t.Fatal(err)
		}
		текст2 := текстИзРезультата(t, рез2.Content[0].Text, рез2.IsError)
		if !strings.Contains(текст2, "line_start=150, line_end=155, total_lines=200, truncated=true, view=body") {
			t.Errorf("from/to не отразились в заголовке:\n%s", текст2)
		}
		if strings.Contains(текст2, "  149|") || !strings.Contains(текст2, "  155|") {
			t.Errorf("диапазон строк неверен:\n%s", текст2)
		}

		// view=outline: сигнатура, директива, задачи и вызовы вместо тела.
		рез3, err := г.cfgMethodSource(context.Background(), map[string]any{
			"name": "Длинный", "view": "outline",
		})
		if err != nil {
			t.Fatal(err)
		}
		текст3 := текстИзРезультата(t, рез3.Content[0].Text, рез3.IsError)
		for _, ждём := range []string{
			"view=outline", "### Паспорт метода", "сигнатура:", "внутренние вызовы", "внешние вызовы",
		} {
			if !strings.Contains(текст3, ждём) {
				t.Errorf("в outline нет %q:\n%s", ждём, текст3)
			}
		}
	})

	t.Run("несколько объявлений без фильтра", func(t *testing.T) {
		г, журнал := серверБазы(t, func(запрос string) string {
			if strings.Contains(запрос, "FROM cfg_declaration") {
				return ответJSON([]map[string]any{
					{"object": "Документ.Один", "path": "Documents/Один/Ext/ObjectModule.bsl", "line": 10, "end_line": 30, "lines": 21, "kind": "Процедура"},
					{"object": "Документ.Два", "path": "Documents/Два/Ext/ObjectModule.bsl", "line": 40, "end_line": 60, "lines": 21, "kind": "Процедура"},
				})
			}
			return "[]"
		})
		рез, err := г.cfgMethodSource(context.Background(), map[string]any{"name": "Одноимённый"})
		if err != nil {
			t.Fatal(err)
		}
		текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
		for _, ждём := range []string{"несколько объявлений", "total=2, shown=2, truncated=false", "Документ.Один", "Документ.Два", "object="} {
			if !strings.Contains(текст, ждём) {
				t.Errorf("в списке объявлений нет %q:\n%s", ждём, текст)
			}
		}
		for _, з := range журнал() {
			if strings.Contains(з, "FROM cfg_method WHERE id =") {
				t.Errorf("при нескольких объявлениях не должно читаться тело без фильтра: %s", з)
			}
		}
	})

	t.Run("квалифицированное имя разводит объявления", func(t *testing.T) {
		г, _ := серверБазы(t, func(запрос string) string {
			switch {
			case strings.Contains(запрос, "FROM cfg_module WHERE"):
				return ответJSON([]map[string]any{{"path": "Documents/Один/Ext/ObjectModule.bsl"}})
			case strings.Contains(запрос, "FROM cfg_declaration"):
				return ответJSON([]map[string]any{{
					"object": "Документ.Один", "path": "Documents/Один/Ext/ObjectModule.bsl",
					"line": 1, "end_line": 3, "lines": 3, "kind": "Процедура",
				}})
			case strings.Contains(запрос, "FROM cfg_method WHERE id ="):
				return ответJSON([]map[string]any{{"body": короткое}})
			default:
				return "[]"
			}
		})
		рез, err := г.cfgMethodSource(context.Background(), map[string]any{
			"name": "Документ.Один.Короткий",
		})
		if err != nil {
			t.Fatal(err)
		}
		текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
		if !strings.Contains(текст, "Документ.Один") || !strings.Contains(текст, "truncated=false, view=body") {
			t.Errorf("квалифицированное имя не выбрало объявление:\n%s", текст)
		}
	})
}

func TestПаспортаБюджетИУсечение(t *testing.T) {
	// Объект с большим составом: markdown-паспорт обязан уложиться в 6000
	// символов и явно сказать, что показано не всё.
	состав := make([]членСтрока, 0, 300)
	for i := 0; i < 250; i++ {
		состав = append(состав, членСтрока{
			Kind: "Реквизит", Name: fmt.Sprintf("Реквизит%03d", i),
			Type: "Строка(100)", Syn: "Описание реквизита",
		})
	}
	for i := 0; i < 50; i++ {
		состав = append(состав, членСтрока{
			Kind: "РеквизитТЧ", Name: fmt.Sprintf("Товары.Поле%02d", i),
			Type: "Число(15, 2)",
		})
	}
	объект := map[string]any{
		"key": "Документ.ЗаказПокупателя", "type": "Документ", "name": "ЗаказПокупателя",
		"syn": "Заказ покупателя", "kind": "", "path": "", "props": "{}",
		"in_count": 0, "out_count": 0, "modules": 2, "defined": 10, "calls": 50,
	}
	г, _ := серверБазы(t, func(запрос string) string {
		switch {
		case strings.Contains(запрос, "FROM cfg_object WHERE key ="):
			return ответJSON([]any{объект})
		case strings.Contains(запрос, "FROM cfg_member WHERE object ="):
			return ответJSON(состав)
		case strings.Contains(запрос, "FROM cfg_ref WHERE (in =") || strings.Contains(запрос, "FROM cfg_ref WHERE in =") ||
			strings.Contains(запрос, "FROM cfg_ref WHERE out ="):
			return "[]"
		case strings.Contains(запрос, "FROM cfg_use"):
			return "[]"
		default:
			return "[]"
		}
	})

	рез, err := г.cfgObjectSummary(context.Background(), map[string]any{
		"key": "Документ.ЗаказПокупателя", "sections": "members", "limit": 40,
	})
	if err != nil {
		t.Fatal(err)
	}
	текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
	if len([]rune(текст)) > 6000 {
		t.Errorf("cfg_object_summary по умолчанию %d символов > 6000", len([]rune(текст)))
	}
	for _, ждём := range []string{"total=300", "truncated=true", "cfg_object_members key=Документ.ЗаказПокупателя"} {
		if !strings.Contains(текст, ждём) {
			t.Errorf("в усечённом паспорте нет %q:\n%s", ждём, текст)
		}
	}

	// JSON отдаёт все секции выбранного раздела без бюджета.
	резJSON, err := г.cfgObjectSummary(context.Background(), map[string]any{
		"key": "Документ.ЗаказПокупателя", "sections": "members", "format": "json",
	})
	if err != nil {
		t.Fatal(err)
	}
	var п паспортСекции
	if err := json.Unmarshal([]byte(текстИзРезультата(t, резJSON.Content[0].Text, резJSON.IsError)), &п); err != nil {
		t.Fatal(err)
	}
	if len(п.Members) != 300 || п.Мета["members"].Total != 300 || п.Мета["members"].Truncated {
		t.Errorf("JSON паспорта должен быть полным: members=%d meta=%+v", len(п.Members), п.Мета["members"])
	}

	// cfg_object_members с limit=1 по виду показывает total/shown/truncated и подсказку.
	гЧлены, _ := серверБазы(t, func(запрос string) string {
		switch {
		case strings.Contains(запрос, "FROM cfg_object WHERE key ="):
			return ответJSON([]any{объект})
		case strings.Contains(запрос, "FROM cfg_member WHERE object ="):
			return ответJSON([]членСтрока{
				{Kind: "Реквизит", Name: "Один"},
				{Kind: "Реквизит", Name: "Два"},
				{Kind: "Реквизит", Name: "Три"},
				{Kind: "Измерение", Name: "Измерение1"},
				{Kind: "Измерение", Name: "Измерение2"},
			})
		case strings.Contains(запрос, "FROM cfg_ref WHERE out ="):
			return "[]"
		default:
			return "[]"
		}
	})
	резЧлены, err := гЧлены.cfgObjectMembers(context.Background(), map[string]any{
		"key": "Документ.ЗаказПокупателя", "limit": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	текстЧлены := текстИзРезультата(t, резЧлены.Content[0].Text, резЧлены.IsError)
	for _, ждём := range []string{
		"total=5, shown=2, truncated=true",
		"cfg_object_members key=Документ.ЗаказПокупателя full=true",
		"… ещё 2",
	} {
		if !strings.Contains(текстЧлены, ждём) {
			t.Errorf("в усечённом составе нет %q:\n%s", ждём, текстЧлены)
		}
	}
}

func TestCfgDocFlow_ДвиженияПоУмолчаниюИБюджет(t *testing.T) {
	объект := map[string]any{
		"key": "Документ.РеализацияТоваровУслуг", "type": "Документ", "name": "РеализацияТоваровУслуг",
		"syn": "Реализация товаров и услуг", "kind": "", "path": "", "props": "{}",
		"in_count": 0, "out_count": 0, "modules": 3, "defined": 20, "calls": 100,
	}
	собрать := func(n int) (*Граф, func() []string) {
		движения := make([]map[string]any, 0, n)
		регистраторы := make([]map[string]any, 0, n)
		for i := 0; i < n; i++ {
			имя := fmt.Sprintf("РегистрНакопления.Регистр%03d", i)
			движения = append(движения, map[string]any{"register": имя})
			регистраторы = append(регистраторы, map[string]any{"document": "Документ.Регистр" + fmt.Sprintf("%03d", i)})
		}
		return серверБазы(t, func(запрос string) string {
			switch {
			case strings.Contains(запрос, "FROM cfg_object WHERE key ="):
				return ответJSON([]any{объект})
			case strings.Contains(запрос, "FROM cfg_ref WHERE in =") && strings.Contains(запрос, "via = 'Движение'"):
				return ответJSON(движения)
			case strings.Contains(запрос, "FROM cfg_ref WHERE out =") && strings.Contains(запрос, "via = 'Движение'"):
				return ответJSON(регистраторы)
			case strings.Contains(запрос, "FROM cfg_member WHERE object ="):
				return ответJSON([]членСтрока{})
			case strings.Contains(запрос, "FROM cfg_method") || strings.Contains(запрос, "FROM cfg_declaration"):
				return "[]"
			default:
				return "[]"
			}
		})
	}

	t.Run("мало движений — секции видны по умолчанию", func(t *testing.T) {
		г, журнал := собрать(3)
		рез, err := г.cfgDocFlow(context.Background(), map[string]any{"key": "Документ.РеализацияТоваровУслуг"})
		if err != nil {
			t.Fatal(err)
		}
		текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
		if len([]rune(текст)) > 6000 {
			t.Errorf("cfg_doc_flow по умолчанию %d символов > 6000", len([]rune(текст)))
		}
		for _, ждём := range []string{"Движения по регистрам (3)", "Документы, двигающие регистр (3)", "РегистрНакопления.Регистр000", "Документ.Регистр000"} {
			if !strings.Contains(текст, ждём) {
				t.Errorf("cfg_doc_flow по умолчанию не показал %q:\n%s", ждём, текст)
			}
		}
		нашёлЗапросДвижений := false
		for _, з := range журнал() {
			if strings.Contains(з, "via = 'Движение'") {
				нашёлЗапросДвижений = true
			}
		}
		if !нашёлЗапросДвижений {
			t.Errorf("движения не запрошены из cfg_ref: %v", журнал())
		}
	})

	t.Run("много движений — бюджет и явное усечение", func(t *testing.T) {
		г, _ := собрать(200)
		рез, err := г.cfgDocFlow(context.Background(), map[string]any{"key": "Документ.РеализацияТоваровУслуг"})
		if err != nil {
			t.Fatal(err)
		}
		текст := текстИзРезультата(t, рез.Content[0].Text, рез.IsError)
		if len([]rune(текст)) > 6000 {
			t.Errorf("cfg_doc_flow с 200 движениями %d символов > 6000", len([]rune(текст)))
		}
		for _, ждём := range []string{
			"total=200, shown=0, truncated=true",
			"не показан, чтобы уложиться в бюджет",
			"cfg_object_summary key=Документ.РеализацияТоваровУслуг mode=full sections=movements",
		} {
			if !strings.Contains(текст, ждём) {
				t.Errorf("усечение бюджета не показано явно (нет %q):\n%s", ждём, текст)
			}
		}
	})
}

// TestПамяткиСодержатВсеИнструментыMCP: каждый зарегистрированный инструмент
// (21 из tools.go и cfg_list_configs из runner) есть в обеих памятках, а
// MCP-инструкция не содержит локальных путей, endpoint и веб-панели.
func TestПамяткиСодержатВсеИнструментыMCP(t *testing.T) {
	var инструменты []string
	for _, и := range Новый(nil, "").Инструменты() {
		инструменты = append(инструменты, и.Name)
	}
	инструменты = append(инструменты, "cfg_list_configs")
	if len(инструменты) != 22 {
		t.Fatalf("ожидали 22 инструмента, получили %d: %v", len(инструменты), инструменты)
	}

	корень := filepath.Join("..", "..")
	файлы := []string{
		filepath.Join(корень, "bin", "ИНСТРУКЦИЯ_MCP_ДЛЯ_АГЕНТОВ.md"),
		filepath.Join(корень, "1c-advisor.md"),
	}
	for _, файл := range файлы {
		байты, err := os.ReadFile(файл)
		if err != nil {
			t.Fatalf("не прочитан %s: %v", файл, err)
		}
		текст := string(байты)
		for _, имя := range инструменты {
			if !strings.Contains(текст, имя) {
				t.Errorf("%s не упоминает инструмент %s", файл, имя)
			}
		}
	}

	байты, err := os.ReadFile(файлы[0])
	if err != nil {
		t.Fatal(err)
	}
	mcpПамятка := string(байты)
	for _, запрещено := range []string{
		"graph1c-runner", ".exe", "/mcp", "127.0.0.1", "localhost", "веб-панел", "веб-интерфейс",
		`C:\`, "surrealdb", "SurrealDB", "http://", "https://",
	} {
		низ := strings.ToLower(mcpПамятка)
		if strings.Contains(низ, strings.ToLower(запрещено)) {
			t.Errorf("MCP-инструкция содержит запрещённое упоминание %q", запрещено)
		}
	}
}

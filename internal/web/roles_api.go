package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"graph1c/internal/store"
)

// СводкаРоли — агрегаты прав одной роли для списка ролей на карте.
type СводкаРоли struct {
	Name    string `json:"name"`
	Key     string `json:"key,omitempty"`
	Syn     string `json:"syn,omitempty"`
	Total   int    `json:"total"`
	Allowed int    `json:"allowed"`
	Denied  int    `json:"denied"`
	RLS     int    `json:"rls"`
}

// ИтогиПравРолей — общие счётчики раздела ролей.
type ИтогиПравРолей struct {
	Roles   int `json:"roles"`
	Records int `json:"records"`
	Allowed int `json:"allowed"`
	Denied  int `json:"denied"`
	RLS     int `json:"rls"`
	Objects int `json:"objects"`
}

// ПраваЗаписи — одна запись cfg_right: права роли на объект.
type ПраваЗаписи struct {
	Role      string   `json:"role"`
	Object    string   `json:"object"`
	ObjectKey string   `json:"object_key"`
	SetForNew bool     `json:"set_for_new"`
	Rights    []string `json:"rights"`
	Denied    []string `json:"denied"`
	RLS       []string `json:"rls"`
}

// ЧастотаПрава — как часто право встречается у роли.
type ЧастотаПрава struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// ПравилоРоли — уникальное RLS-условие роли с частотой и примерами объектов.
type ПравилоРоли struct {
	Rule    string   `json:"rule"`
	Count   int      `json:"count"`
	Objects []string `json:"objects"`
}

// СтатистикаРоли — счётчики записей роли по видам.
type СтатистикаРоли struct {
	Total   int `json:"total"`
	Allowed int `json:"allowed"`
	Denied  int `json:"denied"`
	RLS     int `json:"rls"`
}

// МетаРоли — реквизиты роли из cfg_object.
type МетаРоли struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Syn  string `json:"syn"`
}

// МетаОбъекта — реквизиты объекта метаданных из cfg_object.
type МетаОбъекта struct {
	Key  string `json:"key"`
	Type string `json:"type"`
	Name string `json:"name"`
	Syn  string `json:"syn"`
}

// ручкиРолей регистрирует API карты ролей.
func (п *Панель) ручкиРолей(м *http.ServeMux) {
	м.HandleFunc("/api/roles", func(w http.ResponseWriter, r *http.Request) {
		ответ, err := п.сводкаРолей()
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, ответ)
	})

	м.HandleFunc("/api/roles/role", func(w http.ResponseWriter, r *http.Request) {
		ответ, err := п.сведенияРоли(r.URL.Query().Get("name"))
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, ответ)
	})

	м.HandleFunc("/api/roles/map", func(w http.ResponseWriter, r *http.Request) {
		ответ, err := п.картаРолей(r)
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, ответ)
	})

	м.HandleFunc("/api/roles/object", func(w http.ResponseWriter, r *http.Request) {
		ответ, err := п.праваОбъектаРолей(r.URL.Query().Get("key"))
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, ответ)
	})
}

// разобратьРезультат пакета достаёт JSON-результат одного оператора.
func разобратьРезультат(ответы []store.Ответ, индекс int, куда any) error {
	if индекс < 0 || индекс >= len(ответы) {
		return nil
	}
	сырое := strings.TrimSpace(string(ответы[индекс].Result))
	if сырое == "" || сырое == "null" || сырое == "[]" {
		return nil
	}
	if err := json.Unmarshal([]byte(сырое), куда); err != nil {
		return fmt.Errorf("разбор ответа %d: %w", индекс, err)
	}
	return nil
}

// сводкаРолей читает список ролей с агрегатами, справочники прав и типов.
//
// Все запросы идут одной пачкой: страница открывается сразу целиком, а не
// ждёт пять кругов до базы.
func (п *Панель) сводкаРолей() (map[string]any, error) {
	запрос := strings.Join([]string{
		`SELECT role_name, count() AS total, ` +
			`count(IF array::len(rights) > 0 THEN 1 ELSE NULL END) AS allowed, ` +
			`count(IF array::len(denied) > 0 THEN 1 ELSE NULL END) AS denied, ` +
			`count(IF array::len(rls) > 0 THEN 1 ELSE NULL END) AS rls ` +
			`FROM cfg_right GROUP BY role_name ORDER BY role_name;`,
		`SELECT key, name, syn FROM cfg_object WHERE type = 'Роль' ORDER BY name;`,
		`LET $r = (SELECT VALUE rights FROM cfg_right); RETURN array::sort(array::distinct(array::flatten($r)));`,
		`LET $d = (SELECT VALUE denied FROM cfg_right); RETURN array::sort(array::distinct(array::flatten($d)));`,
		`SELECT count() AS n FROM (SELECT VALUE object_key FROM cfg_right GROUP BY object_key) GROUP ALL;`,
		`SELECT VALUE object_key FROM cfg_right GROUP BY object_key ORDER BY object_key;`,
	}, "\n")

	ответы, err := п.к.Выполнить(запрос)
	if err != nil {
		return nil, fmt.Errorf("чтение ролей: %w", err)
	}

	var агрегаты []struct {
		RoleName string `json:"role_name"`
		Total    int    `json:"total"`
		Allowed  int    `json:"allowed"`
		Denied   int    `json:"denied"`
		RLS      int    `json:"rls"`
	}
	if err := разобратьРезультат(ответы, 0, &агрегаты); err != nil {
		return nil, err
	}

	var мета []МетаРоли
	if err := разобратьРезультат(ответы, 1, &мета); err != nil {
		return nil, err
	}

	var праваРазрешённые []string
	if err := разобратьРезультат(ответы, 3, &праваРазрешённые); err != nil {
		return nil, err
	}
	var праваЗапрещённые []string
	if err := разобратьРезультат(ответы, 5, &праваЗапрещённые); err != nil {
		return nil, err
	}

	var счётчикОбъектов []struct {
		N int `json:"n"`
	}
	if err := разобратьРезультат(ответы, 6, &счётчикОбъектов); err != nil {
		return nil, err
	}

	var ключиОбъектов []string
	if err := разобратьРезультат(ответы, 7, &ключиОбъектов); err != nil {
		return nil, err
	}

	поИмени := map[string]*СводкаРоли{}
	порядок := make([]string, 0, len(агрегаты)+len(мета))
	добавить := func(имя string) *СводкаРоли {
		if с, есть := поИмени[имя]; есть {
			return с
		}
		с := &СводкаРоли{Name: имя}
		поИмени[имя] = с
		порядок = append(порядок, имя)
		return с
	}
	for _, м := range мета {
		с := добавить(м.Name)
		с.Key = м.Key
		с.Syn = м.Syn
	}
	for _, а := range агрегаты {
		с := добавить(а.RoleName)
		с.Total = а.Total
		с.Allowed = а.Allowed
		с.Denied = а.Denied
		с.RLS = а.RLS
	}

	роли := make([]СводкаРоли, 0, len(порядок))
	итоги := ИтогиПравРолей{Roles: len(порядок)}
	for _, имя := range порядок {
		с := поИмени[имя]
		роли = append(роли, *с)
		итоги.Records += с.Total
		итоги.Allowed += с.Allowed
		итоги.Denied += с.Denied
		итоги.RLS += с.RLS
	}
	sort.Slice(роли, func(i, j int) bool {
		return strings.ToLower(роли[i].Name) < strings.ToLower(роли[j].Name)
	})
	if len(счётчикОбъектов) > 0 {
		итоги.Objects = счётчикОбъектов[0].N
	}

	праваМножество := map[string]bool{}
	for _, имяПрава := range праваРазрешённые {
		if имяПрава != "" {
			праваМножество[имяПрава] = true
		}
	}
	for _, имяПрава := range праваЗапрещённые {
		if имяПрава != "" {
			праваМножество[имяПрава] = true
		}
	}
	права := make([]string, 0, len(праваМножество))
	for имяПрава := range праваМножество {
		права = append(права, имяПрава)
	}
	sort.Strings(права)

	типыМножество := map[string]bool{}
	for _, ключ := range ключиОбъектов {
		if и := strings.Index(ключ, "."); и > 0 {
			типыМножество[ключ[:и]] = true
		}
	}
	типы := make([]string, 0, len(типыМножество))
	for т := range типыМножество {
		типы = append(типы, т)
	}
	sort.Strings(типы)

	return map[string]any{
		"roles":  роли,
		"totals": итоги,
		"rights": права,
		"types":  типы,
	}, nil
}

// сведенияРоли отдаёт агрегированные права, запреты и RLS выбранной роли.
func (п *Панель) сведенияРоли(имя string) (map[string]any, error) {
	имя = strings.TrimSpace(имя)
	if имя == "" {
		return nil, fmt.Errorf("нужен параметр name")
	}

	запрос := fmt.Sprintf(`
SELECT role_name AS role, object, object_key, set_for_new, rights, denied, rls FROM cfg_right WHERE role_name = %s ORDER BY object;
SELECT key, name, syn FROM cfg_object WHERE type = 'Роль' AND name = %s LIMIT 1;`,
		store.Кавычка(имя), store.Кавычка(имя))

	ответы, err := п.к.Выполнить(запрос)
	if err != nil {
		return nil, fmt.Errorf("чтение роли %s: %w", имя, err)
	}

	var строки []ПраваЗаписи
	if err := разобратьРезультат(ответы, 0, &строки); err != nil {
		return nil, err
	}
	var мета []МетаРоли
	if err := разобратьРезультат(ответы, 1, &мета); err != nil {
		return nil, err
	}

	статистика := СтатистикаРоли{Total: len(строки)}
	праваЧастота := map[string]int{}
	запретыЧастота := map[string]int{}
	type накоплениеПравила struct {
		count   int
		objects []string
	}
	правила := map[string]*накоплениеПравила{}

	for _, с := range строки {
		if len(с.Rights) > 0 {
			статистика.Allowed++
			for _, имяПрава := range с.Rights {
				праваЧастота[имяПрава]++
			}
		}
		if len(с.Denied) > 0 {
			статистика.Denied++
			for _, имяПрава := range с.Denied {
				запретыЧастота[имяПрава]++
			}
		}
		if len(с.RLS) > 0 {
			статистика.RLS++
			for _, правило := range с.RLS {
				накопление, есть := правила[правило]
				if !есть {
					накопление = &накоплениеПравила{}
					правила[правило] = накопление
				}
				накопление.count++
				if len(накопление.objects) < 4 {
					уже := false
					for _, о := range накопление.objects {
						if о == с.Object {
							уже = true
							break
						}
					}
					if !уже {
						накопление.objects = append(накопление.objects, с.Object)
					}
				}
			}
		}
	}

	частоты := func(источник map[string]int) []ЧастотаПрава {
		итог := make([]ЧастотаПрава, 0, len(источник))
		for имя, количество := range источник {
			итог = append(итог, ЧастотаПрава{Name: имя, Count: количество})
		}
		sort.Slice(итог, func(i, j int) bool {
			if итог[i].Count != итог[j].Count {
				return итог[i].Count > итог[j].Count
			}
			return итог[i].Name < итог[j].Name
		})
		return итог
	}

	всеПравила := make([]ПравилоРоли, 0, len(правила))
	for текст, накопление := range правила {
		объекты := накопление.objects
		if объекты == nil {
			объекты = []string{}
		}
		всеПравила = append(всеПравила, ПравилоРоли{
			Rule:    текст,
			Count:   накопление.count,
			Objects: объекты,
		})
	}
	sort.Slice(всеПравила, func(i, j int) bool {
		if всеПравила[i].Count != всеПравила[j].Count {
			return всеПравила[i].Count > всеПравила[j].Count
		}
		return всеПравила[i].Rule < всеПравила[j].Rule
	})
	всегоУникальных := len(всеПравила)
	if len(всеПравила) > 200 {
		всеПравила = всеПравила[:200]
	}

	роль := МетаРоли{Name: имя}
	if len(мета) > 0 {
		роль = мета[0]
		if роль.Name == "" {
			роль.Name = имя
		}
	}

	return map[string]any{
		"role":          роль,
		"stats":         статистика,
		"rights":        частоты(праваЧастота),
		"deniedRights":  частоты(запретыЧастота),
		"rlsRules":      всеПравила,
		"rlsRulesTotal": всегоУникальных,
	}, nil
}

// условияОтбораРолей собирает WHERE для cfg_right по фильтрам страницы.
func условияОтбораРолей(role, поиск, право, условие, тип string) string {
	части := make([]string, 0, 6)
	if role != "" {
		части = append(части, "role_name = "+store.Кавычка(role))
	}
	if нижний := strings.ToLower(strings.TrimSpace(поиск)); нижний != "" {
		части = append(части, fmt.Sprintf(
			"(string::lowercase(object) CONTAINS %s OR string::lowercase(object_key) CONTAINS %s)",
			store.Кавычка(нижний), store.Кавычка(нижний)))
	}
	if право != "" {
		части = append(части, fmt.Sprintf(
			"(%s IN rights OR %s IN denied)", store.Кавычка(право), store.Кавычка(право)))
	}
	switch условие {
	case "allowed":
		части = append(части, "array::len(rights) > 0")
	case "denied":
		части = append(части, "array::len(denied) > 0")
	case "rls":
		части = append(части, "array::len(rls) > 0")
	}
	if тип != "" {
		части = append(части, fmt.Sprintf("string::starts_with(object_key, %s)", store.Кавычка(тип+".")))
	}
	if len(части) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(части, " AND ")
}

func нормализоватьЗаписи(строки []ПраваЗаписи) []ПраваЗаписи {
	if строки == nil {
		return []ПраваЗаписи{}
	}
	for i := range строки {
		if строки[i].Rights == nil {
			строки[i].Rights = []string{}
		}
		if строки[i].Denied == nil {
			строки[i].Denied = []string{}
		}
		if строки[i].RLS == nil {
			строки[i].RLS = []string{}
		}
	}
	return строки
}

// картаРолей отдаёт страницу связей ролей с объектами по фильтрам.
func (п *Панель) картаРолей(r *http.Request) (map[string]any, error) {
	q := r.URL.Query()
	role := strings.TrimSpace(q.Get("role"))
	поиск := strings.TrimSpace(q.Get("q"))
	право := strings.TrimSpace(q.Get("right"))
	условие := strings.TrimSpace(q.Get("filter"))
	тип := strings.TrimSpace(q.Get("type"))
	limit := число(q.Get("limit"), 200, 1, 1000)
	offset := число(q.Get("offset"), 0, 0, 1000000)

	where := условияОтбораРолей(role, поиск, право, условие, тип)
	запрос := fmt.Sprintf(`SELECT role_name AS role, object, object_key, set_for_new, rights, denied, rls FROM cfg_right%s ORDER BY role_name, object LIMIT %d START %d;
SELECT count() AS n FROM cfg_right%s GROUP ALL;`, where, limit, offset, where)

	ответы, err := п.к.Выполнить(запрос)
	if err != nil {
		return nil, fmt.Errorf("чтение карты ролей: %w", err)
	}

	var строки []ПраваЗаписи
	if err := разобратьРезультат(ответы, 0, &строки); err != nil {
		return nil, err
	}
	строки = нормализоватьЗаписи(строки)
	var счётчик []struct {
		N int `json:"n"`
	}
	if err := разобратьРезультат(ответы, 1, &счётчик); err != nil {
		return nil, err
	}
	всего := 0
	if len(счётчик) > 0 {
		всего = счётчик[0].N
	}

	return map[string]any{
		"items":  строки,
		"total":  всего,
		"limit":  limit,
		"offset": offset,
		"role":   role,
	}, nil
}

// праваОбъектаРолей показывает, каким ролям и что разрешено/запрещено на объекте.
func (п *Панель) праваОбъектаРолей(ключ string) (map[string]any, error) {
	ключ = strings.TrimSpace(ключ)
	if ключ == "" {
		return nil, fmt.Errorf("нужен параметр key")
	}

	запрос := fmt.Sprintf(`
SELECT role_name AS role, object, object_key, set_for_new, rights, denied, rls FROM cfg_right WHERE object_key = %s ORDER BY role_name, object;
SELECT key, type, name, syn FROM cfg_object WHERE key = %s LIMIT 1;`,
		store.Кавычка(ключ), store.Кавычка(ключ))

	ответы, err := п.к.Выполнить(запрос)
	if err != nil {
		return nil, fmt.Errorf("чтение прав объекта %s: %w", ключ, err)
	}

	var строки []ПраваЗаписи
	if err := разобратьРезультат(ответы, 0, &строки); err != nil {
		return nil, err
	}
	строки = нормализоватьЗаписи(строки)
	var мета []МетаОбъекта
	if err := разобратьРезультат(ответы, 1, &мета); err != nil {
		return nil, err
	}

	объект := МетаОбъекта{Key: ключ}
	if len(мета) > 0 {
		объект = мета[0]
	}
	if объект.Key == "" {
		объект.Key = ключ
	}
	if объект.Name == "" {
		if и := strings.Index(ключ, "."); и > 0 {
			if объект.Type == "" {
				объект.Type = ключ[:и]
			}
			объект.Name = ключ[и+1:]
		} else {
			объект.Name = ключ
		}
	}

	ролиМножество := map[string]bool{}
	for _, с := range строки {
		ролиМножество[с.Role] = true
	}

	return map[string]any{
		"object_key": ключ,
		"meta":       объект,
		"items":      строки,
		"total":      len(строки),
		"role_count": len(ролиМножество),
	}, nil
}

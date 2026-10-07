package web

import (
	"encoding/json"
	"fmt"
	"strings"

	"graph1c/internal/cfgdump"
)

// разобрать — тонкая обёртка над json: клиент уже вернул готовые байты.
func разобрать(данные []byte, куда any) error {
	строка := strings.TrimSpace(string(данные))
	if строка == "[]" || строка == "null" {
		return nil
	}
	return json.Unmarshal([]byte(строка), куда)
}

// строки выполняет запрос и раскладывает результат в куда.
func (п *Панель) строки(запрос string, куда any) error {
	ответы, err := п.к.Выполнить(запрос)
	if err != nil {
		return err
	}
	if len(ответы) == 0 {
		return nil
	}
	return разобрать(ответы[0].Result, куда)
}

// кавычка экранирует значение для SurrealQL.
func кавычка(s string) string {
	return "'" + strings.ReplaceAll(s, "\\", "\\\\") + "'"
}

// запись — type::record('cfg_object', 'Ключ').
func запись(ключ string) string {
	return "type::record('cfg_object', " + кавычка(ключ) + ")"
}

// узелПо — строка cfg_object в виде, нужном запросам.
type узелПо struct {
	Ключ    string `json:"key"`
	Тип     string `json:"type"`
	Имя     string `json:"name"`
	Синоним string `json:"syn"`
	Путь    string `json:"path"`
	Вх      int    `json:"in_count"`
	Исх     int    `json:"out_count"`
}

// колонкиУзла — общий список полей в запросах за объектом.
const колонкиУзла = "key, type, name, syn, path, in_count, out_count"

func (п *Панель) вУзел(с узелПо, уровень int) Узел {
	return Узел{
		Ключ: с.Ключ, Тип: с.Тип, Имя: с.Имя, Синоним: с.Синоним, Путь: с.Путь,
		Входящие: []string{}, Исходящие: []string{},
		Вх: с.Вх, Исх: с.Исх, Уровень: уровень,
	}
}

// число достаёт единственное число из ответа.
//
// Отдельная функция, потому что SurrealDB на GROUP ALL и на запросах с
// условием отдаёт массив объектов [{колонка: значение}], и разбор прямо в
// int падает с «cannot unmarshal array».
func (п *Панель) число(запрос string) (int, error) {
	ответы, err := п.к.Выполнить(запрос)
	if err != nil {
		return 0, err
	}
	if len(ответы) == 0 {
		return 0, nil
	}
	var строки []map[string]any
	if err := разобрать(ответы[0].Result, &строки); err != nil {
		return 0, err
	}
	if len(строки) == 0 || len(строки[0]) == 0 {
		return 0, nil
	}
	for _, v := range строки[0] {
		if f, ok := v.(float64); ok {
			return int(f), nil
		}
	}
	return 0, nil
}

// узелЧитает достаёт один объект по ключу. Ответ приходит массивом из одного
// элемента — SurrealDB не отличает «найти одно» от «найти все».
func (п *Панель) узелЧитает(ключ string) (Узел, error) {
	var строки []узелПо
	err := п.строки(fmt.Sprintf("SELECT %s FROM cfg_object WHERE key = %s",
		колонкиУзла, кавычка(ключ)), &строки)
	if err != nil {
		return Узел{}, err
	}
	if len(строки) == 0 {
		return Узел{}, nil
	}
	return п.вУзел(строки[0], 0), nil
}

// сводка собирает счётчики по видам объектов.
func (п *Панель) сводка() (*Сводка, error) {
	с := &Сводка{Виды: []ВидСводки{}}

	var всего []struct {
		Тип   string `json:"type"`
		Всего int    `json:"total"`
	}
	err := п.строки("SELECT type, count() AS total FROM cfg_object GROUP BY type ORDER BY total DESC", &всего)
	if err != nil {
		return nil, err
	}
	var соСвязями []struct {
		Тип    string `json:"type"`
		Связан int    `json:"linked"`
	}
	err = п.строки("SELECT type, count() AS linked FROM cfg_object "+
		"WHERE in_count > 0 OR out_count > 0 GROUP BY type", &соСвязями)
	if err != nil {
		return nil, err
	}
	карта := make(map[string]int, len(соСвязями))
	for _, т := range соСвязями {
		карта[т.Тип] = т.Связан
	}

	for _, т := range всего {
		с.Виды = append(с.Виды, ВидСводки{
			Тип: т.Тип, Всего: т.Всего, СоСвязями: карта[т.Тип],
		})
		с.Объектов += т.Всего
		if карта[т.Тип] == 0 {
			с.БезСвязей += т.Всего
		}
	}

	n, err := п.число("SELECT count() AS n FROM cfg_ref GROUP ALL")
	if err != nil {
		return nil, err
	}
	с.Рёбер = n
	return с, nil
}

// найти ищет объекты по подстроке имени или синонима.
func (п *Панель) найти(запрос, вид string, сколько int) ([]Узел, error) {
	условие := fmt.Sprintf("(name CONTAINS %s OR syn CONTAINS %s)",
		кавычка(запрос), кавычка(запрос))
	if вид != "" {
		условие += " AND type = " + кавычка(вид)
	}
	var строки []узелПо
	err := п.строки(fmt.Sprintf(
		"SELECT %s FROM cfg_object WHERE %s ORDER BY out_count DESC, name LIMIT %d",
		колонкиУзла, условие, сколько), &строки)
	if err != nil {
		return nil, err
	}
	узлы := make([]Узел, 0, len(строки))
	for _, с := range строки {
		узлы = append(узлы, п.вУзел(с, 0))
	}
	return узлы, nil
}

// обход собирает подграф вокруг корня. Рёбра берутся в обе стороны: связь
// «документ → справочник» интересна и со стороны документа, и со стороны
// справочника, поэтому направление только добавляет шума.
func (п *Панель) обход(корень string, глубина, максимум int) (*ОтветГрафа, error) {
	ответ := &ОтветГрафа{Корень: корень, Узлы: []Узел{}, Рёбра: []Ребро{}}

	первый, err := п.узелЧитает(корень)
	if err != nil {
		return nil, err
	}
	if первый.Ключ == "" {
		return nil, fmt.Errorf("объект %q не найден", корень)
	}

	узлы := map[string]Узел{корень: первый}
	// ребра[откуда][куда] — список «реквизит:член», через который ссылаются.
	ребра := map[string]map[string][]string{}
	обрезан := false

	фронт := []string{корень}
	for уровень := 1; уровень <= глубина && len(фронт) > 0; {
		var следующий []string
		for _, откуда := range фронт {
			if len(узлы) >= максимум {
				обрезан = true
				break
			}
			var связи []struct {
				К     string `json:"k"`
				Через string `json:"via"`
				Имя   string `json:"member"`
			}
			err := п.строки(fmt.Sprintf(
				"SELECT out.key AS k, via, name AS member FROM cfg_ref WHERE in = %s LIMIT 400",
				запись(откуда)), &связи)
			if err != nil {
				return nil, err
			}
			for _, с := range связи {
				if с.К == "" {
					continue
				}
				if ребра[откуда] == nil {
					ребра[откуда] = map[string][]string{}
				}
				ребра[откуда][с.К] = append(ребра[откуда][с.К], с.Через+":"+с.Имя)

				if _, было := узлы[с.К]; было {
					continue
				}
				if len(узлы) >= максимум {
					обрезан = true
					break
				}
				сосед, err := п.узелЧитает(с.К)
				if err != nil {
					return nil, err
				}
				if сосед.Ключ == "" {
					continue
				}
				узлы[с.К] = сосед
				следующий = append(следующий, с.К)
			}
		}
		for к, у := range узлы {
			узлы[к] = сУровнем(у, уровень, к == корень)
		}
		фронт = следующий
	}

	for _, у := range узлы {
		ответ.Узлы = append(ответ.Узлы, у)
	}
	for откуда, куда := range ребра {
		for конец, реквизиты := range куда {
			ответ.Рёбра = append(ответ.Рёбра, Ребро{От: откуда, К: конец, Через: реквизиты})
		}
	}
	сортировать(ответ.Узлы)
	ответ.Всего = len(ответ.Узлы)
	ответ.ВсегоРёбер = len(ответ.Рёбра)
	ответ.Обрезан = обрезан
	return ответ, nil
}

// сУровнем проставляет уровень узлу, не затирая корень.
func сУровнем(у Узел, уровень int, корень bool) Узел {
	if !корень {
		у.Уровень = уровень
	}
	return у
}

// соседи отдаёт входящие и исходящие связи узла с описаниями.
func (п *Панель) соседи(ключ string) (*ОтветСоседей, error) {
	о := &ОтветСоседей{
		Ключ: ключ, Входящие: []string{}, Исходящие: []string{},
		Описания: map[string]Описание{},
	}
	var входящие, исходящие []struct {
		К string `json:"k"`
	}
	if err := п.строки("SELECT in.key AS k FROM cfg_ref WHERE out = "+запись(ключ),
		&входящие); err != nil {
		return nil, err
	}
	if err := п.строки("SELECT out.key AS k FROM cfg_ref WHERE in = "+запись(ключ),
		&исходящие); err != nil {
		return nil, err
	}
	о.Входящие = make([]string, 0, len(входящие))
	for _, с := range входящие {
		о.Входящие = append(о.Входящие, с.К)
	}
	о.Исходящие = make([]string, 0, len(исходящие))
	for _, с := range исходящие {
		о.Исходящие = append(о.Исходящие, с.К)
	}

	нужны := map[string]bool{}
	for _, к := range о.Входящие {
		нужны[к] = true
	}
	for _, к := range о.Исходящие {
		нужны[к] = true
	}
	for к := range нужны {
		if к == "" {
			continue
		}
		var строки []узелПо
		if err := п.строки("SELECT "+колонкиУзла+" FROM cfg_object WHERE key = "+кавычка(к),
			&строки); err != nil {
			return nil, err
		}
		if len(строки) == 0 {
			continue
		}
		с := строки[0]
		о.Описания[к] = Описание{
			Тип: с.Тип, Имя: с.Имя, Синоним: с.Синоним, Вх: с.Вх, Исх: с.Исх,
		}
	}
	return о, nil
}

// Член — реквизит, измерение, ресурс или табличная часть.
type Член struct {
	Name    string `json:"name"`
	Syn     string `json:"syn,omitempty"`
	Type    string `json:"type,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// Подробности — ответ /api/object.
type Подробности struct {
	Узел       *Узел  `json:"node"`
	Реквизиты  []Член `json:"attributes"`
	Измерения  []Член `json:"dimensions"`
	Ресурсы    []Член `json:"resources"`
	ТаблЧасти  []Член `json:"tableParts"`
	ЗначенияЭП []Член `json:"enumValues"`
}

// подробности отдаёт состав объекта.
//
// Состава в базе нет: cfg_object хранит только счётчики. Члены читаются из
// XML-выгрузки тем же разбором, что и при загрузке, поэтому карточка
// показывает ровно то, что есть в конфигурации.
func (п *Панель) подробности(ключ string) (*Подробности, error) {
	узел, err := п.узелЧитает(ключ)
	if err != nil {
		return nil, err
	}
	if узел.Ключ == "" {
		return nil, fmt.Errorf("объект %q не найден", ключ)
	}
	о := &Подробности{
		Узел: &узел, Реквизиты: []Член{}, Измерения: []Член{},
		Ресурсы: []Член{}, ТаблЧасти: []Член{}, ЗначенияЭП: []Член{},
	}
	if п.корень == "" {
		return о, nil
	}

	конфиг, err := cfgdump.Load(п.корень)
	if err != nil {
		return о, nil // без выгрузки отдаём то, что есть, и не падаем
	}
	for _, объект := range конфиг.Objects {
		if объект.Kind+"."+объект.Name != ключ {
			continue
		}
		о.Реквизиты = члены(объект.Attributes)
		о.Измерения = члены(объект.Dimensions)
		о.Ресурсы = члены(объект.Resources)
		о.ТаблЧасти = члены(объект.TableParts)
		if объект.Kind == "Перечисление" {
			о.ЗначенияЭП = члены(объект.EnumValues)
		}
		break
	}
	return о, nil
}

func члены(список []cfgdump.Member) []Член {
	out := make([]Член, 0, len(список))
	for _, ч := range список {
		out = append(out, Член{Name: ч.Name, Syn: ч.Syn, Type: ч.Type, Comment: ч.Comment})
	}
	return out
}

// Модули — ответ /api/bsl: методы объекта и где они используются.
type Модули struct {
	Ключ         string      `json:"key"`
	Найден       bool        `json:"found"`
	Причина      string      `json:"reason,omitempty"`
	ВсегоМодулей int         `json:"modules"`
	ВсегоВызовов int         `json:"calls"`
	Объявлено    []Метод     `json:"declared"`
	Используется []Применён `json:"used"`
}

// Метод — объявление процедуры или функции внутри объекта.
type Метод struct {
	Имя    string `json:"name"`
	Вид    string `json:"kind"`
	Модуль string `json:"module"`
	Путь   string `json:"path"`
	Строка int    `json:"line"`
}

// Применён — вызываемый метод: сколько раз здесь и сколько во всей конфигурации.
type Применён struct {
	Имя        string `json:"name"`
	Здесь      int    `json:"here"`
	Всего      int    `json:"total"`
	Своё       bool   `json:"own"`
	Объявлен   string `json:"declaredIn"`
	Платформенный bool `json:"builtin"`
}

// модули собирает объявления и применения методов объекта.
func (п *Панель) модули(ключ string) (*Модули, error) {
	о := &Модули{Ключ: ключ, Объявлено: []Метод{}, Используется: []Применён{}}
	о.Найден = true

	// Модули объекта — по записи владельца.
	var модули []struct {
		Имя  string `json:"name"`
		Путь string `json:"path"`
		Вид  string `json:"kind"`
	}
	err := п.строки(fmt.Sprintf("SELECT name, path, kind FROM cfg_module WHERE owner = %s ORDER BY path",
		запись(ключ)), &модули)
	if err != nil {
		return nil, err
	}
	о.ВсегоМодулей = len(модули)

	// Объявления методов этого объекта. Модуль в cfg_declaration — запись,
	// а не строка: со строковым путём в IN отбор молча даёт пусто, поэтому
	// каждый путь оборачивается в type::record.
	нужны := make([]string, 0, len(модули))
	for _, м := range модули {
		нужны = append(нужны, "type::record('cfg_module', "+кавычка(м.Путь)+")")
	}
	if len(нужны) == 0 {
		о.Причина = "у объекта нет модулей в выгрузке"
		return о, nil
	}

	var объявления []struct {
		Имя    string `json:"name"`
		Вид    string `json:"kind"`
		Строка int    `json:"line"`
		Модуль string `json:"module"`
	}
	err = п.строки(fmt.Sprintf(
		"SELECT method AS name, kind, line, module FROM cfg_declaration "+
			"WHERE module IN [%s] ORDER BY module, line", strings.Join(нужны, ",")),
		&объявления)
	if err != nil {
		return nil, err
	}
	путьПо := make(map[string]string, len(модули))
	имяПо := make(map[string]string, len(модули))
	for _, м := range модули {
		путьПо[м.Путь] = м.Путь
		имяПо[м.Путь] = м.Имя
	}
	своё := map[string]bool{}
	for _, д := range объявления {
		модуль := снятьОбёртку(д.Модуль)
		о.Объявлено = append(о.Объявлено, Метод{
			Имя: снятьОбёртку(д.Имя), Вид: д.Вид,
			Модуль: имяПо[модуль], Путь: путьПо[модуль], Строка: д.Строка,
		})
		своё[снятьОбёртку(д.Имя)] = true
	}

	// Применения: во скольких модулях объекта вызывается каждый метод.
	var вызовы []struct {
		Имя    string `json:"name"`
		Места  int    `json:"here"`
	}
	err = п.строки(fmt.Sprintf(
		"SELECT out.name AS name, count() AS here FROM cfg_call "+
			"WHERE module IN [%s] GROUP BY name ORDER BY here DESC LIMIT 300",
		strings.Join(нужны, ",")), &вызовы)
	if err != nil {
		return nil, err
	}
	о.ВсегоВызовов = 0
	for _, в := range вызовы {
		о.ВсегоВызовов += в.Места
		всего, err := п.число("SELECT total FROM cfg_call_freq WHERE name = " + кавычка(в.Имя))
		if err != nil {
			return nil, err
		}
		применён := Применён{
			Имя: в.Имя, Здесь: в.Места, Всего: всего,
			Своё: своё[в.Имя], Платформенный: !своё[в.Имя],
		}
		if применён.Всего == 0 {
			применён.Всего = в.Места
		}
		о.Используется = append(о.Используется, применён)
	}
	return о, nil
}

// снятьОбёртку убирает оболочку записи: cfg_method:`Имя` → Имя.
// Без неё в панели и в ответах видно служебный синтаксис вместо имени.
func снятьОбёртку(ид string) string {
	ст := ид
	if i := strings.LastIndex(ст, ":"); i >= 0 {
		ст = ст[i+1:]
	}
	return strings.Trim(ст, "`")
}
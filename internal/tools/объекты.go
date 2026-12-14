package tools

import (
	"context"
	"encoding/json"
	"fmt"
	сортировка "sort"
	"strings"

	"graph1c/internal/mcp"
	"graph1c/internal/textproc"
)

// cfgObjectFind ищет объект по подстроке имени или синонима (без учёта регистра).
// При заданном kind подстрока q может быть пустой — вернутся все объекты вида.
func (г *Граф) cfgObjectFind(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, _ := mcp.Args(args).String("q", "")
	вид, _ := mcp.Args(args).String("kind", "")
	вид = нормализоватьВид(вид)
	if q == "" && вид == "" {
		return mcp.ErrorResult("нужен q (подстрока имени/синонима) или kind (вид объекта)"), nil
	}
	limit, _ := mcp.Args(args).Int("limit", 20, 1, 200)

	if q == "" {
		return г.выполнить(ctx, шаг{"объекты", fmt.Sprintf(
			"SELECT key, type, name, syn, in_count, out_count, modules, defined, calls "+
				"FROM cfg_object WHERE type = %s ORDER BY calls DESC, name LIMIT %d",
			кавычка(вид), limit)}), nil
	}

	var где string
	if вид != "" {
		где = " WHERE type = " + кавычка(вид)
	}
	var все []struct {
		Key      string `json:"key"`
		Type     string `json:"type"`
		Name     string `json:"name"`
		Syn      string `json:"syn"`
		InCount  int    `json:"in_count"`
		OutCount int    `json:"out_count"`
		Modules  int    `json:"modules"`
		Defined  int    `json:"defined"`
		Calls    int    `json:"calls"`
	}
	if err := г.к.ЗначениеКонтекст(ctx,
		"SELECT key, type, name, syn, in_count, out_count, modules, defined, calls FROM cfg_object"+где,
		&все); err != nil {
		return mcp.ErrorResult("поиск объектов: %v", err), nil
	}
	type совпадение struct {
		Score    int    `json:"score"`
		Key      string `json:"key"`
		Type     string `json:"type"`
		Name     string `json:"name"`
		Syn      string `json:"syn,omitempty"`
		InCount  int    `json:"in_count"`
		OutCount int    `json:"out_count"`
		Modules  int    `json:"modules"`
		Defined  int    `json:"defined"`
		Calls    int    `json:"calls"`
	}
	найдено := make([]совпадение, 0, limit)
	for _, о := range все {
		sc := textproc.ОценкаСовпадения(q, о.Key, о.Name, о.Syn)
		if sc <= 0 {
			continue
		}
		найдено = append(найдено, совпадение{
			Score: sc, Key: о.Key, Type: о.Type, Name: о.Name, Syn: о.Syn,
			InCount: о.InCount, OutCount: о.OutCount, Modules: о.Modules,
			Defined: о.Defined, Calls: о.Calls,
		})
	}
	сортировка.Slice(найдено, func(i, j int) bool {
		if найдено[i].Score != найдено[j].Score {
			return найдено[i].Score > найдено[j].Score
		}
		if найдено[i].Calls != найдено[j].Calls {
			return найдено[i].Calls > найдено[j].Calls
		}
		return найдено[i].Name < найдено[j].Name
	})
	if len(найдено) > limit {
		найдено = найдено[:limit]
	}
	b, _ := json.MarshalIndent(найдено, "", "  ")
	return mcp.TextResult(fmt.Sprintf("### объекты (%d)\n%s", len(найдено), b)), nil
}

// cfgObjectCard отдаёт объект и его связи в обе стороны (cfg_ref, cfg_use и запросы).
func (г *Граф) cfgObjectCard(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Документ.ЗаказПокупателя"), nil
	}
	key = нормализоватьКлюч(key)
	limit, _ := mcp.Args(args).Int("limit", 40, 1, 500)
	через, _ := mcp.Args(args).String("via", "")
	куда := запись("cfg_object", key)

	шаги := []шаг{
		{"объект", fmt.Sprintf(
			"SELECT key, type, name, syn, in_count, out_count, defined, calls "+
				"FROM cfg_object WHERE key = %s", кавычка(key))},
	}

	нижVia := strings.ToLower(strings.TrimSpace(через))
	толькоВызовы := нижVia == "вызов" || нижVia == "use"

	if !толькоВызовы {
		отбор := ""
		if через != "" {
			отбор = " AND via = " + кавычка(через)
		}
		шаги = append(шаги,
			шаг{"кто ссылается на объект (cfg_ref)", fmt.Sprintf(
				"SELECT in.key AS owner, via, name AS member FROM cfg_ref "+
					"WHERE out = %s%s ORDER BY owner, via LIMIT %d", куда, отбор, limit)},
			шаг{"на кого ссылается объект (cfg_ref)", fmt.Sprintf(
				"SELECT out.key AS target, via, name AS member FROM cfg_ref "+
					"WHERE in = %s%s ORDER BY target, via LIMIT %d", куда, отбор, limit)},
		)
	}

	if через == "" || толькоВызовы {
		шаги = append(шаги,
			шаг{"кто вызывает код объекта (cfg_use)", fmt.Sprintf(
				"SELECT in.key AS caller, via, places FROM cfg_use "+
					"WHERE out = %s ORDER BY places DESC, caller LIMIT %d", куда, limit)},
			шаг{"кого вызывает объект (cfg_use)", fmt.Sprintf(
				"SELECT out.key AS callee, via, places FROM cfg_use "+
					"WHERE in = %s ORDER BY places DESC, callee LIMIT %d", куда, limit)},
		)
	}

	рез := г.выполнить(ctx, шаги...)
	if через != "" || рез.IsError || len(рез.Content) == 0 {
		return рез, nil
	}
	var доп []string
	var предупреждения []string
	читает, сбой := г.чтоЧитаетОбъектЗапросами(ctx, key, limit)
	if len(читает) > 0 {
		b, _ := json.MarshalIndent(читает, "", "  ")
		доп = append(доп, fmt.Sprintf("### что читает объект запросами (cfg_query_text)\n%s", b))
	}
	предупреждения = append(предупреждения, строкиОшибки(сбой)...)
	читатели, сбой := г.ктоЧитаетОбъектЗапросами(ctx, key, limit)
	if len(читатели) > 0 {
		b, _ := json.MarshalIndent(читатели, "", "  ")
		доп = append(доп, fmt.Sprintf("### кто читает объект запросами (cfg_query_text)\n%s", b))
	}
	предупреждения = append(предупреждения, строкиОшибки(сбой)...)
	if блок := секцияПредупреждений(предупреждения); блок != "" {
		доп = append(доп, блок)
	}
	if len(доп) > 0 {
		рез.Content[0].Text = рез.Content[0].Text + "\n\n" + strings.Join(доп, "\n\n")
	}
	return рез, nil
}

// cfgObjectModules перечисляет модули объекта.
func (г *Граф) cfgObjectModules(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Документ.ЗаказПокупателя"), nil
	}
	key = нормализоватьКлюч(key)
	куда := запись("cfg_object", key)
	return г.выполнить(ctx, шаг{"модули", fmt.Sprintf(
		"SELECT path, kind, name, hash FROM cfg_module WHERE owner = %s "+
			"ORDER BY kind, path", куда)}), nil
}

// ребро — одна связь в графе зависимостей.
type ребро struct {
	От    string `json:"from"`
	Куда  string `json:"to"`
	Через string `json:"via"`
	Имя   string `json:"name,omitempty"`
	Места int    `json:"places,omitempty"`
	Вид   string `json:"kind"` // ref | use
}

// cfgObjectGraph обходит граф от объекта на заданную глубину.
//
// Обход в ширину, уровень за уровнем, а не рекурсивным запросом: в SurrealQL
// 3.3.0: -> / <- / <-> работают на TYPE RELATION (проверено). Оптимизация:
// вместо WHERE in IN [список] (полный скан) используем OR по индексу.
// 2-шаговый обход: 65 с → 0.5 с.
//
// Направления считаются от объекта: out — на кого он ссылается и кого вызывает,
// in — кто ссылается на него и кто его вызывает.
func (г *Граф) cfgObjectGraph(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	key, err := mcp.Args(args).String("key", "")
	if err != nil || key == "" {
		return mcp.ErrorResult("key обязателен: например Документ.ЗаказПокупателя"), nil
	}
	key = нормализоватьКлюч(key)
	глубина, _ := mcp.Args(args).Int("depth", 2, 1, 3)
	направление, _ := mcp.Args(args).String("direction", "both")
	вид, _ := mcp.Args(args).String("kind", "")
	максРёбер, _ := mcp.Args(args).Int("max_edges", 200, 1, 1000)

	посещено := map[string]bool{key: true}
	узлы := []string{key}
	var рёбра []ребро
	фронт := []string{key}
	обрезан := false

	добавитьРёбра := func(кандидаты []ребро) {
		for _, р := range кандидаты {
			if len(рёбра) >= максРёбер {
				обрезан = true
				return
			}
			рёбра = append(рёбра, р)
		}
	}

	for шаг := 0; шаг < глубина && len(фронт) > 0 && !обрезан; шаг++ {
		// Формируем условие OR по записям фронта: SurrealDB плохо оптимизирует
		// IN [список], а OR по индексу in/out работает быстро (проверено:
		// 2-шаговый обход 65 с → 0.5 с).
		условияIn := make([]string, 0, len(фронт))
		условияOut := make([]string, 0, len(фронт))
		for _, к := range фронт {
			rec := запись("cfg_object", к)
			условияIn = append(условияIn, "in = "+rec)
			условияOut = append(условияOut, "out = "+rec)
		}
		условиеIn := strings.Join(условияIn, " OR ")
		условиеOut := strings.Join(условияOut, " OR ")

		до := len(рёбра)

		// Все выборки уровня независимы, поэтому идут одним пакетом: одно
		// обращение к базе вместо четырёх. Порядок операторов сохраняется —
		// от него зависит порядок рёбер в ответе.
		type выборка struct {
			таблица     string
			направление string
			вид         string
			запрос      string
		}
		var выборки []выборка
		if вид != "use" && (направление == "both" || направление == "out") {
			выборки = append(выборки, выборка{
				таблица: "cfg_ref", направление: "out", вид: "ref",
				запрос: fmt.Sprintf(
					"SELECT in.key AS from, out.key AS to, via, name FROM cfg_ref WHERE %s LIMIT %d",
					условиеIn, максРёбер),
			})
		}
		if вид != "use" && (направление == "both" || направление == "in") {
			выборки = append(выборки, выборка{
				таблица: "cfg_ref", направление: "in", вид: "ref",
				запрос: fmt.Sprintf(
					"SELECT in.key AS from, out.key AS to, via, name FROM cfg_ref WHERE %s LIMIT %d",
					условиеOut, максРёбер),
			})
		}
		if вид != "ref" && (направление == "both" || направление == "out") {
			выборки = append(выборки, выборка{
				таблица: "cfg_use", направление: "out", вид: "use",
				запрос: fmt.Sprintf(
					"SELECT in.key AS from, out.key AS to, via, places FROM cfg_use WHERE %s LIMIT %d",
					условиеIn, максРёбер),
			})
		}
		if вид != "ref" && (направление == "both" || направление == "in") {
			выборки = append(выборки, выборка{
				таблица: "cfg_use", направление: "in", вид: "use",
				запрос: fmt.Sprintf(
					"SELECT in.key AS from, out.key AS to, via, places FROM cfg_use WHERE %s LIMIT %d",
					условиеOut, максРёбер),
			})
		}
		if len(выборки) == 0 {
			break
		}
		запросы := make([]string, 0, len(выборки))
		for _, в := range выборки {
			запросы = append(запросы, в.запрос)
		}
		ответы, ошибкаОбхода := г.к.ВыполнитьКонтекст(ctx, strings.Join(запросы, ";\n"))
		if ошибкаОбхода != nil {
			return mcp.ErrorResult("обход графа: %v", ошибкаОбхода), nil
		}
		if len(ответы) < len(выборки) {
			return mcp.ErrorResult("обход графа: база вернула %d ответов вместо %d",
				len(ответы), len(выборки)), nil
		}
		for i, в := range выборки {
			if обрезан {
				break
			}
			var строки []struct {
				От    string `json:"from"`
				Куда  string `json:"to"`
				Через string `json:"via"`
				Имя   string `json:"name"`
				Места int    `json:"places"`
			}
			if err := json.Unmarshal(ответы[i].Result, &строки); err != nil {
				return mcp.ErrorResult("обход %s (%s): %v", в.таблица, в.направление, err), nil
			}
			буф := make([]ребро, 0, len(строки))
			for _, с := range строки {
				буф = append(буф, ребро{
					От: с.От, Куда: с.Куда, Через: с.Через,
					Имя: с.Имя, Места: с.Места, Вид: в.вид,
				})
			}
			добавитьРёбра(буф)
		}

		// Собираем новые узлы для следующего уровня из добавленных рёбер.
		следующий := make([]string, 0, len(рёбра)-до)
		for _, р := range рёбра[до:] {
			for _, конец := range []string{р.От, р.Куда} {
				if конец != "" && !посещено[конец] {
					посещено[конец] = true
					узлы = append(узлы, конец)
					следующий = append(следующий, конец)
				}
			}
		}
		фронт = следующий
	}

	// Ответ собирается здесь, а не через выполнить: рёбра уже в памяти, а
	// выполнить отправляет все шаги одним пакетом SurrealQL и не умеет
	// подставлять готовые данные.
	узлыJSON, err := json.MarshalIndent(узлы, "", "  ")
	if err != nil {
		return mcp.ErrorResult("сериализация узлов: %v", err), nil
	}
	рёбраJSON, err := json.MarshalIndent(рёбра, "", "  ")
	if err != nil {
		return mcp.ErrorResult("сериализация рёбер: %v", err), nil
	}
	пометка := ""
	if обрезан {
		пометка = fmt.Sprintf(", обрезано по max_edges=%d", максРёбер)
	}
	итог := fmt.Sprintf("### узлы (%d)\n%s\n\n### рёбра (%d%s)\n%s",
		len(узлы), узлыJSON, len(рёбра), пометка, рёбраJSON)
	return mcp.TextResult(итог), nil
}

// cfgObjectMembers отвечает на два вопроса о метаданных: что внутри объекта и
// у кого ещё есть такой же реквизит.
//
// Состав лежит в cfg_member и был в базе с самого начала, но инструмента, который
// его отдаёт, не было: одиннадцать прежних закрывают связи, объявления и вызовы,
// а вопрос «какие у Заказа реквизиты» оставался без ответа — и агент выдумывал
// его по памяти или лез в XML-выгрузку.
func (г *Граф) cfgObjectMembers(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	ключ, _ := mcp.Args(args).String("key", "")
	ключ = нормализоватьКлюч(ключ)
	член, _ := mcp.Args(args).String("member", "")
	лимит, _ := mcp.Args(args).Int("limit", 50, 1, 500)

	switch {
	case ключ != "" && член != "":
		return mcp.ErrorResult(
			"key и member вместе не задаются: либо состав объекта, либо поиск по имени"), nil

	case ключ != "":
		запись := запись("cfg_object", ключ)
		рез := г.выполнить(ctx,
			шаг{"объект", "SELECT name, syn, type, modules, defined, calls " +
				"FROM cfg_object WHERE id = " + запись},
			шаг{"состав — реквизиты, измерения, ресурсы, табличные части, формы, " +
				"значения перечислений", fmt.Sprintf(
				"SELECT kind, name, syn, type, comment FROM cfg_member "+
					"WHERE object = %s ORDER BY kind, name", запись)},
			шаг{"кто ссылается на объект", fmt.Sprintf(
				"SELECT in.key AS owner, name AS member, via FROM cfg_ref WHERE out = %s ORDER BY owner, via LIMIT %d",
				запись, лимит)},
		)
		if !рез.IsError && len(рез.Content) > 0 {
			доп, сбой := г.форматироватьСтандартИВирт(ctx, ключ)
			if len(доп) > 0 {
				рез.Content[0].Text += "\n\n" + strings.Join(доп, "\n\n")
			}
			if блок := секцияПредупреждений(строкиОшибки(сбой)); блок != "" {
				рез.Content[0].Text += "\n\n" + блок
			}
		}
		return рез, nil

	case член != "":
		// Поиск по имени идёт по индексу cfg_member_name, поэтому дешёвый.
		// Совпадение точное, а не по подстроке: иначе «Сумма» находит
		// «СуммаНДС» и молча путает разные реквизиты.
		return г.выполнить(ctx,
			шаг{"у каких объектов есть такой член", fmt.Sprintf(
				"SELECT object.key AS object, kind, name, type FROM cfg_member "+
					"WHERE name = %s ORDER BY object LIMIT %d", кавычка(член), лимит)},
			шаг{"сколько всего объектов с таким именем", fmt.Sprintf(
				"SELECT count() AS n FROM cfg_member WHERE name = %s", кавычка(член))},
		), nil
	}
	return mcp.ErrorResult(
		"нужен key (состав объекта) или member (поиск по имени реквизита)"), nil
}

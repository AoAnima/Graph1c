package tools

import (
	"context"
	"fmt"
	"strings"

	"graph1c/internal/mcp"
)

// helpSearch ищет по корпусу справки полнотекстом, с ранжированием.
//
// Номера индексов в операторе @N@ — не украшение: у SurrealDB индекс полнотекста
// адресуется номером в порядке определения на таблице. На help_doc их восемь,
// из них полнотекстовые — 5 (name), 6 (title), 7 (kw), 8 (body). Порядок взят
// из сервисной миграции migrations/service/0001_service.surql,
// и при добавлении индекса посередине номера поедут — тогда и миграцию, и эти
// константы.
//
// Ранжирование суммарное: сортировка по одному индексу хоронила совпадения по
// другому — документ, попавший и в подслова, и в текст, обязан быть первым.
// Подсветку через search::highlight пришлось оставить: она требует литерального
// индекса подсветки, отдельного от индекса поля, и в 3.3.0 с HIGHLIGHTS это
// не работает. Вместо неё сниппет собирается здесь.
func (г *Граф) helpSearch(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	q, err := mcp.Args(args).String("q", "")
	if err != nil || strings.TrimSpace(q) == "" {
		return mcp.ErrorResult("q обязателен: слова для поиска"), nil
	}
	где, _ := mcp.Args(args).String("where", "текст")
	корпус, _ := mcp.Args(args).String("src", "")
	лимит, _ := mcp.Args(args).Int("limit", 20, 1, 100)

	var строки []struct {
		Корпус    string         `json:"src"`
		Путь      string         `json:"path"`
		Имя       string         `json:"name"`
		Заголовок string         `json:"title"`
		Версия    string         `json:"since"`
		Раздел    string         `json:"section"`
		Вид       string         `json:"kind"`
		Размер    int            `json:"size"`
		Балл      float64        `json:"score"`
		Смещения1 смещенияДвижка `json:"off1"`
		Смещения2 смещенияДвижка `json:"off2"`
		Тело      string         `json:"body"`
	}
	if err := г.к.ЗначениеКонтекст(ctx, запросПоиска(q, где, корпус, лимит), &строки); err != nil {
		return mcp.ErrorResult("поиск по справке: %v", err), nil
	}
	if len(строки) == 0 {
		return mcp.TextResult(fmt.Sprintf(
			"по справке ничего не найдено на «%s»%s", q,
			подсказкаКорпуса(корпус))), nil
	}

	var отчёт strings.Builder
	fmt.Fprintf(&отчёт, "### найдено %d\n", len(строки))
	for i, с := range строки {
		fmt.Fprintf(&отчёт, "\n%d. %s#%s — %s\n", i+1, с.Корпус, с.Путь, с.Имя)
		if с.Заголовок != "" {
			fmt.Fprintf(&отчёт, "   заголовок: %s\n", с.Заголовок)
		}
		мета := []string{}
		if с.Версия != "" {
			мета = append(мета, "с "+с.Версия)
		}
		if с.Раздел != "" {
			мета = append(мета, с.Раздел)
		}
		if с.Вид != "" {
			мета = append(мета, с.Вид)
		}
		if len(мета) > 0 {
			fmt.Fprintf(&отчёт, "   %s\n", strings.Join(мета, " · "))
		}
		// Смещения — только по телу (условие 2). По подсловам они указывают
		// в другое поле, и применённые к телу уезжают за его конец.
		fmt.Fprintf(&отчёт, "   %s\n", сниппет(с.Тело, с.Смещения2, 320))
	}
	return mcp.TextResult(отчёт.String()), nil
}

// cfgHelp отдаёт описание метода или события из справки платформы.
func (г *Граф) cfgHelp(ctx context.Context, args map[string]any) (*mcp.ToolResult, error) {
	сырое, err := mcp.Args(args).String("name", "")
	if err != nil || сырое == "" {
		return mcp.ErrorResult("name обязателен: имя метода или события"), nil
	}
	имя := сырое
	if i := strings.LastIndex(имя, "."); i > 0 {
		имя = имя[i+1:]
	}
	return г.выполнить(ctx,
		шаг{"описания", fmt.Sprintf(
			"SELECT base, member, doc.since, doc.body FROM cfg_alias "+
				"WHERE member = %s AND space = 'platform' AND doc != NONE "+
				"ORDER BY base", кавычка(имя))},
	), nil
}

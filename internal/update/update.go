// Package update обновляет индекс по новой выгрузке конфигурации.
//
// Смысл обновления — не трогать то, что не менялось. Модуль переписывается целиком,
// когда изменился его хеш или его нет в базе; иначе пропускается. Для
// изменённого модуля удаляются его объявления и его вызовы, и они пишутся заново.
//
// Почему по модулям, а не по объектам: перезапись одного модуля не должна
// трогать остальные модули того же объекта, а объект может состоять из четырёх
// модулей. Модуль — единица, у которой есть целый текст и хеш.
//
// Всё, что пересчитывается по итогам, считается заново и сверяется с фактами.
package update

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"graph1c/internal/cfgdump"
	"graph1c/internal/ingest"
	"graph1c/internal/store"
)

// ИтогОбновления — что изменилось.
type ИтогОбновления struct {
	Объектов     int
	НовыхОбъектов int
	УдалённыхОбъектов int
	Модулей      int
	ОбновлённыхМодулей int
	ПропущеноМодулей   int
	Объявлений   int
	Вызовов      int
}

// Обновить сверяет базу с новой выгрузкой и приводит её в соответствие.
func Обновить(к *store.Клиент, корень string, журнал func(string, ...any)) (ingest.Итог, error) {
	var итог ingest.Итог

	конфиг, err := cfgdump.Load(корень)
	if err != nil {
		return итог, fmt.Errorf("чтение выгрузки: %w", err)
	}
	if len(конфиг.Objects) == 0 {
		return итог, fmt.Errorf("в выгрузке нет ни одного объекта метаданных")
	}
	журнал("объектов метаданных: %d", len(конфиг.Objects))

	// 1. Хеши модулей, которые уже лежат в базе.
	прежние, err := хешиМодулей(к)
	if err != nil {
		return итог, err
	}
	журнал("модулей в базе: %d", len(прежние))

	// 2. Объекты новой выгрузки.
	объектПоПути := make(map[string]string, len(конфиг.Objects))
	for _, о := range конфиг.Objects {
		объектПоПути[strings.TrimSuffix(о.Path, ".xml")] = о.Kind + "." + о.Name
	}

	модули, потеряно, err := ingest.ПрочитатьМодули(корень, объектПоПути, журнал)
	if err != nil {
		return итог, err
	}
	if len(потеряно) > 0 {
		журнал("НЕ ПРОЧИТАНО модулей: %d", len(потеряно))
	}

	// 3. Какие модули меняем: новые или с другим хешем.
	изменились := make([]ingest.Модуль, 0, 64)
	актуальные := make(map[string]bool, len(модули))
	for _, м := range модули {
		актуальные[м.Путь] = true
		if прежний, есть := прежние[м.Путь]; !есть || прежний != м.Хеш {
			изменились = append(изменились, м)
		}
	}

	// 4. Модули, которых больше нет в выгрузке: их содержимое удаляем.
	исчезли := make([]string, 0)
	for путь := range прежние {
		if !актуальные[путь] {
			исчезли = append(исчезли, путь)
		}
	}
	sort.Strings(исчезли)
	for _, путь := range исчезли {
		if err := удалитьМодуль(к, путь, журнал); err != nil {
			return итог, err
		}
	}
	if len(исчезли) > 0 {
		журнал("удалено модулей: %d", len(исчезли))
	}

	// 5. Объекты, которых больше нет: связи и модули с ними. Именно до загрузки
	// новых: сверка числа объектов внутри загрузки сравнивает «сколько строим» с
	// «сколько в базе», и оставшийся лишний объект роняет её. Обратный порядок
	// означал, что удаление объекта не проходит вовсе.
	удалено, err := удалитьОтсутствующиеОбъекты(к, конфиг, журнал)
	if err != nil {
		return итог, err
	}

	// 6. Читаем объекты и связи: они малы и меняются вместе с метаданными.
	итогОбъектов := ingest.Итог{}
	if err := ingest.ЗагрузитьТолькоМетаданные(к, конфиг, &итогОбъектов, журнал); err != nil {
		return итог, err
	}

	// 7. Перезаписываем изменившиеся модули.
	перезаписано, итогКода, err := перезаписатьКод(к, изменились, журнал)
	if err != nil {
		return итог, err
	}

	// 8. Производные величины: пересчёт и сверка.
	if err := ingest.ПересчитатьПроизводные(к, журнал); err != nil {
		return итог, err
	}

	журнал("обновлено: модулей %d, удалено объектов %d, объявлений %d, мест вызова %d",
		перезаписано, удалено, итогКода.Объявлений, итогКода.Вызовов)

	// Сводим счётчики в общий итог для единого отчёта.
	итог = итогКода
	итог.Объектов = итогОбъектов.Объектов
	итог.Связей = итогОбъектов.Связей
	return итог, nil
}

// хешиМодулей читает из базы путь и хеш каждого модуля.
func хешиМодулей(к *store.Клиент) (map[string]string, error) {
	var строки []struct {
		Путь string `json:"path"`
		Хеш  string `json:"hash"`
	}
	if err := к.Значение("SELECT path, hash FROM cfg_module;", &строки); err != nil {
		return nil, fmt.Errorf("чтение модулей из базы: %w", err)
	}
	хеши := make(map[string]string, len(строки))
	for _, с := range строки {
		хеши[с.Путь] = с.Хеш
	}
	return хеши, nil
}

// удалитьМодуль убирает содержимое модуля: его объявления и его вызовы.
func удалитьМодуль(к *store.Клиент, путь string, журнал func(string, ...any)) error {
	модуль := fmt.Sprintf("type::record('cfg_module', %s)", кавычка(путь))
	for _, запрос := range []string{
		fmt.Sprintf("DELETE cfg_declaration WHERE module = %s;", модуль),
		fmt.Sprintf("DELETE cfg_call WHERE module = %s;", модуль),
		fmt.Sprintf("DELETE cfg_module WHERE id = %s;", модуль),
	} {
		if _, err := к.Выполнить(запрос); err != nil {
			return fmt.Errorf("удаление модуля %s: %w", путь, err)
		}
	}
	return nil
}

// удалитьОтсутствующиеОбъекты убирает объекты, которых нет в новой выгрузке.
func удалитьОтсутствующиеОбъекты(к *store.Клиент, конфиг *cfgdump.Config, журнал func(string, ...any)) (int, error) {
	var вБаузе []struct {
		Ключ string `json:"key"`
	}
	if err := к.Значение("SELECT key FROM cfg_object;", &вБаузе); err != nil {
		return 0, err
	}
	есть := make(map[string]bool, len(конфиг.Objects))
	for _, о := range конфиг.Objects {
		есть[о.Kind+"."+о.Name] = true
	}
	лишние := make([]string, 0)
	for _, о := range вБаузе {
		if !есть[о.Ключ] {
			лишние = append(лишние, о.Ключ)
		}
	}
	sort.Strings(лишние)
	for i := 0; i < len(лишние); i += 100 {
		конец := i + 100
		if конец > len(лишние) {
			конец = len(лишние)
		}
		список := make([]string, 0, конец-i)
		for _, ключ := range лишние[i:конец] {
			список = append(список, кавычка(ключ))
		}
		запрос := fmt.Sprintf("DELETE cfg_object WHERE key IN [%s];", strings.Join(список, ", "))
		if _, err := к.Выполнить(запрос); err != nil {
			return 0, fmt.Errorf("удаление объектов: %w", err)
		}
	}
	if len(лишние) == 0 {
		return 0, nil
	}

	// Всё, что ссылалось на удалённые объекты, удаляется вместе с ними.
	// Оставить эти записи — значит оставить в графе рёбра, оба конца которых
	// ведут в пустоту: они не видны ни в обходе, ни в сверке целостности по
	// ключу, но занимают место и портят счётчики.
	// Форма именно IN: «object = [rec]» сравнивает поле с массивом и не удаляет
	// ничего, хотя сервер отвечает «OK» и ошибки не возникает.
	чистим := []struct{ таблица, условие string }{
		{"cfg_ref", "in IN $keys OR out IN $keys"},
		{"cfg_use", "in IN $keys OR out IN $keys"},
		{"cfg_member", "object IN $keys"},
	}
	for i := 0; i < len(лишние); i += 100 {
		конец := i + 100
		if конец > len(лишние) {
			конец = len(лишние)
		}
		список := make([]string, 0, конец-i)
		for _, ключ := range лишние[i:конец] {
			список = append(список, кавычка(ключ))
		}
		списокЗаписей := make([]string, 0, конец-i)
		for _, ключ := range лишние[i:конец] {
			списокЗаписей = append(списокЗаписей, recordID("cfg_object", ключ))
		}
		for _, т := range чистим {
			куда := список
			if т.таблица == "cfg_member" {
				куда = списокЗаписей
			}
			запрос := fmt.Sprintf("DELETE %s WHERE %s;", т.таблица,
				strings.ReplaceAll(т.условие, "$keys", "["+strings.Join(куда, ", ")+"]"))
			if _, err := к.Выполнить(запрос); err != nil {
				return 0, fmt.Errorf("очистка %s после удаления объектов: %w", т.таблица, err)
			}
		}
		журнал("удалено объектов: %d, с них снято членов и рёбер", конец-i)
	}
	return len(лишние), nil
}

// recordID собирает запись таблицы по ключу — та же форма, что при загрузке.
func recordID(таблица, ключ string) string {
	return fmt.Sprintf("type::record(%s, %s)", кавычка(таблица), кавычка(ключ))
}

// перезаписатьКод удаляет содержимое изменившихся модулей и пишет его заново.
func перезаписатьКод(к *store.Клиент, модули []ingest.Модуль, журнал func(string, ...any)) (int, ingest.Итог, error) {
	var итог ingest.Итог
	if len(модули) == 0 {
		журнал("ни один модуль не изменился — код не перезаписывается")
		return 0, итог, nil
	}
	for _, м := range модули {
		if _, err := к.Выполнить(fmt.Sprintf(
			"DELETE cfg_declaration WHERE module = type::record('cfg_module', %s);",
			кавычка(м.Путь))); err != nil {
			return 0, итог, fmt.Errorf("удаление объявлений %s: %w", м.Путь, err)
		}
		if _, err := к.Выполнить(fmt.Sprintf(
			"DELETE cfg_call WHERE module = type::record('cfg_module', %s);",
			кавычка(м.Путь))); err != nil {
			return 0, итог, fmt.Errorf("удаление вызовов %s: %w", м.Путь, err)
		}
	}
	журнал("перезаписываю модулей: %d", len(модули))
	if err := ingest.ЗагрузитьКодМодулей(к, модули, &итог, журнал); err != nil {
		return 0, итог, err
	}
	return len(модули), итог, nil
}

// число выполняет один запрос и достаёт из ответа единственное значение.
//
// Отдельный разбор вместо store.Значение: тот умеет только голое число, а
// SurrealDB на GROUP ALL отдаёт массив объектов вида [{колонка: значение}].
func число(к *store.Клиент, запрос string) (int, error) {
	ответы, err := к.Выполнить(запрос)
	if err != nil {
		return 0, err
	}
	ответ := ответы[0].Result

	var голое int
	if json.Unmarshal(ответ, &голое) == nil {
		return голое, nil
	}

	var строки []map[string]any
	if err := json.Unmarshal(ответ, &строки); err != nil {
		return 0, fmt.Errorf("ожидалось число, получено: %s", запрос)
	}
	if len(строки) != 1 || len(строки[0]) != 1 {
		return 0, fmt.Errorf("ожидалась одна величина, получено строк: %d, колонок: %d — %s",
			len(строки), len(строки), запрос)
	}
	for _, v := range строки[0] {
		switch x := v.(type) {
		case float64:
			return int(x), nil
		case []any:
			// math::sum иногда приходит списком из одного элемента.
			if len(x) == 1 {
				if f, ok := x[0].(float64); ok {
					return int(f), nil
				}
			}
		case nil:
			return 0, nil
		}
	}
	return 0, fmt.Errorf("в ответе нет числа: %s", запрос)
}

// Сверить проверяет согласованность загруженного графа.
//
// Каждая сверка опирается на два независимых источника правды: рёбра против
// агрегатов, узлы против объявлений. Прежняя версия сравнивала count() с тем же
// count() и была зелёной всегда — в том числе на пустой базе.
func Сверить(к *store.Клиент, журнал func(string, ...any)) error {
	журнал("проверка согласованности:")
	плохо := 0

	// Сверки равенства: две величины, полученные разными путями.
	// В SurrealQL 3.3.0 нет sum(): сумма берётся как math::sum().
	сверки := []struct{ что, факт, ожидается string }{
		{"рёбра cfg_call против суммы частот",
			"SELECT count() FROM cfg_call GROUP ALL",
			"SELECT math::sum(total) FROM cfg_call_freq GROUP ALL"},
		{"объявления против суммы declared",
			"SELECT count() FROM cfg_declaration GROUP ALL",
			"SELECT math::sum(declared) FROM cfg_method GROUP ALL"},
		{"сумма calls узлов против рёбер cfg_call",
			"SELECT math::sum(calls) FROM cfg_method GROUP ALL",
			"SELECT count() FROM cfg_call GROUP ALL"},
		// Счётчики связей на объектах обязаны сойтись с числом рёбер обоих
		// видов: именно они молча оставались нулевыми, пока пересчёт их не трогал.
		// in_count и out_count считают и связи по типам реквизитов, и связи по
		// вызовам — для панели это просто рёбра между объектами, и смешивать их
		// в одной цифре можно, а держать в двух разных полях нельзя: тогда в
		// графе у объекта 23 связи, а в его карточке написано «входящих 0».
		{"сумма out_count против всех рёбер",
			"SELECT math::sum(out_count) FROM cfg_object GROUP ALL",
			"SELECT type::int(v) AS n FROM cfg_meta WHERE k = 'связей_всего'"},
		{"сумма in_count против всех рёбер",
			"SELECT math::sum(in_count) FROM cfg_object GROUP ALL",
			"SELECT type::int(v) AS n FROM cfg_meta WHERE k = 'связей_всего'"},
		// Места вызова, сведённые в связи по коду, обязаны совпасть с тем
		// числом, которое загрузка насчитала при построении рёбер и положила
		// в cfg_meta. Считаются дважды и по-разному: один раз при загрузке,
		// второй — суммой по готовым рёбрам. Если сумма меньше, часть рёбер
		// потерялась при склейке по паре объектов.
		{"сумма places против счётчика загрузки",
			"SELECT math::sum(places) FROM cfg_use GROUP ALL",
			"SELECT type::int(v) AS n FROM cfg_meta WHERE k = 'мест_по_коду'"},
		{"рёбер cfg_use против счётчика загрузки",
			"SELECT count() FROM cfg_use GROUP ALL",
			"SELECT type::int(v) AS n FROM cfg_meta WHERE k = 'связей_по_коду'"},
	}
	for _, с := range сверки {
		факт, err := число(к, с.факт)
		if err != nil {
			return fmt.Errorf("сверка %q: %w", с.что, err)
		}
		ожидается, err := число(к, с.ожидается)
		if err != nil {
			return fmt.Errorf("сверка %q: %w", с.что, err)
		}
		знак := "сходится"
		if факт != ожидается {
			знак = "РАСХОЖДЕНИЕ"
			плохо++
		}
		журнал("  %-40s факт %8d, ожидалось %8d — %s", с.что, факт, ожидается, знак)
	}

	// Проверки целостности: правильный ответ — ноль.
	целостность := []struct{ что, запрос string }{
		{"рёбер cfg_ref всего", "SELECT count() FROM cfg_ref GROUP ALL"},
		{"рёбер cfg_call всего", "SELECT count() FROM cfg_call GROUP ALL"},
		{"cfg_ref без начала", "SELECT count() FROM cfg_ref WHERE in = NONE GROUP ALL"},
		{"cfg_ref без конца", "SELECT count() FROM cfg_ref WHERE out = NONE GROUP ALL"},
		{"cfg_call без начала", "SELECT count() FROM cfg_call WHERE in = NONE GROUP ALL"},
		{"cfg_call без конца", "SELECT count() FROM cfg_call WHERE out = NONE GROUP ALL"},
		{"объявлений без метода", "SELECT count() FROM cfg_declaration WHERE method = NONE GROUP ALL"},
		{"объявлений без модуля", "SELECT count() FROM cfg_declaration WHERE module = NONE GROUP ALL"},
		// Ребро может формально существовать, указывая на запись, которой
		// нет: out.key окажется пустым. Такие рёбра невидимы без этой проверки.
		{"cfg_ref с несуществующим концом",
			"SELECT count() FROM cfg_ref WHERE out.key = '' OR out.key IS NONE GROUP ALL"},
		{"cfg_ref с несуществующим началом",
			"SELECT count() FROM cfg_ref WHERE in.key = '' OR in.key IS NONE GROUP ALL"},
		// Связи по коду строятся по именам методов, где имя указывает ровно на
		// один модуль. Если после перезагрузки их число упало — правило
		// распалось, и молчаливую половину графа никто не заметит.
		{"cfg_use с несуществующим концом",
			"SELECT count() FROM cfg_use WHERE out.key = '' OR out.key IS NONE GROUP ALL"},
		{"cfg_use с несуществующим началом",
			"SELECT count() FROM cfg_use WHERE in.key = '' OR in.key IS NONE GROUP ALL"},
		{"cfg_use с нулём мест вызова",
			"SELECT count() FROM cfg_use WHERE places = 0 GROUP ALL"},
	}
	for _, п := range целостность {
		n, err := число(к, п.запрос)
		if err != nil {
			return fmt.Errorf("целостность %q: %w", п.что, err)
		}
		знак := ""
		if п.что != "рёбер cfg_ref всего" && п.что != "рёбер cfg_call всего" {
			знак = "чисто"
			if n != 0 {
				знак = "НАЙДЕНО"
				плохо++
			}
		}
		журнал("  %-40s %8d %s", п.что, n, знак)
	}

	if плохо > 0 {
		return fmt.Errorf("расхождений: %d", плохо)
	}
	журнал("расхождений нет")
	return nil
}

// кавычка экранирует значение. Раньше здесь стояло удвоение одинарной кавычки
// и ничего больше: в SurrealDB 3.3.0 удвоение не разбирается, а обратный слэш не
// экранировался вовсе. На ключах вида «Вид.Имя» без кавычек и слэшей обе версии
// давали одинаковый результат, поэтому ошибка дожила до переноса справки,
// где значения содержат и то, и другое.
func кавычка(значение string) string {
	return store.Кавычка(значение)
}
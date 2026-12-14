package ingest

import (
	"fmt"
	"sort"

	"graph1c/internal/store"
)

// собратьЧастоты пересчитывает производные частоты из рёбер и сверяет их.
func собратьЧастоты(к *store.Клиент, итог *Итог, журнал func(string, ...any)) error {
	if _, err := к.Выполнить("DELETE cfg_call_freq;"); err != nil {
		return fmt.Errorf("очистка частот: %w", err)
	}
	// INSERT ... SELECT в SurrealDB не поддерживается, поэтому частоты читаются
	// запросом и пишутся пачками.
	var частоты []struct {
		Имя   string `json:"name"`
		Всего int    `json:"vsego"`
	}
	if err := к.Значение(
		"SELECT out.name AS name, count() AS vsego FROM cfg_call GROUP BY out.name;",
		&частоты); err != nil {
		return fmt.Errorf("расчёт частот: %w", err)
	}
	строки := make([]string, 0, len(частоты))
	for _, ч := range частоты {
		строки = append(строки, fmt.Sprintf(
			"(%s, %d, %s)", кавычка(ч.Имя), ч.Всего,
			recordID("cfg_method", ч.Имя)))
	}
	if err := вставитьПачками(к, "cfg_call_freq",
		[]string{"name", "total", "method"}, строки, размерПачки); err != nil {
		return fmt.Errorf("запись частот: %w", err)
	}

	// Сверка: сумма частот обязана совпасть с числом рёбер.
	факт, err := посчитать(к, "SELECT count() AS n FROM cfg_call GROUP ALL;")
	if err != nil {
		return err
	}
	сумма := 0
	for _, ч := range частоты {
		сумма += ч.Всего
	}
	if сумма != факт {
		return fmt.Errorf("частоты не сошлись с фактами: сумма %d, рёбер %d", сумма, факт)
	}
	// Частота дублируется в узел метода. Именно поле calls читает карточка
	// метода, а cfg_call_freq — отдельная таблица ради быстрой выборки по
	// имени. Одно без другого даёт видимую неправду: карточка показывала
	// «0 мест вызова» при фактических 480.
	узлы := make([]string, 0, len(частоты))
	for _, ч := range частоты {
		узлы = append(узлы, fmt.Sprintf("(%s, %s, %d)",
			recordID("cfg_method", ч.Имя), кавычка(ч.Имя), ч.Всего))
	}
	if err := вставитьПачками(к, "cfg_method",
		[]string{"id", "name", "calls"}, узлы, размерПачки); err != nil {
		return fmt.Errorf("частоты в узлы методов: %w", err)
	}

	// Обнуление тех, кто остался без рёбер. Сбор идёт только по вызываемым, и
	// метод, у которого рёбра исчезли — переименовали вызывающий, метод
	// перестали звать — ни разу не попадает в список и навсегда сохраняет
	// счётчик от прежней конфигурации. На сумме calls это давало расхождение
	// с числом рёбер: 462170 против 462162 на выгрузке 09.10.2026.
	//
	// Список вызываемых уже в руках, поэтому обход дешёвый: читаются только
	// узлы с ненулевым счётчиком, а не вся таблица.
	var сОстатком []struct {
		Имя    string `json:"name"`
		Звонки int    `json:"calls"`
	}
	if err := к.Значение(
		"SELECT name, calls FROM cfg_method WHERE calls > 0", &сОстатком); err != nil {
		return fmt.Errorf("поиск узлов с остаточным счётчиком: %w", err)
	}
	естьВызов := make(map[string]bool, len(частоты))
	for _, ч := range частоты {
		естьВызов[ч.Имя] = true
	}
	хвост := make([]string, 0, len(сОстатком))
	for _, м := range сОстатком {
		if !естьВызов[м.Имя] {
			хвост = append(хвост, fmt.Sprintf("(%s, %s, 0)",
				recordID("cfg_method", м.Имя), кавычка(м.Имя)))
		}
	}
	if len(хвост) > 0 {
		if err := вставитьПачками(к, "cfg_method",
			[]string{"id", "name", "calls"}, хвост, размерПачки); err != nil {
			return fmt.Errorf("обнуление счётчиков у методов без вызовов: %w", err)
		}
		журнал("обнулено счётчиков у методов без вызовов: %d", len(хвост))
	}

	журнал("частот: %d, сумма мест вызова: %d — совпала с числом рёбер", len(частоты), сумма)
	return nil
}

// пересчитатьМетоды переписывает у узлов методов объявления и признак
// «метод платформы» по всей базе.
//
// Значения считаются из cfg_declaration, а не из того, что пришло в загрузку:
// при обновлении приходит лишь handful изменившихся модулей, и метод из
// нетронутого модуля получил бы declared=0 и builtin=true. Проверено на живом
// прогоне update — сверка «объявления против суммы declared» расходилась на 81.
func пересчитатьМетоды(к *store.Клиент, журнал func(string, ...any)) error {
	var объявления []struct {
		Имя     string `json:"n"`
		Сколько int    `json:"c"`
	}
	// GROUP BY только по псевдониму: по полю группировка в SurrealQL 3.3.0
	// схлопывает всё в одну группу.
	if err := к.Значение(
		"SELECT method AS n, count() AS c FROM cfg_declaration GROUP BY n",
		&объявления); err != nil {
		return fmt.Errorf("счётчики методов: чтение объявлений: %w", err)
	}
	сколько := make(map[string]int, len(объявления))
	for _, о := range объявления {
		сколько[store.СнятьОбёртку(о.Имя)] = о.Сколько
	}

	var узлы []struct {
		Ключ string `json:"key"`
		Имя  string `json:"name"`
		Вид  string `json:"kind"`
	}
	if err := к.Значение("SELECT key, name, kind FROM cfg_method", &узлы); err != nil {
		return fmt.Errorf("счётчики методов: чтение узлов: %w", err)
	}
	строки := make([]string, 0, len(узлы))
	for _, у := range узлы {
		n := сколько[у.Имя]
		строки = append(строки, fmt.Sprintf("(%s, %s, %s, %v, %d)",
			recordID("cfg_method", у.Имя), кавычка(у.Имя),
			кавычка(у.Вид), n == 0, n))
	}
	if err := вставитьПачками(к, "cfg_method",
		[]string{"id", "name", "kind", "builtin", "declared"}, строки, размерПачки); err != nil {
		return fmt.Errorf("счётчики методов: запись: %w", err)
	}
	журнал("узлы методов пересчитаны: %d", len(строки))
	return nil
}

// пересчитатьСчётчики обновляет сводные числа на объектах и узлах методов.
func пересчитатьСчётчики(к *store.Клиент, итог *Итог, журнал func(string, ...any)) error {
	// declared и builtin у узлов методов пересчитываются по всей базе, а не по
	// загружаемому куску модулей. Иначе точечное обновление затирает их: метод,
	// объявленный в нетронутом модуле, попадает в загрузку с declared=0 и
	// builtin=true. На полной загрузке кусок и есть вся база, поэтому расхождения
	// не было видно — вылезло только при update.
	if err := пересчитатьМетоды(к, журнал); err != nil {
		return err
	}

	// Модуль → объект. У модулей самой конфигурации владельца нет.
	var модули []struct {
		Путь   string `json:"path"`
		Объект string `json:"owner"`
	}
	if err := к.Значение("SELECT path, owner.key AS owner FROM cfg_module;", &модули); err != nil {
		return fmt.Errorf("счётчики: чтение модулей: %w", err)
	}
	владелец := make(map[string]string, len(модули))
	for _, м := range модули {
		владелец[м.Путь] = м.Объект
	}

	модулей := map[string]int{}
	объявлений := map[string]int{}
	вызовов := map[string]int{}
	for _, ключ := range владелец {
		if ключ != "" && ключ != "<nil>" {
			модулей[ключ]++
		}
	}

	for _, шаг := range []struct {
		запрос string
		куда   map[string]int
	}{
		{"SELECT module.path AS p, count() AS n FROM cfg_declaration GROUP BY module.path;", объявлений},
		{"SELECT module.path AS p, count() AS n FROM cfg_call GROUP BY module.path;", вызовов},
	} {
		var строки []struct {
			Путь       string `json:"p"`
			Количество int    `json:"n"`
		}
		if err := к.Значение(шаг.запрос, &строки); err != nil {
			return fmt.Errorf("счётчики: %w", err)
		}
		for _, с := range строки {
			if ключ, есть := владелец[с.Путь]; есть && ключ != "" && ключ != "<nil>" {
				шаг.куда[ключ] += с.Количество
			}
		}
	}

	// Счётчики связей по обоим концам ребра. Без них in_count и out_count
	// остаются нулевыми: сортировать объекты по связности и показывать
	// «кто на кого ссылается» по этим полям было нельзя.
	входящих := map[string]int{}
	исходящих := map[string]int{}
	for _, шаг := range []struct {
		запрос string
		куда   map[string]int
	}{
		// Без префикса cfg_ref. перед in/out: с префиксом GROUP BY отдаёт
		// null вместо ключа, и счётчики молча остаются нулевыми.
		{"SELECT in.key AS k, count() AS n FROM cfg_ref GROUP BY k;", входящих},
		{"SELECT out.key AS k, count() AS n FROM cfg_ref GROUP BY k;", исходящих},
		// Связи по коду считаются в тех же счётчиках: с точки зрения панели
		// это просто рёбра между объектами. Различаются они только подписью на
		// ребре. Иначе получится расхождение, которого не видно: в графе у
		// общего модуля 23 связи, а в его карточке «входящих 0».
		{"SELECT in.key AS k, count() AS n FROM cfg_use GROUP BY k;", входящих},
		{"SELECT out.key AS k, count() AS n FROM cfg_use GROUP BY k;", исходящих},
	} {
		var строки []struct {
			Ключ       string `json:"k"`
			Количество int    `json:"n"`
		}
		if err := к.Значение(шаг.запрос, &строки); err != nil {
			return fmt.Errorf("счётчики связей: %w", err)
		}
		for _, с := range строки {
			if с.Ключ != "" {
				шаг.куда[с.Ключ] += с.Количество
			}
		}
	}

	// Все колонки объекта, а не одни счётчики: таблица SCHEMAFULL, и запись
	// без обязательного поля падает с «Expected string but found NONE» — даже
	// если запись уже существует и обновляется.
	var все []struct {
		Ключ  string `json:"key"`
		Тип   string `json:"type"`
		Имя   string `json:"name"`
		Син   string `json:"syn"`
		Вид   string `json:"kind"`
		Путь  string `json:"path"`
		Props string `json:"props"`
	}
	if err := к.Значение("SELECT key, type, name, syn, kind, path, props FROM cfg_object;", &все); err != nil {
		return fmt.Errorf("счётчики: чтение объектов: %w", err)
	}
	объекты := make([]string, 0, len(модулей))
	for ключ := range модулей {
		объекты = append(объекты, ключ)
	}
	sort.Strings(объекты)
	// Пачками по 200: длинный UPDATE не помещается в одну транзакцию.
	for начало := 0; начало < len(все); начало += 200 {
		конец := начало + 200
		if конец > len(все) {
			конец = len(все)
		}
		кусок := make([]string, 0, конец-начало)
		for _, о := range все[начало:конец] {
			кусок = append(кусок, fmt.Sprintf("(%s, %s, %s, %s, %s, %s, %s, %s, %d, %d, %d, %d, %d)",
				recordID("cfg_object", о.Ключ), кавычка(о.Ключ), кавычка(о.Тип),
				кавычка(о.Имя), кавычка(о.Син), кавычка(о.Вид), кавычка(о.Путь), кавычка(о.Props),
				модулей[о.Ключ], объявлений[о.Ключ], вызовов[о.Ключ],
				исходящих[о.Ключ], входящих[о.Ключ]))
		}
		if err := вставитьПачками(к, "cfg_object",
			[]string{"id", "key", "type", "name", "syn", "kind", "path", "props",
				"modules", "defined", "calls", "out_count", "in_count"}, кусок, размерПачки); err != nil {
			return fmt.Errorf("счётчики: запись: %w", err)
		}
	}
	журнал("счётчики объектов пересчитаны: объектов с модулями %d", len(объекты))
	return nil
}

// проверитьПустотуКода отказывается загружать код поверх уже загруженного:
// у объявлений и рёбер вызовов нет детерминированных идентификаторов, поэтому
// повторная вставка создала бы дубли, а не обновила записи.
func проверитьПустотуКода(к *store.Клиент) error {
	for _, таблица := range []string{"cfg_declaration", "cfg_call"} {
		n, err := счётчикТаблицы(к, таблица)
		if err != nil {
			return fmt.Errorf("проверка %s перед загрузкой: %w", таблица, err)
		}
		if n > 0 {
			return fmt.Errorf(
				"таблица %s уже содержит %d записей: повторная загрузка задвоит объявления и вызовы. "+
					"Запустите полный ingest или rebuild — они сносят таблицы перед загрузкой",
				таблица, n)
		}
	}
	return nil
}

// счётчикТаблицы возвращает число записей. Отсутствующая таблица — это ноль:
// после сноса SELECT по ней возвращает пустой результат, а не ошибку.
func счётчикТаблицы(к *store.Клиент, таблица string) (int, error) {
	var строки []struct {
		N int `json:"n"`
	}
	if err := к.Значение("SELECT count() AS n FROM "+таблица+" GROUP ALL;", &строки); err != nil {
		return 0, err
	}
	if len(строки) == 0 {
		return 0, nil
	}
	return строки[0].N, nil
}

// посчитать возвращает единственное число из ответа.
func посчитать(к *store.Клиент, запрос string) (int, error) {
	var строки []struct {
		N int `json:"n"`
	}
	if err := к.Значение(запрос, &строки); err != nil {
		return 0, err
	}
	if len(строки) != 1 {
		return 0, fmt.Errorf("ожидалась одна строка, получено %d: %s", len(строки), запрос)
	}
	return строки[0].N, nil
}

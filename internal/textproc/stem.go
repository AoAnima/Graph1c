package textproc

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// НормализоватьСлово приводит слово к нижнему регистру, заменяет ё→е и очищает знаки.
func НормализоватьСлово(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "ё", "е")
	return strings.Trim(s, ".,;:!?()[]{}«»\"'`/\\")
}

// StemRU — облегчённый русский стеммер Портера (Snowball Porter2 без внешних зависимостей).
// Сводит разные словоформы русского слова («покупателя», «покупателю», «покупателям» → «покупател»)
// для морфологического поиска по объектам 1С, методам и справке.
func StemRU(word string) string {
	w := НормализоватьСлово(word)
	r := []rune(w)
	if len(r) < 4 {
		return w
	}

	rvIdx := findRV(r)
	if rvIdx >= len(r) {
		return w
	}

	rv := string(r[rvIdx:])
	prefix := string(r[:rvIdx])

	// 1. Perfective gerund / Reflexive / Adjectival / Verb / Noun (стандартный порядок Портера).
	step1 := trimSuffixRU(rv,
		"ившись", "ывшись", "ивши", "ывши", "ив", "ыв",
		"авшись", "явшись", "авши", "явши", "ав", "яв",
	)
	if step1 == rv {
		rv = trimSuffixRU(rv, "ся", "сь")
		// Adjectival = adjective (+ participle)
		adj := trimAdjectival(rv)
		if adj != rv {
			rv = adj
		} else {
			vrb := trimVerb(rv)
			if vrb != rv {
				rv = vrb
			} else {
				rv = trimNoun(rv)
			}
		}
	} else {
		rv = step1
	}

	// 2. Конечная «и»
	rv = strings.TrimSuffix(rv, "и")

	// 3. Derivational (-ость, -ост)
	r2 := findR2(r)
	if r2 <= len(r) {
		full := []rune(prefix + rv)
		if r2 < len(full) {
			tail := string(full[r2:])
			if strings.HasSuffix(tail, "ость") {
				rv = strings.TrimSuffix(rv, "ость")
			} else if strings.HasSuffix(tail, "ост") {
				rv = strings.TrimSuffix(rv, "ост")
			}
		}
	}

	// 4. Superlative (-ейш, -ейше) или -нн -> -н или конечный ь
	if newRV := trimSuffixRU(rv, "ейше", "ейш"); newRV != rv {
		rv = newRV
		if strings.HasSuffix(rv, "нн") {
			rv = strings.TrimSuffix(rv, "н")
		}
	} else if strings.HasSuffix(rv, "нн") {
		rv = strings.TrimSuffix(rv, "н")
	} else {
		rv = strings.TrimSuffix(rv, "ь")
	}

	res := prefix + rv
	if utf8.RuneCountInString(res) < 2 {
		return w
	}
	return res
}

func isVowelRU(c rune) bool {
	switch c {
	case 'а', 'е', 'и', 'о', 'у', 'ы', 'э', 'ю', 'я':
		return true
	}
	return false
}

func findRV(r []rune) int {
	for i, c := range r {
		if isVowelRU(c) {
			return i + 1
		}
	}
	return len(r)
}

func findR2(r []rune) int {
	r1 := len(r)
	for i := 1; i < len(r); i++ {
		if !isVowelRU(r[i]) && isVowelRU(r[i-1]) {
			r1 = i + 1
			break
		}
	}
	for i := r1 + 1; i < len(r); i++ {
		if !isVowelRU(r[i]) && isVowelRU(r[i-1]) {
			return i + 1
		}
	}
	return len(r)
}

func trimSuffixRU(s string, suffixes ...string) string {
	for _, suf := range suffixes {
		if strings.HasSuffix(s, suf) {
			return strings.TrimSuffix(s, suf)
		}
	}
	return s
}

func trimAdjectival(s string) string {
	base := trimSuffixRU(s,
		"ее", "ие", "ые", "ое", "ими", "ыми", "ей", "ий", "ый", "ой",
		"ем", "им", "ым", "ом", "его", "ого", "ему", "ому", "их", "ых",
		"ую", "юю", "ая", "яя", "ою", "ею",
	)
	if base == s {
		return s
	}
	return trimSuffixRU(base, "ивш", "ывш", "ующ", "ем", "нн", "вш", "ющ", "щ")
}

func trimVerb(s string) string {
	return trimSuffixRU(s,
		"ете", "ите", "ешь", "ишь", "нно", "ейте", "уйте",
		"ила", "ыла", "ена", "ило", "ыло", "ено", "ят", "ует", "уют",
		"ит", "ыт", "ены", "ить", "ыть", "ишь", "ую", "ю",
		"ла", "на", "ете", "йте", "ли", "й", "л", "ем", "н", "ло", "но", "ет", "ют", "ны", "ть",
		"ать", "ять", "еть",
	)
}

func trimNoun(s string) string {
	return trimSuffixRU(s,
		"иями", "ями", "ами", "ией", "иям", "ием", "иях",
		"ев", "ов", "ие", "ье", "еи", "ии", "ей", "ой", "ий",
		"ям", "ем", "ам", "ом", "ах", "ях", "ию", "ью", "ия", "ья",
		"а", "е", "и", "о", "у", "ы", "ь", "ю", "я",
	)
}

// Доменные синонимы 1С УТ 10.3: каждая группа объединяет эквивалентные термины.
var группыСинонимов = [][]string{
	{"покупатель", "клиент", "контрагент", "заказчик"},
	{"поставщик", "контрагент", "продавец"},
	{"приход", "поступление", "оприходование"},
	{"расход", "реализация", "продажа", "отгрузка", "списание"},
	{"товар", "номенклатура", "позиция", "артикул"},
	{"заказ", "заявка"},
	{"оплата", "платеж", "расчет", "деньги", "денежный", "касса", "банк"},
	{"остаток", "остатки", "наличие", "доступность"},
	{"резерв", "резервирование", "бронь"},
	{"склад", "хранение", "помещение"},
	{"цена", "цены", "прайс", "ценообразование", "тариф"},
	{"скидка", "наценка", "бонус"},
	{"возврат", "корректировка", "сторно"},
	{"перемещение", "перевод", "трансфер"},
	{"взаиморасчет", "взаиморасчеты", "долг", "задолженность", "баланс"},
	{"организация", "фирма", "юрлицо"},
	{"договор", "контракт", "соглашение"},
	{"документ", "док"},
	{"справочник", "спр"},
	{"регистр", "рег"},
	{"отчет", "анализ", "сводка", "ведомость"},
	{"проводка", "движение", "запись"},
	{"табличная", "таблица", "тч"},
	{"временная", "временный", "вт"},
	{"соединение", "джойн", "связь"},
}

var (
	картаСинонимов = построитьКартуСинонимов()
)

func построитьКартуСинонимов() map[string][]string {
	idx := map[string]map[string]bool{}
	for _, grp := range группыСинонимов {
		stems := make([]string, 0, len(grp))
		seen := map[string]bool{}
		for _, w := range grp {
			nw := НормализоватьСлово(w)
			st := StemRU(nw)
			for _, f := range []string{nw, st} {
				if f != "" && !seen[f] {
					seen[f] = true
					stems = append(stems, f)
				}
			}
		}
		for _, k := range stems {
			if idx[k] == nil {
				idx[k] = map[string]bool{}
			}
			for _, target := range grp {
				nt := НормализоватьСлово(target)
				idx[k][nt] = true
				if st := StemRU(nt); len([]rune(st)) >= 3 {
					idx[k][st] = true
				}
			}
		}
	}
	res := make(map[string][]string, len(idx))
	for k, set := range idx {
		list := make([]string, 0, len(set))
		for v := range set {
			if v != k {
				list = append(list, v)
			}
		}
		sort.Strings(list)
		res[k] = list
	}
	return res
}

// ВариантыСлова возвращает исходное слово, стем и доменные синонимы (для расширения поиска).
func ВариантыСлова(word string) []string {
	nw := НормализоватьСлово(word)
	if len([]rune(nw)) < 2 {
		return nil
	}
	seen := map[string]bool{nw: true}
	out := []string{nw}

	st := StemRU(nw)
	if st != "" && len([]rune(st)) >= 3 && !seen[st] {
		seen[st] = true
		out = append(out, st)
	}
	for _, key := range []string{nw, st} {
		for _, syn := range картаСинонимов[key] {
			if !seen[syn] {
				seen[syn] = true
				out = append(out, syn)
			}
		}
	}
	return out
}

// ТокеныИСинонимы разбирает CamelCase/фразу и возвращает набор стемов и синонимов.
func ТокеныСтроки(s string) ([]string, []string) {
	parts := strings.Fields(SplitCamel(s))
	var stems, syns []string
	seenSt := map[string]bool{}
	seenSy := map[string]bool{}
	for _, p := range parts {
		np := НормализоватьСлово(p)
		if len([]rune(np)) < 2 {
			continue
		}
		if !seenSt[np] {
			seenSt[np] = true
			stems = append(stems, np)
		}
		st := StemRU(np)
		if len([]rune(st)) >= 3 && !seenSt[st] {
			seenSt[st] = true
			stems = append(stems, st)
		}
		for _, k := range []string{np, st} {
			for _, syn := range картаСинонимов[k] {
				if !seenSy[syn] {
					seenSy[syn] = true
					syns = append(syns, syn)
				}
			}
		}
	}
	return stems, syns
}

// ОценкаСовпадения оценивает релевантность объекта конфигурации запросу (0 — не подходит).
func ОценкаСовпадения(query, key, name, syn string) int {
	nq := НормализоватьСлово(query)
	if nq == "" {
		return 1
	}
	nKey := НормализоватьСлово(key)
	nName := НормализоватьСлово(name)
	nSyn := НормализоватьСлово(syn)

	score := 0
	if nName == nq || nKey == nq || nSyn == nq {
		score += 120
	} else {
		if strings.Contains(nName, nq) {
			score += 80
		}
		if strings.Contains(nSyn, nq) {
			score += 70
		}
		if strings.Contains(nKey, nq) {
			score += 40
		}
	}

	targetStems, _ := ТокеныСтроки(name + " " + syn + " " + key)
	targetSet := make(map[string]bool, len(targetStems))
	for _, ts := range targetStems {
		targetSet[ts] = true
	}
	joinedTarget := strings.Join(targetStems, " ")

	qWords := splitNonAlnum(nq)
	if len(qWords) == 0 {
		return score
	}
	matchedWords := 0
	for _, qw := range qWords {
		nqw := НормализоватьСлово(qw)
		if len([]rune(nqw)) < 2 {
			continue
		}
		qst := StemRU(nqw)
		wordHit := false
		if targetSet[nqw] || (len([]rune(qst)) >= 3 && targetSet[qst]) {
			score += 30
			wordHit = true
		} else if len([]rune(qst)) >= 4 && strings.Contains(joinedTarget, qst) {
			score += 22
			wordHit = true
		}
		if !wordHit {
			for _, synWord := range картаСинонимов[qst] {
				if targetSet[synWord] || (len([]rune(synWord)) >= 4 && strings.Contains(joinedTarget, synWord)) {
					score += 15
					wordHit = true
					break
				}
			}
			if !wordHit {
				for _, synWord := range картаСинонимов[nqw] {
					if targetSet[synWord] || (len([]rune(synWord)) >= 4 && strings.Contains(joinedTarget, synWord)) {
						score += 15
						wordHit = true
						break
					}
				}
			}
		}
		if wordHit {
			matchedWords++
		}
	}
	if matchedWords == len(qWords) && len(qWords) > 1 {
		score += 25
	}
	return score
}

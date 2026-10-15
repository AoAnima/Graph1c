// Package textproc готовит текст справки 1С к индексации.
//
// Главная проблема корпуса: все идентификаторы платформы — горбатые
// комбинации. «СрезПоследних», «СтрРазделить», «РегистрСведений».
// Токенизатор FTS5 unicode61 не делит такие слова, поэтому поиск по «срез»
// не находит «СрезПоследних», а поиск по «срезпоследних» не находит «Срез».
// На корпусе из 52 064 документов это делает полнотекстовый поиск почти
// бесполезным для имен.
//
// Решение: при загрузке в отдельную колонку писать не только исходное слово,
// но и его подслова. Исходная колонка остаётся для точного фразового поиска.
package textproc

import (
	"strings"
	"unicode"
)

// SplitCamel раскладывает идентификатор на исходное слово и его подслова.
//
//	РегистрСведений.СрезПоследних
//	→ регистрсведений срезпоследних регистр сведений срез последних
//
// Числа отделяются от букв: Add4692 → add4692 add 4692.
// Результат всегда содержит и исходную форму, поэтому точный поиск по полному
// имени продолжает работать.
func SplitCamel(s string) string {
	var b strings.Builder
	b.Grow(len(s) * 2)
	for _, tok := range splitNonAlnum(s) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		// 1. исходная форма целиком, в нижнем регистре
		b.WriteString(strings.ToLower(tok))
		// 2. подслова по границам регистра и цифр
		for _, sub := range camelParts(tok) {
			if len(sub) == len(tok) {
				continue // нечего добавлять: уже записано
			}
			b.WriteByte(' ')
			b.WriteString(sub)
		}
	}
	return b.String()
}

// camelParts режет токен по границам lower→upper, буква↔цифра и по началу слова
// после прогона заглавных (XMLСтрока → XML + Строка, HTTPЗапрос → HTTP + Запрос).
// Сохранение написания в нижнем регистре.
func camelParts(tok string) []string {
	r := []rune(tok)
	var out []string
	start := 0
	for i := 1; i < len(r); i++ {
		prev, cur := r[i-1], r[i]
		var next rune
		if i+1 < len(r) {
			next = r[i+1]
		}
		boundary := false
		switch {
		case unicode.IsLower(prev) && unicode.IsUpper(cur):
			boundary = true
		case unicode.IsLetter(prev) && unicode.IsDigit(cur):
			boundary = true
		case unicode.IsDigit(prev) && unicode.IsLetter(cur):
			boundary = true
		// Пробег заглавных заканчивается, начинается новое слово:
		// нужно три подряд: …X|Y|lower, где X и Y заглавные.
		case unicode.IsUpper(prev) && unicode.IsUpper(cur) &&
			i+1 < len(r) && unicode.IsLower(next):
			boundary = true
		}
		if boundary {
			out = append(out, strings.ToLower(string(r[start:i])))
			start = i
		}
	}
	out = append(out, strings.ToLower(string(r[start:])))
	return out
}

// splitNonAlnum режет строку по всему, что не буква и не цифра.
func splitNonAlnum(s string) []string {
	var out []string
	var cur strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// Enrich возвращает текст, дополненный подсловами всех идентификаторов.
//
// Вызывается для колонки FTS, а исходное тело хранится в обычной таблице.
// Стоимость: текст растёт примерно вдвое, зато «срез» начинает находить
// «СрезПоследних».
func Enrich(body string) string {
	var b strings.Builder
	b.Grow(len(body) + len(body)/2)
	b.WriteString(body)
	for _, tok := range splitNonAlnum(body) {
		parts := camelParts(tok)
		if len(parts) < 2 {
			continue // слово не составное, подслова не нужны
		}
		b.WriteByte('\n')
		for _, p := range parts {
			if p != strings.ToLower(tok) {
				b.WriteString(p)
				b.WriteByte(' ')
			}
		}
	}
	return b.String()
}

package corpus

import (
	"regexp"
	"strings"
	"unicode"
)

// Разбор заголовков страниц справки в имена, по которым можно обращаться.
//
// Заголовок 1С устроен так:
//
//	РегистрСведений.<Имя регистра сведений>.СрезПоследних
//	(InformationRegister.<Имя регистра сведений>.SliceLast)
//
// Это три уровня в одной строке: русское имя с плейсхолдером, английское имя
// с тем же плейсхолдером. Из неё нужно получить имена, по которым агент
// обращается в реальности:
//
//	РегистрСведений.СрезПоследних
//	InformationRegister.SliceLast
//	СрезПоследних
//	SliceLast
//
// Без этого resolve() не найдёт почти ничего: 2 227 документов справки имеют
// заголовок-плейсхолдер вида «<Имя измерения>», и имя объекта конфигурации
// справнику неизвестно по построению.

var (
	// хвост вида « (EnglishName)» — английская часть имени.
	reEnglishTail = regexp.MustCompile(`^(.*?)\s*\(([^()]*)\)\s*$`)
	// плейсхолдер вида <Имя измерения> с любым содержимым внутри.
	rePlaceholder = regexp.MustCompile(`<[^<>]*>`)
)

// Space — пространство имён.
const (
	SpacePlatform = "platform"
	SpaceConfig   = "config"
)

// Alias — одно разрешимое имя.
type Alias struct {
	Name   string // нормализованное имя, например РегистрСведений.СрезПоследних
	Base   string // часть до последней точки
	Member string // часть после последней точки
	Title  string // исходный заголовок, для показа
	Since  string // версия появления
}

// AliasesFromTitle выделяет все имена, которые можно получить из заголовка.
//
//	РегистрСведений.<Имя регистра сведений>.СрезПоследних (InformationRegister.<…>.SliceLast)
//	→ РегистрСведений.СрезПоследних
//	→ InformationRegister.SliceLast
//	→ СрезПоследних
//	→ SliceLast
//
// Плейсхолдеры удаляются, но их следы убираются аккуратно: «РегистрСведений..СрезПоследних»
// схлопывается в «РегистрСведений.СрезПоследних».
func AliasesFromTitle(title string) []Alias {
	if strings.TrimSpace(title) == "" {
		return nil
	}

	var variants []string
	if ru, en, ok := splitEnglish(title); ok {
		variants = append(variants, ru, en)
	} else {
		variants = append(variants, title)
	}

	seen := make(map[string]struct{})
	out := make([]Alias, 0, 6)

	add := func(v string) {
		clean := normalizeName(v)
		if clean == "" || isPlaceholderOnly(clean) {
			return
		}
		if _, dup := seen[clean]; dup {
			return
		}
		seen[clean] = struct{}{}
		a := Alias{Name: clean, Title: title}
		if i := strings.LastIndex(clean, "."); i > 0 {
			a.Base, a.Member = clean[:i], clean[i+1:]
		} else {
			a.Member = clean
		}
		out = append(out, a)
	}

	for _, v := range variants {
		stripped := rePlaceholder.ReplaceAllString(v, "")
		add(stripped)
		add(stripped)
		// хвост после точки: СрезПоследних
		if i := strings.LastIndex(stripped, "."); i > 0 && i+1 < len(stripped) {
			add(stripped[i+1:])
		}
	}
	return out
}

// splitEnglish отделяет русскую часть от английской в скобках.
func splitEnglish(title string) (string, string, bool) {
	m := reEnglishTail.FindStringSubmatch(title)
	if m == nil {
		return "", "", false
	}
	ru, en := strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
	if ru == "" || en == "" {
		return "", "", false
	}
	// в скобках должен быть латинский идентификатор, иначе это не хвост имени
	if !containsLatin(en) {
		return "", "", false
	}
	return ru, en, true
}

// normalizeName убирает схлопывания точек и лишние пробелы после удаления
// плейсхолдеров: «РегистрСведений..СрезПоследних» → «РегистрСведений.СрезПоследних».
func normalizeName(s string) string {
	s = strings.ReplaceAll(s, "..", ".")
	s = strings.Trim(s, " .")
	// хвост вида «(Recorder)» без имени слева убираем целиком
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		return ""
	}
	return strings.TrimSpace(s)
}

// isPlaceholderOnly сообщает, что после очистки не осталось ничего, кроме
// служебных слов.
func isPlaceholderOnly(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

func containsLatin(s string) bool {
	for _, r := range s {
		if r < 128 && unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// ИдентификаторПути достаёт из пути имя файла без расширения, если оно
// пригодно как идентификатор: без пробелов, точек и служебных символов.
//
// Так добавляются ключи вида LEFTJOIN, GROUPStatement, IS_NULL — канонические
// имена конструкций языка запросов, которых нет в русских заголовках.
//
// Экспортировано потому, что загрузчик в SurrealDB повторяет это правило, и
// оно обязано совпадать с тем, что делает разбор псевдонимов из заголовков.
// Две копии правила разъедутся при первой же правке.
func ИдентификаторПути(p string) string { return pathIdentifier(p) }

// pathIdentifier достаёт из пути имя файла без расширения, если оно пригодно
// как идентификатор: без пробелов, точек и служебных символов.
func pathIdentifier(p string) string {
	base := p
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.LastIndex(base, "."); i > 0 {
		base = base[:i]
	}
	if base == "" || base == "__categories__" {
		return ""
	}
	for _, r := range base {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return ""
		}
	}
	// Длинные прозаические имена из общего контекста псевдонимами не нужны:
	// там полнотекстовый поиск работает лучше точного совпадения.
	if len(base) < 3 || len(base) > 40 {
		return ""
	}
	return base
}

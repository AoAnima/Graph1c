// Функции очистки HTML документации 1С: заголовок и текст без разметки.
//
// Формат страниц: 1С отдаёт их как HTML с классом заголовка V8SH_pagetitle,
// кодировка UTF-8 с BOM. Текст нужен индексу и выдаче поиска, поэтому
// разметка, скрипты и стили отбрасываются, а структура абзацев сохраняется.

package textproc

import (
	"html"
	"regexp"
	"strings"
)

var (
	// RE2 не поддерживает обратные ссылки, поэтому script и style и��утся отдельно.
	reScript     = regexp.MustCompile(`(?is)<script\b.*?</\s*script\s*>`)
	reStyle      = regexp.MustCompile(`(?is)<style\b.*?</\s*style\s*>`)
	reTitle      = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title\s*>`)
	rePageTitle  = regexp.MustCompile(`(?is)<h1[^>]*class\s*=\s*["']?V8SH_pagetitle[^"'>]*["']?[^>]*>(.*?)</h1\s*>`)
	reAnyH1      = regexp.MustCompile(`(?is)<h1[^>]*>(.*?)</h1\s*>`)
	reBreak      = regexp.MustCompile(`(?is)<(br|hr)\s*/?\s*>`)
	reBlockEnd   = regexp.MustCompile(`(?is)</\s*(p|div|tr|li|h[1-6]|table|thead|tbody|dt|dd)\s*>`)
	reBlockStart = regexp.MustCompile(`(?is)<\s*(p|div|tr|li|h[1-6]|table|thead|tbody|dt|dd)\b[^>]*>`)
	reTag        = regexp.MustCompile(`(?s)<[^>]*>`)
	reSpace      = regexp.MustCompile(`[ \t\x{00a0}]+`)
	reBlankLines = regexp.MustCompile(`\n{3,}`)
)

// Title вытаскивает заголовок документа.
//
// Порядок проб продиктован разнородностью источников:
//
//  1. h1 с классом V8SH_pagetitle — так оформлен общий контекст (shcntx);
//  2. <title> — обычная html-страница;
//  3. любой первый <h1> — справка по языку запросов (shquery) не имеет ни
//     класса, ни <title>, только голый <H1>: «Спецификации соединений»,
//     «Предложение СГРУППИРОВАТЬ ПО», «Оператор проверки значения на NULL».
//
// Без третьего варианта все 129 документов shquery остаются без заголовка, и
// поиск по «СОЕДИНЕНИЕ» их не находит: слово есть в теле, но не в имени, по
// которому документ идентифицируется и по которому ранжируется bm25.
func Title(src []byte) string {
	for _, re := range []*regexp.Regexp{rePageTitle, reTitle, reAnyH1} {
		if m := re.FindSubmatch(src); m != nil {
			if t := cleanText(m[1]); t != "" {
				return t
			}
		}
	}
	return ""
}

// Text превращает HTML документа в читаемый текст без разметки.
func Text(src []byte) string {
	b := reScript.ReplaceAll(src, nil)
	b = reStyle.ReplaceAll(b, nil)
	b = reBreak.ReplaceAll(b, []byte("\n"))
	b = reBlockEnd.ReplaceAll(b, []byte("\n\n"))
	b = reBlockStart.ReplaceAll(b, []byte("\n"))
	b = reTag.ReplaceAll(b, nil)
	s := html.UnescapeString(string(b))
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = reSpace.ReplaceAllString(s, " ")
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			out = append(out, ln)
		}
	}
	s = strings.Join(out, "\n")
	return reBlankLines.ReplaceAllString(s, "\n\n")
}

func cleanText(b []byte) string {
	s := html.UnescapeString(reTag.ReplaceAllString(string(b), ""))
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

// StripBOM убирает метку порядка байтов UTF-8. Страницы справки 1С приходят
// с BOM, и в выдаче поиска он выглядит как невидимый символ в начале текста.
// В исходном коде Go литеральный BOM запрещён, поэтому используем escape.
func StripBOM(s string) string {
	return strings.TrimPrefix(s, "\uFEFF")
}

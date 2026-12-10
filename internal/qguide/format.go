package qguide

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// РазобратьФайл читает источник справочника и возвращает разделы.
// Поддерживаются HTML/HTM (глава 8), Markdown и текстовые файлы.
func РазобратьФайл(путь string) ([]*Раздел, error) {
	return Загрузить(путь)
}

// РазрешитьИсточникГлавы возвращает путь к файлу, который нужно разобрать.
// Поддерживает путь к файлу, папке или ZIP-архиву.
// Для ZIP создаёт временный каталог и распаковывает туда безопасно.
func РазрешитьИсточникГлавы(путь string) (файл string, формат string, временныйКаталог string, ошибка error) {
	инфо, ошибка := os.Stat(путь)
	if ошибка != nil {
		return "", "", "", fmt.Errorf("источник не найден: %w", ошибка)
	}
	if инфо.IsDir() {
		найденный, форматНайденного, ошибкаПоиска := найтиКандидатаВКаталоге(путь)
		if ошибкаПоиска != nil {
			return "", "", "", ошибкаПоиска
		}
		return найденный, форматНайденного, "", nil
	}

	расширение := strings.ToLower(filepath.Ext(путь))
	if расширение == ".zip" {
		каталог, ошибкаРаспаковки := распаковатьZipВоВременныйКаталог(путь)
		if ошибкаРаспаковки != nil {
			return "", "", "", ошибкаРаспаковки
		}
		найденный, форматНайденного, ошибкаПоиска := найтиКандидатаВКаталоге(каталог)
		if ошибкаПоиска != nil {
			_ = os.RemoveAll(каталог)
			return "", "", "", ошибкаПоиска
		}
		return найденный, форматНайденного, каталог, nil
	}

	return путь, форматПоРасширению(расширение), "", nil
}

func форматПоРасширению(расширение string) string {
	switch strings.ToLower(расширение) {
	case ".html", ".htm":
		return "html"
	case ".md", ".markdown":
		return "markdown"
	case ".txt", ".text", "":
		return "text"
	default:
		return "text"
	}
}

func найтиКандидатаВКаталоге(каталог string) (string, string, error) {
	кандидаты := make([]string, 0, 32)
	ошибкаОбхода := filepath.WalkDir(каталог, func(путь string, запись os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if запись.IsDir() {
			return nil
		}
		имя := strings.ToLower(запись.Name())
		расш := strings.ToLower(filepath.Ext(имя))
		switch расш {
		case ".html", ".htm", ".md", ".markdown", ".txt", ".text":
			кандидаты = append(кандидаты, путь)
		}
		return nil
	})
	if ошибкаОбхода != nil {
		return "", "", fmt.Errorf("поиск источника в каталоге: %w", ошибкаОбхода)
	}
	if len(кандидаты) == 0 {
		return "", "", fmt.Errorf("в каталоге %s не найдено файлов .html/.htm/.md/.txt", каталог)
	}
	sort.Strings(кандидаты)

	приоритет := func(путь string) int {
		имя := strings.ToLower(filepath.Base(путь))
		расш := strings.ToLower(filepath.Ext(имя))
		балл := 100
		if strings.Contains(имя, "глава 8") || strings.Contains(имя, "глава8") {
			балл -= 50
		}
		switch расш {
		case ".html", ".htm":
			балл -= 10
		case ".md", ".markdown":
			балл -= 5
		case ".txt", ".text":
			балл -= 1
		}
		return балл
	}

	лучший := кандидаты[0]
	лучшийБалл := приоритет(лучший)
	for _, кандидат := range кандидаты[1:] {
		балл := приоритет(кандидат)
		if балл < лучшийБалл || (балл == лучшийБалл && кандидат < лучший) {
			лучший = кандидат
			лучшийБалл = балл
		}
	}
	return лучший, форматПоРасширению(filepath.Ext(лучший)), nil
}

func распаковатьZipВоВременныйКаталог(путь string) (string, error) {
	читатель, ошибка := zip.OpenReader(путь)
	if ошибка != nil {
		return "", fmt.Errorf("открытие zip: %w", ошибка)
	}
	defer читатель.Close()

	каталог, ошибка := os.MkdirTemp("", "graph1c-guide-*")
	if ошибка != nil {
		return "", fmt.Errorf("создание временного каталога: %w", ошибка)
	}
	корень, ошибка := filepath.Abs(каталог)
	if ошибка != nil {
		_ = os.RemoveAll(каталог)
		return "", ошибка
	}

	for _, файл := range читатель.File {
		очищенный := filepath.Clean("/" + файл.Name)
		относительный := strings.TrimPrefix(очищенный, string(filepath.Separator))
		if относительный == "" || относительный == "." {
			continue
		}
		назначение := filepath.Join(корень, filepath.FromSlash(strings.TrimPrefix(очищенный, "/")))
		абсолютный, ошибкаНазначения := filepath.Abs(назначение)
		if ошибкаНазначения != nil {
			_ = os.RemoveAll(каталог)
			return "", fmt.Errorf("проверка пути в zip: %w", ошибкаНазначения)
		}
		if абсолютный != корень && !strings.HasPrefix(абсолютный, корень+string(os.PathSeparator)) {
			_ = os.RemoveAll(каталог)
			return "", fmt.Errorf("zip содержит небезопасный путь: %s", файл.Name)
		}
		if файл.FileInfo().IsDir() {
			if ошибка := os.MkdirAll(абсолютный, 0o755); ошибка != nil {
				_ = os.RemoveAll(каталог)
				return "", ошибка
			}
			continue
		}
		if ошибка := os.MkdirAll(filepath.Dir(абсолютный), 0o755); ошибка != nil {
			_ = os.RemoveAll(каталог)
			return "", ошибка
		}
		источник, ошибкаОткрытия := файл.Open()
		if ошибкаОткрытия != nil {
			_ = os.RemoveAll(каталог)
			return "", fmt.Errorf("чтение файла из zip: %w", ошибкаОткрытия)
		}
		приёмник, ошибкаСоздания := os.OpenFile(абсолютный, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if ошибкаСоздания != nil {
			источник.Close()
			_ = os.RemoveAll(каталог)
			return "", ошибкаСоздания
		}
		_, ошибкаКопирования := io.Copy(приёмник, источник)
		ошибкаЗакрытияПриёмника := приёмник.Close()
		ошибкаЗакрытияИсточника := источник.Close()
		if ошибкаКопирования != nil {
			_ = os.RemoveAll(каталог)
			return "", fmt.Errorf("распаковка zip: %w", ошибкаКопирования)
		}
		if ошибкаЗакрытияПриёмника != nil {
			_ = os.RemoveAll(каталог)
			return "", ошибкаЗакрытияПриёмника
		}
		if ошибкаЗакрытияИсточника != nil {
			_ = os.RemoveAll(каталог)
			return "", ошибкаЗакрытияИсточника
		}
	}
	return корень, nil
}

func разобратьMarkdownФайл(путь string) ([]*Раздел, error) {
	данные, err := os.ReadFile(путь)
	if err != nil {
		return nil, fmt.Errorf("чтение markdown: %w", err)
	}
	разделы := РазобратьMarkdownТекст(string(данные), filepath.Base(путь))
	if len(разделы) == 0 {
		return nil, fmt.Errorf("markdown не содержит разделов: %s", путь)
	}
	return разделы, nil
}

func разобратьТекстовыйФайл(путь string) ([]*Раздел, error) {
	данные, err := os.ReadFile(путь)
	if err != nil {
		return nil, fmt.Errorf("чтение текста: %w", err)
	}
	текст := string(данные)
	нижний := strings.ToLower(текст)
	if strings.Contains(нижний, "<html") || strings.Contains(нижний, "<h1") || strings.Contains(нижний, "<body") {
		return разобратьHTMLТекст(декодировать1251(данные))
	}
	разделы := РазобратьПростойТекст(текст, filepath.Base(путь))
	if len(разделы) == 0 {
		return nil, fmt.Errorf("текстовый файл не содержит разделов: %s", путь)
	}
	return разделы, nil
}

// РазобратьMarkdownТекст строит разделы из markdown по заголовкам #..######.
func РазобратьMarkdownТекст(текст string, имяФайла string) []*Раздел {
	текст = strings.ReplaceAll(текст, "\r\n", "\n")
	текст = strings.ReplaceAll(текст, "\r", "\n")
	линии := strings.Split(текст, "\n")
	разделы := make([]*Раздел, 0, 64)
	стек := make([]*Раздел, 0, 6)
	заголовокРе := regexp.MustCompile(`^(#{1,6})\s+(.*\S)\s*$`)
	вКоде := false
	текущийКод := make([]string, 0, 16)
	текущийТекст := make([]string, 0, 32)
	счётчик := 0

	сброситьТекущий := func() {
		if len(разделы) == 0 {
			return
		}
		последний := разделы[len(разделы)-1]
		if len(текущийКод) > 0 {
			последний.Код = append(последний.Код, strings.Join(текущийКод, "\n"))
			текущийКод = текущийКод[:0]
		}
		последний.Текст = strings.TrimSpace(strings.Join(текущийТекст, "\n"))
		текущийТекст = текущийТекст[:0]
	}

	создатьРаздел := func(глубина int, заголовок string) {
		сброситьТекущий()
		счётчик++
		номер, имя := разобратьЗаголовокСтроки(заголовок)
		if номер == "" {
			номер = fmt.Sprintf("md.%d", счётчик)
		}
		р := &Раздел{Номер: номер, Заголовок: имя, Глубина: глубина}
		for len(стек) > 0 && стек[len(стек)-1].Глубина >= глубина {
			стек = стек[:len(стек)-1]
		}
		if len(стек) > 0 {
			р.Родитель = стек[len(стек)-1].Номер
		}
		стек = append(стек, р)
		разделы = append(разделы, р)
	}

	естьЗаголовок := false
	for _, линия := range линии {
		if заголовокРе.MatchString(линия) {
			естьЗаголовок = true
			break
		}
	}
	if !естьЗаголовок {
		return РазобратьПростойТекст(текст, имяФайла)
	}

	создатьРаздел(1, strings.TrimSuffix(имяФайла, filepath.Ext(имяФайла)))

	for _, линия := range линии {
		обрезанная := strings.TrimSpace(линия)
		if strings.HasPrefix(обрезанная, "```") {
			if вКоде {
				вКоде = false
				if len(разделы) > 0 && len(текущийКод) > 0 {
					разделы[len(разделы)-1].Код = append(разделы[len(разделы)-1].Код, strings.Join(текущийКод, "\n"))
					текущийКод = текущийКод[:0]
				}
				continue
			}
			вКоде = true
			текущийКод = текущийКод[:0]
			continue
		}
		if вКоде {
			текущийКод = append(текущийКод, линия)
			continue
		}
		if m := заголовокРе.FindStringSubmatch(линия); m != nil {
			создатьРаздел(len(m[1]), strings.TrimSpace(m[2]))
			continue
		}
		текущийТекст = append(текущийТекст, линия)
	}
	сброситьТекущий()
	return разделы
}

// РазобратьПростойТекст строит разделы из обычного текста.
func РазобратьПростойТекст(текст string, имяФайла string) []*Раздел {
	текст = strings.ReplaceAll(текст, "\r\n", "\n")
	текст = strings.ReplaceAll(текст, "\r", "\n")
	линии := strings.Split(текст, "\n")
	разделы := make([]*Раздел, 0, 32)
	стек := make([]*Раздел, 0, 6)
	счётчик := 0
	текущийТекст := make([]string, 0, 64)

	сбросить := func() {
		if len(разделы) == 0 {
			return
		}
		последний := разделы[len(разделы)-1]
		последний.Текст = strings.TrimSpace(strings.Join(текущийТекст, "\n"))
		текущийТекст = текущийТекст[:0]
	}
	создать := func(глубина int, заголовок string) {
		сбросить()
		счётчик++
		номер, имя := разобратьЗаголовокСтроки(заголовок)
		if номер == "" {
			номер = fmt.Sprintf("txt.%d", счётчик)
		}
		р := &Раздел{Номер: номер, Заголовок: имя, Глубина: глубина}
		for len(стек) > 0 && стек[len(стек)-1].Глубина >= глубина {
			стек = стек[:len(стек)-1]
		}
		if len(стек) > 0 {
			р.Родитель = стек[len(стек)-1].Номер
		}
		стек = append(стек, р)
		разделы = append(разделы, р)
	}

	база := strings.TrimSuffix(имяФайла, filepath.Ext(имяФайла))
	еслиПусто := strings.TrimSpace(база)
	if еслиПусто == "" {
		еслиПусто = "Текстовый источник"
	}
	создать(1, еслиПусто)

	нумерованный := regexp.MustCompile(`^(\d+(?:\.\d+)*)\.?\s+\S+`)
	for _, линия := range линии {
		обрез := strings.TrimSpace(линия)
		if m := нумерованный.FindStringSubmatch(обрез); m != nil && len(обрез) < 180 {
			глубина := strings.Count(m[1], ".") + 2
			if глубина > 6 {
				глубина = 6
			}
			создать(глубина, обрез)
			continue
		}
		текущийТекст = append(текущийТекст, линия)
	}
	сбросить()
	return разделы
}

func разобратьЗаголовокСтроки(заголовок string) (номер, имя string) {
	заголовок = strings.TrimSpace(заголовок)
	m := regexp.MustCompile(`^(\d+(?:\.\d+)*)\.?\s+(.*)$`).FindStringSubmatch(заголовок)
	if m == nil {
		return "", заголовок
	}
	return m[1], strings.TrimSpace(m[2])
}

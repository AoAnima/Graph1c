package qguide

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// РазобратьФайл читает источник справочника и возвращает разделы.
// Поддерживаются HTML/HTM (глава 8), Markdown и текстовые файлы.
func РазобратьФайл(путь string) ([]*Раздел, error) {
	return Загрузить(путь)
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
	// Пустой корневой контейнер оставляем только если он реально контейнер.
	if len(разделы) > 1 && strings.TrimSpace(разделы[0].Текст) == "" && len(разделы[0].Код) == 0 && разделы[0].Заголовок == strings.TrimSuffix(имяФайла, filepath.Ext(имяФайла)) {
		// ok
	}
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

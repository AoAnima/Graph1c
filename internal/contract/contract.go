// Package contract машинно проверяет правила контракта, которые не ловит
// компилятор: единственное хранилище и запрет дублировать имена таблиц в коде.
//
// Проверка примитивная — читает исходники как текст. Это осознанно: контракт
// должен проверяться до того, как появится код, который можно запустить.
package contract

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Нарушение — место в исходниках, где правило нарушено.
type Нарушение struct {
	Файл    string // путь относительно корня проверки
	Строка  int    // номер строки, начиная с 1
	Правило string // номер правила контракта
	Текст   string // сама строка
}

func (н Нарушение) String() string {
	return fmt.Sprintf("%s:%d  %s\n    %s", н.Файл, н.Строка, н.Правило, н.Текст)
}

// запрещённое — подстроки, которых не должно быть в коде, и правило,
// которое они нарушают. Сами документы исключаются: иначе правило не описать.
var запрещённое = []struct {
	подстрока string
	правило   string
}{
	{"docs.db", "К-1"},
	{"bsl.db", "К-1"},
	{"modernc.org/sqlite", "К-1"},
	{"sqlite3", "К-1"},
}

// неПроверять — каталоги и файлы, которые не имеют отношения к коду.
func неПроверять(путь string, d fs.DirEntry) bool {
	имя := d.Name()
	if d.IsDir() {
		switch имя {
		case ".git", "surreal", "data", "node_modules":
			return true
		}
		// Бинарник сервера и каталог с базой лежат рядом с кодом и весят
		// сотни мегабайт; читать их незачем.
		if filepath.Ext(имя) == ".exe" || filepath.Ext(имя) == ".db" {
			return true
		}
		return false
	}
	switch filepath.Ext(имя) {
	case ".exe", ".db", ".png", ".jpg", ".jpeg", ".ico", ".woff", ".woff2", ".bin":
		return true
	}
	return false
}

// Проверить обходит каталог и возвращает найденные нарушения.
func Проверить(корень string) ([]Нарушение, error) {
	var нарушения []Нарушение

	ошибка := filepath.WalkDir(корень, func(путь string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if неПроверять(путь, d) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		// Документы описывают запрет, поэтому из проверки исключены: иначе
		// написание «docs.db» в CONTRACT.md считалось бы нарушением.
		if filepath.Ext(путь) == ".md" || filepath.Ext(путь) == ".surql" {
			return nil
		}
		if d.IsDir() {
			return nil
		}

		данные, err := os.ReadFile(путь)
		if err != nil {
			return err
		}
		содержимое := string(данные)

		for номер, строка := range strings.Split(содержимое, "\n") {
			for _, запрет := range запрещённое {
				if strings.Contains(строка, запрет.подстрока) {
					нарушения = append(нарушения, Нарушение{
						Файл:    путь,
						Строка:  номер + 1,
						Правило: запрет.правило,
						Текст:   strings.TrimSpace(строка),
					})
				}
			}
		}
		return nil
	})
	if ошибка != nil {
		return nil, ошибка
	}
	return нарушения, nil
}

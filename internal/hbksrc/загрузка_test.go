package hbksrc

import (
	"os"
	"path/filepath"
	"testing"

	"graph1c/internal/corpus"
)

func TestФайлыПлатформыБерётТолькоРусские(t *testing.T) {
	каталог := t.TempDir()
	for _, имя := range []string{
		"shquery_root.hbk", "shquery_ru.hbk",
		"shcntx_root.hbk", "shcntx_ru.hbk",
		"shcntx_uk.hbk", // украинский: в русском интерфейсе не нужен
		"readme.txt",
	} {
		if ошибка := os.WriteFile(filepath.Join(каталог, имя), nil, 0o600); ошибка != nil {
			t.Fatalf("создать %s: %v", имя, ошибка)
		}
	}

	получено := ФайлыПлатформы(каталог)
	ожидались := []string{"shcntx_ru.hbk", "shquery_ru.hbk"}
	if len(получено) != len(ожидались) {
		t.Fatalf("получено %d файлов, ожидалось %d: %v",
			len(получено), len(ожидались), получилиИмена(получено))
	}
	for i := range ожидались {
		if базовое(получено[i]) != ожидались[i] {
			t.Errorf("позиция %d: получено %s, ожидалось %s",
				i, базовое(получено[i]), ожидались[i])
		}
	}
}

// TestФайлыПлатформыВсеВключаетКорневые — охрана от тихого удвоения корпуса.
//
// Корневые файлы содержат те же страницы в нейтральной локали. Если они
// попадут в обычную загрузку, корпус станет вдвое больше при том же самом
// поиске, и заметить это можно будет только по числу документов.
func TestФайлыПлатформыВсеВключаетКорневые(t *testing.T) {
	каталог := t.TempDir()
	for _, имя := range []string{
		"shquery_root.hbk", "shquery_ru.hbk",
		"shcntx_root.hbk", "shcntx_ru.hbk", "shcntx_uk.hbk",
	} {
		if ошибка := os.WriteFile(filepath.Join(каталог, имя), nil, 0o600); ошибка != nil {
			t.Fatalf("создать %s: %v", имя, ошибка)
		}
	}

	получено := получилиИмена(ФайлыПлатформыВсе(каталог))
	ожидались := []string{"shcntx_ru.hbk", "shquery_ru.hbk", "shcntx_root.hbk", "shquery_root.hbk"}
	if len(получено) != len(ожидались) {
		t.Fatalf("получено %v, ожидалось %v", получено, ожидались)
	}
	for i := range ожидались {
		if получено[i] != ожидались[i] {
			t.Errorf("позиция %d: получено %s, ожидалось %s", i, получено[i], ожидались[i])
		}
	}
}

func TestФайлыПлатформыПустойКаталог(t *testing.T) {
	if файлы := ФайлыПлатформы(t.TempDir()); len(файлы) != 0 {
		t.Fatalf("в пустом каталоге найдено %d файлов: %v", len(файлы), получилиИмена(файлы))
	}
}

// TestИдентификаторПутиОдинНаОбоихПутях — охрана от разъезда правил.
//
// Загрузчик зовёт corpus.ИдентификаторПути, а разбор псевдонимов из заголовков
// внутри того же пакета пользуется своим pathIdentifier. Экспортированная
// обёртка обязана вести себя так же; если когда-нибудь перестанет, ключи вида
// LEFTJOIN пропадут из cfg_alias, и это будет выглядеть как «поиск перестал
// находить», а не как ошибка сборки.
func TestИдентификаторПутиОдинНаОбоихПутях(t *testing.T) {
	случаи := []struct {
		путь  string
		хотим string
	}{
		{"objects/catalog125.html", "catalog125"},
		{"keywords/LEFTJOIN.html", "LEFTJOIN"},
		{"keywords/IS_NULL.html", "IS_NULL"},
		{"objects/__categories__", ""},
		{"objects/с пробелом.html", ""},
		{"objects/имя.с.точками.html", ""},
		{"objects/ab.html", ""}, // короче трёх букв
		{"objects/" + длинное(41) + ".html", ""},
	}
	for _, с := range случаи {
		if получил := corpus.ИдентификаторПути(с.путь); получил != с.хотим {
			t.Errorf("%s: получено %q, ожидалось %q", с.путь, получил, с.хотим)
		}
	}
}

func длинное(n int) string {
	буквы := make([]rune, n)
	for i := range буквы {
		буквы[i] = 'я'
	}
	return string(буквы)
}

func базовое(путь string) string { return filepath.Base(путь) }

func получилиИмена(файлы []string) []string {
	имена := make([]string, len(файлы))
	for i, ф := range файлы {
		имена[i] = базовое(ф)
	}
	return имена
}

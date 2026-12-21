package reference

import (
	"os"
	"path/filepath"
	"testing"
)

func TestФайлыСправкиИзКаталога(t *testing.T) {
	каталог := t.TempDir()
	for _, имя := range []string{"shcntx_ru.hbk", "shcntx_root.hbk", "other.txt"} {
		if ошибка := os.WriteFile(filepath.Join(каталог, имя), []byte("x"), 0o644); ошибка != nil {
			t.Fatal(ошибка)
		}
	}
	русские := файлыСправки(каталог, false)
	if len(русские) != 1 || filepath.Base(русские[0]) != "shcntx_ru.hbk" {
		t.Fatalf("русские файлы: %v", русские)
	}
	все := файлыСправки(каталог, true)
	if len(все) != 2 {
		t.Fatalf("оба локали: ожидалось 2 файла, получили %v", все)
	}
}

func TestОбеспечитьБезКлиентаДаётПредупреждение(t *testing.T) {
	итог := Обеспечить(nil, Настройки{}, nil)
	if len(итог.Предупреждения) == 0 {
		t.Fatal("ожидалось предупреждение об отсутствии клиента")
	}
}

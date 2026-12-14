package cfgdump

// T-01: фикстура реального масштаба для чтения выгрузки.
//
// Тест на двух-трёх объектах не видит квадратичного прохода по каталогу.
// Синтетическая выгрузка на 3000 XML-объектов собирается во временном
// каталоге; большие данные в репозитории не хранятся.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	масштабОбъектов = 3000
	масштабБюджет   = 5 * time.Second
)

// масштабнаяВыгрузка создаёт каталог с масштабОбъектов справочниками.
func масштабнаяВыгрузка(t *testing.T) string {
	t.Helper()
	корень := t.TempDir()
	каталог := filepath.Join(корень, "Catalogs")
	if err := os.MkdirAll(каталог, 0o755); err != nil {
		t.Fatal(err)
	}
	шаблон := `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses"><Catalog uuid="%08x"><Properties><Name>%s</Name></Properties></Catalog></MetaDataObject>`
	for i := 0; i < масштабОбъектов; i++ {
		имя := fmt.Sprintf("Тест%d", i)
		файл := filepath.Join(каталог, имя+".xml")
		текст := fmt.Sprintf(шаблон, i, имя)
		if err := os.WriteFile(файл, []byte(текст), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return корень
}

// TestLoadМасштабнаяВыгрузка проверяет полноту разбора и бюджет времени.
func TestLoadМасштабнаяВыгрузка(t *testing.T) {
	корень := масштабнаяВыгрузка(t)
	начало := time.Now()
	cfg, err := Load(корень)
	заняло := time.Since(начало)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("объектов %d, разбор %v", len(cfg.Objects), заняло)
	if len(cfg.Objects) != масштабОбъектов {
		t.Fatalf("объектов %d, ждали %d", len(cfg.Objects), масштабОбъектов)
	}
	if len(cfg.Errors) != 0 {
		t.Fatalf("ошибки разбора: %v", cfg.Errors[:min(3, len(cfg.Errors))])
	}
	if заняло > масштабБюджет {
		t.Errorf("разбор занял %v при бюджете %v: похоже на квадратичный проход",
			заняло, масштабБюджет)
	}
}

// BenchmarkLoadНастоящаяВыгрузка меряет чтение XML-объектов на реальной
// выгрузке. Без GRAPH1C_SCALE_DUMP пропускается.
func BenchmarkLoadНастоящаяВыгрузка(b *testing.B) {
	корень := os.Getenv("GRAPH1C_SCALE_DUMP")
	if корень == "" {
		b.Skip("GRAPH1C_SCALE_DUMP не задан")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cfg, err := Load(корень)
		if err != nil {
			b.Fatal(err)
		}
		if i == 0 {
			b.Logf("объектов %d, ошибок %d", len(cfg.Objects), len(cfg.Errors))
		}
	}
}

// TestLoadНастоящаяВыгрузка — необязательный прогон на настоящей выгрузке.
// Без GRAPH1C_SCALE_DUMP тест пропускается.
func TestLoadНастоящаяВыгрузка(t *testing.T) {
	корень := os.Getenv("GRAPH1C_SCALE_DUMP")
	if корень == "" {
		t.Skip("GRAPH1C_SCALE_DUMP не задан")
	}
	начало := time.Now()
	cfg, err := Load(корень)
	заняло := time.Since(начало)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: объектов %d, ошибок %d, разбор %v",
		корень, len(cfg.Objects), len(cfg.Errors), заняло)
	if len(cfg.Objects) == 0 {
		t.Fatal("в выгрузке не нашлось объектов")
	}
}

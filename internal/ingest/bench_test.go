package ingest

import (
	"os"
	"testing"
)

// BenchmarkПрочитатьМодулиНастоящаяВыгрузка меряет фазу чтения и разбора
// модулей на реальной выгрузке. Без GRAPH1C_SCALE_DUMP пропускается: в
// репозитории больших данных нет.
func BenchmarkПрочитатьМодулиНастоящаяВыгрузка(b *testing.B) {
	корень := os.Getenv("GRAPH1C_SCALE_DUMP")
	if корень == "" {
		b.Skip("GRAPH1C_SCALE_DUMP не задан")
	}
	тихий := func(string, ...any) {}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		модули, потеряно, err := ПрочитатьМодули(корень, nil, тихий)
		if err != nil {
			b.Fatal(err)
		}
		if len(потеряно) != 0 {
			b.Fatalf("потеряно модулей: %d", len(потеряно))
		}
		if i == 0 {
			объявлений := 0
			вызовов := 0
			for _, м := range модули {
				объявлений += len(м.Объявления)
				вызовов += len(м.Вызовы)
			}
			b.Logf("модулей %d, объявлений %d, вызовов %d",
				len(модули), объявлений, вызовов)
		}
	}
}

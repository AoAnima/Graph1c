package cfgdump

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLoadНезнакомыйВидНеПропускается закрепляет главное: каталог, которого
// нет в таблице, разбирается по имени элемента XML, а не исчезает молча.
// Заодно проверяются новые стандартные виды и то, что Ext не считается
// коллекцией объектов.
func TestLoadНезнакомыйВидНеПропускается(t *testing.T) {
	корень := t.TempDir()

	файлы := map[string]string{
		"Catalogs/Товар.xml": `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses"><Catalog uuid="00000000-0000-0000-0000-000000000001"><Properties><Name>Товар</Name></Properties></Catalog></MetaDataObject>`,
		"CommonPictures/Логотип.xml": `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses"><CommonPicture uuid="00000000-0000-0000-0000-000000000002"><Properties><Name>Логотип</Name></Properties></CommonPicture></MetaDataObject>`,
		"FutureObjects/Будущий.xml": `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses"><FutureObject uuid="00000000-0000-0000-0000-000000000003"><Properties><Name>Будущий</Name></Properties></FutureObject></MetaDataObject>`,
		// Ext — не коллекция объектов: корень не MetaDataObject,
		// поэтому каталог должен быть пропущен без ошибки и предупреждения.
		"Ext/ClientApplicationInterface.xml": `<?xml version="1.0" encoding="UTF-8"?>
<ClientApplicationInterface xmlns="http://v8.1c.ru/8.3/MDClasses"><Interface>...</Interface></ClientApplicationInterface>`,
	}
	for путь, текст := range файлы {
		полный := filepath.Join(корень, filepath.FromSlash(путь))
		if err := os.MkdirAll(filepath.Dir(полный), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(полный, []byte(текст), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cfg, err := Load(корень)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Objects) != 3 {
		t.Fatalf("объектов %d, ждали 3: %+v", len(cfg.Objects), cfg.Objects)
	}
	виды := map[string]string{}
	for _, о := range cfg.Objects {
		виды[о.Name] = о.Kind
	}
	if виды["Товар"] != "Справочник" {
		t.Errorf("Товар: вид %q", виды["Товар"])
	}
	if виды["Логотип"] != "ОбщаяКартинка" {
		t.Errorf("Логотип: вид %q, ждали ОбщаяКартинка", виды["Логотип"])
	}
	if виды["Будущий"] != "FutureObject" {
		t.Errorf("Будущий: вид %q, ждали FutureObject", виды["Будущий"])
	}
	if cfg.Stats["ОбщаяКартинка"] != 1 || cfg.Stats["FutureObject"] != 1 {
		t.Errorf("счётчики видов: %+v", cfg.Stats)
	}
	if len(cfg.Errors) != 0 {
		t.Errorf("ошибки разбора: %v", cfg.Errors)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "FutureObjects") {
		t.Errorf("предупреждения: %v, ждали одно про FutureObjects", cfg.Warnings)
	}
}

// TestLoadИзвестныйЭлементВНезнакомомКаталоге проверяет второй путь:
// каталог новый, но элемент XML уже известен — русское имя берётся из
// обратной таблицы, а не подменяется английским.
func TestLoadИзвестныйЭлементВНезнакомомКаталоге(t *testing.T) {
	корень := t.TempDir()
	каталог := filepath.Join(корень, "ChartsOfCalculationTypesNew")
	if err := os.MkdirAll(каталог, 0o755); err != nil {
		t.Fatal(err)
	}
	текст := `<?xml version="1.0" encoding="UTF-8"?>
<MetaDataObject xmlns="http://v8.1c.ru/8.3/MDClasses"><ChartOfCalculationTypes uuid="00000000-0000-0000-0000-000000000004"><Properties><Name>Основной</Name></Properties></ChartOfCalculationTypes></MetaDataObject>`
	if err := os.WriteFile(filepath.Join(каталог, "Основной.xml"), []byte(текст), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(корень)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Objects) != 1 || cfg.Objects[0].Kind != "ПланВидовРасчёта" {
		t.Fatalf("объекты: %+v", cfg.Objects)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "ChartsOfCalculationTypesNew") {
		t.Errorf("предупреждения: %v", cfg.Warnings)
	}
}

package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func собратьZip(t *testing.T, файлы map[string]string) ([]byte, string) {
	t.Helper()
	буфер := &bytes.Buffer{}
	писарь := zip.NewWriter(буфер)
	for имя, содержимое := range файлы {
		w, ошибка := писарь.Create(имя)
		if ошибка != nil {
			t.Fatal(ошибка)
		}
		if _, ошибка := w.Write([]byte(содержимое)); ошибка != nil {
			t.Fatal(ошибка)
		}
	}
	if ошибка := писарь.Close(); ошибка != nil {
		t.Fatal(ошибка)
	}
	сумма := sha256.Sum256(буфер.Bytes())
	return буфер.Bytes(), hex.EncodeToString(сумма[:])
}

func подготовитьУстановку(t *testing.T) (корень string, план План, архив []byte, сервер *httptest.Server) {
	t.Helper()
	корень, ошибка := os.MkdirTemp("", "g1c-update-test-*")
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	t.Cleanup(func() {
		for попытка := 0; попытка < 10; попытка++ {
			if os.RemoveAll(корень) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	bin := filepath.Join(корень, "bin")
	if ошибка := os.MkdirAll(bin, 0o755); ошибка != nil {
		t.Fatal(ошибка)
	}
	записать := func(отн, содержимое string) {
		путь := filepath.Join(корень, filepath.FromSlash(отн))
		if ошибка := os.MkdirAll(filepath.Dir(путь), 0o755); ошибка != nil {
			t.Fatal(ошибка)
		}
		if ошибка := os.WriteFile(путь, []byte(содержимое), 0o644); ошибка != nil {
			t.Fatal(ошибка)
		}
	}
	записать("bin/graph1c-runner.exe", "old-runner")
	записать("bin/graph1c-updater.exe", "old-updater")
	записать("bin/graph1c-runner.settings.json", `{"old":true}`)
	записать("web/index.html", "old-web")
	записать("migrations/service/0001_service.surql", "old-service")
	записать("migrations/graph/0001_graph.surql", "old-graph")
	записать("schema.surql", "old-schema")
	записать("README.md", "old-readme")
	записать("data/db/db.dat", "old-data")

	архив, хеш := собратьZip(t, map[string]string{
		"graph1c-20261222-0000/bin/graph1c-runner.exe":                "new-runner",
		"graph1c-20261222-0000/bin/graph1c-updater.exe":               "new-updater",
		"graph1c-20261222-0000/bin/graph1c-runner.settings.json":      `{"new":true}`,
		"graph1c-20261222-0000/bin/icon.jpeg":                         "new-icon",
		"graph1c-20261222-0000/web/index.html":                        "new-web",
		"graph1c-20261222-0000/migrations/service/0001_service.surql": "new-service",
		"graph1c-20261222-0000/migrations/graph/0001_graph.surql":     "new-graph",
		"graph1c-20261222-0000/schema.surql":                          "new-schema",
		"graph1c-20261222-0000/README.md":                             "new-readme",
		"graph1c-20261222-0000/справка/guide.htm":                     "new-guide",
		"graph1c-20261222-0000/data/db/должен-игнорироваться":         "bad",
	})
	сервер = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/asset.zip" {
			_, _ = w.Write(архив)
			return
		}
		http.NotFound(w, r)
	}))
	план = План{
		ВерсияТекущая:    "20261221-1019",
		ВерсияНовая:      "20261222-0000",
		Тег:              "v20261222-0000",
		AssetID:          1,
		AssetName:        "graph1c-20261222-0000.zip",
		AssetURL:         сервер.URL + "/asset.zip",
		SHA256:           хеш,
		КаталогУстановки: корень,
		ИсполняемыйФайл:  filepath.Join(корень, "bin", "graph1c-runner.exe"),
		РабочийКаталог:   корень,
		Аргументы:        []string{"-tls"},
		PID:              111,
		КаталогДанных:    filepath.Join(корень, "data", "db"),
		КаталогРезервныхКопий: filepath.Join(корень, "backups"),
		ДелатьРезервнуюКопию:  true,
		ХранитьКопий:          1,
		Журнал:                filepath.Join(корень, "data", "update.log"),
		ПутьСтатуса:           filepath.Join(корень, "data", "update-status.json"),
		URLПроверки:           "http://127.0.0.1:1/api/health",
		ОжидатьСек:            5,
		ТаймаутЗапускаСек:     5,
	}
	return
}

func прочитать(t *testing.T, корень, отн string) string {
	t.Helper()
	данные, ошибка := os.ReadFile(filepath.Join(корень, filepath.FromSlash(отн)))
	if ошибка != nil {
		t.Fatalf("чтение %s: %v", отн, ошибка)
	}
	return string(данные)
}

func TestУстановщикУспешноеОбновление(t *testing.T) {
	корень, план, _, сервер := подготовитьУстановку(t)
	defer сервер.Close()

	у, ошибка := НовыйУстановщик(план, "")
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	defer у.Закрыть()

	var остановлен int
	var запуски []string
	у.остановить = func(pid int, timeout time.Duration) error {
		остановлен = pid
		return nil
	}
	у.остановитьЖёстко = func(pid int) error { return nil }
	у.запустить = func(exe, workDir string, args, env []string) (int, error) {
		запуски = append(запуски, exe+" "+strings.Join(args, " "))
		return 777, nil
	}
	у.проверитьЗдоровье = func(url, version string, timeout time.Duration) error { return nil }
	у.ожидатьЗакрытияБД = func(addr string, timeout time.Duration) {}

	if ошибка := у.Выполнить(context.Background()); ошибка != nil {
		t.Fatal(ошибка)
	}
	if остановлен != 111 {
		t.Errorf("остановлен PID %d", остановлен)
	}
	if len(запуски) != 1 || !strings.Contains(запуски[0], "-tls") {
		t.Errorf("запуски runner: %v", запуски)
	}
	if got := прочитать(t, корень, "bin/graph1c-runner.exe"); got != "new-runner" {
		t.Errorf("runner=%q", got)
	}
	if got := прочитать(t, корень, "bin/graph1c-updater.exe"); got != "new-updater" {
		t.Errorf("updater=%q", got)
	}
	if got := прочитать(t, корень, "bin/graph1c-runner.settings.json"); got != `{"old":true}` {
		t.Errorf("settings перезаписаны: %q", got)
	}
	if got := прочитать(t, корень, "web/index.html"); got != "new-web" {
		t.Errorf("web=%q", got)
	}
	if got := прочитать(t, корень, "migrations/graph/0001_graph.surql"); got != "new-graph" {
		t.Errorf("migrations=%q", got)
	}
	if got := прочитать(t, корень, "README.md"); got != "old-readme" {
		t.Errorf("корневой md из архива не должен устанавливаться: %q", got)
	}
	if got := прочитать(t, корень, "справка/guide.htm"); got != "new-guide" {
		t.Errorf("справка=%q", got)
	}
	if got := прочитать(t, корень, "data/db/db.dat"); got != "old-data" {
		t.Errorf("data/db изменена: %q", got)
	}
	if _, ошибка := os.Stat(filepath.Join(корень, "data", "db", "должен-игнорироваться")); !os.IsNotExist(ошибка) {
		t.Errorf("файл из data в архиве не должен устанавливаться")
	}
	бэкапы, _ := filepath.Glob(filepath.Join(корень, "backups", "db-*"))
	if len(бэкапы) == 0 {
		t.Error("нет резервной копии data\\db")
	} else if got := прочитать(t, бэкапы[0], "db.dat"); got != "old-data" {
		t.Errorf("бэкап данных=%q", got)
	}
	файлБэкапы, _ := filepath.Glob(filepath.Join(корень, "backups", "files-*"))
	if len(файлБэкапы) == 0 {
		t.Error("нет резервной копии файлов")
	} else if got := прочитать(t, файлБэкапы[0], "files/bin/graph1c-runner.exe"); got != "old-runner" {
		t.Errorf("бэкап файлов=%q", got)
	}
	статус, есть := ПрочитатьРезультат(план.ПутьСтатуса)
	if !есть || статус.Статус != СтатусУспех {
		t.Errorf("статус: %+v есть=%v", статус, есть)
	}
	журнал, _ := os.ReadFile(план.Журнал)
	if !strings.Contains(string(журнал), "обновление установлено") {
		t.Errorf("журнал: %s", журнал)
	}
}

func TestУстановщикОткатПриСбоеЗапуска(t *testing.T) {
	корень, план, _, сервер := подготовитьУстановку(t)
	defer сервер.Close()

	у, ошибка := НовыйУстановщик(план, "")
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	defer у.Закрыть()

	var мутекс sync.Mutex
	var запуски []string
	var остановки []int
	у.остановить = func(pid int, timeout time.Duration) error {
		мутекс.Lock()
		остановки = append(остановки, pid)
		мутекс.Unlock()
		return nil
	}
	у.остановитьЖёстко = func(pid int) error { return nil }
	у.запустить = func(exe, workDir string, args, env []string) (int, error) {
		мутекс.Lock()
		содержимое := прочитать(t, корень, "bin/graph1c-runner.exe")
		запуски = append(запуски, содержимое)
		pid := 700 + len(запуски)
		мутекс.Unlock()
		return pid, nil
	}
	у.проверитьЗдоровье = func(url, version string, timeout time.Duration) error {
		if version == "20261222-0000" {
			// Имитируем миграцию БД новой версией перед провалом health-check.
			путь := filepath.Join(корень, "data", "db", "db.dat")
			_ = os.WriteFile(путь, []byte("new-data-broken"), 0o644)
			return context.DeadlineExceeded
		}
		return nil
	}
	у.ожидатьЗакрытияБД = func(addr string, timeout time.Duration) {}

	ошибка = у.Выполнить(context.Background())
	if ошибка == nil || !strings.Contains(ошибка.Error(), "откат") {
		t.Fatalf("ожидалась ошибка с откатом, получено: %v", ошибка)
	}
	if len(запуски) != 2 || запуски[0] != "new-runner" || запуски[1] != "old-runner" {
		t.Fatalf("запуски при откате: %v", запуски)
	}
	if got := прочитать(t, корень, "bin/graph1c-runner.exe"); got != "old-runner" {
		t.Errorf("runner не восстановлен: %q", got)
	}
	if got := прочитать(t, корень, "bin/graph1c-updater.exe"); got != "old-updater" {
		t.Errorf("updater не восстановлен: %q", got)
	}
	if got := прочитать(t, корень, "web/index.html"); got != "old-web" {
		t.Errorf("web не восстановлен: %q", got)
	}
	if got := прочитать(t, корень, "README.md"); got != "old-readme" {
		t.Errorf("README не восстановлен: %q", got)
	}
	if _, ошибка := os.Stat(filepath.Join(корень, "справка")); !os.IsNotExist(ошибка) {
		t.Errorf("новая папка справка должна быть удалена при откате")
	}
	if got := прочитать(t, корень, "data/db/db.dat"); got != "old-data" {
		t.Errorf("data/db не восстановлена: %q", got)
	}
	if len(остановки) < 2 || остановки[0] != 111 || остановки[1] != 701 {
		t.Errorf("остановки: %v", остановки)
	}
	статус, есть := ПрочитатьРезультат(план.ПутьСтатуса)
	if !есть || статус.Статус != СтатусОткат {
		t.Errorf("статус отката: %+v есть=%v", статус, есть)
	}
}

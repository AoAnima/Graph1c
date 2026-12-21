package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestСравнениеВерсий(t *testing.T) {
	случаи := []struct {
		a, b string
		want int
	}{
		{"v20261221-1019", "20261221-1019", 0},
		{"20261222-0000", "20261221-1019", 1},
		{"20261221-1019", "20261222-0000", -1},
		{"1.10.0", "1.9.9", 1},
		{"1.0.0", "1.0.0-beta", 1},
		{"dev", "20261221-1019", -1},
	}
	for _, с := range случаи {
		if got := СравнитьВерсии(с.a, с.b); got != с.want {
			t.Errorf("СравнитьВерсии(%q,%q)=%d, ожидалось %d", с.a, с.b, got, с.want)
		}
	}
	if !Новее("v20261222-0000", "20261221-1019") {
		t.Error("новая версия не распознана")
	}
	if Новее("20261221-1019", "20261221-1019") {
		t.Error("равная версия не должна считаться новой")
	}
	if Новее("20261222-0000", "dev") {
		t.Error("dev-сборка не должна автоматически обновляться")
	}
}

func TestНормализацияРепозиторияИНастроек(t *testing.T) {
	if got := НормализоватьРепозиторий("https://github.com/AoAnima/Graph1c.git"); got != "AoAnima/Graph1c" {
		t.Errorf("репозиторий %q", got)
	}
	н := НормализоватьНастройки(Настройки{})
	if н.Репозиторий != РепозиторийПоУмолчанию || н.Интервал != ИнтервалПоУмолчанию || н.ХранитьКопий != 1 {
		t.Errorf("настройки по умолчанию: %+v", н)
	}
}

func TestПоследнийРелизИКонтрольнаяСумма(t *testing.T) {
	хеш := strings.Repeat("a", 64)
	var сервер *httptest.Server
	сервер = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("нет Authorization: %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			_ = json.NewEncoder(w).Encode(Релиз{
				Тег: "v20261222-0000",
				URL: "https://github.com/o/r/releases/tag/v20261222-0000",
				Активы: []Актив{
					{ID: 1, Имя: "graph1c-20261222-0000.zip", URL: сервер.URL + "/asset/1"},
					{ID: 2, Имя: "graph1c-20261222-0000.zip.sha256", URL: сервер.URL + "/asset/2"},
				},
			})
		case "/asset/2":
			_, _ = w.Write([]byte(хеш + "  graph1c.zip\n"))
		default:
			t.Errorf("неожиданный путь %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer сервер.Close()

	клиент := &Клиент{Репозиторий: "o/r", Токен: "secret", БазовыйURL: сервер.URL}
	релиз, ошибка := клиент.ПоследнийРелиз(context.Background())
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if релиз.Версия() != "20261222-0000" {
		t.Fatalf("версия %q", релиз.Версия())
	}
	актив, ошибка := АктивПакета(релиз)
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if актив.Имя != "graph1c-20261222-0000.zip" {
		t.Fatalf("выбран актив %q", актив.Имя)
	}
	сумма, ошибка := КонтрольнаяСумма(context.Background(), клиент, релиз, актив)
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if сумма != хеш {
		t.Fatalf("сумма %q, ожидалось %q", сумма, хеш)
	}
}

func TestПоследнийРелизОшибкаБезТокена(t *testing.T) {
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer сервер.Close()
	клиент := &Клиент{Репозиторий: "o/r", БазовыйURL: сервер.URL}
	_, ошибка := клиент.ПоследнийРелиз(context.Background())
	if ошибка == nil || !strings.Contains(ошибка.Error(), "токен") {
		t.Fatalf("ожидалась подсказка про токен, получено: %v", ошибка)
	}
}

func TestСкачатьАктив(t *testing.T) {
	данные := []byte("zip-content")
	ожидаемый := sha256.Sum256(данные)
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/asset" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(данные)
	}))
	defer сервер.Close()
	клиент := &Клиент{Репозиторий: "o/r", БазовыйURL: сервер.URL}
	путь := filepath.Join(t.TempDir(), "a.zip")
	хеш, ошибка := клиент.СкачатьАктив(context.Background(), Актив{Имя: "a.zip", URL: сервер.URL + "/asset"}, путь)
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if хеш != hex.EncodeToString(ожидаемый[:]) {
		t.Fatalf("хеш %s", хеш)
	}
	получено, _ := os.ReadFile(путь)
	if !bytes.Equal(получено, данные) {
		t.Fatalf("скачано %q", получено)
	}
}

func TestБезопаснаяРаспаковкаИКореньПакета(t *testing.T) {
	путьZip := filepath.Join(t.TempDir(), "pkg.zip")
	буфер := &bytes.Buffer{}
	писарь := zip.NewWriter(буфер)
	файлы := map[string]string{
		"graph1c-1.0/bin/graph1c-runner.exe":                "runner",
		"graph1c-1.0/web/index.html":                        "<html>",
		"graph1c-1.0/migrations/service/0001_service.surql": "DEFINE TABLE x;",
		"graph1c-1.0/migrations/graph/0001_graph.surql":     "DEFINE TABLE y;",
	}
	for имя, содержимое := range файлы {
		w, ошибка := писарь.Create(имя)
		if ошибка != nil {
			t.Fatal(ошибка)
		}
		_, _ = w.Write([]byte(содержимое))
	}
	if ошибка := писарь.Close(); ошибка != nil {
		t.Fatal(ошибка)
	}
	if ошибка := os.WriteFile(путьZip, буфер.Bytes(), 0o644); ошибка != nil {
		t.Fatal(ошибка)
	}
	каталог := t.TempDir()
	if ошибка := РаспаковатьZipБезопасно(путьZip, каталог); ошибка != nil {
		t.Fatal(ошибка)
	}
	корень, ошибка := НайтиКореньПакета(каталог)
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if filepath.Base(корень) != "graph1c-1.0" {
		t.Fatalf("корень %q", корень)
	}

	вредный := filepath.Join(t.TempDir(), "evil.zip")
	буфер.Reset()
	писарь = zip.NewWriter(буфер)
	w, _ := писарь.Create("../evil.txt")
	_, _ = w.Write([]byte("x"))
	_ = писарь.Close()
	_ = os.WriteFile(вредный, буфер.Bytes(), 0o644)
	if ошибка := РаспаковатьZipБезопасно(вредный, t.TempDir()); ошибка == nil {
		t.Fatal("путь .. должен быть отвергнут")
	}
}

func TestПланИСтатус(t *testing.T) {
	каталог := t.TempDir()
	путьПлана := filepath.Join(каталог, "plan.json")
	план := План{
		ВерсияТекущая:    "1.0.0",
		ВерсияНовая:      "1.0.1",
		Тег:              "v1.0.1",
		КаталогУстановки: каталог,
		ИсполняемыйФайл:  filepath.Join(каталог, "bin", "graph1c-runner.exe"),
		Аргументы:        []string{"-tls"},
	}
	if ошибка := ЗаписатьПлан(путьПлана, план); ошибка != nil {
		t.Fatal(ошибка)
	}
	прочитан, ошибка := ПрочитатьПлан(путьПлана)
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if прочитан.ВерсияНовая != "1.0.1" || len(прочитан.Аргументы) != 1 || прочитан.Аргументы[0] != "-tls" {
		t.Fatalf("план прочитан неверно: %+v", прочитан)
	}
	путьСтатуса := filepath.Join(каталог, "status.json")
	if ошибка := ЗаписатьРезультат(путьСтатуса, РезультатОбновления{Статус: СтатусУспех, Куда: "1.0.1"}); ошибка != nil {
		t.Fatal(ошибка)
	}
	результат, есть := ПрочитатьРезультат(путьСтатуса)
	if !есть || результат.Статус != СтатусУспех || результат.КогдаUnix == 0 || результат.Время == "" {
		t.Fatalf("статус прочитан неверно: %+v (есть=%v)", результат, есть)
	}
}

func TestПовторЗапросаРелизаПриВременнойОшибке(t *testing.T) {
	var вызовов atomic.Int32
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if вызовов.Add(1) == 1 {
			http.Error(w, "temporary", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(Релиз{Тег: "v20261222-0000"})
	}))
	defer сервер.Close()
	клиент := &Клиент{
		Репозиторий: "o/r", БазовыйURL: сервер.URL,
		ЗадержкаПовтора: time.Millisecond,
	}
	релиз, ошибка := клиент.ПоследнийРелиз(context.Background())
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if релиз.Тег != "v20261222-0000" || вызовов.Load() != 2 {
		t.Fatalf("тег=%q вызовов=%d", релиз.Тег, вызовов.Load())
	}
}

func TestСлужбаСохраняетДоступноеОбновлениеПриСбое(t *testing.T) {
	хеш := strings.Repeat("c", 64)
	var сбой atomic.Bool
	var сервер *httptest.Server
	сервер = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if сбой.Load() {
			http.Error(w, "network down", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(Релиз{
			Тег: "v20261222-0000",
			Активы: []Актив{{
				ID: 7, Имя: "graph1c-20261222-0000.zip",
				URL: сервер.URL + "/asset/7", Digest: "sha256:" + хеш,
			}},
		})
	}))
	defer сервер.Close()
	служба := НоваяСлужба(ПараметрыСлужбы{
		Версия: "20261221-1019",
		Настройки: Настройки{
			Репозиторий: "o/r", Авто: false,
			БазовыйURLAPI: сервер.URL, ЗадержкаПовтора: time.Millisecond,
		},
		КаталогУстановки: t.TempDir(),
	})
	состояние, ошибка := служба.Проверить(context.Background())
	if ошибка != nil || !состояние.Available || состояние.State != "available" {
		t.Fatalf("первая проверка: состояние=%+v ошибка=%v", состояние, ошибка)
	}
	сбой.Store(true)
	состояние, ошибка = служба.Проверить(context.Background())
	if ошибка == nil {
		t.Fatal("ожидалась ошибка проверки при 503")
	}
	if !состояние.Available || состояние.State != "available" ||
		состояние.Latest != "20261222-0000" || состояние.Error == "" {
		t.Fatalf("доступное обновление потеряно после сбоя: %+v", состояние)
	}
}

func TestСлужбаПроверкаИЗапускОбновлятора(t *testing.T) {
	хеш := strings.Repeat("b", 64)
	var сервер *httptest.Server
	сервер = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/o/r/releases/latest" {
			_ = json.NewEncoder(w).Encode(Релиз{
				Тег: "v20261222-0000",
				URL: "https://github.com/o/r/releases/tag/v20261222-0000",
				Активы: []Актив{{
					ID: 7, Имя: "graph1c-20261222-0000.zip",
					URL: сервер.URL + "/asset/7", Digest: "sha256:" + хеш,
				}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer сервер.Close()

	корень := t.TempDir()
	bin := filepath.Join(корень, "bin")
	if ошибка := os.MkdirAll(bin, 0o755); ошибка != nil {
		t.Fatal(ошибка)
	}
	runnerExe := filepath.Join(bin, "graph1c-runner.exe")
	updaterExe := filepath.Join(bin, "graph1c-updater.exe")
	_ = os.WriteFile(runnerExe, []byte("runner"), 0o755)
	_ = os.WriteFile(updaterExe, []byte("updater"), 0o755)

	служба := НоваяСлужба(ПараметрыСлужбы{
		Версия: "20261221-1019",
		Настройки: Настройки{
			Репозиторий: "o/r", Токен: "secret", Авто: true,
			Интервал: time.Hour, РезервнаяКопия: true, ХранитьКопий: 1,
			БазовыйURLAPI: сервер.URL,
		},
		КаталогУстановки: корень,
		ИсполняемыйФайл:  runnerExe,
		РабочийКаталог:   корень,
		Аргументы:        []string{"-tls"},
		PID:              1234,
		КаталогДанных:    filepath.Join(корень, "data", "db"),
		АдресБД:          "127.0.0.1:1",
		URLПроверки:      "http://127.0.0.1:1/api/health",
	})
	var запусков atomic.Int32
	var аргументыЗапуска []string
	var окружениеЗапуска []string
	служба.запускФункции = func(exe, workDir string, args, env []string) error {
		запусков.Add(1)
		аргументыЗапуска = append([]string(nil), args...)
		окружениеЗапуска = append([]string(nil), env...)
		if _, ошибка := os.Stat(exe); ошибка != nil {
			return ошибка
		}
		return nil
	}

	состояние, ошибка := служба.Проверить(context.Background())
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if !состояние.Available || состояние.Latest != "20261222-0000" {
		t.Fatalf("состояние после проверки: %+v", состояние)
	}

	состояние, ошибка = служба.Установить(context.Background(), false)
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if запусков.Load() != 1 || !состояние.UpdateStarted || состояние.State != "installing" {
		t.Fatalf("обновлятор не запущен: запусков=%d состояние=%+v", запусков.Load(), состояние)
	}
	if len(аргументыЗапуска) != 2 || аргументыЗапуска[0] != "-plan" {
		t.Fatalf("аргументы обновлятора: %v", аргументыЗапуска)
	}
	найдено := false
	for _, строка := range окружениеЗапуска {
		if строка == "GRAPH1C_UPDATE_TOKEN=secret" {
			найдено = true
		}
	}
	if !найдено {
		t.Fatal("токен не передан обновлятору через окружение")
	}
	план, ошибка := ПрочитатьПлан(аргументыЗапуска[1])
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if план.ВерсияНовая != "20261222-0000" || план.SHA256 != хеш || план.Аргументы[0] != "-tls" {
		t.Fatalf("план: %+v", план)
	}
	if план.PID != 1234 || план.АдресБД != "127.0.0.1:1" || !план.ДелатьРезервнуюКопию {
		t.Fatalf("поля плана: %+v", план)
	}

	// После неудачной попытки автоматический запуск того же релиза приостановлен,
	// ручной (force=true) — разрешён.
	_ = ЗаписатьРезультат(план.ПутьСтатуса, РезультатОбновления{
		Статус: СтатусОткат, Куда: "20261222-0000", КогдаUnix: time.Now().Unix(), Сообщение: "сбой",
	})
	служба2 := НоваяСлужба(ПараметрыСлужбы{
		Версия: "20261221-1019",
		Настройки: Настройки{
			Репозиторий: "o/r", Токен: "secret", Авто: true, Интервал: time.Hour,
			БазовыйURLAPI: сервер.URL,
		},
		КаталогУстановки: корень, ИсполняемыйФайл: runnerExe, РабочийКаталог: корень,
		PID: 1234, КаталогДанных: filepath.Join(корень, "data", "db"),
	})
	служба2.запускФункции = func(exe, workDir string, args, env []string) error {
		запусков.Add(1)
		return nil
	}
	if _, ошибка := служба2.Установить(context.Background(), false); ошибка == nil ||
		!strings.Contains(ошибка.Error(), "приостановлена") {
		t.Fatalf("ожидалась приостановка автоустановки, получено: %v", ошибка)
	}
	до := запусков.Load()
	if _, ошибка := служба2.Установить(context.Background(), true); ошибка != nil {
		t.Fatal(ошибка)
	}
	if запусков.Load() != до+1 {
		t.Fatal("ручная установка должна обходить приостановку")
	}
}

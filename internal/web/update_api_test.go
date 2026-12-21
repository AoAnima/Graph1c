package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"graph1c/internal/selfupdate"
)

func TestAPIОбновлениеБезСлужбы(t *testing.T) {
	п := &Панель{}
	запрос := httptest.NewRequest(http.MethodGet, "/api/update", nil)
	ответ := httptest.NewRecorder()
	п.Обработчик().ServeHTTP(ответ, запрос)
	if ответ.Code != http.StatusOK {
		t.Fatalf("код %d: %s", ответ.Code, ответ.Body.String())
	}
	var данные map[string]any
	if ошибка := json.Unmarshal(ответ.Body.Bytes(), &данные); ошибка != nil {
		t.Fatal(ошибка)
	}
	if данные["enabled"] != false || данные["current"] == "" {
		t.Fatalf("ответ: %+v", данные)
	}
}

func TestAPIОбновлениеСоСлужбой(t *testing.T) {
	корень := t.TempDir()
	bin := filepath.Join(корень, "bin")
	if ошибка := os.MkdirAll(bin, 0o755); ошибка != nil {
		t.Fatal(ошибка)
	}
	runner := filepath.Join(bin, "graph1c-runner.exe")
	_ = os.WriteFile(runner, []byte("x"), 0o755)
	служба := selfupdate.НоваяСлужба(selfupdate.ПараметрыСлужбы{
		Версия: "1.2.3",
		Настройки: selfupdate.Настройки{
			Репозиторий: "o/r", Токен: "secret", Авто: true,
			Интервал: 10 * time.Minute, ИнтервалМинут: 10,
			РезервнаяКопия: true, ХранитьКопий: 1,
		},
		КаталогУстановки: корень,
		ИсполняемыйФайл:  runner,
		PID:              1,
	})
	п := &Панель{}
	п.настройки.Store(&состояниеНастроек{
		обновлениеАвто:           true,
		репозиторийОбновлений:    "o/r",
		токенОбновлений:          "secret",
		интервалОбновленийМинут:  10,
		резервнаяКопияОбновления: true,
		числоКопийОбновления:     1,
	})
	п.УстановитьОбновление(служба)
	запрос := httptest.NewRequest(http.MethodGet, "/api/update", nil)
	ответ := httptest.NewRecorder()
	п.Обработчик().ServeHTTP(ответ, запрос)
	if ответ.Code != http.StatusOK {
		t.Fatalf("код %d: %s", ответ.Code, ответ.Body.String())
	}
	var данные struct {
		Enabled         bool   `json:"enabled"`
		Current         string `json:"current"`
		Auto            bool   `json:"auto"`
		Repo            string `json:"repo"`
		HasToken        bool   `json:"hasToken"`
		IntervalMinutes int    `json:"intervalMinutes"`
		State           string `json:"state"`
	}
	if ошибка := json.Unmarshal(ответ.Body.Bytes(), &данные); ошибка != nil {
		t.Fatal(ошибка)
	}
	if !данные.Enabled || данные.Current != "1.2.3" || !данные.Auto || данные.Repo != "o/r" ||
		!данные.HasToken || данные.IntervalMinutes != 10 || данные.State != "idle" {
		t.Fatalf("ответ /api/update: %+v", данные)
	}
}

func TestНастройкиОбновленияТокенНеОтдаётся(t *testing.T) {
	каталог := t.TempDir()
	путьНастроек := filepath.Join(каталог, "graph1c-runner.settings.json")
	п := &Панель{путьНастроек: путьНастроек}
	п.настройки.Store(&состояниеНастроек{
		обновлениеАвто:           true,
		репозиторийОбновлений:    selfupdate.РепозиторийПоУмолчанию,
		интервалОбновленийМинут:  360,
		резервнаяКопияОбновления: true,
		числоКопийОбновления:     1,
	})
	тело := bytes.NewBufferString(`{
		"updateAuto": false,
		"updateRepo": "https://github.com/AoAnima/Graph1c.git",
		"updateToken": "secret-token",
		"updateIntervalMinutes": 90,
		"updateBackup": false,
		"updateBackupKeep": 2
	}`)
	запрос := httptest.NewRequest(http.MethodPost, "/api/settings", тело)
	ответ := httptest.NewRecorder()
	п.Обработчик().ServeHTTP(ответ, запрос)
	if ответ.Code != http.StatusOK {
		t.Fatalf("код %d: %s", ответ.Code, ответ.Body.String())
	}
	if strings.Contains(ответ.Body.String(), "secret-token") {
		t.Fatalf("токен утёк в ответ API: %s", ответ.Body.String())
	}
	var разбор struct {
		OK       bool            `json:"ok"`
		Settings json.RawMessage `json:"settings"`
	}
	if ошибка := json.Unmarshal(ответ.Body.Bytes(), &разбор); ошибка != nil {
		t.Fatal(ошибка)
	}
	if !разбор.OK {
		t.Fatalf("ответ: %s", ответ.Body.String())
	}
	var настройки НастройкиПанели
	if ошибка := json.Unmarshal(разбор.Settings, &настройки); ошибка != nil {
		t.Fatal(ошибка)
	}
	if настройки.АвтоОбновление() || настройки.РепозиторийОбновлений != "AoAnima/Graph1c" ||
		настройки.ИнтервалОбновленийМинут != 90 || настройки.РезервнаяКопияБД() ||
		настройки.ЧислоКопийОбновления != 2 || настройки.ТокенОбновлений != "" {
		t.Fatalf("публичные настройки: %+v", настройки)
	}
	текущие := п.текущиеНастройки()
	if текущие.токенОбновлений != "secret-token" || текущие.обновлениеАвто ||
		текущие.репозиторийОбновлений != "AoAnima/Graph1c" {
		t.Fatalf("состояние настроек: %+v", текущие)
	}
	сохранённые, ошибка := ПрочитатьНастройкиПанели(путьНастроек)
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	if сохранённые.ТокенОбновлений != "secret-token" || сохранённые.АвтоОбновление() {
		t.Fatalf("файл настроек: %+v", сохранённые)
	}

	// Очистка токена.
	запрос = httptest.NewRequest(http.MethodPost, "/api/settings", bytes.NewBufferString(`{"clearUpdateToken":true}`))
	ответ = httptest.NewRecorder()
	п.Обработчик().ServeHTTP(ответ, запрос)
	if ответ.Code != http.StatusOK {
		t.Fatalf("код очистки %d: %s", ответ.Code, ответ.Body.String())
	}
	сохранённые, _ = ПрочитатьНастройкиПанели(путьНастроек)
	if сохранённые.ТокенОбновлений != "" {
		t.Fatalf("токен не очищен: %+v", сохранённые)
	}
}

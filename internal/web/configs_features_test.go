package web

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"graph1c/internal/configs"
)

func собратьZipФайл(t *testing.T, файлы map[string]string) string {
	t.Helper()
	буфер := &bytes.Buffer{}
	писатель := zip.NewWriter(буфер)
	for имя, содержимое := range файлы {
		запись, ошибка := писатель.Create(имя)
		if ошибка != nil {
			t.Fatalf("zip create %s: %v", имя, ошибка)
		}
		if _, ошибка := запись.Write([]byte(содержимое)); ошибка != nil {
			t.Fatalf("zip write %s: %v", имя, ошибка)
		}
	}
	if ошибка := писатель.Close(); ошибка != nil {
		t.Fatalf("zip close: %v", ошибка)
	}
	путь := filepath.Join(t.TempDir(), "dump.zip")
	if ошибка := os.WriteFile(путь, буфер.Bytes(), 0o644); ошибка != nil {
		t.Fatalf("запись zip: %v", ошибка)
	}
	return путь
}

func TestПереименованиеКонфигурации(t *testing.T) {
	м, путь := newTestManager(t)
	до, _ := м.Получить("ut10")
	обновлённая, ошибка := м.Переименовать("ut10", "  УТ 10.3  ")
	if ошибка != nil {
		t.Fatalf("переименование: %v", ошибка)
	}
	if обновлённая.Название != "УТ 10.3" {
		t.Fatalf("название %q, ждали «УТ 10.3»", обновлённая.Название)
	}
	if обновлённая.ID != до.ID || обновлённая.Пространство != до.Пространство ||
		обновлённая.База != до.База || обновлённая.Выгрузка != до.Выгрузка {
		t.Fatalf("переименование затронуло другие поля: было %+v, стало %+v", до, обновлённая)
	}
	реестр, ошибка := configs.Прочитать(путь)
	if ошибка != nil {
		t.Fatal(ошибка)
	}
	вРеестре, есть := реестр.Найти("ut10")
	if !есть || вРеестре.Название != "УТ 10.3" {
		t.Fatalf("название не сохранилось в реестр: %+v", вРеестре)
	}
	if _, ошибка := м.Переименовать("ut10", "   "); ошибка == nil {
		t.Fatal("пустое название должно отклоняться")
	}
	if _, ошибка := м.Переименовать("нет-такой", "Имя"); ошибка == nil {
		t.Fatal("неизвестная конфигурация должна отклоняться")
	}

	// HTTP-обработчик возвращает обновлённую запись.
	п := &Панель{менеджерКонфигураций: м}
	тело := bytes.NewBufferString(`{"title":"Новое имя"}`)
	запрос := httptest.NewRequest(http.MethodPost, "/api/configs/ut10/rename", тело)
	ответ := httptest.NewRecorder()
	п.обработатьПереименоватьКонфигурацию(ответ, запрос, "ut10")
	if ответ.Code != http.StatusOK {
		t.Fatalf("код ответа %d: %s", ответ.Code, ответ.Body.String())
	}
	var разбор struct {
		OK     bool                 `json:"ok"`
		Config configs.Конфигурация `json:"config"`
	}
	if ошибка := json.Unmarshal(ответ.Body.Bytes(), &разбор); ошибка != nil {
		t.Fatal(ошибка)
	}
	if !разбор.OK || разбор.Config.Название != "Новое имя" {
		t.Fatalf("ответ переименования: %+v", разбор)
	}
}

func TestРаспаковкаАрхиваВыгрузки(t *testing.T) {
	zipПуть := собратьZipФайл(t, map[string]string{
		"dump/Configuration.xml":       "<Configuration/>",
		"dump/Documents/Заказ.xml":     "<Document/>",
		"dump/Documents/Ext/Object.bsl": "Процедура Тест()\nКонецПроцедуры",
	})
	каталог := t.TempDir()
	if ошибка := распаковатьZipБезопасно(zipПуть, каталог); ошибка != nil {
		t.Fatalf("распаковка: %v", ошибка)
	}
	корень, ошибка := найтиКореньВыгрузки(каталог)
	if ошибка != nil {
		t.Fatalf("поиск корня: %v", ошибка)
	}
	if filepath.Base(корень) != "dump" {
		t.Fatalf("корень %q, ждали папку dump", корень)
	}
	if _, ошибка := os.Stat(filepath.Join(корень, "Configuration.xml")); ошибка != nil {
		t.Fatalf("Configuration.xml не найден: %v", ошибка)
	}
}

func TestРаспаковкаАрхиваОтклоняетОпасныеПути(t *testing.T) {
	zipПуть := собратьZipФайл(t, map[string]string{
		"../evil.txt": "вред",
	})
	if ошибка := распаковатьZipБезопасно(zipПуть, t.TempDir()); ошибка == nil {
		t.Fatal("ожидалась ошибка на путь с ..")
	}
}

func TestКореньВыгрузкиНеНайден(t *testing.T) {
	zipПуть := собратьZipФайл(t, map[string]string{"readme.txt": "нет выгрузки"})
	каталог := t.TempDir()
	if ошибка := распаковатьZipБезопасно(zipПуть, каталог); ошибка != nil {
		t.Fatalf("распаковка: %v", ошибка)
	}
	if _, ошибка := найтиКореньВыгрузки(каталог); ошибка == nil ||
		!strings.Contains(ошибка.Error(), "Configuration.xml") {
		t.Fatalf("ожидалась ошибка про Configuration.xml, получили %v", ошибка)
	}
}

func TestОчисткаСтарыхРаспаковок(t *testing.T) {
	база := t.TempDir()
	старая := filepath.Join(база, "data", "dumps", "ut10", "20260101-000000")
	текущая := filepath.Join(база, "data", "dumps", "ut10", "20260102-000000", "dump")
	if ошибка := os.MkdirAll(старая, 0o755); ошибка != nil {
		t.Fatal(ошибка)
	}
	if ошибка := os.MkdirAll(текущая, 0o755); ошибка != nil {
		t.Fatal(ошибка)
	}
	м := &МенеджерКонфигураций{}
	м.очиститьСтарыеВыгрузки(текущая, func(string, ...any) {})
	if _, ошибка := os.Stat(старая); !os.IsNotExist(ошибка) {
		t.Fatalf("старая распаковка не удалена: %v", ошибка)
	}
	if _, ошибка := os.Stat(текущая); ошибка != nil {
		t.Fatalf("текущая распаковка удалена: %v", ошибка)
	}
}

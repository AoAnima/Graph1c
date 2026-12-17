package web

import (
	"path/filepath"
	"strings"
	"testing"

	"graph1c/internal/configs"
)

func newTestManager(t *testing.T) (*МенеджерКонфигураций, string) {
	t.Helper()
	путь := filepath.Join(t.TempDir(), configs.ИмяФайла)
	реестр := configs.Реестр{
		Версия: configs.ТекущаяВерсия,
		Конфигурации: []configs.Конфигурация{
			{ID: "ut10", Название: "УТ 10", Пространство: "ut10", База: "ut10", Выгрузка: "C:\\ut10"},
			{ID: "ut11", Название: "УТ 11", Пространство: "ut11", База: "ut11", Выгрузка: "C:\\ut11"},
		},
	}
	if err := configs.Сохранить(путь, реестр); err != nil {
		t.Fatal(err)
	}
	м, err := НовыйМенеджерКонфигураций(&configs.Файл{Путь: путь}, "127.0.0.1:8000", "root", "root", "C:\\по-умолчанию")
	if err != nil {
		t.Fatal(err)
	}
	return м, путь
}

func TestРазрешитьДляMCPБезIDПриНесколькихКонфигурациях(t *testing.T) {
	м, _ := newTestManager(t)
	_, _, err := м.РазрешитьДляMCP("")
	if err == nil {
		t.Fatal("ожидалась ошибка: config_id обязателен без флага по умолчанию")
	}
	for _, часть := range []string{"config_id", "ut10", "ut11"} {
		if !strings.Contains(err.Error(), часть) {
			t.Fatalf("в ошибке нет %q: %v", часть, err)
		}
	}
}

func TestРазрешитьДляMCPБерётКонфигурациюПоУмолчанию(t *testing.T) {
	м, _ := newTestManager(t)
	if err := м.УстановитьПоУмолчанию("ut11"); err != nil {
		t.Fatal(err)
	}
	if got := м.ПоУмолчанию(); got != "ut11" {
		t.Fatalf("флаг по умолчанию: %q", got)
	}
	// Активная для просмотра конфигурация не подменяет флаг «по умолчанию».
	if err := м.УстановитьАктивный("ut10"); err != nil {
		t.Fatal(err)
	}
	_, каталог, err := м.РазрешитьДляMCP("")
	if err != nil {
		t.Fatal(err)
	}
	if каталог != `C:\ut11` {
		t.Fatalf("без config_id ожидали ut11 (%q), получили %q", `C:\ut11`, каталог)
	}
	// Явный config_id важнее флага «по умолчанию».
	_, каталог, err = м.РазрешитьДляMCP("ut10")
	if err != nil {
		t.Fatal(err)
	}
	if каталог != `C:\ut10` {
		t.Fatalf("явный config_id не перекрыл умолчание: %q", каталог)
	}
}

func TestАктивнаяКонфигурацияНеЗаменяетУмолчаниеДляMCP(t *testing.T) {
	м, путь := newTestManager(t)
	if err := м.УстановитьАктивный("ut10"); err != nil {
		t.Fatal(err)
	}
	if got := м.Активный(); got != "ut10" {
		t.Fatalf("активная после выбора: %q", got)
	}
	if got := м.ПоУмолчанию(); got != "" {
		t.Fatalf("выбор в сайдбаре назначил конфигурацию по умолчанию: %q", got)
	}
	_, _, err := м.РазрешитьДляMCP("")
	if err == nil || !strings.Contains(err.Error(), "config_id") {
		t.Fatalf("MCP без config_id должен падать без флага по умолчанию: %v", err)
	}

	if err := м.УстановитьПоУмолчанию("ut11"); err != nil {
		t.Fatal(err)
	}
	if got := м.Активный(); got != "ut10" {
		t.Fatalf("установка флага сменила активную конфигурацию: %q", got)
	}
	реестр, err := configs.Прочитать(путь)
	if err != nil {
		t.Fatal(err)
	}
	if реестр.ПоУмолчанию != "ut11" {
		t.Fatalf("флаг по умолчанию не сохранён в реестр: %q", реестр.ПоУмолчанию)
	}
	// Переключение просмотра не перезаписывает сохранённый флаг.
	if err := м.УстановитьАктивный("ut10"); err != nil {
		t.Fatal(err)
	}
	реестр, err = configs.Прочитать(путь)
	if err != nil {
		t.Fatal(err)
	}
	if реестр.ПоУмолчанию != "ut11" {
		t.Fatalf("выбор активной изменил сохранённый флаг: %q", реестр.ПоУмолчанию)
	}
}

func TestУмолчаниеMCPПереживаетПерезапуск(t *testing.T) {
	м, путь := newTestManager(t)
	if err := м.УстановитьПоУмолчанию("ut11"); err != nil {
		t.Fatal(err)
	}
	// Новый менеджер читает тот же реестр — как после перезапуска сервиса.
	перезапущенный, err := НовыйМенеджерКонфигураций(
		&configs.Файл{Путь: путь}, "127.0.0.1:8000", "root", "root", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := перезапущенный.ПоУмолчанию(); got != "ut11" {
		t.Fatalf("после перезапуска по умолчанию: %q", got)
	}
	_, каталог, err := перезапущенный.РазрешитьДляMCP("")
	if err != nil {
		t.Fatal(err)
	}
	if каталог != `C:\ut11` {
		t.Fatalf("после перезапуска без config_id: %q", каталог)
	}
}

func TestОчисткаУмолчанияВозвращаетОшибкуСписка(t *testing.T) {
	м, путь := newTestManager(t)
	if err := м.УстановитьПоУмолчанию("ut11"); err != nil {
		t.Fatal(err)
	}
	if err := м.УстановитьПоУмолчанию(""); err != nil {
		t.Fatal(err)
	}
	if got := м.ПоУмолчанию(); got != "" {
		t.Fatalf("флаг не очищен: %q", got)
	}
	реестр, err := configs.Прочитать(путь)
	if err != nil {
		t.Fatal(err)
	}
	if реестр.ПоУмолчанию != "" {
		t.Fatalf("очистка не сохранена в реестр: %q", реестр.ПоУмолчанию)
	}
	_, _, err = м.РазрешитьДляMCP("")
	if err == nil || !strings.Contains(err.Error(), "config_id") ||
		!strings.Contains(err.Error(), "ut10") || !strings.Contains(err.Error(), "ut11") {
		t.Fatalf("ожидалась ошибка со списком id: %v", err)
	}
}

func TestРазрешитьДляMCPСID(t *testing.T) {
	м, _ := newTestManager(t)
	клиент, каталог, err := м.РазрешитьДляMCP("ut11")
	if err != nil {
		t.Fatal(err)
	}
	if клиент == nil {
		t.Fatal("хранилище не создано")
	}
	if каталог != "C:\\ut11" {
		t.Fatalf("каталог выгрузки: %q", каталог)
	}
	if _, _, err := м.РазрешитьДляMCP("нет-такой"); err == nil {
		t.Fatal("ожидалась ошибка о неизвестной конфигурации")
	}
}

func TestСтатусЗадачиКопируетЖурнал(t *testing.T) {
	м, _ := newTestManager(t)
	задача := &СтатусЗадачи{ID: "task-1", ConfigID: "ut10", Вид: "build", Состояние: "running"}
	м.мьютекс.Lock()
	м.задачи[задача.ID] = задача
	м.последняяПоКонфигу[задача.ConfigID] = задача
	задача.Log = append(задача.Log, "первая строка")
	м.мьютекс.Unlock()

	статус, ok := м.СтатусЗадачи(задача.ID)
	if !ok || len(статус.Log) != 1 || статус.Log[0] != "первая строка" {
		t.Fatalf("журнал в статусе: %+v, %v", статус, ok)
	}
	м.мьютекс.Lock()
	задача.Log[0] = "изменено после копирования"
	м.мьютекс.Unlock()
	if статус.Log[0] != "первая строка" {
		t.Fatalf("копия журнала изменилась вместе с оригиналом: %q", статус.Log[0])
	}
}

func TestДобавлениеПодставляетВыгрузкуПоУмолчанию(t *testing.T) {
	м, _ := newTestManager(t)
	к, err := м.Добавить(configs.Конфигурация{ID: "ut12", Название: "УТ 12"})
	if err != nil {
		t.Fatal(err)
	}
	if к.Пространство != "ut12" || к.База != "ut12" {
		t.Fatalf("умолчания не подставлены: %+v", к)
	}
	if к.Выгрузка != "C:\\по-умолчанию" {
		t.Fatalf("выгрузка по умолчанию не подставлена: %q", к.Выгрузка)
	}
	if err := м.УстановитьАктивный("ut12"); err != nil {
		t.Fatal(err)
	}
	if инициал, err := м.РазрешитьID(""); err != nil || инициал != "ut12" {
		t.Fatalf("активная конфигурация: %q, %v", инициал, err)
	}
}

func TestСлужебноеПространствоЗащищено(t *testing.T) {
	м, _ := newTestManager(t)
	if _, err := м.Добавить(configs.Конфигурация{ID: "graph1c"}); err == nil {
		t.Fatal("добавлена конфигурация с ID graph1c")
	}
	if _, err := м.Добавить(configs.Конфигурация{ID: "ut12", Пространство: "graph1c"}); err == nil {
		t.Fatal("добавлена конфигурация в служебном пространстве graph1c")
	}
	if _, err := м.Изменить(configs.Конфигурация{ID: "ut10", Пространство: "graph1c"}); err == nil {
		t.Fatal("существующая конфигурация перенесена в graph1c")
	}
	к, есть := м.Получить("ut10")
	if !есть || к.Пространство != "ut10" {
		t.Fatalf("отклонённая правка испортила реестр: %+v, %v", к, есть)
	}
}

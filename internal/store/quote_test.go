package store

// Q-03/A-05: разбор ответа и экранирование. Ошибки здесь не видны в обычной
// работе: запрос «успешно» возвращает пустоту, а значение с кавычкой молча
// ломает вставку на середине.

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// ответТела собирает HTTP-ответ с заданным телом.
func ответТела(тело string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(тело)),
	}
}

// TestКавычка проверяет порядок экранирования: сперва обратные слэши, потом
// кавычки. Обратный порядок ломает значение, где кавычка стоит за слэшем.
func TestКавычка(t *testing.T) {
	случаи := []struct {
		вход string
		ждём string
	}{
		{"простое", "'простое'"},
		{"a'b", `'a\'b'`},
		{`a\b`, `'a\\b'`},
		{`a\'b`, `'a\\\'b'`}, // сперва слэш, потом кавычка
		{"", "''"},
		{"имя с пробелом", "'имя с пробелом'"},
	}
	for _, с := range случаи {
		if получили := Кавычка(с.вход); получили != с.ждём {
			t.Errorf("Кавычка(%q) = %s, ждали %s", с.вход, получили, с.ждём)
		}
	}
}

// TestИдентификатор проверяет экранирование имён пространств и баз: дефис без
// обратных кавычек SurrealDB разбирает как вычитание.
func TestИдентификатор(t *testing.T) {
	случаи := []struct {
		вход string
		ждём string
	}{
		{"ut10", "`ut10`"},
		{"ut10-1512", "`ut10-1512`"},
		{"a_b", "`a_b`"},
		{"a`b", "`a\\`b`"},
		{`a\b`, "`a\\\\b`"},
		{`a\` + "`" + `b`, "`a\\\\\\`b`"},
	}
	for _, с := range случаи {
		if получили := Идентификатор(с.вход); получили != с.ждём {
			t.Errorf("Идентификатор(%q) = %s, ждали %s", с.вход, получили, с.ждём)
		}
	}
}

// TestЗначениеНаNullВозвращаетОшибку: пустой result — это не успех. Иначе
// загрузка считает, что записала данные, которых нет.
func TestЗначениеНаNullВозвращаетОшибку(t *testing.T) {
	к := Создать("http://example.invalid", "root", "root", "ns", "db")
	к.http = &http.Client{Transport: функцияТранспорта(func(r *http.Request) (*http.Response, error) {
		return ответSurreal("null"), nil
	})}

	var куда []map[string]any
	err := к.ЗначениеКонтекст(context.Background(), "SELECT 1;", &куда)
	if err == nil {
		t.Fatal("null принят за успешный ответ")
	}
	if ВидОшибки(err) != СбойБазы {
		t.Errorf("класс ошибки %v, ожидался СбойБазы", ВидОшибки(err))
	}
	if !strings.Contains(err.Error(), "пусто") {
		t.Errorf("причина не объяснена: %q", err)
	}
}

// TestЗначениеНаПустомМассиве: пустой массив — законный ответ (записей нет),
// в отличие от null.
func TestЗначениеНаПустомМассиве(t *testing.T) {
	к := Создать("http://example.invalid", "root", "root", "ns", "db")
	к.http = &http.Client{Transport: функцияТранспорта(func(r *http.Request) (*http.Response, error) {
		return ответSurreal("[]"), nil
	})}

	var куда []map[string]any
	if err := к.ЗначениеКонтекст(context.Background(), "SELECT 1;", &куда); err != nil {
		t.Fatalf("пустой массив отвергнут: %v", err)
	}
	if len(куда) != 0 {
		t.Fatalf("в срез записалось %d элементов", len(куда))
	}
}

// TestСтатусERRПроваливаетЗапрос: HTTP 200 с status ERR — это ошибка базы, а не
// успешный ответ. Иначе оператор молча пропускается.
func TestСтатусERRПроваливаетЗапрос(t *testing.T) {
	к := Создать("http://example.invalid", "root", "root", "ns", "db")
	к.http = &http.Client{Transport: функцияТранспорта(func(r *http.Request) (*http.Response, error) {
		return ответТела(`[{"status":"ERR","result":{"information":"таблица не найдена"}}]`), nil
	})}

	var куда []map[string]any
	err := к.ЗначениеКонтекст(context.Background(), "SELECT 1;", &куда)
	if err == nil {
		t.Fatal("статус ERR принят за успех")
	}
	if ВидОшибки(err) != СбойБазы {
		t.Errorf("класс ошибки %v, ожидался СбойБазы", ВидОшибки(err))
	}
	if !strings.Contains(err.Error(), "таблица не найдена") {
		t.Errorf("причина из ответа потеряна: %q", err)
	}
}

// TestПустойОтветОператоровОшибка: сервер принял запрос, но не вернул ни одного
// оператора — это сбой, а не «ничего не найдено».
func TestПустойОтветОператоровОшибка(t *testing.T) {
	к := Создать("http://example.invalid", "root", "root", "ns", "db")
	к.http = &http.Client{Transport: функцияТранспорта(func(r *http.Request) (*http.Response, error) {
		return ответТела(`[]`), nil
	})}

	var куда []map[string]any
	err := к.ЗначениеКонтекст(context.Background(), "SELECT 1;", &куда)
	if err == nil {
		t.Fatal("пустой ответ принят за успех")
	}
	if !strings.Contains(err.Error(), "операторов") {
		t.Errorf("причина не объяснена: %q", err)
	}
}

package main

// Проверки stdio-обёртки: на любой сбой транспорта клиент получает JSON-RPC-
// ошибку с исходным id за конечное время; уведомления ответа не получают;
// повторяются только идемпотентные чтения и только при обрыве соединения.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// транспортФункция подменяет сеть, чтобы точно управлять числом попыток.
type транспортФункция func(*http.Request) (*http.Response, error)

func (ф транспортФункция) RoundTrip(r *http.Request) (*http.Response, error) {
	return ф(r)
}

// ответJSON собирает успешный HTTP-ответ SurrealDB-подобного сервера.
func ответJSON(тело string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(тело)),
	}
}

// разобратьОшибку читает JSON-RPC-ошибку из вывода обёртки.
func разобратьОшибку(t *testing.T, вывод []byte) struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   struct {
		Code    int               `json:"code"`
		Message string            `json:"message"`
		Data    map[string]string `json:"data"`
	} `json:"error"`
} {
	t.Helper()
	var ответ struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   struct {
			Code    int               `json:"code"`
			Message string            `json:"message"`
			Data    map[string]string `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(вывод, &ответ); err != nil {
		t.Fatalf("ответ не разобран: %v: %s", err, вывод)
	}
	if ответ.JSONRPC != "2.0" || ответ.Error.Message == "" {
		t.Fatalf("это не JSON-RPC-ошибка: %s", вывод)
	}
	return ответ
}

// Сервер принял соединение и не отвечает: обёртка обязана вернуть ошибку за
// конечное время, а не ждать, пока клиент прервёт вызов вручную.
func TestСерверПринялИНеОтвечает(t *testing.T) {
	// Тело дочитывается, а обработчик освобождается до закрытия сервера:
	// иначе Close() ждёт его и тест выглядит как зависание.
	освободить := make(chan struct{})
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-освободить
	}))
	defer сервер.Close()
	defer close(освободить)

	клиент := &http.Client{Timeout: 150 * time.Millisecond}
	сообщение := []byte(`{"jsonrpc":"2.0","id":7,"method":"help_search","params":{"q":"x"}}`)
	var вывод bytes.Buffer

	начало := time.Now()
	ошибка := обработатьСтроку(клиент, сервер.URL, сообщение, &вывод, 2)
	прошло := time.Since(начало)

	if прошло > 3*time.Second {
		t.Fatalf("обёртка ждала слишком долго: %s", прошло)
	}
	ответ := разобратьОшибку(t, вывод.Bytes())
	if string(ответ.ID) != "7" {
		t.Errorf("id ответа %s, ожидался 7", ответ.ID)
	}
	if ответ.Error.Data["kind"] != "timeout" {
		t.Errorf("класс ошибки %q, ожидался timeout", ответ.Error.Data["kind"])
	}
	if !strings.Contains(ответ.Error.Message, "не ответил") {
		t.Errorf("в тексте нет объяснения таймаута: %q", ответ.Error.Message)
	}
	// Ошибка транспорта параллельно уходит в stderr — это нормально.
	_ = ошибка
}

// Сервер закрыл соединение: tools/call не повторяется, клиент сразу получает
// понятную ошибку с исходным id.
func TestСерверЗакрылСоединение(t *testing.T) {
	var попыток int32
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&попыток, 1)
		соединение, _, ошибка := w.(http.Hijacker).Hijack()
		if ошибка != nil {
			t.Errorf("hijack: %v", ошибка)
			return
		}
		_ = соединение.Close()
	}))
	defer сервер.Close()

	клиент := &http.Client{Timeout: 2 * time.Second}
	сообщение := []byte(`{"jsonrpc":"2.0","id":"abc","method":"tools/call",` +
		`"params":{"name":"help_search","arguments":{"q":"x"}}}`)
	var вывод bytes.Buffer

	if ошибка := обработатьСтроку(клиент, сервер.URL, сообщение, &вывод, 2); ошибка != nil {
		t.Logf("ошибка транспорта для stderr: %v", ошибка)
	}
	ответ := разобратьОшибку(t, вывод.Bytes())
	if string(ответ.ID) != `"abc"` {
		t.Errorf("id ответа %s, ожидался \"abc\"", ответ.ID)
	}
	if ответ.Error.Data["kind"] != "connection" {
		t.Errorf("класс ошибки %q, ожидался connection", ответ.Error.Data["kind"])
	}
	if !strings.Contains(ответ.Error.Message, "оборвано") &&
		!strings.Contains(ответ.Error.Message, "связаться") {
		t.Errorf("текст не объясняет обрыв: %q", ответ.Error.Message)
	}
	if попыток != 1 {
		t.Errorf("tools/call отправлен %d раз, ожидался 1", попыток)
	}
}

// Runner перезапущен: соединение отклонено. Обёртка делает ограниченное число
// попыток и возвращает ошибку, а не висит и не повторяет бесконечно.
func TestRunnerНедоступен(t *testing.T) {
	слушатель, ошибка := net.Listen("tcp", "127.0.0.1:0")
	if ошибка != nil {
		t.Fatalf("не удалось занять порт: %v", ошибка)
	}
	адрес := "http://" + слушатель.Addr().String() + "/mcp"
	_ = слушатель.Close()

	клиент := &http.Client{Timeout: 2 * time.Second}
	сообщение := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	var вывод bytes.Buffer

	начало := time.Now()
	_ = обработатьСтроку(клиент, адрес, сообщение, &вывод, 2)
	прошло := time.Since(начало)
	if прошло > 5*time.Second {
		t.Fatalf("повторы заняли слишком много времени: %s", прошло)
	}
	ответ := разобратьОшибку(t, вывод.Bytes())
	if ответ.Error.Data["kind"] != "connection" {
		t.Errorf("класс ошибки %q, ожидался connection", ответ.Error.Data["kind"])
	}
	if !strings.Contains(ответ.Error.Message, "недоступен") {
		t.Errorf("текст не говорит, что runner не запущен: %q", ответ.Error.Message)
	}
}

// Уведомление без id не получает ответа даже при полностью недоступном
// сервере: писать в stdout в этом случае запрещено спецификацией.
func TestУведомлениеБезОтветаПриОбрыве(t *testing.T) {
	клиент := &http.Client{Transport: транспортФункция(func(r *http.Request) (*http.Response, error) {
		return nil, io.EOF
	})}
	сообщение := []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	var вывод bytes.Buffer

	ошибка := обработатьСтроку(клиент, "http://example.invalid/mcp", сообщение, &вывод, 2)
	if ошибка == nil {
		t.Error("ошибка не передана в stderr")
	}
	if вывод.Len() != 0 {
		t.Errorf("на уведомление написан ответ: %s", вывод.String())
	}
}

// Идемпотентное чтение повторяется после обрыва и доходит до второй попытки.
func TestЧтениеПовторяетсяПослеОбрыва(t *testing.T) {
	var попыток int32
	успех := `{"jsonrpc":"2.0","id":1,"result":{}}`
	клиент := &http.Client{Transport: транспортФункция(func(r *http.Request) (*http.Response, error) {
		if atomic.AddInt32(&попыток, 1) == 1 {
			return nil, io.EOF
		}
		return ответJSON(успех), nil
	})}
	сообщение := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	var вывод bytes.Buffer

	if ошибка := обработатьСтроку(клиент, "http://example.invalid/mcp", сообщение, &вывод, 2); ошибка != nil {
		t.Fatalf("чтение не пережило обрыв: %v", ошибка)
	}
	if попыток != 2 {
		t.Fatalf("попыток %d, ожидалось 2", попыток)
	}
	if вывод.String() != успех+"\n" {
		t.Errorf("ответ не передан как есть: %q", вывод.String())
	}
}

// Число повторов ограничено: бесконечного цикла нет, клиент получает ошибку.
func TestПовторыОграничены(t *testing.T) {
	var попыток int32
	клиент := &http.Client{Transport: транспортФункция(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&попыток, 1)
		return nil, errors.New("сеть недоступна")
	})}
	сообщение := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	var вывод bytes.Buffer

	_ = обработатьСтроку(клиент, "http://example.invalid/mcp", сообщение, &вывод, 2)
	if попыток != 3 {
		t.Errorf("попыток %d, ожидалось 3 (1 + 2 повтора)", попыток)
	}
	разобратьОшибку(t, вывод.Bytes())
}

// Пустой ответ сервера на запрос — тоже ошибка: клиент не должен решить, что
// инструмент отработал молча.
func TestПустойОтветЭтоОшибка(t *testing.T) {
	клиент := &http.Client{Transport: транспортФункция(func(r *http.Request) (*http.Response, error) {
		return ответJSON(""), nil
	})}
	сообщение := []byte(`{"jsonrpc":"2.0","id":5,"method":"tools/call",` +
		`"params":{"name":"cfg_object_find","arguments":{}}}`)
	var вывод bytes.Buffer

	_ = обработатьСтроку(клиент, "http://example.invalid/mcp", сообщение, &вывод, 0)
	ответ := разобратьОшибку(t, вывод.Bytes())
	if ответ.Error.Data["kind"] != "empty" {
		t.Errorf("класс ошибки %q, ожидался empty", ответ.Error.Data["kind"])
	}
}

// Неразобранный JSON получает ответ с id null: клиент хотя бы видит, что
// сообщение отвергнуто, а не молчание.
func TestНеразобранныйJSON(t *testing.T) {
	клиент := &http.Client{Transport: транспортФункция(func(r *http.Request) (*http.Response, error) {
		t.Fatal("запрос с битым JSON не должен уходить на сервер")
		return nil, nil
	})}
	var вывод bytes.Buffer

	_ = обработатьСтроку(клиент, "http://example.invalid/mcp", []byte("не json"), &вывод, 0)
	ответ := разобратьОшибку(t, вывод.Bytes())
	if string(ответ.ID) != "null" {
		t.Errorf("id ответа %s, ожидался null", ответ.ID)
	}
	if ответ.Error.Code != кодОшибкиРазбора {
		t.Errorf("код ошибки %d, ожидался %d", ответ.Error.Code, кодОшибкиРазбора)
	}
}

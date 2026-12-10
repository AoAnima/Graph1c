package mcp

// Проверки надёжности MCP-сервера: обработчик, который не уважает контекст, не
// должен держать клиента дольше per-tool таймаута; отмена клиента возвращает
// ответ сразу; уведомления не получают ответа.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// разобратьОтвет достаёт результат или ошибку JSON-RPC из ответа сервера.
func разобратьОтвет(t *testing.T, данные []byte) struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  *ToolResult     `json:"result"`
	Error   *responseError  `json:"error"`
} {
	t.Helper()
	var ответ struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  *ToolResult     `json:"result"`
		Error   *responseError  `json:"error"`
	}
	if err := json.Unmarshal(данные, &ответ); err != nil {
		t.Fatalf("ответ не разобран: %v: %s", err, данные)
	}
	return ответ
}

// вызвать отправляет tools/call и возвращает разобранный ответ.
func вызвать(t *testing.T, ctx context.Context, s *Server, id, имя string) (
	[]byte, struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  *ToolResult     `json:"result"`
		Error   *responseError  `json:"error"`
	},
) {
	t.Helper()
	сообщение := []byte(`{"jsonrpc":"2.0","id":` + id +
		`,"method":"tools/call","params":{"name":"` + имя + `","arguments":{}}}`)
	данные, уведомление, ошибка := s.ОбработатьСообщение(ctx, сообщение)
	if ошибка != nil {
		t.Fatalf("ОбработатьСообщение: %v", ошибка)
	}
	if уведомление {
		t.Fatal("запрос с id принят за уведомление")
	}
	return данные, разобратьОтвет(t, данные)
}

// Обработчик игнорирует ctx и блокируется: клиент обязан получить ошибку
// таймаута за конечное время, а не ждать, пока обработчик проснётся.
func TestCallToolТаймаутНезависитОтОбработчика(t *testing.T) {
	освободить := make(chan struct{})
	defer close(освободить)

	s := &Server{Tools: []*Tool{{
		Name:    "медленный",
		Timeout: 120 * time.Millisecond,
		Handler: func(ctx context.Context, args map[string]any) (*ToolResult, error) {
			// Нарочно не смотрим на ctx: это страховка от старого кода,
			// который ещё не научился отменяться.
			<-освободить
			return TextResult("поздний ответ"), nil
		},
	}}}

	начало := time.Now()
	_, ответ := вызвать(t, context.Background(), s, "7", "медленный")
	прошло := time.Since(начало)

	if прошло > 3*time.Second {
		t.Fatalf("таймаут сработал слишком поздно: %s", прошло)
	}
	if ответ.Result == nil || !ответ.Result.IsError {
		t.Fatalf("ожидался результат с isError, получено: %+v", ответ.Result)
	}
	текст := текстРезультата(ответ.Result)
	if !strings.Contains(текст, "не ответил за") {
		t.Errorf("в тексте нет объяснения таймаута: %q", текст)
	}
	if !strings.Contains(текст, "120ms") {
		t.Errorf("в тексте нет длительности таймаута: %q", текст)
	}
	if string(ответ.ID) != "7" {
		t.Errorf("id ответа %s, ожидался 7", ответ.ID)
	}
}

// Отмена родительского контекста (клиент закрыл соединение) возвращает ответ
// сразу, не дожидаясь обработчика.
func TestCallToolОтменаКлиента(t *testing.T) {
	освободить := make(chan struct{})
	defer close(освободить)

	s := &Server{Tools: []*Tool{{
		Name: "медленный",
		Handler: func(ctx context.Context, args map[string]any) (*ToolResult, error) {
			<-освободить
			return TextResult("поздний ответ"), nil
		},
	}}}

	ctx, отмена := context.WithCancel(context.Background())
	отмена()

	начало := time.Now()
	_, ответ := вызвать(t, ctx, s, `"abc"`, "медленный")
	if прошло := time.Since(начало); прошло > time.Second {
		t.Fatalf("отмена не сработала мгновенно: %s", прошло)
	}
	if ответ.Result == nil || !ответ.Result.IsError {
		t.Fatalf("ожидался результат с isError, получено: %+v", ответ.Result)
	}
	if текст := текстРезультата(ответ.Result); !strings.Contains(текст, "отменён") {
		t.Errorf("в тексте нет упоминания отмены: %q", текст)
	}
}

// Обычный успешный вызов не меняется: результат приходит как есть.
func TestCallToolУспешныйВызов(t *testing.T) {
	s := &Server{Tools: []*Tool{{
		Name: "быстрый",
		Handler: func(ctx context.Context, args map[string]any) (*ToolResult, error) {
			return TextResult("готово"), nil
		},
	}}}

	_, ответ := вызвать(t, context.Background(), s, "1", "быстрый")
	if ответ.Error != nil {
		t.Fatalf("неожиданная ошибка JSON-RPC: %+v", ответ.Error)
	}
	if ответ.Result == nil || ответ.Result.IsError {
		t.Fatalf("ожидался успешный результат: %+v", ответ.Result)
	}
	if текст := текстРезультата(ответ.Result); текст != "готово" {
		t.Errorf("текст результата %q, ожидался «готово»", текст)
	}
}

// Ошибка обработчика превращается в isError, а context.DeadlineExceeded — в
// понятное объяснение таймаута, а не в сырой текст ошибки.
func TestCallToolОшибкиОбработчика(t *testing.T) {
	s := &Server{Tools: []*Tool{
		{
			Name: "сбой",
			Handler: func(ctx context.Context, args map[string]any) (*ToolResult, error) {
				return nil, errors.New("база недоступна")
			},
		},
		{
			Name: "дедлайн",
			Handler: func(ctx context.Context, args map[string]any) (*ToolResult, error) {
				return nil, context.DeadlineExceeded
			},
		},
	}}

	_, ответ := вызвать(t, context.Background(), s, "1", "сбой")
	if ответ.Result == nil || !ответ.Result.IsError {
		t.Fatalf("ожидался isError: %+v", ответ.Result)
	}
	if текст := текстРезультата(ответ.Result); !strings.Contains(текст, "база недоступна") {
		t.Errorf("текст ошибки потерян: %q", текст)
	}

	_, ответ = вызвать(t, context.Background(), s, "2", "дедлайн")
	if ответ.Result == nil || !ответ.Result.IsError {
		t.Fatalf("ожидался isError: %+v", ответ.Result)
	}
	if текст := текстРезультата(ответ.Result); !strings.Contains(текст, "не ответил за") {
		t.Errorf("дедлайн не объяснён: %q", текст)
	}
}

// Неизвестный метод — ошибка JSON-RPC method not found с исходным id, а не
// молчаливый пустой успех: клиент должен понимать, что метод не поддержан.
func TestНеизвестныйМетод(t *testing.T) {
	s := &Server{}
	сообщение := []byte(`{"jsonrpc":"2.0","id":"77","method":"tools/unknown","params":{}}`)
	данные, уведомление, ошибка := s.ОбработатьСообщение(context.Background(), сообщение)
	if ошибка != nil {
		t.Fatalf("ОбработатьСообщение: %v", ошибка)
	}
	if уведомление {
		t.Fatal("запрос с id принят за уведомление")
	}
	ответ := разобратьОтвет(t, данные)
	if ответ.Error == nil {
		t.Fatalf("неизвестный метод не дал ошибки: %s", данные)
	}
	if ответ.Error.Code != codeMethodNotFound {
		t.Errorf("код %d, ожидался %d", ответ.Error.Code, codeMethodNotFound)
	}
	if string(ответ.ID) != `"77"` {
		t.Errorf("id ответа %s, ожидался \"77\"", ответ.ID)
	}
	if !strings.Contains(ответ.Error.Message, "tools/unknown") {
		t.Errorf("в тексте нет имени метода: %q", ответ.Error.Message)
	}
}

// Уведомление без id не получает ответа, даже если инструмент есть.
func TestУведомлениеБезОтвета(t *testing.T) {
	s := &Server{Tools: []*Tool{{
		Name: "быстрый",
		Handler: func(ctx context.Context, args map[string]any) (*ToolResult, error) {
			return TextResult("готово"), nil
		},
	}}}
	сообщение := []byte(`{"jsonrpc":"2.0","method":"tools/call",` +
		`"params":{"name":"быстрый","arguments":{}}}`)
	данные, уведомление, ошибка := s.ОбработатьСообщение(context.Background(), сообщение)
	if ошибка != nil {
		t.Fatalf("ОбработатьСообщение: %v", ошибка)
	}
	if !уведомление {
		t.Error("уведомление не распознано")
	}
	if len(данные) != 0 {
		t.Errorf("на уведомление написан ответ: %s", данные)
	}
}

// текстРезультата склеивает текстовые элементы ответа.
func текстРезультата(р *ToolResult) string {
	var части []string
	for _, c := range р.Content {
		части = append(части, c.Text)
	}
	return strings.Join(части, "\n")
}

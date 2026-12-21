package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"graph1c/internal/neterr"
)

// Коды JSON-RPC 2.0. Разбор и внутренняя ошибка — единственные, которые нужны
// обёртке: остальное приходит готовым ответом от graph1c-runner.
const (
	кодОшибкиРазбора    = -32700
	кодВнутреннейОшибки = -32603
)

// сообщениеJSON — минимум полей, нужный обёртке: id для ответа и method для
// решения, можно ли повторять запрос.
type сообщениеJSON struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
}

// ошибкаОбмена — сбой транспорта с классом. Класс нужен и для текста клиенту,
// и для политики повторов: таймауты и ошибки базы не повторяются.
type ошибкаОбмена struct {
	вид     string // timeout | connection | response | http | request
	текст   string
	причина error
}

func (о *ошибкаОбмена) Error() string { return о.текст }

func (о *ошибкаОбмена) Unwrap() error { return о.причина }

// ответОшибки — JSON-RPC-ответ с ошибкой, который обёртка обязана отдать
// клиенту вместо молчания. Раньше при обрыве или таймауте сообщение уходило
// только в stderr, а клиент ждал ответ до ручного прерывания.
type ответОшибки struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   struct {
		Code    int               `json:"code"`
		Message string            `json:"message"`
		Data    map[string]string `json:"data,omitempty"`
	} `json:"error"`
}

// main запускает тонкую stdio-обёртку MCP.
// Обёртка читает JSON-RPC сообщения из stdin и пересылает их в MCP HTTP endpoint
// запущенного graph1c-runner.exe, а ответ пишет в stdout.
func main() {
	адрес := flag.String("url", "http://127.0.0.1:8099/mcp", "URL MCP HTTP endpoint сервиса graph1c-runner")
	таймаут := flag.Duration("timeout", 60*time.Second,
		"таймаут HTTP-запроса; должен быть больше per-tool таймаута сервера")
	повторы := flag.Int("retries", 2,
		"сколько раз повторять идемпотентное чтение при обрыве соединения")
	токен := flag.String("token", os.Getenv("GRAPH1C_TOKEN"),
		"токен доступа к /mcp; если не задан, берётся из переменной GRAPH1C_TOKEN")
	небезопасно := flag.Bool("insecure", os.Getenv("GRAPH1C_INSECURE_TLS") != "",
		"не проверять сертификат HTTPS (для самоподписанного сертификата graph1c-runner)")
	flag.Parse()

	клиент := &http.Client{Timeout: *таймаут}
	if *небезопасно {
		клиент.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	}
	вход := bufio.NewReaderSize(os.Stdin, 1<<20)

	for {
		строка, ошибкаЧтения := вход.ReadBytes('\n')
		if len(bytes.TrimSpace(строка)) > 0 {
			ошибка := обработатьСтрокуСТокеном(клиент, *адрес, bytes.TrimSpace(строка), os.Stdout, *повторы, *токен)
			if ошибка != nil {
				fmt.Fprintln(os.Stderr, "graph1c-mcp-stdio:", ошибка)
			}
		}
		if ошибкаЧтения != nil {
			if ошибкаЧтения == io.EOF {
				return
			}
			fmt.Fprintln(os.Stderr, "graph1c-mcp-stdio: чтение stdin:", ошибкаЧтения)
			os.Exit(1)
		}
	}
}

// обработатьСтроку пересылает одно сообщение и гарантирует ответ на запрос.
//
// Контракт: на запрос с id клиент получает либо ответ runner'а, либо
// JSON-RPC-ошибку с тем же id. Уведомления без id не получают ничего — даже
// если транспорт упал: ответ на уведомление запрещён спецификацией.
func обработатьСтроку(клиент *http.Client, адрес string, сообщение []byte, выход io.Writer, повторы int) error {
	return обработатьСтрокуСТокеном(клиент, адрес, сообщение, выход, повторы, "")
}

func обработатьСтрокуСТокеном(клиент *http.Client, адрес string, сообщение []byte, выход io.Writer, повторы int, токен string) error {
	var разобранное сообщениеJSON
	if ошибка := json.Unmarshal(сообщение, &разобранное); ошибка != nil {
		// id неизвестен: JSON-RPC требует в этом случае null.
		return написатьОшибку(выход, json.RawMessage("null"), кодОшибкиРазбора,
			"не разобран JSON-RPC: "+ошибка.Error(), "parse")
	}
	уведомление := len(разобранное.ID) == 0

	тело, ошибка := доставить(клиент, адрес, сообщение, разобранное.Method, повторы, токен)
	if ошибка != nil {
		if уведомление {
			return ошибка
		}
		текст, вид := дляКлиента(ошибка)
		if ошибкаЗаписи := написатьОшибку(выход, разобранное.ID, кодВнутреннейОшибки, текст, вид); ошибкаЗаписи != nil {
			return ошибкаЗаписи
		}
		return nil
	}
	if len(bytes.TrimSpace(тело)) == 0 {
		if уведомление {
			return nil
		}
		if ошибкаЗаписи := написатьОшибку(выход, разобранное.ID, кодВнутреннейОшибки,
			"graph1c-runner вернул пустой ответ", "empty"); ошибкаЗаписи != nil {
			return ошибкаЗаписи
		}
		return nil
	}
	if !уведомление && !json.Valid(bytes.TrimSpace(тело)) {
		if ошибкаЗаписи := написатьОшибку(выход, разобранное.ID, кодВнутреннейОшибки,
			"graph1c-runner вернул не JSON: "+кратко(тело), "bad-response"); ошибкаЗаписи != nil {
			return ошибкаЗаписи
		}
		return nil
	}
	return записать(выход, bytes.TrimSpace(тело))
}

// доставить отправляет сообщение с ограниченными повторами.
//
// Повторяем только обрыв соединения до получения ответа. Таймаут и ошибка
// базы не повторяются: первый уже съел всё отведённое время, вторая не станет
// успешной от повтора.
func доставить(клиент *http.Client, адрес string, сообщение []byte, метод string, повторы int, токен string) ([]byte, error) {
	попыток := повторы + 1
	if попыток < 1 {
		попыток = 1
	}
	var последняя error
	for попытка := 1; попытка <= попыток; попытка++ {
		тело, ошибка := переслать(клиент, адрес, сообщение, токен)
		if ошибка == nil {
			return тело, nil
		}
		последняя = ошибка
		if попытка == попыток || !повторДопустим(метод, ошибка) {
			break
		}
		пауза := time.Duration(попытка) * 200 * time.Millisecond
		if пауза > time.Second {
			пауза = time.Second
		}
		time.Sleep(пауза)
	}
	return nil, последняя
}

// повторДопустим отвечает, безопасно ли отправить сообщение ещё раз.
func повторДопустим(метод string, err error) bool {
	var обмен *ошибкаОбмена
	if !errors.As(err, &обмен) || обмен.вид != "connection" {
		return false
	}
	// Соединение отклонено: запрос до сервера не дошёл, поэтому повторять
	// можно любой метод, включая tools/call.
	if neterr.ОтказВСоединении(err) {
		return true
	}
	// Обрыв после отправки: tools/call может менять состояние, его не повторяем.
	// Остальные методы MCP — чтения.
	return метод != "tools/call"
}

// переслать отправляет одно MCP JSON-RPC сообщение в HTTP endpoint.
func переслать(клиент *http.Client, адрес string, сообщение []byte, токен string) ([]byte, error) {
	запрос, ошибка := http.NewRequest(http.MethodPost, адрес, bytes.NewReader(сообщение))
	if ошибка != nil {
		return nil, &ошибкаОбмена{
			вид:     "request",
			текст:   "не удалось собрать запрос к graph1c-runner: " + ошибка.Error(),
			причина: ошибка,
		}
	}
	запрос.Header.Set("Content-Type", "application/json")
	запрос.Header.Set("Accept", "application/json")
	if токен = strings.TrimSpace(токен); токен != "" {
		запрос.Header.Set("Authorization", "Bearer "+токен)
	}

	ответ, ошибка := клиент.Do(запрос)
	if ошибка != nil {
		return nil, описатьТранспорт(адрес, ошибка)
	}
	defer ответ.Body.Close()

	тело, ошибка := io.ReadAll(io.LimitReader(ответ.Body, 8<<20))
	if ошибка != nil {
		// Ответ уже начался: это не «обрыв до ответа», повторять нельзя.
		return nil, &ошибкаОбмена{
			вид:     "response",
			текст:   "ответ graph1c-runner прочитан не полностью: " + ошибка.Error(),
			причина: ошибка,
		}
	}

	// Для уведомлений сервер возвращает 202/204 или пустое тело.
	if ответ.StatusCode == http.StatusAccepted || ответ.StatusCode == http.StatusNoContent ||
		len(bytes.TrimSpace(тело)) == 0 {
		return nil, nil
	}
	if ответ.StatusCode < 200 || ответ.StatusCode >= 300 {
		текст := strings.TrimSpace(string(тело))
		if текст == "" {
			текст = ответ.Status
		}
		if ответ.StatusCode == http.StatusUnauthorized {
			текст += ". Укажите токен доступа через -token или переменную GRAPH1C_TOKEN"
		}
		return nil, &ошибкаОбмена{
			вид:     "http",
			текст:   fmt.Sprintf("graph1c-runner вернул HTTP %d: %s", ответ.StatusCode, текст),
			причина: fmt.Errorf("HTTP %d", ответ.StatusCode),
		}
	}
	return bytes.TrimSpace(тело), nil
}

// описатьТранспорт превращает ошибку HTTP-клиента в понятный текст и класс.
func описатьТранспорт(адрес string, ошибка error) error {
	var сетевая net.Error
	switch {
	case errors.Is(ошибка, context.DeadlineExceeded),
		errors.As(ошибка, &сетевая) && сетевая.Timeout():
		return &ошибкаОбмена{
			вид: "timeout",
			текст: fmt.Sprintf("graph1c-runner не ответил за отведённое время (%s). "+
				"Проверьте, что runner и база живы, и повторите вызов", адрес),
			причина: ошибка,
		}
	case neterr.ОтказВСоединении(ошибка):
		return &ошибкаОбмена{
			вид: "connection",
			текст: fmt.Sprintf("graph1c-runner недоступен по адресу %s: соединение отклонено. "+
				"Запустите graph1c-runner.exe и повторите вызов", адрес),
			причина: ошибка,
		}
	case neterr.ОбрывСоединения(ошибка),
		errors.Is(ошибка, io.EOF), errors.Is(ошибка, io.ErrUnexpectedEOF),
		errors.Is(ошибка, net.ErrClosed):
		return &ошибкаОбмена{
			вид: "connection",
			текст: "соединение с graph1c-runner оборвано: " + ошибка.Error() +
				". Похоже, runner перезапускается; повторите вызов",
			причина: ошибка,
		}
	}
	return &ошибкаОбмена{
		вид:     "connection",
		текст:   fmt.Sprintf("не удалось связаться с graph1c-runner (%s): %v", адрес, ошибка),
		причина: ошибка,
	}
}

// дляКлиента достаёт понятный текст и класс из ошибки обмена.
func дляКлиента(err error) (string, string) {
	var обмен *ошибкаОбмена
	if errors.As(err, &обмен) {
		return обмен.текст, обмен.вид
	}
	return "graph1c-mcp-stdio: " + err.Error(), "internal"
}

// написатьОшибку отправляет JSON-RPC-ошибку с исходным id.
func написатьОшибку(выход io.Writer, id json.RawMessage, код int, текст, вид string) error {
	if len(id) == 0 {
		return nil // уведомление: ответ не пишем
	}
	if !json.Valid(id) {
		id = json.RawMessage("null")
	}
	ответ := ответОшибки{JSONRPC: "2.0", ID: id}
	ответ.Error.Code = код
	ответ.Error.Message = текст
	if вид != "" {
		ответ.Error.Data = map[string]string{"kind": вид}
	}
	данные, ошибка := json.Marshal(ответ)
	if ошибка != nil {
		return ошибка
	}
	return записать(выход, данные)
}

// записать пишет одну строку в stdout. Синхронизация нужна, чтобы ответ не
// остался в буфере, если клиент читает поток построчно.
func записать(выход io.Writer, данные []byte) error {
	if _, ошибка := выход.Write(append(данные, '\n')); ошибка != nil {
		return ошибка
	}
	if файл, ok := выход.(*os.File); ok {
		return файл.Sync()
	}
	return nil
}

// кратко обрезает тело ответа для текста ошибки, не разрывая UTF-8.
func кратко(данные []byte) string {
	текст := strings.TrimSpace(string(данные))
	руны := []rune(текст)
	if len(руны) > 200 {
		return string(руны[:200]) + "…"
	}
	return текст
}

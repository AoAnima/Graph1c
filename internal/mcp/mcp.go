// Package mcp — минимальная реализация Model Context Protocol поверх stdio.
//
// Зачем своя реализация, а не готовый SDK: протокол для этого сервера сводится
// к JSON-RPC 2.0 с переводом строки между сообщениями, а лишняя зависимость в
// проекте, где уже есть modernc.org/sqlite, обходится дороже, чем 250 строк.
//
// Что покрыто: initialize, tools/list, tools/call, resources/list,
// resources/templates/list, resources/read, prompts/list, prompts/get и ping.
// Подписки на изменения и потоковая раздача не поддерживаются — сервер работает
// с неизменяемым индексом.
//
// ГЛАВНОЕ ПРАВИЛО: stdout принадлежит протоколу. Любой диагностический вывод
// обязан идти в stderr, иначе поток JSON будет испорчен и клиент не сможет
// разобрать ни одного ответа. Для этого весь лог вызывающей стороны настроен
// на stderr через SetOutput.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// ProtocolVersion — версия протокола, которую сервер объявляет.
const ProtocolVersion = "2025-06-18"

// DefaultToolTimeout — сколько инструмент может работать, если своё время не
// задано. Сорок пять секунд с запасом покрывают самый тяжёлый обход графа, но
// не дают вызову висеть полчаса, как это было до проброса контекста.
const DefaultToolTimeout = 45 * time.Second

// supportedVersions — версии, которые сервер готов обслуживать. Клиент может
// прислать любую из них, а вот незнакомую версию сервер обязан отвергнуть,
// ответив той, которую поддерживает.
var supportedVersions = map[string]bool{
	"2024-11-05": true,
	"2025-03-26": true,
	"2025-06-18": true,
}

// JSON-RPC 2.0.

// ErrClosed — входной поток закрыт клиентом, пора завершаться.
var ErrClosed = errors.New("mcp: клиент закрыл канал")

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type responseError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *responseError  `json:"error,omitempty"`
}

// Коды ошибок JSON-RPC 2.0 плюс коды из спецификации MCP.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

// Content — элемент результата инструмента.
type Content struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// ToolResult — ответ на tools/call.
type ToolResult struct {
	Content []Content `json:"content"`
	IsError bool      `json:"isError,omitempty"`
}

// TextResult собирает результат из одной текстовой строки.
func TextResult(s string) *ToolResult {
	return &ToolResult{Content: []Content{{Type: "text", Text: s}}}
}

// ErrorResult собирает результат с признаком ошибки. Ошибка инструмента — это
// обычный ответ с isError, а не JSON-RPC error: так модель её увидит и сможет
// исправиться, а не просто получит отказ.
func ErrorResult(format string, args ...any) *ToolResult {
	return &ToolResult{
		Content: []Content{{Type: "text", Text: fmt.Sprintf(format, args...)}},
		IsError: true,
	}
}

// Schema — JSON Schema описания входных параметров инструмента.
type Schema struct {
	Type       string           `json:"type"`
	Properties map[string]*Prop `json:"properties,omitempty"`
	Required   []string         `json:"required,omitempty"`
	Defs       map[string]*Prop `json:"$defs,omitempty"`
	Extra      map[string]any   `json:"-"`
}

// Prop — свойство схемы.
type Prop struct {
	Type        string   `json:"type,omitempty"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Default     any      `json:"default,omitempty"`
	Minimum     *float64 `json:"minimum,omitempty"`
	Maximum     *float64 `json:"maximum,omitempty"`
}

// Tool — объявленный инструмент.
type Tool struct {
	Name        string  `json:"name"`
	Title       string  `json:"title,omitempty"`
	Description string  `json:"description"`
	InputSchema *Schema `json:"inputSchema"`

	// Timeout ограничивает один вызов инструмента. Ноль — DefaultToolTimeout.
	// Инструменты графа только читают базу, поэтому даже «опоздавший» результат
	// можно безопасно выбросить: клиент всё равно получит ошибку за конечное
	// время, а не будет ждать, пока истечёт тридцатиминутный таймаут хранилища.
	Timeout time.Duration

	// Handler вызывается при tools/call. args — разобранные параметры.
	Handler func(ctx context.Context, args map[string]any) (*ToolResult, error)
}

// Resource — статический ресурс.
type Resource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`

	// Read возвращает содержимое ресурса.
	Read func(ctx context.Context) (string, error)
}

// ResourceTemplate — параметризованный ресурс.
type ResourceTemplate struct {
	URITemplate string `json:"uriTemplate"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`

	// Match проверяет, что адрес принадлежит шаблону, и возвращает параметры.
	Match func(uri string) (map[string]string, bool)
	// Read возвращает содержимое по разобранным параметрам.
	Read func(ctx context.Context, params map[string]string) (string, error)
}

// PromptArgument — аргумент промпта.
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// Prompt — объявленный промпт.
type Prompt struct {
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`

	// Render возвращает текст промпта по значениям аргументов.
	Render func(args map[string]string) (string, error)
}

// PromptMessage — сообщение промпта.
type PromptMessage struct {
	Role    string  `json:"role"`
	Content Content `json:"content"`
}

// Server — сервер справки 1С.
type Server struct {
	Name    string
	Title   string
	Version string
	// Instructions попадают клиенту при initialize и экономят отдельный
	// вызов инструмента: агент сразу знает, когда сюда стоит идти.
	Instructions string

	Tools     []*Tool
	Resources []*Resource
	Templates []*ResourceTemplate
	Prompts   []*Prompt

	in  *bufio.Reader
	out io.Writer

	mu      sync.Mutex
	closed  bool
	version string
}

// Serve читает сообщения из in и пишет ответы в out до закрытия входа.
func Serve(ctx context.Context, s *Server, in io.Reader, out io.Writer) error {
	if s.version == "" {
		s.version = ProtocolVersion
	}
	s.in = bufio.NewReaderSize(in, 1<<20)
	s.out = out

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := s.in.ReadBytes('\n')
		if len(bytesTrim(line)) > 0 {
			if perr := s.handle(ctx, bytesTrim(line)); perr != nil {
				return perr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return ErrClosed
			}
			return err
		}
	}
}

func bytesTrim(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

// ОбработатьСообщение разбирает одно JSON-RPC сообщение MCP и возвращает готовый JSON-ответ.
// Для уведомлений (нет id) ответ не требуется: возвращается nil, true, nil.
func (s *Server) ОбработатьСообщение(ctx context.Context, сообщение []byte) ([]byte, bool, error) {
	var запрос request
	if err := json.Unmarshal(сообщение, &запрос); err != nil {
		ответ := response{
			JSONRPC: "2.0",
			Error:   &responseError{Code: codeParseError, Message: "не разобран JSON: " + err.Error()},
		}
		данные, ошибкаМаршалинга := json.Marshal(ответ)
		return данные, false, ошибкаМаршалинга
	}
	// Идентификатор может отсутствовать: это уведомление, ответа на него не
	// требуется, и отправлять error в этом случае нельзя.
	этоУведомление := len(запрос.ID) == 0

	результат, ошибкаОтвета := s.dispatch(ctx, запрос.Method, запрос.Params)
	if этоУведомление {
		return nil, true, nil
	}
	if ошибкаОтвета != nil {
		данные, ошибкаМаршалинга := json.Marshal(response{JSONRPC: "2.0", ID: запрос.ID, Error: ошибкаОтвета})
		return данные, false, ошибкаМаршалинга
	}
	данные, ошибкаМаршалинга := json.Marshal(response{JSONRPC: "2.0", ID: запрос.ID, Result: результат})
	return данные, false, ошибкаМаршалинга
}

func (s *Server) handle(ctx context.Context, line []byte) error {
	ответ, этоУведомление, ошибка := s.ОбработатьСообщение(ctx, line)
	if ошибка != nil {
		return ошибка
	}
	if этоУведомление || len(ответ) == 0 {
		return nil
	}
	return s.writeBytes(ответ)
}

func (s *Server) dispatch(ctx context.Context, method string, params json.RawMessage) (any, *responseError) {
	switch method {
	case "initialize":
		return s.initialize(params)
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		out := make([]map[string]any, 0, len(s.Tools))
		for _, t := range s.Tools {
			out = append(out, map[string]any{
				"name":        t.Name,
				"title":       t.Title,
				"description": t.Description,
				"inputSchema": t.InputSchema,
			})
		}
		return map[string]any{"tools": out}, nil

	case "tools/call":
		return s.callTool(ctx, params)

	case "resources/list":
		out := make([]map[string]any, 0, len(s.Resources))
		for _, r := range s.Resources {
			out = append(out, map[string]any{
				"uri": r.URI, "name": r.Name, "title": r.Title,
				"description": r.Description, "mimeType": r.MimeType,
			})
		}
		return map[string]any{"resources": out}, nil

	case "resources/templates/list":
		out := make([]map[string]any, 0, len(s.Templates))
		for _, t := range s.Templates {
			out = append(out, map[string]any{
				"uriTemplate": t.URITemplate, "name": t.Name, "title": t.Title,
				"description": t.Description, "mimeType": t.MimeType,
			})
		}
		return map[string]any{"resourceTemplates": out}, nil

	case "resources/read":
		return s.readResource(ctx, params)

	case "prompts/list":
		out := make([]map[string]any, 0, len(s.Prompts))
		for _, p := range s.Prompts {
			out = append(out, map[string]any{
				"name": p.Name, "title": p.Title,
				"description": p.Description, "arguments": p.Arguments,
			})
		}
		return map[string]any{"prompts": out}, nil

	case "prompts/get":
		return s.getPrompt(params)

	case "notifications/initialized", "notifications/cancelled":
		return nil, nil
	}
	return nil, &responseError{Code: codeMethodNotFound, Message: "метод не поддерживается: " + method}
}

func (s *Server) initialize(params json.RawMessage) (any, *responseError) {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &p)

	version := p.ProtocolVersion
	if version == "" || !supportedVersions[version] {
		// Спецификация требует ответить поддерживаемой версией, если клиент
		// прислал неизвестную, а не отказывать.
		version = ProtocolVersion
	}
	s.mu.Lock()
	s.version = version
	s.mu.Unlock()

	return map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools":     map[string]any{"listChanged": false},
			"resources": map[string]any{"subscribe": false, "listChanged": false},
			"prompts":   map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{
			"name": s.Name, "title": s.Title, "version": s.Version,
		},
		"instructions": s.Instructions,
	}, nil
}

// исходВызова — результат работы инструмента в отдельной горутине.
type исходВызова struct {
	результат *ToolResult
	ошибка    error
}

func (s *Server) callTool(ctx context.Context, params json.RawMessage) (any, *responseError) {
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &responseError{Code: codeInvalidParams, Message: "не разобран params: " + err.Error()}
	}
	for _, t := range s.Tools {
		if t.Name != p.Name {
			continue
		}
		if p.Arguments == nil {
			p.Arguments = map[string]any{}
		}

		таймаут := t.Timeout
		if таймаут <= 0 {
			таймаут = DefaultToolTimeout
		}
		ctxВызова, отмена := context.WithTimeout(ctx, таймаут)
		defer отмена()

		// Обработчик идёт отдельной горутиной, а ответ ждём не дольше таймаута.
		// Это страховка на случай, если какой-то запрос ещё не научился
		// уважать ctx: клиент обязан получить ошибку, а не зависнуть навсегда.
		// Инструменты только читают, поэтому поздний результат можно выбросить.
		итог := make(chan исходВызова, 1)
		go func() {
			результат, ошибка := t.Handler(ctxВызова, p.Arguments)
			итог <- исходВызова{результат: результат, ошибка: ошибка}
		}()

		var исход исходВызова
		select {
		case исход = <-итог:
			if ctxВызова.Err() != nil {
				return ошибкаТаймаута(t.Name, таймаут, ctxВызова.Err()), nil
			}
		case <-ctxВызова.Done():
			return ошибкаТаймаута(t.Name, таймаут, ctxВызова.Err()), nil
		}

		if исход.ошибка != nil {
			if errors.Is(исход.ошибка, context.DeadlineExceeded) {
				return ошибкаТаймаута(t.Name, таймаут, исход.ошибка), nil
			}
			return ErrorResult("%s", исход.ошибка), nil
		}
		if исход.результат == nil {
			return ErrorResult("инструмент %s вернул пустой результат", t.Name), nil
		}
		return исход.результат, nil
	}
	return nil, &responseError{
		Code:    codeInvalidParams,
		Message: "инструмент не найден: " + p.Name,
	}
}

// ошибкаТаймаута объясняет клиенту, почему вызов прерван, и что делать дальше.
func ошибкаТаймаута(имя string, таймаут time.Duration, причина error) *ToolResult {
	if errors.Is(причина, context.Canceled) {
		return ErrorResult("вызов %s отменён: клиент закрыл соединение", имя)
	}
	return ErrorResult(
		"инструмент %s не ответил за %s: запрос к базе прерван по таймауту. "+
			"Проверьте, что graph1c-runner и SurrealDB запущены, и повторите вызов.",
		имя, таймаут)
}

func (s *Server) readResource(ctx context.Context, params json.RawMessage) (any, *responseError) {
	var p struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &responseError{Code: codeInvalidParams, Message: "не разобран params: " + err.Error()}
	}
	for _, r := range s.Resources {
		if r.URI == p.URI {
			text, err := r.Read(ctx)
			if err != nil {
				return nil, &responseError{Code: codeInternalError, Message: err.Error()}
			}
			return map[string]any{"contents": []map[string]any{{
				"uri": r.URI, "mimeType": r.MimeType, "text": text,
			}}}, nil
		}
	}
	for _, t := range s.Templates {
		m, ok := t.Match(p.URI)
		if !ok {
			continue
		}
		text, err := t.Read(ctx, m)
		if err != nil {
			return nil, &responseError{Code: codeInternalError, Message: err.Error()}
		}
		return map[string]any{"contents": []map[string]any{{
			"uri": p.URI, "mimeType": t.MimeType, "text": text,
		}}}, nil
	}
	return nil, &responseError{
		Code:    codeInvalidParams,
		Message: "ресурс не найден: " + p.URI,
	}
}

func (s *Server) getPrompt(params json.RawMessage) (any, *responseError) {
	var p struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &responseError{Code: codeInvalidParams, Message: "не разобран params: " + err.Error()}
	}
	for _, pr := range s.Prompts {
		if pr.Name != p.Name {
			continue
		}
		if p.Arguments == nil {
			p.Arguments = map[string]string{}
		}
		text, err := pr.Render(p.Arguments)
		if err != nil {
			return nil, &responseError{Code: codeInvalidParams, Message: err.Error()}
		}
		return map[string]any{"messages": []map[string]any{{
			"role":    "user",
			"content": map[string]any{"type": "text", "text": text},
		}}}, nil
	}
	return nil, &responseError{Code: codeInvalidParams, Message: "промпт не найден: " + p.Name}
}

// ОбработатьHTTP обслуживает MCP JSON-RPC по HTTP (минимальный транспорт POST).
// Используется основным сервисом graph1c-runner для агентов по протоколу MCP.
func (s *Server) ОбработатьHTTP(ctx context.Context) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "нужен POST", http.StatusMethodNotAllowed)
			return
		}
		тело, ошибкаЧтения := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if ошибкаЧтения != nil {
			http.Error(w, "не удалось прочитать тело", http.StatusBadRequest)
			return
		}
		ответ, этоУведомление, ошибка := s.ОбработатьСообщение(r.Context(), bytesTrim(тело))
		if ошибка != nil {
			http.Error(w, ошибка.Error(), http.StatusInternalServerError)
			return
		}
		if этоУведомление || len(ответ) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(ответ)
	})
}

// write отправляет одно сообщение. Сериализация и запись идут под замком:
// сообщения могут отправляться из разных горутин.
func (s *Server) write(r response) error {
	данные, ошибка := json.Marshal(r)
	if ошибка != nil {
		return ошибка
	}
	return s.writeBytes(данные)
}

// writeBytes отправляет готовый JSON-ответ в stdio-поток.
func (s *Server) writeBytes(данные []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if _, ошибка := s.out.Write(append(данные, '\n')); ошибка != nil {
		s.closed = true
		return ошибка
	}
	if f, ok := s.out.(interface{ Flush() error }); ok {
		return f.Flush()
	}
	return nil
}

// Args — разбор аргументов инструмента с проверкой типа.
type Args map[string]any

// String возвращает строковый аргумент.
func (a Args) String(key, def string) (string, error) {
	v, ok := a[key]
	if !ok || v == nil {
		return def, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("параметр %q должен быть строкой", key)
	}
	return s, nil
}

// Int возвращает целочисленный аргумент. JSON приносит числа как float64,
// поэтому приводим через обратное преобразование.
func (a Args) Int(key string, def, min, max int) (int, error) {
	v, ok := a[key]
	if !ok || v == nil {
		return def, nil
	}
	switch n := v.(type) {
	case float64:
		return clamp(int(n), min, max), nil
	case int:
		return clamp(n, min, max), nil
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, fmt.Errorf("параметр %q должен быть целым числом", key)
		}
		return clamp(int(i), min, max), nil
	default:
		return 0, fmt.Errorf("параметр %q должен быть числом", key)
	}
}

// Bool возвращает логический аргумент.
func (a Args) Bool(key string, def bool) bool {
	v, ok := a[key]
	if !ok || v == nil {
		return def
	}
	b, ok := v.(bool)
	if !ok {
		return def
	}
	return b
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

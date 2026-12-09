package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// main запускает тонкую stdio-обёртку MCP.
// Обёртка читает JSON-RPC сообщения из stdin и пересылает их в MCP HTTP endpoint
// запущенного graph1c-runner.exe, а ответ пишет в stdout.
func main() {
	адрес := flag.String("url", "http://127.0.0.1:8099/mcp", "URL MCP HTTP endpoint сервиса graph1c-runner")
	таймаут := flag.Duration("timeout", 120*time.Second, "таймаут HTTP-запроса")
	flag.Parse()

	клиент := &http.Client{Timeout: *таймаут}
	вход := bufio.NewReaderSize(os.Stdin, 1<<20)

	for {
		строка, ошибкаЧтения := вход.ReadBytes('\n')
		if len(bytes.TrimSpace(строка)) > 0 {
			ошибка := переслать(клиент, *адрес, bytes.TrimSpace(строка), os.Stdout)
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

// переслать отправляет одно MCP JSON-RPC сообщение в HTTP endpoint и пишет ответ в stdout.
func переслать(клиент *http.Client, адрес string, сообщение []byte, выход io.Writer) error {
	запрос, ошибка := http.NewRequest(http.MethodPost, адрес, bytes.NewReader(сообщение))
	if ошибка != nil {
		return ошибка
	}
	запрос.Header.Set("Content-Type", "application/json")
	запрос.Header.Set("Accept", "application/json")

	ответ, ошибка := клиент.Do(запрос)
	if ошибка != nil {
		return fmt.Errorf("не удалось подключиться к %s: %w (запустите graph1c-runner.exe)", адрес, ошибка)
	}
	defer ответ.Body.Close()

	тело, ошибка := io.ReadAll(io.LimitReader(ответ.Body, 8<<20))
	if ошибка != nil {
		return ошибка
	}

	// Для уведомлений сервер может вернуть 202/пусто — stdout писать нечего.
	if ответ.StatusCode == http.StatusAccepted || ответ.StatusCode == http.StatusNoContent || len(bytes.TrimSpace(тело)) == 0 {
		return nil
	}
	if ответ.StatusCode < 200 || ответ.StatusCode >= 300 {
		текст := strings.TrimSpace(string(тело))
		if текст == "" {
			текст = ответ.Status
		}
		return fmt.Errorf("HTTP %d: %s", ответ.StatusCode, текст)
	}

	if _, ошибка = выход.Write(append(bytes.TrimSpace(тело), '\n')); ошибка != nil {
		return ошибка
	}
	if файловыйПоток, ok := выход.(*os.File); ok {
		_ = файловыйПоток.Sync()
	}
	return nil
}

package tools

// T-01: сквозной замер MCP на живой базе.
//
// Запускается только при GRAPH1C_MCP_BENCH=1, чтобы обычный go test ./...
// оставался офлайн. URL берётся из GRAPH1C_MCP_URL (по умолчанию
// http://127.0.0.1:8099/mcp), id конфигурации — из GRAPH1C_CONFIG_ID (если
// задан, передаётся в каждый вызов; на стенде с одной конфигурацией можно не
// задавать).
//
//	$env:GRAPH1C_MCP_BENCH='1'
//	go test ./internal/tools -run TestСквознойЗамер -v

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type замерMCP struct {
	url      string
	configID string
	клиент   *http.Client
	id       int
}

type замерФакт struct {
	имя       string
	проверить func(текст string) bool
}

type замерШаг struct {
	инструмент string
	аргументы  map[string]any
	факты      []замерФакт
}

type замерСчёт struct {
	вызовов  int
	рун      int
	времени  time.Duration
	фактов   int
	провалов int
}

func фактПодстрока(подстрока, имя string) замерФакт {
	return замерФакт{
		имя:       имя,
		проверить: func(текст string) bool { return strings.Contains(текст, подстрока) },
	}
}

func фактСтрока(якорь, подстрока, имя string) замерФакт {
	return замерФакт{
		имя: имя,
		проверить: func(текст string) bool {
			for _, строка := range strings.Split(текст, "\n") {
				if strings.Contains(строка, якорь) && strings.Contains(строка, подстрока) {
					return true
				}
			}
			return false
		},
	}
}

func (з *замерMCP) вызвать(инструмент string, args map[string]any) (string, error) {
	з.id++
	аргументы := make(map[string]any, len(args)+1)
	for k, v := range args {
		аргументы[k] = v
	}
	if з.configID != "" {
		аргументы["config_id"] = з.configID
	}
	тело, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      з.id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      инструмент,
			"arguments": аргументы,
		},
	})
	if err != nil {
		return "", err
	}
	ответ, err := з.клиент.Post(з.url, "application/json; charset=utf-8", bytes.NewReader(тело))
	if err != nil {
		return "", err
	}
	defer ответ.Body.Close()
	сырое, err := io.ReadAll(ответ.Body)
	if err != nil {
		return "", err
	}
	if ответ.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d: %s", ответ.StatusCode, strings.TrimSpace(string(сырое)))
	}
	var разбор struct {
		Result *struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(сырое, &разбор); err != nil {
		return "", fmt.Errorf("разбор ответа: %w", err)
	}
	if разбор.Error != nil {
		return "", fmt.Errorf("JSON-RPC %d: %s", разбор.Error.Code, разбор.Error.Message)
	}
	if разбор.Result == nil {
		return "", fmt.Errorf("пустой result: %s", сырое)
	}
	var b strings.Builder
	for _, ч := range разбор.Result.Content {
		b.WriteString(ч.Text)
	}
	текст := b.String()
	if разбор.Result.IsError {
		return "", fmt.Errorf("инструмент вернул ошибку: %s", текст)
	}
	return текст, nil
}

func TestСквознойЗамерMCP(t *testing.T) {
	if os.Getenv("GRAPH1C_MCP_BENCH") != "1" {
		t.Skip("сквозной замер живой базы: включить GRAPH1C_MCP_BENCH=1 " +
			"(URL — GRAPH1C_MCP_URL, по умолчанию http://127.0.0.1:8099/mcp)")
	}
	url := strings.TrimSpace(os.Getenv("GRAPH1C_MCP_URL"))
	if url == "" {
		url = "http://127.0.0.1:8099/mcp"
	}
	конфиг := strings.TrimSpace(os.Getenv("GRAPH1C_CONFIG_ID"))
	з := &замерMCP{
		url:      url,
		configID: конфиг,
		клиент:   &http.Client{Timeout: 90 * time.Second},
	}

	fmt.Println("=== T-01 сквозной замер MCP ===")
	fmt.Printf("URL: %s\n", url)
	if конфиг != "" {
		fmt.Printf("config_id: %s\n", конфиг)
	} else {
		fmt.Println("config_id: (не задан — активная конфигурация стенда)")
	}

	сценарии := []struct {
		имя  string
		шаги []замерШаг
	}{
		{
			имя: "Заказ на раскрой: основание и движения",
			шаги: []замерШаг{
				{
					инструмент: "cfg_object_find",
					аргументы:  map[string]any{"q": "ЗаказНаРаскрой"},
					факты: []замерФакт{
						фактПодстрока("Документ.ЗаказНаРаскрой", "найден Документ.ЗаказНаРаскрой"),
					},
				},
				{
					инструмент: "cfg_doc_flow",
					аргументы:  map[string]any{"key": "Документ.ЗаказНаРаскрой"},
					факты: []замерФакт{
						фактПодстрока("Документ.ЗаказНаРаскрой", "паспорт Документ.ЗаказНаРаскрой"),
						фактПодстрока("РегистрНакопления.ЗаказыНаРаскрой", "движение РегистрНакопления.ЗаказыНаРаскрой"),
						фактСтрока("Вводится на основании", "Документ.ЗаказПокупателя", "вводится на основании Документ.ЗаказПокупателя"),
					},
				},
			},
		},
		{
			имя: "Регистр сведений РаботающиеБлокиКода: состав и поиск по идентификатору",
			шаги: []замерШаг{
				{
					инструмент: "cfg_object_summary",
					аргументы:  map[string]any{"key": "РегистрСведений.РаботающиеБлокиКода"},
					факты: []замерФакт{
						фактПодстрока("РегистрСведений.РаботающиеБлокиКода", "паспорт РегистрСведений.РаботающиеБлокиКода"),
						фактПодстрока("Измерение (2)", "измерения (2)"),
						фактПодстрока("Ресурс (1)", "ресурсы (1)"),
						фактПодстрока("ПередЗаписью", "метод ПередЗаписью"),
					},
				},
				{
					инструмент: "cfg_method_search",
					аргументы:  map[string]any{"q": "РаботающиеБлокиКода", "mode": "identifier"},
					факты: []замерФакт{
						фактПодстрока("ПроверкаРаботающиеБлокиКода", "найден ПроверкаРаботающиеБлокиКода"),
						фактПодстрока("строка совпадения:", "указана строка совпадения"),
					},
				},
			},
		},
	}

	var общий замерСчёт
	for i, сценарий := range сценарии {
		fmt.Printf("\nСценарий %d: %s\n", i+1, сценарий.имя)
		var итог замерСчёт
		for j, шаг := range сценарий.шаги {
			аргументыJSON, _ := json.Marshal(шаг.аргументы)
			начало := time.Now()
			текст, err := з.вызвать(шаг.инструмент, шаг.аргументы)
			прошло := time.Since(начало)
			итог.вызовов++
			итог.времени += прошло
			if err != nil {
				итог.фактов += len(шаг.факты)
				итог.провалов += len(шаг.факты)
				fmt.Printf("  [FAIL] %d.%d %s %s — %.1f мс: %v\n",
					i+1, j+1, шаг.инструмент, аргументыJSON,
					float64(прошло)/float64(time.Millisecond), err)
				t.Errorf("сценарий %d, шаг %d: %s: %v", i+1, j+1, шаг.инструмент, err)
				continue
			}
			рун := utf8.RuneCountInString(текст)
			итог.рун += рун
			fmt.Printf("  [OK] %d.%d %s %s — %d симв., %.1f мс\n",
				i+1, j+1, шаг.инструмент, аргументыJSON, рун,
				float64(прошло)/float64(time.Millisecond))
			for _, факт := range шаг.факты {
				итог.фактов++
				if факт.проверить(текст) {
					fmt.Printf("       факт OK: %s\n", факт.имя)
				} else {
					итог.провалов++
					fmt.Printf("       факт FAIL: %s\n", факт.имя)
					t.Errorf("сценарий %d, %s: факт не подтверждён: %s", i+1, шаг.инструмент, факт.имя)
				}
			}
		}
		fmt.Printf("  Итог сценария: вызовов=%d, символов=%d, время=%.3f с, фактов=%d/%d\n",
			итог.вызовов, итог.рун, итог.времени.Seconds(),
			итог.фактов-итог.провалов, итог.фактов)
		общий.вызовов += итог.вызовов
		общий.рун += итог.рун
		общий.времени += итог.времени
		общий.фактов += итог.фактов
		общий.провалов += итог.провалов
	}
	fmt.Printf("\nИТОГО: вызовов=%d, символов=%d, время=%.3f с, фактов=%d/%d\n",
		общий.вызовов, общий.рун, общий.времени.Seconds(),
		общий.фактов-общий.провалов, общий.фактов)
}

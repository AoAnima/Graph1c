package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"graph1c/internal/store"
	"graph1c/internal/web"
)

// областьТокена — разрешения конкретного токена на время запроса к /mcp.
type областьТокена struct {
	имяВладельца string
	конфиги      map[string]bool
}

type ключОбласти struct{}

func (о *областьТокена) разрешён(id string) bool {
	if о == nil {
		return true
	}
	return о.конфиги[id]
}

func доступИзКонтекста(ctx context.Context) *областьТокена {
	область, _ := ctx.Value(ключОбласти{}).(*областьТокена)
	return область
}

func токенИзЗапроса(r *http.Request) string {
	заголовок := strings.TrimSpace(r.Header.Get("Authorization"))
	if заголовок == "" {
		return ""
	}
	части := strings.Fields(заголовок)
	if len(части) != 2 || !strings.EqualFold(части[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(части[1])
}

func ответитьОшибкойMCP(w http.ResponseWriter, статус int, сообщение string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("WWW-Authenticate", `Bearer realm="graph1c-mcp"`)
	w.WriteHeader(статус)
	тело := map[string]any{
		"jsonrpc": "2.0",
		"id":      nil,
		"error": map[string]any{
			"code":    -32001,
			"message": сообщение,
		},
	}
	_ = json.NewEncoder(w).Encode(тело)
}

// защитаMCPТокеном требует Authorization: Bearer <токен> для /mcp
// и кладёт область разрешённых конфигураций в контекст запроса.
func защитаMCPТокеном(токены *web.МенеджерТокенов, следующий http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.Header().Set("Allow", "POST, OPTIONS")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		значение := токенИзЗапроса(r)
		if значение == "" {
			ответитьОшибкойMCP(w, http.StatusUnauthorized, "нужен токен доступа: заголовок Authorization: Bearer <токен>")
			return
		}
		if токены == nil {
			ответитьОшибкойMCP(w, http.StatusServiceUnavailable, "токены доступа не настроены")
			return
		}
		т, ошибка := токены.Проверить(значение)
		if ошибка != nil {
			ответитьОшибкойMCP(w, http.StatusUnauthorized, "доступ запрещён: "+ошибка.Error())
			return
		}
		область := &областьТокена{имяВладельца: т.Name, конфиги: map[string]bool{}}
		for _, id := range т.Configs {
			область.конфиги[id] = true
		}
		ctx := context.WithValue(r.Context(), ключОбласти{}, область)
		следующий.ServeHTTP(w, r.WithContext(ctx))
	})
}

// разрешитьДляMCPСОбластью выбирает конфигурацию с учётом разрешений токена.
// Без области (тесты/локальный вызов) поведение прежнее — менеджер.РазрешитьДляMCP.
func разрешитьДляMCPСОбластью(менеджер *web.МенеджерКонфигураций, id string, область *областьТокена) (*store.Клиент, string, error) {
	if область == nil {
		return менеджер.РазрешитьДляMCP(id)
	}
	разрешённые := make([]string, 0)
	for _, к := range менеджер.Список() {
		if область.разрешён(к.ID) {
			разрешённые = append(разрешённые, к.ID)
		}
	}
	sort.Strings(разрешённые)
	if len(разрешённые) == 0 {
		return nil, "", fmt.Errorf("этому токену не разрешена ни одна загруженная конфигурация")
	}
	id = strings.TrimSpace(id)
	if id != "" {
		if !область.разрешён(id) {
			return nil, "", fmt.Errorf("конфигурация %q не разрешена для этого токена; разрешённые: %s",
				id, strings.Join(разрешённые, ", "))
		}
		return менеджер.РазрешитьДляMCP(id)
	}
	if len(разрешённые) == 1 {
		return менеджер.РазрешитьДляMCP(разрешённые[0])
	}
	поУмолчанию := менеджер.ПоУмолчанию()
	for _, id := range разрешённые {
		if id == поУмолчанию {
			return менеджер.РазрешитьДляMCP("")
		}
	}
	return nil, "", fmt.Errorf("нужно указать config_id; разрешённые: %s", strings.Join(разрешённые, ", "))
}

package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

func (п *Панель) ручкиТокенов(м *http.ServeMux) {
	м.HandleFunc("/api/tokens", func(w http.ResponseWriter, r *http.Request) {
		if п.токены == nil {
			http.Error(w, "токены не настроены", http.StatusServiceUnavailable)
			return
		}
		switch r.Method {
		case http.MethodGet:
			список, err := п.токены.Список()
			if err != nil {
				ошибка(w, err)
				return
			}
			отдать(w, map[string]any{"tokens": список})
		case http.MethodPost:
			var тело struct {
				Name      string   `json:"name"`
				Configs   []string `json:"configs"`
				ExpiresAt string   `json:"expires_at"`
			}
			if err := json.NewDecoder(r.Body).Decode(&тело); err != nil {
				ошибка(w, fmt.Errorf("плохой запрос: %w", err))
				return
			}
			if п.менеджерКонфигураций != nil {
				существующие := map[string]bool{}
				for _, к := range п.менеджерКонфигураций.Список() {
					существующие[к.ID] = true
				}
				for _, id := range тело.Configs {
					if !существующие[id] {
						ошибка(w, fmt.Errorf("конфигурация %q не найдена в реестре", id))
						return
					}
				}
			}
			т, err := п.токены.Создать(тело.Name, тело.Configs, тело.ExpiresAt)
			if err != nil {
				ошибка(w, err)
				return
			}
			отдать(w, map[string]any{"ok": true, "token": т})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	м.HandleFunc("/api/tokens/", func(w http.ResponseWriter, r *http.Request) {
		if п.токены == nil {
			http.Error(w, "токены не настроены", http.StatusServiceUnavailable)
			return
		}
		остаток := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/tokens/"), "/")
		части := strings.Split(остаток, "/")
		if len(части) < 2 || части[0] == "" {
			http.NotFound(w, r)
			return
		}
		id := части[0]
		действие := части[1]
		if r.Method != http.MethodPost {
			http.Error(w, "нужен POST", http.StatusMethodNotAllowed)
			return
		}
		switch действие {
		case "revoke":
			if err := п.токены.Отозвать(id); err != nil {
				ошибка(w, err)
				return
			}
			отдать(w, map[string]any{"ok": true})
		case "expiry":
			var тело struct {
				ExpiresAt string `json:"expires_at"`
			}
			if err := json.NewDecoder(r.Body).Decode(&тело); err != nil {
				ошибка(w, fmt.Errorf("плохой запрос: %w", err))
				return
			}
			if err := п.токены.ИзменитьСрок(id, тело.ExpiresAt); err != nil {
				ошибка(w, err)
				return
			}
			отдать(w, map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	})
}

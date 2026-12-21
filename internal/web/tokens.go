package web

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"graph1c/internal/store"
)

// Токен — доступ к MCP для одного владельца и фиксированного набора баз.
type Токен struct {
	ID        string   `json:"id"`
	Token     string   `json:"token"`
	Name      string   `json:"name"`
	Configs   []string `json:"configs"`
	ExpiresAt string   `json:"expires_at,omitempty"`
	CreatedAt string   `json:"created_at"`
	Revoked   bool     `json:"revoked"`
}

const таблицаТокенов = "cfg_token"

// МенеджерТокенов хранит токены в служебной базе (таблица cfg_token).
type МенеджерТокенов struct {
	клиент  *store.Клиент
	мьютекс sync.Mutex
}

// НовыйМенеджерТокенов создаёт менеджер токенов поверх служебного клиента.
func НовыйМенеджерТокенов(клиент *store.Клиент) (*МенеджерТокенов, error) {
	м := &МенеджерТокенов{клиент: клиент}
	if _, ошибка := клиент.Выполнить("DEFINE TABLE IF NOT EXISTS " + таблицаТокенов + ";"); ошибка != nil {
		return nil, fmt.Errorf("токены: инициализация: %w", ошибка)
	}
	return м, nil
}

type записьТокена struct {
	TokenID   string   `json:"token_id"`
	Token     string   `json:"token"`
	Name      string   `json:"name"`
	Configs   []string `json:"configs"`
	ExpiresAt string   `json:"expires_at"`
	CreatedAt string   `json:"created_at"`
	Revoked   bool     `json:"revoked"`
}

func (м *МенеджерТокенов) прочитать() ([]Токен, error) {
	var записи []записьТокена
	if ошибка := м.клиент.Значение("SELECT * FROM "+таблицаТокенов+";", &записи); ошибка != nil {
		if strings.Contains(strings.ToLower(ошибка.Error()), "does not exist") {
			return []Токен{}, nil
		}
		return nil, fmt.Errorf("чтение токенов: %w", ошибка)
	}
	список := make([]Токен, 0, len(записи))
	for _, з := range записи {
		if з.TokenID == "" || з.Token == "" {
			continue
		}
		конфиги := append([]string(nil), з.Configs...)
		sort.Strings(конфиги)
		список = append(список, Токен{
			ID: з.TokenID, Token: з.Token, Name: з.Name, Configs: конфиги,
			ExpiresAt: з.ExpiresAt, CreatedAt: з.CreatedAt, Revoked: з.Revoked,
		})
	}
	sort.Slice(список, func(i, j int) bool { return список[i].CreatedAt < список[j].CreatedAt })
	return список, nil
}

func (м *МенеджерТокенов) сохранить(список []Токен) error {
	var зп strings.Builder
	зп.WriteString("DEFINE TABLE IF NOT EXISTS " + таблицаТокенов + "; DELETE " + таблицаТокенов + ";")
	if len(список) > 0 {
		зп.WriteString(" INSERT INTO " + таблицаТокенов +
			" (token_id, token, name, configs, expires_at, created_at, revoked) VALUES ")
		for i, т := range список {
			if i > 0 {
				зп.WriteString(", ")
			}
			fmt.Fprintf(&зп, "(%s, %s, %s, [",
				store.Кавычка(т.ID), store.Кавычка(т.Token), store.Кавычка(т.Name))
			for j, к := range т.Configs {
				if j > 0 {
					зп.WriteString(", ")
				}
				зп.WriteString(store.Кавычка(к))
			}
			fmt.Fprintf(&зп, "], %s, %s, %t)",
				store.Кавычка(т.ExpiresAt), store.Кавычка(т.CreatedAt), т.Revoked)
		}
		зп.WriteString(";")
	}
	if _, ошибка := м.клиент.Выполнить(зп.String()); ошибка != nil {
		return fmt.Errorf("сохранение токенов: %w", ошибка)
	}
	return nil
}

// Список возвращает все токены (для панели).
func (м *МенеджерТокенов) Список() ([]Токен, error) {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	return м.прочитать()
}

// Создать добавляет токен и возвращает его.
func (м *МенеджерТокенов) Создать(name string, configs []string, expiresAt string) (Токен, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Токен{}, fmt.Errorf("укажите имя владельца")
	}
	if len(configs) == 0 {
		return Токен{}, fmt.Errorf("выберите хотя бы одну базу")
	}
	очищенные := make([]string, 0, len(configs))
	видно := map[string]bool{}
	for _, id := range configs {
		id = strings.TrimSpace(id)
		if id == "" || видно[id] {
			continue
		}
		видно[id] = true
		очищенные = append(очищенные, id)
	}
	sort.Strings(очищенные)
	expiresAt = strings.TrimSpace(expiresAt)
	if expiresAt != "" {
		if _, ошибка := time.Parse(time.RFC3339, expiresAt); ошибка != nil {
			return Токен{}, fmt.Errorf("срок действия должен быть датой ISO-8601")
		}
	}
	случайные := make([]byte, 32)
	if _, ошибка := rand.Read(случайные); ошибка != nil {
		return Токен{}, fmt.Errorf("генерация токена: %w", ошибка)
	}
	idBytes := make([]byte, 8)
	if _, ошибка := rand.Read(idBytes); ошибка != nil {
		return Токен{}, fmt.Errorf("генерация id: %w", ошибка)
	}
	т := Токен{
		ID:        hex.EncodeToString(idBytes),
		Token:     "g1c_" + base64.RawURLEncoding.EncodeToString(случайные),
		Name:      name,
		Configs:   очищенные,
		ExpiresAt: expiresAt,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	список, ошибка := м.прочитать()
	if ошибка != nil {
		return Токен{}, ошибка
	}
	список = append(список, т)
	if ошибка := м.сохранить(список); ошибка != nil {
		return Токен{}, ошибка
	}
	return т, nil
}

// ИзменитьСрок меняет срок действия токена (пустая строка — бессрочно).
func (м *МенеджерТокенов) ИзменитьСрок(id, expiresAt string) error {
	expiresAt = strings.TrimSpace(expiresAt)
	if expiresAt != "" {
		if _, ошибка := time.Parse(time.RFC3339, expiresAt); ошибка != nil {
			return fmt.Errorf("срок действия должен быть датой ISO-8601")
		}
	}
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	список, ошибка := м.прочитать()
	if ошибка != nil {
		return ошибка
	}
	найден := false
	for i := range список {
		if список[i].ID == id {
			список[i].ExpiresAt = expiresAt
			найден = true
			break
		}
	}
	if !найден {
		return fmt.Errorf("токен %q не найден", id)
	}
	return м.сохранить(список)
}

// Отозвать помечает токен отозванным.
func (м *МенеджерТокенов) Отозвать(id string) error {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	список, ошибка := м.прочитать()
	if ошибка != nil {
		return ошибка
	}
	найден := false
	for i := range список {
		if список[i].ID == id {
			список[i].Revoked = true
			найден = true
			break
		}
	}
	if !найден {
		return fmt.Errorf("токен %q не найден", id)
	}
	return м.сохранить(список)
}

// Проверить находит действующий токен. Просроченный и отозванный — ошибка.
func (м *МенеджерТокенов) Проверить(токен string) (Токен, error) {
	токен = strings.TrimSpace(токен)
	if токен == "" {
		return Токен{}, fmt.Errorf("пустой токен")
	}
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	список, ошибка := м.прочитать()
	if ошибка != nil {
		return Токен{}, ошибка
	}
	for _, т := range список {
		if т.Token != токен {
			continue
		}
		if т.Revoked {
			return Токен{}, fmt.Errorf("токен отозван")
		}
		if т.ExpiresAt != "" {
			срок, ошибка := time.Parse(time.RFC3339, т.ExpiresAt)
			if ошибка != nil || !time.Now().Before(срок) {
				return Токен{}, fmt.Errorf("срок действия токена истёк")
			}
		}
		return т, nil
	}
	return Токен{}, fmt.Errorf("токен не найден")
}

// Package store обращается к SurrealDB по HTTP без внешних зависимостей.
//
// Клиента на Go здесь нет и он не нужен: для загрузки индекса хватает одного
// эндпоинта /sql, который принимает SurrealQL текстом и отдаёт JSON. Свой
// клиент даёт две вещи, которых нет в готовых библиотеках: запросы уходят
// пачками в одном HTTP-вызове, а ответ разбирается ровно настолько, насколько
// нужно, — при загрузке 390 тысяч рёбер лишние байты тоже считаются.
package store

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Клиент — подключение к базе SurrealDB.
type Клиент struct {
	endpoint      string
	namespace     string
	database      string
	authorization string
	http          *http.Client
}

// Ответ одного оператора SurrealQL.
type Ответ struct {
	Status string          `json:"status"`
	Result json.RawMessage `json:"result"`
	Time   string          `json:"time"`
	Detail string          `json:"detail"`
}

// Создать открывает клиента на указанной базе.
func Создать(endpoint, пользователь, пароль, namespace, database string) *Клиент {
	токен := base64.StdEncoding.EncodeToString([]byte(пользователь + ":" + пароль))
	// Без схемы Go считает «127.0.0.1:8000» относительным путём и падает на
	// двоеточии ещё до отправки запроса.
	if !strings.Contains(endpoint, "://") {
		endpoint = "http://" + endpoint
	}
	return &Клиент{
		endpoint:  strings.TrimSuffix(endpoint, "/") + "/sql",
		namespace: namespace,
		database:  database,
		http: &http.Client{
			Timeout: 30 * time.Minute, // заливка индекса идёт долго
			Transport: &http.Transport{
				MaxIdleConnsPerHost:   8,
				MaxConnsPerHost:       8,
				ResponseHeaderTimeout: 5 * time.Minute,
			},
		},
		authorization: "Basic " + токен,
	}
}

// Выполнить отправляет SurrealQL и возвращает ответы по каждому оператору.
//
// Пустой ответ без операторов не считается успехом: на загрузке это выглядело
// бы как «записалось», а на самом деле ничего не записалось.
func (к *Клиент) Выполнить(запрос string) ([]Ответ, error) {
	httpЗапрос, err := http.NewRequest(http.MethodPost, к.endpoint,
		bytes.NewReader([]byte(запрос)))
	if err != nil {
		return nil, err
	}
	httpЗапрос.Header.Set("Content-Type", "text/plain; charset=utf-8")
	httpЗапрос.Header.Set("Accept", "application/json")
	httpЗапрос.Header.Set("surreal-ns", к.namespace)
	httpЗапрос.Header.Set("surreal-db", к.database)
	httpЗапрос.Header.Set("Authorization", к.authorization)

	httpОтвет, err := к.http.Do(httpЗапрос)
	if err != nil {
		return nil, fmt.Errorf("запрос к SurrealDB: %w", err)
	}
	defer httpОтвет.Body.Close()

	данные, err := io.ReadAll(httpОтвет.Body)
	if err != nil {
		return nil, err
	}
	if httpОтвет.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SurrealDB вернул %d: %s",
			httpОтвет.StatusCode, firstMeaning(данные))
	}

	var ответы []Ответ
	if err := json.Unmarshal(данные, &ответы); err != nil {
		return nil, fmt.Errorf("разбор ответа SurrealDB: %w: %s", err, firstMeaning(данные))
	}
	if len(ответы) == 0 {
		return nil, fmt.Errorf("SurrealDB принял запрос, но операторов в ответе нет: %s",
			truncate(string(данные), 200))
	}
	// Любой оператор с состоянием не-OK проваливает всю пачку: молча пропущенная
	// запись выглядит как загруженные данные, которых нет.
	for i, о := range ответы {
		if о.Status != "" && о.Status != "OK" {
			return nil, fmt.Errorf("оператор %d завершился как %s: %s",
				i, о.Status, truncate(firstMeaning([]byte(о.Result)), 300))
		}
	}
	return ответы, nil
}

// Значение выполняет запрос и разбирает единственный результат.
func (к *Клиент) Значение(запрос string, куда any) error {
	ответы, err := к.Выполнить(запрос)
	if err != nil {
		return err
	}
	результат := ответы[0].Result
	if len(результат) == 0 || string(результат) == "null" {
		return fmt.Errorf("запрос вернул пусто: %s", truncate(запрос, 160))
	}
	return json.Unmarshal(результат, куда)
}

// firstMeaning достаёт текст ошибки из тела ответа: сервер отдаёт JSON, а в
// нём поле information с указанием места в запросе.
func firstMeaning(данные []byte) string {
	var разбор struct {
		Information string `json:"information"`
		Details     string `json:"details"`
	}
	if json.Unmarshal(данные, &разбор) == nil {
		if разбор.Information != "" {
			return разбор.Information
		}
		if разбор.Details != "" {
			return разбор.Details
		}
	}
	return truncate(string(данные), 300)
}

func truncate(текст string, сколько int) string {
	текст = strings.TrimSpace(текст)
	if len(текст) <= сколько {
		return текст
	}
	return текст[:сколько] + "…"
}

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
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"graph1c/internal/neterr"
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

// ВидСбоя различает классы ошибок SurrealDB. Раньше таймаут, обрыв связи и
// ошибка запроса приходили одной строкой, и вызывающий не мог понять, стоит ли
// повторять запрос или показывать человеку «ничего не найдено».
type ВидСбоя int

const (
	// СбойБазы — SurrealDB ответила, но запрос не выполнен: синтаксис, права,
	// несуществующая таблица. Повторять бессмысленно.
	СбойБазы ВидСбоя = iota + 1
	// СбойТаймаута — ответа не дождались. Повтор без нового дедлайна не поможет.
	СбойТаймаута
	// СбойСоединения — соединение не установлено или оборвано до ответа.
	// Только этот класс имеет смысл повторять.
	СбойСоединения
	// СбойОтмены — запрос отменён вызывающим: клиент закрыл соединение или
	// истёк его контекст.
	СбойОтмены
)

// ОшибкаЗапроса — ошибка SurrealDB с классом и понятным текстом.
type ОшибкаЗапроса struct {
	Вид     ВидСбоя
	Текст   string
	Причина error
}

func (о *ОшибкаЗапроса) Error() string { return о.Текст }

// Unwrap сохраняет исходную ошибку: по ней работают errors.Is и errors.As.
func (о *ОшибкаЗапроса) Unwrap() error { return о.Причина }

// ВидОшибки возвращает класс ошибки. Для чужих ошибок считает её ошибкой базы:
// лучше не повторять запрос, чем повторять неизвестно что.
func ВидОшибки(err error) ВидСбоя {
	var о *ОшибкаЗапроса
	if errors.As(err, &о) {
		return о.Вид
	}
	return СбойБазы
}

// классифицировать переводит ошибку транспорта или ответа в ОшибкаЗапроса.
func классифицировать(err error) error {
	if err == nil {
		return nil
	}
	var уже *ОшибкаЗапроса
	if errors.As(err, &уже) {
		return err
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return &ОшибкаЗапроса{
			Вид:     СбойТаймаута,
			Текст:   "SurrealDB не ответила за отведённое время (таймаут запроса)",
			Причина: err,
		}
	case errors.Is(err, context.Canceled):
		return &ОшибкаЗапроса{
			Вид:     СбойОтмены,
			Текст:   "запрос к SurrealDB отменён",
			Причина: err,
		}
	}
	var сетевая net.Error
	if errors.As(err, &сетевая) && сетевая.Timeout() {
		return &ОшибкаЗапроса{
			Вид:     СбойТаймаута,
			Текст:   "SurrealDB не ответила за отведённое время (таймаут запроса)",
			Причина: err,
		}
	}
	if neterr.ОтказВСоединении(err) {
		return &ОшибкаЗапроса{
			Вид: СбойСоединения,
			Текст: "нет связи с SurrealDB: соединение отклонено — " +
				"проверьте, что graph1c-runner и база запущены",
			Причина: err,
		}
	}
	if neterr.ОбрывСоединения(err) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) {
		return &ОшибкаЗапроса{
			Вид:     СбойСоединения,
			Текст:   "соединение с SurrealDB оборвано: " + err.Error(),
			Причина: err,
		}
	}
	return &ОшибкаЗапроса{
		Вид:     СбойБазы,
		Текст:   "ошибка SurrealDB: " + err.Error(),
		Причина: err,
	}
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

// Выполнить отправляет SurrealQL без ограничения по времени вызывающего.
// Используется загрузкой и пересборкой, где один запрос может идти минутами.
func (к *Клиент) Выполнить(запрос string) ([]Ответ, error) {
	return к.ВыполнитьКонтекст(context.Background(), запрос)
}

// ВыполнитьКонтекст отправляет SurrealQL и отменяет запрос вместе с ctx.
// Это и есть проброс отмены до базы: если MCP-клиент ушёл, HTTP-запрос к
// SurrealDB закрывается, а не висит до тридцатиминутного таймаута.
//
// Пустой ответ без операторов не считается успехом: на загрузке это выглядело
// бы как «записалось», а на самом деле ничего не записалось.
func (к *Клиент) ВыполнитьКонтекст(ctx context.Context, запрос string) ([]Ответ, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, классифицировать(err)
	}

	httpЗапрос, err := http.NewRequestWithContext(ctx, http.MethodPost, к.endpoint,
		bytes.NewReader([]byte(запрос)))
	if err != nil {
		return nil, классифицировать(err)
	}
	httpЗапрос.Header.Set("Content-Type", "text/plain; charset=utf-8")
	httpЗапрос.Header.Set("Accept", "application/json")
	httpЗапрос.Header.Set("surreal-ns", к.namespace)
	httpЗапрос.Header.Set("surreal-db", к.database)
	httpЗапрос.Header.Set("Authorization", к.authorization)

	httpОтвет, err := к.http.Do(httpЗапрос)
	if err != nil {
		return nil, классифицировать(err)
	}
	defer httpОтвет.Body.Close()

	данные, err := io.ReadAll(httpОтвет.Body)
	if err != nil {
		// Ответ уже начался, поэтому это не «обрыв до ответа»: повторять
		// запрос нельзя, иначе SELECT выполнится ещё раз без нужды.
		if причина := ctx.Err(); причина != nil {
			return nil, классифицировать(причина)
		}
		return nil, &ОшибкаЗапроса{
			Вид:     СбойБазы,
			Текст:   "ответ SurrealDB прочитан не полностью: " + err.Error(),
			Причина: err,
		}
	}
	if httpОтвет.StatusCode != http.StatusOK {
		return nil, &ОшибкаЗапроса{
			Вид: СбойБазы,
			Текст: fmt.Sprintf("SurrealDB вернула %d: %s",
				httpОтвет.StatusCode, firstMeaning(данные)),
			Причина: fmt.Errorf("HTTP %d", httpОтвет.StatusCode),
		}
	}

	var ответы []Ответ
	if err := json.Unmarshal(данные, &ответы); err != nil {
		return nil, &ОшибкаЗапроса{
			Вид:     СбойБазы,
			Текст:   fmt.Sprintf("разбор ответа SurrealDB: %v: %s", err, firstMeaning(данные)),
			Причина: err,
		}
	}
	if len(ответы) == 0 {
		return nil, &ОшибкаЗапроса{
			Вид: СбойБазы,
			Текст: fmt.Sprintf("SurrealDB приняла запрос, но операторов в ответе нет: %s",
				truncate(string(данные), 200)),
		}
	}
	// Любой оператор с состоянием не-OK проваливает всю пачку: молча пропущенная
	// запись выглядит как загруженные данные, которых нет.
	for i, о := range ответы {
		if о.Status != "" && о.Status != "OK" {
			return nil, &ОшибкаЗапроса{
				Вид: СбойБазы,
				Текст: fmt.Sprintf("оператор %d завершился как %s: %s",
					i, о.Status, truncate(firstMeaning([]byte(о.Result)), 300)),
			}
		}
	}
	return ответы, nil
}

// Значение выполняет запрос и разбирает единственный результат.
func (к *Клиент) Значение(запрос string, куда any) error {
	return к.ЗначениеКонтекст(context.Background(), запрос, куда)
}

// ЗначениеКонтекст выполняет запрос и разбирает единственный результат.
//
// Чтение идемпотентно, поэтому обрыв соединения до ответа повторяется
// ограниченно: не больше трёх попыток с паузами 200 и 400 мс. Таймауты и
// ошибки базы не повторяются: иначе один сбой превратился бы в тройной, а
// таймаут — в ещё более долгое ожидание.
func (к *Клиент) ЗначениеКонтекст(ctx context.Context, запрос string, куда any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	const попыток = 3
	for попытка := 1; попытка <= попыток; попытка++ {
		ответы, err := к.ВыполнитьКонтекст(ctx, запрос)
		if err != nil {
			if попытка == попыток || ВидОшибки(err) != СбойСоединения || ctx.Err() != nil {
				return err
			}
			пауза := time.Duration(попытка) * 200 * time.Millisecond
			select {
			case <-ctx.Done():
				return классифицировать(ctx.Err())
			case <-time.After(пауза):
			}
			continue
		}
		результат := ответы[0].Result
		if len(результат) == 0 || string(результат) == "null" {
			return &ОшибкаЗапроса{
				Вид:   СбойБазы,
				Текст: fmt.Sprintf("запрос вернул пусто: %s", truncate(запрос, 160)),
			}
		}
		if err := json.Unmarshal(результат, куда); err != nil {
			return &ОшибкаЗапроса{
				Вид:     СбойБазы,
				Текст:   "разбор результата SurrealDB: " + err.Error(),
				Причина: err,
			}
		}
		return nil
	}
	return &ОшибкаЗапроса{Вид: СбойСоединения, Текст: "запрос к SurrealDB не выполнен"}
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

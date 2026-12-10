package store

// Проверки надёжности клиента SurrealDB: контекст доходит до HTTP-запроса,
// таймаут возвращается за конечное время, обрыв чтения повторяется ограниченно,
// а ошибка базы — нет.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// функцияТранспорта подменяет сеть в тесте: настоящий SurrealDB не нужен.
type функцияТранспорта func(*http.Request) (*http.Response, error)

func (ф функцияТранспорта) RoundTrip(r *http.Request) (*http.Response, error) {
	return ф(r)
}

func ответSurreal(результат string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`[{"status":"OK","result":` + результат + `,"time":"1ms"}]`)),
	}
}

// Сервер принял соединение и не отвечает: запрос обязан прерваться по ctx, а
// не ждать пятиминутного ResponseHeaderTimeout.
func TestЗначениеКонтекстПрерываетсяПоТаймауту(t *testing.T) {
	запросДошёл := make(chan struct{}, 1)
	// Обработчик обязан дочитать тело: иначе сервер не заметит закрытие
	// соединения клиентом и httptest.Server.Close() будет ждать вечно.
	освободить := make(chan struct{})
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		запросДошёл <- struct{}{}
		<-освободить
	}))
	defer сервер.Close()
	defer close(освободить)

	к := Создать(сервер.URL, "root", "root", "ns", "db")
	ctx, отмена := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer отмена()

	начало := time.Now()
	var куда []map[string]any
	err := к.ЗначениеКонтекст(ctx, "SELECT 1;", &куда)
	if err == nil {
		t.Fatal("ожидалась ошибка таймаута, получен успех")
	}
	if ВидОшибки(err) != СбойТаймаута {
		t.Fatalf("класс ошибки %v, ожидался СбойТаймаута: %v", ВидОшибки(err), err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ошибка не сохранила context.DeadlineExceeded: %v", err)
	}
	if прошло := time.Since(начало); прошло > 3*time.Second {
		t.Errorf("таймаут сработал слишком поздно: %s", прошло)
	}
	select {
	case <-запросДошёл:
	case <-time.After(time.Second):
		t.Error("запрос не дошёл до сервера")
	}
	if !strings.Contains(err.Error(), "время") {
		t.Errorf("в тексте ошибки нет объяснения таймаута: %q", err)
	}
}

// Сервер закрыл соединение до ответа: чтение повторяется и проходит со второй
// попытки, а клиент видит результат, а не вечную ошибку.
func TestЗначениеКонтекстПовторяетОбрывЧтения(t *testing.T) {
	var попыток int32
	к := Создать("http://example.invalid", "root", "root", "ns", "db")
	к.http = &http.Client{Transport: функцияТранспорта(func(r *http.Request) (*http.Response, error) {
		if atomic.AddInt32(&попыток, 1) == 1 {
			return nil, io.EOF
		}
		return ответSurreal(`[{"n":1}]`), nil
	})}

	var строки []struct {
		N int `json:"n"`
	}
	if err := к.ЗначениеКонтекст(context.Background(), "SELECT 1;", &строки); err != nil {
		t.Fatalf("чтение не пережило обрыв: %v", err)
	}
	if попыток != 2 {
		t.Fatalf("попыток %d, ожидалось 2", попыток)
	}
	if len(строки) != 1 || строки[0].N != 1 {
		t.Fatalf("результат не разобран: %+v", строки)
	}
}

// Запись не повторяется: оборванный DELETE не должен выполниться дважды.
func TestВыполнитьКонтекстНеПовторяетОбрыв(t *testing.T) {
	var попыток int32
	к := Создать("http://example.invalid", "root", "root", "ns", "db")
	к.http = &http.Client{Transport: функцияТранспорта(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&попыток, 1)
		return nil, io.EOF
	})}

	_, err := к.ВыполнитьКонтекст(context.Background(), "DELETE cfg_use;")
	if err == nil {
		t.Fatal("ожидалась ошибка обрыва")
	}
	if ВидОшибки(err) != СбойСоединения {
		t.Fatalf("класс ошибки %v, ожидался СбойСоединения: %v", ВидОшибки(err), err)
	}
	if попыток != 1 {
		t.Fatalf("запись повторилась %d раз — это недопустимо", попыток)
	}
}

// Ошибка самой базы не повторяется: иначе один сбой превращается в три, а
// текст ошибки теряется за повторами.
func TestОшибкаБазыНеПовторяется(t *testing.T) {
	var попыток int32
	к := Создать("http://example.invalid", "root", "root", "ns", "db")
	к.http = &http.Client{Transport: функцияТранспорта(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&попыток, 1)
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"information":"таблица не найдена"}`)),
		}, nil
	})}

	var куда []map[string]any
	err := к.ЗначениеКонтекст(context.Background(), "SELECT * FROM нет_такой;", &куда)
	if err == nil {
		t.Fatal("ожидалась ошибка базы")
	}
	if ВидОшибки(err) != СбойБазы {
		t.Fatalf("класс ошибки %v, ожидался СбойБазы: %v", ВидОшибки(err), err)
	}
	if попыток != 1 {
		t.Fatalf("ошибка базы повторена %d раз", попыток)
	}
	if !strings.Contains(err.Error(), "таблица не найдена") {
		t.Errorf("текст ошибки базы потерян: %q", err)
	}
}

// Отмена клиента должна доходить до транспорта: запрос к SurrealDB закрывается
// вместе с ctx, а не продолжает занимать соединение.
func TestОтменаДоходитДоТранспорта(t *testing.T) {
	получили := make(chan struct{})
	к := Создать("http://example.invalid", "root", "root", "ns", "db")
	к.http = &http.Client{Transport: функцияТранспорта(func(r *http.Request) (*http.Response, error) {
		close(получили)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}

	ctx, отмена := context.WithCancel(context.Background())
	go func() {
		<-получили
		отмена()
	}()

	var куда []map[string]any
	err := к.ЗначениеКонтекст(ctx, "SELECT 1;", &куда)
	if err == nil {
		t.Fatal("ожидалась ошибка отмены")
	}
	if ВидОшибки(err) != СбойОтмены {
		t.Fatalf("класс ошибки %v, ожидался СбойОтмены: %v", ВидОшибки(err), err)
	}
}

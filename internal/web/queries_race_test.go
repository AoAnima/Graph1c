package web

// Воспроизведение C-01: два первых обращения к /api/bsl или /api/forms
// приходят одновременно, проходят проверку «индекс ещё не готов» и пишут
// карты индекса параллельно. Под -race это гонка, без замка — лишние запросы
// к базе и потеря одного из результатов.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"graph1c/internal/store"
)

// поддельнаяБаза отвечает на три запроса индекса методов и считает обращения.
func поддельнаяБаза(t *testing.T, задержка time.Duration) (*httptest.Server, *атомарныеСчётчики) {
	t.Helper()
	счётчики := &атомарныеСчётчики{}
	сервер := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		тело, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("чтение запроса: %v", err)
			http.Error(w, "плохой запрос", http.StatusBadRequest)
			return
		}
		запрос := string(тело)
		// Задержка расширяет окно между проверкой флага и записью карт: без
		// неё горутины успевают пройти инициализацию строго по очереди.
		time.Sleep(задержка)

		var результат string
		switch {
		case strings.Contains(запрос, "FROM cfg_declaration"):
			счётчики.объявления.Add(1)
			результат = `[{"name":"МойМетод","kind":"Процедура","line":3,"module_path":"/объект/ObjectModule.bsl"}]`
		case strings.Contains(запрос, "FROM cfg_call GROUP BY"):
			счётчики.вызовы.Add(1)
			результат = `[{"module_path":"/объект/ObjectModule.bsl","name":"ЧужойМетод","places":2}]`
		case strings.Contains(запрос, "FROM cfg_call_freq"):
			счётчики.частоты.Add(1)
			результат = `[{"name":"ЧужойМетод","total":5}]`
		default:
			t.Errorf("неожиданный запрос: %s", запрос)
			результат = `[]`
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `[{"status":"OK","result":%s}]`, результат)
	}))
	t.Cleanup(сервер.Close)
	return сервер, счётчики
}

type атомарныеСчётчики struct {
	объявления atomic.Int64
	вызовы     atomic.Int64
	частоты    atomic.Int64
}

// TestИндексМетодовОдинРаз проверяет, что параллельные первые обращения
// строят индекс ровно один раз и не пишут карты одновременно.
func TestИндексМетодовОдинРаз(t *testing.T) {
	сервер, счётчики := поддельнаяБаза(t, 20*time.Millisecond)
	п := &Панель{к: store.Создать(сервер.URL, "пользователь", "пароль", "ns", "db")}

	const горутин = 16
	старт := make(chan struct{})
	ошибки := make(chan error, горутин)
	var ждать sync.WaitGroup
	for i := 0; i < горутин; i++ {
		ждать.Add(1)
		go func() {
			defer ждать.Done()
			<-старт
			if _, err := п.ИндексМетодов(); err != nil {
				ошибки <- err
			}
		}()
	}
	close(старт)
	ждать.Wait()
	close(ошибки)
	for err := range ошибки {
		t.Fatalf("ИндексМетодов: %v", err)
	}

	индекс := п.индекс.Load()
	if индекс == nil {
		t.Fatal("индекс не опубликован")
	}
	if got := счётчики.объявления.Load(); got != 1 {
		t.Errorf("объявления прочитаны %d раз, ожидался 1", got)
	}
	if got := счётчики.вызовы.Load(); got != 1 {
		t.Errorf("вызовы прочитаны %d раз, ожидался 1", got)
	}
	if got := счётчики.частоты.Load(); got != 1 {
		t.Errorf("частоты прочитаны %d раз, ожидался 1", got)
	}
	if len(индекс.объявленияПо["/объект/ObjectModule.bsl"]) != 1 {
		t.Errorf("объявления не попали в индекс: %v", индекс.объявленияПо)
	}
	if len(индекс.вызовыПо["/объект/ObjectModule.bsl"]) != 1 {
		t.Errorf("вызовы не попали в индекс: %v", индекс.вызовыПо)
	}
	if индекс.частоты["ЧужойМетод"] != 5 {
		t.Errorf("частоты не попали в индекс: %v", индекс.частоты)
	}
}

// graph1c-web — веб-панель графа конфигурации 1С.
//
// Панель и контракт API взяты из 1c-mcp-help без изменений: те же страницы и
// те же шесть ручек. Отличается только источник данных — SurrealDB вместо
// SQLite, где рёбра уже посчитаны загрузкой.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"graph1c/internal/store"
	"graph1c/internal/web"
)

func main() {
	if err := запустить(); err != nil {
		fmt.Fprintln(os.Stderr, "graph1c-web:", err)
		os.Exit(1)
	}
}

func запустить() error {
	ф := flag.NewFlagSet("graph1c-web", flag.ExitOnError)
	адрес := ф.String("addr", "127.0.0.1:8000", "адрес SurrealDB")
	пользователь := ф.String("user", "root", "пользователь SurrealDB")
	пароль := ф.String("pass", "root", "пароль SurrealDB")
	пространство := ф.String("ns", "graph1c", "пространство")
	база := ф.String("db", "graph1c", "база")
	слушать := ф.String("listen", "127.0.0.1:8099", "адрес веб-панели")
	каталогWeb := ф.String("web", "web", "каталог со страницами панели")
	каталогCfg := ф.String("cfg", "", "каталог XML-выгрузки: нужен ручке /api/source за текстом метода")
	_ = ф.Parse(os.Args[1:])

	корень, err := полныйПуть(*каталогWeb)
	if err != nil {
		return err
	}
	if сведения, err := os.Stat(корень); err != nil || !сведения.IsDir() {
		return fmt.Errorf("каталог панели не найден: %s", корень)
	}

	// Каталог выгрузки необязателен: без него панель показывает всё, кроме
	// тела метода, и ручка /api/source отвечает объяснением, а не ошибкой.
	выгрузка := ""
	if *каталогCfg != "" {
		выгрузка, err = полныйПуть(*каталогCfg)
		if err != nil {
			return err
		}
		if сведения, err := os.Stat(выгрузка); err != nil || !сведения.IsDir() {
			return fmt.Errorf("каталог выгрузки не найден: %s", выгрузка)
		}
	}

	клиент := store.Создать(*адрес, *пользователь, *пароль, *пространство, *база)
	панель, err := web.Новая(клиент, корень, выгрузка, web.Соединение{
		Адрес: *адрес, Пользователь: *пользователь, Пароль: *пароль,
		Пространство: *пространство, База: *база,
	})
	if err != nil {
		return fmt.Errorf("не удалось прочитать граф из базы: %w", err)
	}
	сервер := &http.Server{
		Addr:              *слушать,
		Handler:           панель.Обработчик(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, отмена := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer отмена()

	go func() {
		<-ctx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = сервер.Shutdown(shutdownCtx)
	}()

	log.Printf("веб-панель: http://%s/", *слушать)
	log.Printf("база: %s/%s, страницы: %s", *пространство, *база, корень)
	go прогреть(панель)

	if err := сервер.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Print("веб-панель остановлена")
	return nil
}

// прогреть строит индекс методов заранее, до первого обращения из браузера:
// 38110 объявлений и 390558 вызовов не читаются на клик.
func прогреть(панель *web.Панель) {
	начло := time.Now()
	if err := панель.ИндексМетодов(); err != nil {
		log.Printf("прогрев: индекс методов недоступен: %v", err)
	}
	log.Printf("прогрев закончен за %s", time.Since(начло).Round(time.Millisecond))
}

// полныйПуть превращает относительный путь в абсолютный: рабочий каталог
// сервера не обязательно совпадает с каталогом запуска.
func полныйПуть(п string) (string, error) {
	if filepath.IsAbs(п) {
		return п, nil
	}
	рабочий, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Join(рабочий, п), nil
}

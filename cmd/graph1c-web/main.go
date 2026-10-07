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
	выгрузка := ф.String("cfg", "", "каталог XML-выгрузки: нужен для состава объекта в карточке")
	слушать := ф.String("listen", "127.0.0.1:8099", "адрес веб-панели")
	каталогWeb := ф.String("web", "web", "каталог со страницами панели")
	_ = ф.Parse(os.Args[1:])

	корень, err := полныйПуть(*каталогWeb)
	if err != nil {
		return err
	}
	if сведения, err := os.Stat(корень); err != nil || !сведения.IsDir() {
		return fmt.Errorf("каталог панели не найден: %s", корень)
	}

	выг := ""
	if *выгрузка != "" {
		выг, err = полныйПуть(*выгрузка)
		if err != nil {
			return err
		}
		if сведения, err := os.Stat(выг); err != nil || !сведения.IsDir() {
			return fmt.Errorf("каталог выгрузки не найден: %s", выг)
		}
	}

	клиент := store.Создать(*адрес, *пользователь, *пароль, *пространство, *база)
	панель := web.Новая(клиент, корень, выг)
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
	if выг == "" {
		log.Print("каталог выгрузки не задан: карточка объекта покажет состав пустым, " +
			"укажите -cfg <каталог выгрузки>")
	}

	if err := сервер.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Print("веб-панель остановлена")
	return nil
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
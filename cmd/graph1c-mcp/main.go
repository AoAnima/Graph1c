// graph1c-mcp — MCP-сервер графа конфигурации 1С.
//
// Отвечает на два вопроса агента: с кем связан объект и кто вызывает метод.
// Работает по stdio, как и полагается протоколу.
//
// ПРАВИЛО ПРОТОКОЛА: stdout принадлежит JSON-RPC. Любой диагностический вывод
// идёт в stderr, иначе поток сообщений рассыпается и клиент не разберёт ни
// одного ответа.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"graph1c/internal/dbase"
	"graph1c/internal/mcp"
	"graph1c/internal/store"
	"graph1c/internal/tools"
)

func main() {
	if err := запустить(); err != nil {
		// Ошибка уходит в stderr: stdout в этот момент может содержать
		// недописанное сообщение протокола.
		fmt.Fprintln(os.Stderr, "graph1c-mcp:", err)
		os.Exit(1)
	}
}

func запустить() error {
	ф := flag.NewFlagSet("graph1c-mcp", flag.ExitOnError)
	адрес := ф.String("addr", "127.0.0.1:8000", "адрес SurrealDB")
	пользователь := ф.String("user", "root", "пользователь SurrealDB")
	пароль := ф.String("pass", "root", "пароль SurrealDB")
	пространство := ф.String("ns", "graph1c", "пространство")
	база := ф.String("db", "graph1c", "база")
	выгрузка := ф.String("cfg", "", "каталог XML-выгрузки: нужен для чтения исходников методов")
	бинарьБазы := ф.String("db-bin", "", "путь к surreal.exe: база поднимется сама, если не отвечает")
	данныеБазы := ф.String("db-data", "", "каталог хранилища SurrealDB; обязателен вместе с -db-bin")
	движокБазы := ф.String("db-engine", dbase.ДвижокПоУмолчанию, "движок хранилища: surrealkv или rocksdb")
	журналБазы := ф.String("db-log", "", "журнал базы; пусто — рядом с хранилищем")
	_ = ф.Parse(os.Args[1:])

	ctx, отмена := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer отмена()

	// База поднимается до чтения stdin. Иначе хост успеет решить, что сервер
	// не отвечает: handshake не уйдёт, пока база не готова.
	адресБазы, err := dbase.Обеспечить(dbase.Параметры{
		Адрес:        *адрес,
		Бинарь:       *бинарьБазы,
		Данные:       *данныеБазы,
		Пользователь: *пользователь,
		Пароль:       *пароль,
		Движок:       *движокБазы,
		Журнал:       *журналБазы,
	})
	if err != nil {
		return err
	}
	if *бинарьБазы != "" {
		fmt.Fprintf(os.Stderr, "база готова: %s\n", адресБазы)
	}

	клиент := store.Создать(адресБазы, *пользователь, *пароль, *пространство, *база)

	граф := tools.Новый(клиент, *выгрузка)
	if *выгрузка != "" {
		if сведения, err := os.Stat(*выгрузка); err != nil || !сведения.IsDir() {
			return fmt.Errorf("каталог выгрузки не найден: %s", *выгрузка)
		}
		fmt.Fprintf(os.Stderr, "чтение исходников методов: %s\n", *выгрузка)
	}

	сервер := &mcp.Server{
		Name:    "graph1c",
		Title:   "Граф конфигурации 1С",
		Version: "0.1.0",
		Instructions: "Граф конфигурации 1С: объекты метаданных, связи по типам реквизитов, " +
			"модули, объявления и граф вызовов методов. Начинай с cfg_object_find, " +
			"если известно имя объекта, и с cfg_method_find, если известно имя метода. " +
			"Число мест вызова и место объявления метода даёт cfg_method_card.",
		Tools: граф.Инструменты(),
	}

	fmt.Fprintf(os.Stderr, "graph1c-mcp: %d инструментов, база %s/%s\n",
		len(сервер.Tools), *пространство, *база)

	if err := mcp.Serve(ctx, сервер, os.Stdin, os.Stdout); err != nil &&
		!errors.Is(err, mcp.ErrClosed) {
		return err
	}
	return nil
}

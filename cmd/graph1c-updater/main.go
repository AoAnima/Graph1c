// Command graph1c-updater выполняет автоматическое обновление Graph1c,
// подготовленное graph1c-runner.exe.
//
// Runner находит новый релиз GitHub, копирует этот бинарник во временный
// каталог, пишет JSON-план и запускает его отдельно. Обновлятор скачивает
// архив, проверяет SHA256, штатно останавливает runner, делает резервные
// копии data\db и управляемых файлов, заменяет runner/web/migrations/документы,
// запускает сервис, проверяет /api/health и при ошибке откатывается.
//
//	graph1c-updater -plan <plan.json>
//	graph1c-updater -version
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"graph1c/internal/selfupdate"
	"graph1c/internal/version"
)

func main() {
	путьПлана := flag.String("plan", "", "путь к JSON-плану обновления от graph1c-runner")
	показатьВерсию := flag.Bool("version", false, "показать версию обновлятора")
	токен := flag.String("token", "", "токен GitHub (по умолчанию GRAPH1C_UPDATE_TOKEN)")
	flag.Parse()

	if *показатьВерсию {
		fmt.Printf("graph1c-updater %s\n", version.Значение())
		return
	}
	if *путьПлана == "" {
		fmt.Fprintln(os.Stderr, "нужен флаг -plan <файл плана обновления>")
		fmt.Fprintln(os.Stderr, "обновление обычно запускается автоматически из graph1c-runner.exe")
		os.Exit(2)
	}
	план, ошибка := selfupdate.ПрочитатьПлан(*путьПлана)
	if ошибка != nil {
		fmt.Fprintln(os.Stderr, "ошибка:", ошибка)
		os.Exit(1)
	}

	// Если обновлятор запущен прямо из bin\graph1c-updater.exe, он не сможет
	// заменить сам себя: Windows блокирует запущенный exe. Перезапускаемся из
	// временной копии в data\updates, как это делает runner.
	if свойПуть, ошибкаПути := os.Executable(); ошибкаПути == nil && будетЗаменён(свойПуть, план) {
		if ошибка := перезапуститьсяИзКопии(свойПуть, план, os.Args[1:]); ошибка != nil {
			fmt.Fprintln(os.Stderr, "ошибка подготовки временной копии обновлятора:", ошибка)
			os.Exit(1)
		}
		return
	}
	// План не содержит секретов (токен передаётся через окружение); после
	// чтения файл плана можно удалить, чтобы не оставлять мусор в data\updates.
	_ = os.Remove(*путьПлана)

	установщик, ошибка := selfupdate.НовыйУстановщик(план, *токен)
	if ошибка != nil {
		fmt.Fprintln(os.Stderr, "ошибка:", ошибка)
		os.Exit(1)
	}
	defer установщик.Закрыть()

	контекст, стоп := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer стоп()
	if ошибка := установщик.Выполнить(контекст); ошибка != nil {
		fmt.Fprintln(os.Stderr, "обновление не выполнено:", ошибка)
		fmt.Fprintf(os.Stderr, "подробности в журнале: %s\n", план.Журнал)
		os.Exit(1)
	}
	fmt.Printf("обновление установлено: %s -> %s\n", план.ВерсияТекущая, план.ВерсияНовая)
}

func будетЗаменён(свойПуть string, план selfupdate.План) bool {
	свой, ошибка := filepath.Abs(свойПуть)
	if ошибка != nil {
		return false
	}
	цель := filepath.Join(план.КаталогУстановки, "bin", "graph1c-updater.exe")
	цель, ошибка = filepath.Abs(цель)
	if ошибка != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(свой), filepath.Clean(цель))
}

func перезапуститьсяИзКопии(свойПуть string, план selfupdate.План, аргументы []string) error {
	родитель := filepath.Join(план.КаталогУстановки, "data", "updates")
	if ошибка := os.MkdirAll(родитель, 0o755); ошибка != nil {
		return ошибка
	}
	каталог, ошибка := os.MkdirTemp(родитель, "self-*")
	if ошибка != nil {
		return ошибка
	}
	копия := filepath.Join(каталог, "graph1c-updater.exe")
	источник, ошибка := os.Open(свойПуть)
	if ошибка != nil {
		_ = os.RemoveAll(каталог)
		return ошибка
	}
	приёмник, ошибка := os.OpenFile(копия, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if ошибка != nil {
		_ = источник.Close()
		_ = os.RemoveAll(каталог)
		return ошибка
	}
	_, ошибкаКопии := io.Copy(приёмник, источник)
	_ = источник.Close()
	_ = приёмник.Close()
	if ошибкаКопии != nil {
		_ = os.RemoveAll(каталог)
		return ошибкаКопии
	}
	рабочийКаталог, _ := os.Getwd()
	if ошибка := selfupdate.ЗапуститьОтделённо(копия, рабочийКаталог, аргументы, os.Environ()); ошибка != nil {
		_ = os.RemoveAll(каталог)
		return ошибка
	}
	// Даём дочернему процессу время прочитать план до выхода родителя (сам
	// файл плана удалит уже дочерний процесс после чтения).
	time.Sleep(300 * time.Millisecond)
	return nil
}

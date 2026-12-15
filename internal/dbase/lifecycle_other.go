//go:build !windows

package dbase

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// МетаданныеБлокировки — сведения о процессе SurrealDB, которым управляет runner.
type МетаданныеБлокировки struct {
	PID         int    `json:"pid"`
	Исполняемый string `json:"exe"`
	Адрес       string `json:"bind"`
	Данные      string `json:"data_dir"`
	ЗапущенUnix int64  `json:"started_unix"`
}

func путьБлокировки(каталогДанных string) string {
	return filepath.Join(каталогДанных, "runner-db.lock.json")
}

// скрытьКонсоль на не-Windows ничего не делает: там runner запускается обычным
// процессом, и отдельного окна терминала не возникает.
func скрытьКонсоль(команда *exec.Cmd) {}

func записатьБлокировку(параметры Параметры, pid int) error {
	метаданные := МетаданныеБлокировки{PID: pid, Исполняемый: параметры.Бинарь, Адрес: параметры.Адрес, Данные: параметры.Данные, ЗапущенUnix: time.Now().Unix()}
	данные, ошибка := json.MarshalIndent(метаданные, "", "  ")
	if ошибка != nil {
		return ошибка
	}
	данные = append(данные, '\n')
	временный := путьБлокировки(параметры.Данные) + ".tmp"
	if ошибка := os.WriteFile(временный, данные, 0o644); ошибка != nil {
		return ошибка
	}
	return os.Rename(временный, путьБлокировки(параметры.Данные))
}

func прочитатьБлокировку(каталогДанных string) (МетаданныеБлокировки, error) {
	данные, ошибка := os.ReadFile(путьБлокировки(каталогДанных))
	if ошибка != nil {
		return МетаданныеБлокировки{}, ошибка
	}
	var метаданные МетаданныеБлокировки
	if ошибка := json.Unmarshal(данные, &метаданные); ошибка != nil {
		return МетаданныеБлокировки{}, ошибка
	}
	return метаданные, nil
}

func удалитьБлокировку(каталогДанных string) {
	_ = os.Remove(путьБлокировки(каталогДанных))
}

func создатьJobОбъект() (uintptr, error)                  { return 0, nil }
func назначитьПроцессВJob(_ uintptr, _ *os.Process) error { return nil }
func закрытьJobОбъект(_ uintptr)                          {}

func процессЖив(pid int) bool {
	if pid <= 0 {
		return false
	}
	процесс, ошибка := os.FindProcess(pid)
	if ошибка != nil {
		return false
	}
	_ = процесс
	// На unix нельзя надёжно проверить без сигнала; считаем живым.
	return true
}

func имяПроцессаПоPID(pid int) string {
	данные, ошибка := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if ошибка != nil {
		return ""
	}
	return string(данные)
}

func завершитьПроцессПоPID(pid int) error {
	процесс, ошибка := os.FindProcess(pid)
	if ошибка != nil {
		return ошибка
	}
	return процесс.Kill()
}

func найтиPIDПоПорту(адрес string) (int, error) {
	части := strings.Split(адрес, ":")
	портСтрока := части[len(части)-1]
	команда := exec.Command("sh", "-c", "lsof -ti tcp:"+портСтрока+" -sTCP:LISTEN | head -n 1")
	вывод, ошибка := команда.Output()
	if ошибка != nil {
		return 0, ошибка
	}
	pid, ошибка := strconv.Atoi(strings.TrimSpace(string(вывод)))
	if ошибка != nil {
		return 0, ошибка
	}
	return pid, nil
}

func совпадаетПроцессПроверка(метаданные МетаданныеБлокировки, параметры Параметры) bool {
	if метаданные.PID <= 0 {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(метаданные.Адрес), strings.TrimSpace(параметры.Адрес)) {
		return false
	}
	if filepath.Clean(strings.TrimSpace(метаданные.Данные)) != filepath.Clean(strings.TrimSpace(параметры.Данные)) {
		return false
	}
	имя := strings.ToLower(filepath.Base(имяПроцессаПоPID(метаданные.PID)))
	if имя == "" {
		return процессЖив(метаданные.PID)
	}
	return strings.Contains(имя, "surreal")
}

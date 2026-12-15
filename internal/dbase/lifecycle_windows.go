//go:build windows

package dbase

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	ядроДлл              = syscall.NewLazyDLL("kernel32.dll")
	процСоздатьJob       = ядроДлл.NewProc("CreateJobObjectW")
	процНастроитьJob     = ядроДлл.NewProc("SetInformationJobObject")
	процНазначитьJob     = ядроДлл.NewProc("AssignProcessToJobObject")
	процОткрытьПроцесс   = ядроДлл.NewProc("OpenProcess")
	процЗавершитьПроцесс = ядроДлл.NewProc("TerminateProcess")
	процИмяПроцесса      = ядроДлл.NewProc("QueryFullProcessImageNameW")
	процВремяПроцесса    = ядроДлл.NewProc("GetProcessTimes")
)

const (
	доступЗапросОграниченный  = 0x1000
	доступЗавершение          = 0x0001
	доступСинхронизация       = 0x00100000
	классРасширенныйЛимит     = 9
	лимитЗавершитьПриЗакрытии = 0x00002000
	созданиеБезОкна           = 0x08000000 // CREATE_NO_WINDOW
)

// скрытьКонсоль убирает чёрное окно SurrealDB. Иначе консольный процесс,
// запущенный из трей-приложения без консоли, получает собственное окно: стоит
// его закрыть — SurrealDB получает CTRL_CLOSE и гасится посреди сборки графа.
func скрытьКонсоль(команда *exec.Cmd) {
	if команда.SysProcAttr == nil {
		команда.SysProcAttr = &syscall.SysProcAttr{}
	}
	команда.SysProcAttr.CreationFlags |= созданиеБезОкна
}

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// МетаданныеБлокировки — сведения о процессе SurrealDB, которым управляет runner.
type МетаданныеБлокировки struct {
	PID         int    `json:"pid"`
	Исполняемый string `json:"exe"`
	Адрес       string `json:"bind"`
	Данные      string `json:"data_dir"`
	ЗапущенUnix int64  `json:"started_unix"`
}

// путьБлокировки возвращает путь lock-файла SurrealDB.
func путьБлокировки(каталогДанных string) string {
	return filepath.Join(каталогДанных, "runner-db.lock.json")
}

// записатьБлокировку сохраняет метаданные управляемого процесса SurrealDB.
func записатьБлокировку(параметры Параметры, pid int) error {
	метаданные := МетаданныеБлокировки{
		PID:         pid,
		Исполняемый: параметры.Бинарь,
		Адрес:       параметры.Адрес,
		Данные:      параметры.Данные,
		ЗапущенUnix: time.Now().Unix(),
	}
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

// прочитатьБлокировку читает lock-файл процесса SurrealDB.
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

// удалитьБлокировку удаляет lock-файл процесса SurrealDB.
func удалитьБлокировку(каталогДанных string) {
	_ = os.Remove(путьБлокировки(каталогДанных))
}

// создатьJobОбъект создаёт Job Object, который завершает процессы при закрытии handle.
func создатьJobОбъект() (uintptr, error) {
	handle, _, err := процСоздатьJob.Call(0, 0)
	if handle == 0 {
		return 0, fmt.Errorf("CreateJobObject: %v", err)
	}
	info := jobObjectExtendedLimitInformation{}
	info.BasicLimitInformation.LimitFlags = лимитЗавершитьПриЗакрытии
	ret, _, err2 := процНастроитьJob.Call(
		handle,
		uintptr(классРасширенныйЛимит),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if ret == 0 {
		_ = syscall.CloseHandle(syscall.Handle(handle))
		return 0, fmt.Errorf("SetInformationJobObject: %v", err2)
	}
	return handle, nil
}

// назначитьПроцессВJob привязывает процесс к Job Object.
func назначитьПроцессВJob(job uintptr, процесс *os.Process) error {
	if job == 0 || процесс == nil {
		return nil
	}
	handle, _, err := процОткрытьПроцесс.Call(uintptr(0x1FFFFF), 0, uintptr(процесс.Pid))
	if handle == 0 {
		return fmt.Errorf("OpenProcess(%d): %v", процесс.Pid, err)
	}
	defer syscall.CloseHandle(syscall.Handle(handle))
	ret, _, err2 := процНазначитьJob.Call(job, handle)
	if ret == 0 {
		return fmt.Errorf("AssignProcessToJobObject: %v", err2)
	}
	return nil
}

// процессЖив проверяет, что процесс с PID существует.
func процессЖив(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, _, _ := процОткрытьПроцесс.Call(uintptr(доступЗапросОграниченный|доступСинхронизация), 0, uintptr(pid))
	if handle == 0 {
		return false
	}
	_ = syscall.CloseHandle(syscall.Handle(handle))
	return true
}

// имяПроцессаПоPID возвращает путь exe процесса (если доступно).
func имяПроцессаПоPID(pid int) string {
	handle, _, _ := процОткрытьПроцесс.Call(uintptr(доступЗапросОграниченный), 0, uintptr(pid))
	if handle == 0 {
		return ""
	}
	defer syscall.CloseHandle(syscall.Handle(handle))
	буфер := make([]uint16, 1024)
	размер := uint32(len(буфер))
	ret, _, _ := процИмяПроцесса.Call(handle, 0, uintptr(unsafe.Pointer(&буфер[0])), uintptr(unsafe.Pointer(&размер)))
	if ret == 0 || размер == 0 {
		return ""
	}
	return syscall.UTF16ToString(буфер[:размер])
}

// завершитьПроцессПоPID принудительно завершает процесс по PID.
func завершитьПроцессПоPID(pid int) error {
	handle, _, err := процОткрытьПроцесс.Call(uintptr(доступЗавершение|доступСинхронизация), 0, uintptr(pid))
	if handle == 0 {
		return fmt.Errorf("OpenProcess(%d): %v", pid, err)
	}
	defer syscall.CloseHandle(syscall.Handle(handle))
	ret, _, err2 := процЗавершитьПроцесс.Call(handle, 1)
	if ret == 0 {
		return fmt.Errorf("TerminateProcess(%d): %v", pid, err2)
	}
	_, _ = syscall.WaitForSingleObject(syscall.Handle(handle), 5000)
	return nil
}

// найтиPIDПоПорту пытается определить PID слушателя TCP-порта (Windows).
func найтиPIDПоПорту(адрес string) (int, error) {
	_, портСтрока, ошибка := splitHostPort(адрес)
	if ошибка != nil {
		return 0, ошибка
	}
	команда := exec.Command("cmd", "/c", "netstat -ano -p tcp")
	вывод, ошибка := команда.Output()
	if ошибка != nil {
		return 0, ошибка
	}
	порт := ":" + портСтрока
	for _, строка := range strings.Split(string(вывод), "\n") {
		поля := strings.Fields(strings.TrimSpace(строка))
		if len(поля) < 5 {
			continue
		}
		if !strings.EqualFold(поля[0], "TCP") {
			continue
		}
		if !strings.HasSuffix(поля[1], порт) {
			continue
		}
		if !strings.EqualFold(поля[3], "LISTENING") {
			continue
		}
		pid, ошибкаПреобразования := strconv.Atoi(поля[4])
		if ошибкаПреобразования == nil && pid > 0 {
			return pid, nil
		}
	}
	return 0, fmt.Errorf("PID для порта %s не найден", портСтрока)
}

func splitHostPort(адрес string) (string, string, error) {
	// маленькая обёртка, чтобы не тянуть net в этом файле дополнительно
	части := strings.Split(адрес, ":")
	if len(части) == 2 {
		return части[0], части[1], nil
	}
	// [::1]:8000
	if strings.HasPrefix(адрес, "[") {
		индекс := strings.LastIndex(адрес, "]:")
		if индекс > 0 {
			return адрес[1:индекс], адрес[индекс+2:], nil
		}
	}
	return "", "", errors.New("некорректный адрес: " + адрес)
}

// совпадаетПроцессПроверка проверяет, что PID похож на наш surreal.exe.
func совпадаетПроцессПроверка(метаданные МетаданныеБлокировки, параметры Параметры) bool {
	if метаданные.PID <= 0 {
		return false
	}
	if !строкиРавныБезУчётаРегистра(метаданные.Адрес, параметры.Адрес) {
		return false
	}
	if !путиРавны(метаданные.Данные, параметры.Данные) {
		return false
	}
	имя := имяПроцессаПоPID(метаданные.PID)
	if имя == "" {
		// не смогли прочитать имя (прав нет) — доверяем lock только если PID жив
		// и конфиг совпал; это лучше, чем терять управление.
		return процессЖив(метаданные.PID)
	}
	базаИмени := strings.ToLower(filepath.Base(имя))
	return strings.Contains(базаИмени, "surreal")
}

func строкиРавныБезУчётаРегистра(а, б string) bool {
	return strings.EqualFold(strings.TrimSpace(а), strings.TrimSpace(б))
}

func путиРавны(а, б string) bool {
	нормА := strings.ToLower(filepath.Clean(strings.TrimSpace(а)))
	нормБ := strings.ToLower(filepath.Clean(strings.TrimSpace(б)))
	return нормА == нормБ
}

// закрытьJobОбъект закрывает handle Job Object.
func закрытьJobОбъект(job uintptr) {
	if job == 0 {
		return
	}
	_ = syscall.CloseHandle(syscall.Handle(job))
}

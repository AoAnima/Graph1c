//go:build windows

package selfupdate

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32DLL                    = syscall.NewLazyDLL("user32.dll")
	procEnumWindows              = user32DLL.NewProc("EnumWindows")
	procGetWindowThreadProcessID = user32DLL.NewProc("GetWindowThreadProcessId")
	procGetClassNameW            = user32DLL.NewProc("GetClassNameW")
	procPostMessageW             = user32DLL.NewProc("PostMessageW")

	kernel32DLL                   = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcess               = kernel32DLL.NewProc("OpenProcess")
	procWaitForSingleObject       = kernel32DLL.NewProc("WaitForSingleObject")
	procTerminateProcess          = kernel32DLL.NewProc("TerminateProcess")
	procQueryFullProcessImageName = kernel32DLL.NewProc("QueryFullProcessImageNameW")
)

const (
	доступСинхронизация = 0x00100000
	доступЗавершение    = 0x0001
	доступЗапросИмени   = 0x1000
	окноЗакрыть         = 0x0010
	ожиданиеТаймаута    = 0x00000102
	создатьНовуюГруппу  = 0x00000200
)

func запуститьОтделённо(exe, workDir string, args, env []string) error {
	команда := exec.Command(exe, args...)
	if workDir != "" {
		команда.Dir = workDir
	}
	if env != nil {
		команда.Env = env
	}
	команда.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: создатьНовуюГруппу,
	}
	if ошибка := команда.Start(); ошибка != nil {
		return ошибка
	}
	_ = команда.Process.Release()
	return nil
}

// ЗапуститьРаннер запускает новый graph1c-runner.exe после замены файлов.
func ЗапуститьРаннер(exe, workDir string, args, env []string) (int, error) {
	команда := exec.Command(exe, args...)
	if workDir != "" {
		команда.Dir = workDir
	}
	if env != nil {
		команда.Env = env
	}
	команда.SysProcAttr = &syscall.SysProcAttr{CreationFlags: создатьНовуюГруппу}
	if ошибка := команда.Start(); ошибка != nil {
		return 0, ошибка
	}
	pid := команда.Process.Pid
	_ = команда.Process.Release()
	return pid, nil
}

func открытьПроцесс(pid int, доступ uint32) (syscall.Handle, error) {
	handle, _, ошибка := procOpenProcess.Call(uintptr(доступ), 0, uintptr(pid))
	if handle == 0 {
		return 0, fmt.Errorf("OpenProcess(%d): %v", pid, ошибка)
	}
	return syscall.Handle(handle), nil
}

func процессЖив(pid int) bool {
	handle, ошибка := открытьПроцесс(pid, доступСинхронизация|доступЗапросИмени)
	if ошибка != nil {
		return false
	}
	defer syscall.CloseHandle(handle)
	результат, _, _ := procWaitForSingleObject.Call(uintptr(handle), 0)
	return результат == ожиданиеТаймаута
}

func имяПроцесса(pid int) string {
	handle, ошибка := открытьПроцесс(pid, доступЗапросИмени)
	if ошибка != nil {
		return ""
	}
	defer syscall.CloseHandle(handle)
	буфер := make([]uint16, 1024)
	размер := uint32(len(буфер))
	результат, _, _ := procQueryFullProcessImageName.Call(
		uintptr(handle), 0, uintptr(unsafe.Pointer(&буфер[0])), uintptr(unsafe.Pointer(&размер)))
	if результат == 0 || размер == 0 {
		return ""
	}
	return syscall.UTF16ToString(буфер[:размер])
}

// ОстановитьРаннер штатно закрывает окно трея (SystrayClass) процесса runner
// и ждёт его завершения. Win32 WM_CLOSE — тот же путь, что и кнопка «Выход»
// в меню трея: runner успевает остановить HTTP-серверы и SurrealDB.
func ОстановитьРаннер(pid int, таймаут time.Duration) error {
	if pid <= 0 {
		return nil
	}
	if !процессЖив(pid) {
		return nil
	}
	if имя := имяПроцесса(pid); имя != "" {
		нижнее := strings.ToLower(имя)
		if !strings.HasSuffix(нижнее, "graph1c-runner.exe") {
			return fmt.Errorf("процесс с PID %d — не graph1c-runner.exe (%s)", pid, имя)
		}
	}
	if таймаут <= 0 {
		таймаут = 60 * time.Second
	}
	дедлайн := time.Now().Add(таймаут)
	отправлено := false
	for {
		if !процессЖив(pid) {
			return nil
		}
		if !отправлено {
			if закрытьОкнаТрея(pid) > 0 {
				отправлено = true
			}
		}
		if time.Now().After(дедлайн) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !отправлено {
		return fmt.Errorf("у процесса runner PID %d не найдено окно трея; штатная остановка не удалась", pid)
	}
	return fmt.Errorf("runner PID %d не завершился за %v", pid, таймаут)
}

func закрытьОкнаТрея(pid int) int {
	количество := 0
	колбэк := syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
		var pidОкна uint32
		procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pidОкна)))
		if int(pidОкна) != pid {
			return 1
		}
		буфер := make([]uint16, 256)
		длина, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&буфер[0])), uintptr(len(буфер)))
		if длина == 0 {
			return 1
		}
		класс := syscall.UTF16ToString(буфер[:длина])
		if класс == "SystrayClass" {
			procPostMessageW.Call(hwnd, окноЗакрыть, 0, 0)
			количество++
		}
		return 1
	})
	procEnumWindows.Call(колбэк, 0)
	return количество
}

// ОстановитьРаннерЖёстко — крайняя мера при откате, если новый runner завис
// и не реагирует на штатное закрытие окна.
func ОстановитьРаннерЖёстко(pid int) error {
	if pid <= 0 {
		return nil
	}
	handle, ошибка := открытьПроцесс(pid, доступЗавершение|доступСинхронизация)
	if ошибка != nil {
		if !процессЖив(pid) {
			return nil
		}
		return ошибка
	}
	defer syscall.CloseHandle(handle)
	результат, _, ошибкаЗавершения := procTerminateProcess.Call(uintptr(handle), 1)
	if результат == 0 {
		return fmt.Errorf("TerminateProcess(%d): %v", pid, ошибкаЗавершения)
	}
	procWaitForSingleObject.Call(uintptr(handle), 5000)
	return nil
}

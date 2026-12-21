//go:build !windows

package selfupdate

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func запуститьОтделённо(exe, workDir string, args, env []string) error {
	команда := exec.Command(exe, args...)
	if workDir != "" {
		команда.Dir = workDir
	}
	if env != nil {
		команда.Env = env
	}
	команда.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if ошибка := команда.Start(); ошибка != nil {
		return ошибка
	}
	_ = команда.Process.Release()
	return nil
}

// ЗапуститьРаннер запускает новый runner после замены файлов.
func ЗапуститьРаннер(exe, workDir string, args, env []string) (int, error) {
	команда := exec.Command(exe, args...)
	if workDir != "" {
		команда.Dir = workDir
	}
	if env != nil {
		команда.Env = env
	}
	команда.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if ошибка := команда.Start(); ошибка != nil {
		return 0, ошибка
	}
	pid := команда.Process.Pid
	_ = команда.Process.Release()
	return pid, nil
}

// ОстановитьРаннер на не-Windows посылает SIGINT и ждёт завершения.
func ОстановитьРаннер(pid int, таймаут time.Duration) error {
	if pid <= 0 {
		return nil
	}
	процесс, ошибка := os.FindProcess(pid)
	if ошибка != nil {
		return nil
	}
	_ = процесс.Signal(os.Interrupt)
	if таймаут <= 0 {
		таймаут = 60 * time.Second
	}
	дедлайн := time.Now().Add(таймаут)
	for time.Now().Before(дедлайн) {
		if ошибка := процесс.Signal(syscall.Signal(0)); ошибка != nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("процесс %d не завершился за %v", pid, таймаут)
}

// ОстановитьРаннерЖёстко завершает процесс принудительно.
func ОстановитьРаннерЖёстко(pid int) error {
	if pid <= 0 {
		return nil
	}
	процесс, ошибка := os.FindProcess(pid)
	if ошибка != nil {
		return nil
	}
	return процесс.Kill()
}

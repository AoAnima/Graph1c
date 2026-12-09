package v8dump

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// ПараметрыВыгрузки описывает параметры выгрузки конфигурации 1С в XML.
type ПараметрыВыгрузки struct {
	Сервер1С       string
	База1С         string
	Пользователь1С string
	Пароль1С       string
	ПутьКПлатформе string
	КаталогВыгрузки string
	РежимВыгрузки  string // Full | Changes
}

// НайтиПлатформу находит путь к 1cv8.exe.
// Приоритет: указанный путь; затем поиск в стандартных каталогах установки 1С.
func НайтиПлатформу(указанныйПуть string) (string, error) {
	if strings.TrimSpace(указанныйПуть) != "" {
		кандидат := strings.TrimSpace(указанныйПуть)
		сведения, ошибка := os.Stat(кандидат)
		if ошибка == nil && !сведения.IsDir() {
			return кандидат, nil
		}
		if ошибка == nil && сведения.IsDir() {
			кандидатExe := filepath.Join(кандидат, "1cv8.exe")
			if _, ошибкаExe := os.Stat(кандидатExe); ошибкаExe == nil {
				return кандидатExe, nil
			}
		}
		return "", fmt.Errorf("1cv8.exe не найден по указанному пути: %s", указанныйПуть)
	}

	корни := []string{}
	for _, имя := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		значение := os.Getenv(имя)
		if значение != "" {
			корни = append(корни, filepath.Join(значение, "1cv8"))
		}
	}
	// Явные типовые пути (на случай пустых env).
	корни = append(корни,
		`C:\Program Files\1cv8`,
		`C:\Program Files (x86)\1cv8`,
	)

	кандидаты := []string{}
	видели := map[string]bool{}
	for _, корень := range корни {
		совпадения, _ := filepath.Glob(filepath.Join(корень, "*", "bin", "1cv8.exe"))
		for _, путь := range совпадения {
			норм := strings.ToLower(filepath.Clean(путь))
			if видели[норм] {
				continue
			}
			видели[норм] = true
			кандидаты = append(кандидаты, путь)
		}
	}
	if len(кандидаты) == 0 {
		return "", errors.New("1cv8.exe не найден. Укажите путь к платформе 1С (v8path)")
	}
	sort.Slice(кандидаты, func(i, j int) bool { return кандидаты[i] > кандидаты[j] })
	return кандидаты[0], nil
}

// ВыгрузитьКонфигурациюВXML выгружает конфигурацию серверной ИБ 1С в каталог XML.
// Возвращает путь к файлу лога 1cv8.
func ВыгрузитьКонфигурациюВXML(параметры ПараметрыВыгрузки, журнал func(string, ...any)) (string, error) {
	if strings.TrimSpace(параметры.Сервер1С) == "" || strings.TrimSpace(параметры.База1С) == "" {
		return "", errors.New("не указаны сервер или база 1С")
	}
	путьКПлатформе, ошибка := НайтиПлатформу(параметры.ПутьКПлатформе)
	if ошибка != nil {
		return "", ошибка
	}
	if ошибка := os.MkdirAll(параметры.КаталогВыгрузки, 0o755); ошибка != nil {
		return "", fmt.Errorf("не удалось создать каталог выгрузки %s: %w", параметры.КаталогВыгрузки, ошибка)
	}

	файлЛога := filepath.Join(os.TempDir(), fmt.Sprintf("graph1c-dump-%d.log", os.Getpid()))
	аргументы := []string{
		"DESIGNER",
		"/DisableStartupDialogs",
		"/S", параметры.Сервер1С + "\\" + параметры.База1С,
	}
	if strings.TrimSpace(параметры.Пользователь1С) != "" {
		аргументы = append(аргументы, "/N"+параметры.Пользователь1С)
	}
	if параметры.Пароль1С != "" {
		аргументы = append(аргументы, "/P"+параметры.Пароль1С)
	}
	аргументы = append(аргументы,
		"/DumpConfigToFiles", параметры.КаталогВыгрузки,
		"-Format", "Hierarchical",
	)
	режим := strings.ToLower(strings.TrimSpace(параметры.РежимВыгрузки))
	if режим == "" || режим == "changes" || режим == "incremental" {
		аргументы = append(аргументы, "-update", "-force")
		журнал("режим выгрузки: Changes (-update -force)")
	} else {
		журнал("режим выгрузки: Full")
	}
	аргументы = append(аргументы, "/Out", файлЛога)

	журнал("платформа 1С: %s", путьКПлатформе)
	журнал("сервер/база: %s/%s", параметры.Сервер1С, параметры.База1С)
	журнал("каталог выгрузки: %s", параметры.КаталогВыгрузки)
	журнал("запуск: 1cv8.exe DESIGNER /DumpConfigToFiles ...")

	команда := exec.Command(путьКПлатформе, аргументы...)
	вывод, ошибкаЗапуска := команда.CombinedOutput()
	if ошибкаЗапуска != nil {
		текстЛога := прочитатьХвостЛога(файлЛога, 4000)
		текстВывода := strings.TrimSpace(string(вывод))
		сообщение := объяснитьОшибку1С(ошибкаЗапуска, текстЛога, текстВывода)
		return файлЛога, fmt.Errorf("%s", сообщение)
	}

	журнал("выгрузка XML завершена успешно")
	return файлЛога, nil
}

func прочитатьХвостЛога(путь string, лимит int) string {
	данные, ошибка := os.ReadFile(путь)
	if ошибка != nil {
		return ""
	}
	текст := strings.TrimSpace(string(данные))
	if len(текст) <= лимит {
		return текст
	}
	return "... " + текст[len(текст)-лимит:]
}

// объяснитьОшибку1С превращает ошибку запуска 1cv8 в понятное сообщение для панели.
func объяснитьОшибку1С(ошибкаЗапуска error, лог string, вывод string) string {
	всё := strings.ToLower(лог + "\n" + вывод + "\n" + ошибкаЗапуска.Error())

	причина := "не удалось выгрузить конфигурацию через 1cv8 DESIGNER"
	switch {
	case strings.Contains(всё, "заблок") || strings.Contains(всё, "lock") || strings.Contains(всё, "монопол") || strings.Contains(всё, "exclusive") || strings.Contains(всё, "разделен") || strings.Contains(всё, "конфигуратор"):
		причина = "не удалось подключиться/выгрузить: конфигуратор или информационная база заняты (блокировка/монопольный режим)"
	case strings.Contains(всё, "auth") || strings.Contains(всё, "аутенти") || strings.Contains(всё, "парол") || strings.Contains(всё, "пользовател") || strings.Contains(всё, "logon"):
		причина = "ошибка авторизации в 1С (проверьте пользователя и пароль)"
	case strings.Contains(всё, "сервер") && strings.Contains(всё, "недоступ") || strings.Contains(всё, "cluster") || strings.Contains(всё, "infobase"):
		причина = "не удалось подключиться к серверу/информационной базе 1С"
	case strings.Contains(всё, "не найден") || strings.Contains(всё, "not found"):
		причина = "не найден файл/ресурс при запуске выгрузки 1С"
	}

	детали := strings.TrimSpace(лог)
	if детали == "" {
		детали = strings.TrimSpace(вывод)
	}
	if детали == "" {
		детали = ошибкаЗапуска.Error()
	}
	if len(детали) > 2000 {
		детали = "... " + детали[len(детали)-2000:]
	}
	return fmt.Sprintf("%s. Код/ошибка: %v. Лог 1cv8: %s", причина, ошибкаЗапуска, детали)
}

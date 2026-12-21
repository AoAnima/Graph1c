package web

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"graph1c/internal/selfupdate"
	"graph1c/internal/version"
)

// УстановитьОбновление подключает службу автоматического обновления.
func (п *Панель) УстановитьОбновление(с *selfupdate.Служба) {
	п.обновление = с
	if с != nil {
		п.применитьНастройкиОбновления()
	}
}

// применитьНастройкиОбновления передаёт службе актуальные параметры из
// снимка настроек панели. Вызывается после сохранения настроек из UI.
func (п *Панель) применитьНастройкиОбновления() {
	if п.обновление == nil {
		return
	}
	н := п.текущиеНастройки()
	п.обновление.ОбновитьНастройки(selfupdate.Настройки{
		Репозиторий:    н.репозиторийОбновлений,
		Токен:          н.токенОбновлений,
		Авто:           н.обновлениеАвто,
		Интервал:       time.Duration(н.интервалОбновленийМинут) * time.Minute,
		ИнтервалМинут:  н.интервалОбновленийМинут,
		РезервнаяКопия: н.резервнаяКопияОбновления,
		ХранитьКопий:   н.числоКопийОбновления,
	})
}

// состояниеОбновления отдаёт статус службы либо заглушку, если она не подключена.
func (п *Панель) состояниеОбновления() any {
	if п.обновление == nil {
		return map[string]any{
			"enabled": false,
			"current": version.Значение(),
			"state":   "disabled",
		}
	}
	return п.обновление.Статус()
}

func (п *Панель) ручкиОбновления(м *http.ServeMux) {
	м.HandleFunc("/api/update", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "нужен GET", http.StatusMethodNotAllowed)
			return
		}
		отдать(w, п.состояниеОбновления())
	})

	м.HandleFunc("/api/update/check", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "нужен POST", http.StatusMethodNotAllowed)
			return
		}
		if п.обновление == nil {
			отдать(w, map[string]any{"ok": false, "error": "служба обновления не подключена"})
			return
		}
		состояние, ошибка := п.обновление.Проверить(r.Context())
		if ошибка != nil {
			отдать(w, map[string]any{"ok": false, "error": ошибка.Error(), "update": состояние})
			return
		}
		отдать(w, map[string]any{"ok": true, "update": состояние})
	})

	м.HandleFunc("/api/update/install", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "нужен POST", http.StatusMethodNotAllowed)
			return
		}
		if п.обновление == nil {
			отдать(w, map[string]any{"ok": false, "error": "служба обновления не подключена"})
			return
		}
		состояние, ошибка := п.обновление.Установить(r.Context(), true)
		if ошибка != nil {
			отдать(w, map[string]any{"ok": false, "error": ошибка.Error(), "update": состояние})
			return
		}
		отдать(w, map[string]any{"ok": true, "update": состояние})
	})

	м.HandleFunc("/api/update/log", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "нужен GET", http.StatusMethodNotAllowed)
			return
		}
		if п.обновление == nil {
			отдать(w, map[string]any{"lines": []string{}})
			return
		}
		состояние := п.обновление.Статус()
		строк := 200
		if n, ошибка := strconv.Atoi(r.URL.Query().Get("lines")); ошибка == nil && n > 0 && n <= 2000 {
			строк = n
		}
		строки, ошибка := прочитатьХвостЖурнала(состояние.LogFile, строк)
		if ошибка != nil {
			отдать(w, map[string]any{"lines": []string{}, "error": ошибка.Error()})
			return
		}
		отдать(w, map[string]any{"lines": строки, "file": состояние.LogFile})
	})
}

func прочитатьХвостЖурнала(путь string, строк int) ([]string, error) {
	путь = strings.TrimSpace(путь)
	if путь == "" {
		return []string{}, nil
	}
	сведения, ошибка := os.Stat(путь)
	if ошибка != nil {
		if os.IsNotExist(ошибка) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("журнал обновления: %w", ошибка)
	}
	размер := сведения.Size()
	if размер > 2<<20 {
		размер = 2 << 20
	}
	файл, ошибка := os.Open(путь)
	if ошибка != nil {
		return nil, fmt.Errorf("журнал обновления: %w", ошибка)
	}
	defer файл.Close()
	if сведения.Size() > размер {
		if _, ошибка := файл.Seek(сведения.Size()-размер, 0); ошибка != nil {
			return nil, ошибка
		}
	}
	данные, ошибка := io.ReadAll(файл)
	if ошибка != nil {
		return nil, ошибка
	}
	if len(данные) > int(размер) {
		данные = данные[len(данные)-int(размер):]
	}
	части := strings.Split(strings.TrimRight(string(данные), "\r\n"), "\n")
	if len(части) > строк {
		части = части[len(части)-строк:]
	}
	for i := range части {
		части[i] = strings.TrimRight(части[i], "\r")
	}
	return части, nil
}

package web

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"graph1c/internal/ops"
)

// ручкаИмпортаИсточникаГлавы принимает путь или загруженные файлы и
// запускает операцию guide-load. Ответ приходит сразу: разбор, запись и
// построение связей идут в горутине операции, а панель следит за журналом и
// прогрессом через /api/ops/log.
func (п *Панель) ручкаИмпортаИсточникаГлавы(м *http.ServeMux) {
	м.HandleFunc("/api/guide-source/import", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "нужен POST", http.StatusMethodNotAllowed)
			return
		}

		// Без лимита по размеру (по договорённости). Multipart читает потоково
		// в temp файлы, а наши копии лежат в data/uploads до конца операции.
		if err := r.ParseMultipartForm(32 << 20); err != nil && err != http.ErrNotMultipart {
			отдать(w, map[string]any{"ok": false, "error": "разбор формы: " + err.Error()})
			return
		}

		путь := strings.TrimSpace(r.FormValue("path"))
		загруженныйПуть, каталогЗагрузок, загруженоФайлов, ошибкаЗагрузки := п.сохранитьЗагруженныеФайлыГлавы(r)
		if ошибкаЗагрузки != nil {
			отдать(w, map[string]any{"ok": false, "error": ошибкаЗагрузки.Error()})
			return
		}

		источник := путь
		if источник == "" {
			источник = загруженныйПуть
		} else if каталогЗагрузок != "" {
			// Указан путь — загруженные файлы лишние, не оставляем мусор.
			_ = os.RemoveAll(каталогЗагрузок)
			каталогЗагрузок = ""
		}
		if источник == "" {
			отдать(w, map[string]any{"ok": false, "error": "нужно указать путь или выбрать файл/папку"})
			return
		}

		о, есть := ops.Найти("guide-load")
		if !есть {
			отдать(w, map[string]any{"ok": false, "error": "операция guide-load не зарегистрирована"})
			return
		}

		текущие := п.текущиеНастройки()
		н := ops.Настройки{
			Адрес: п.адрес, Пользователь: п.пользователь, Пароль: п.пароль,
			Пространство: п.пространство, База: п.база,
			Выгрузка: текущие.выгрузка, Глава: источник, Архивы: текущие.каталогПлатформы,
			ВременныйИсточник: каталогЗагрузок,
			СохранитьИсточник: п.запомнитьИсточникГлавы8,
			БинарьБД:          п.бинарьБД, ДанныеБД: п.данныеБД,
			ДвижокБД: п.движокБД, ЖурналБД: п.журналБД,
			УправляемаяБД: п.управляемаяБД,
		}
		id, ошибка := п.руководитель.Запустить(о, н)
		if ошибка != nil {
			// Операция не стартовала — загруженные файлы ей уже не нужны.
			if каталогЗагрузок != "" {
				_ = os.RemoveAll(каталогЗагрузок)
			}
			отдать(w, map[string]any{"ok": false, "error": ошибка.Error()})
			return
		}

		отдать(w, map[string]any{
			"ok":            true,
			"id":            id,
			"op":            "guide-load",
			"source":        источник,
			"uploadedFiles": загруженоФайлов,
			"message":       "Операция запущена: импорт идёт в фоне",
		})
	})
}

// сохранитьЗагруженныеФайлыГлавы складывает multipart-файлы в отдельный
// каталог data/uploads/guide-source/<timestamp> и возвращает источник
// (единственный файл или каталог), корень загрузок для последующей очистки и
// число файлов.
func (п *Панель) сохранитьЗагруженныеФайлыГлавы(r *http.Request) (источник string, каталогЗагрузок string, файлов int, ошибка error) {
	if r.MultipartForm == nil || len(r.MultipartForm.File) == 0 {
		return "", "", 0, nil
	}

	кореньЗагрузок := filepath.Join(filepath.Dir(п.путьНастроек), "data", "uploads", "guide-source", time.Now().Format("20060102-150405"))
	if п.путьНастроек == "" {
		кореньЗагрузок = filepath.Join("data", "uploads", "guide-source", time.Now().Format("20060102-150405"))
	}
	if err := os.MkdirAll(кореньЗагрузок, 0o755); err != nil {
		return "", "", 0, fmt.Errorf("создание каталога загрузок: %w", err)
	}

	счётчик := 0
	первыйФайл := ""
	for _, файлы := range r.MultipartForm.File {
		for _, заголовок := range файлы {
			имя := заголовок.Filename
			if имя == "" {
				имя = fmt.Sprintf("upload-%d", счётчик)
			}
			// webkitdirectory передаёт относительный путь в filename.
			очищенный := filepath.Clean("/" + filepath.ToSlash(имя))
			относительный := strings.TrimPrefix(очищенный, "/")
			if относительный == "" || относительный == "." {
				continue
			}
			назначение := filepath.Join(кореньЗагрузок, filepath.FromSlash(относительный))
			абсолютный, err := filepath.Abs(назначение)
			if err != nil {
				return "", "", счётчик, err
			}
			кореньАбс, err := filepath.Abs(кореньЗагрузок)
			if err != nil {
				return "", "", счётчик, err
			}
			if абсолютный != кореньАбс && !strings.HasPrefix(абсолютный, кореньАбс+string(os.PathSeparator)) {
				return "", "", счётчик, fmt.Errorf("небезопасное имя загруженного файла: %s", имя)
			}
			if err := os.MkdirAll(filepath.Dir(абсолютный), 0o755); err != nil {
				return "", "", счётчик, err
			}
			источникФайла, err := заголовок.Open()
			if err != nil {
				return "", "", счётчик, err
			}
			приёмник, err := os.OpenFile(абсолютный, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				источникФайла.Close()
				return "", "", счётчик, err
			}
			_, ошибкаКопирования := io.Copy(приёмник, источникФайла)
			ошибкаЗакрытияПриёмника := приёмник.Close()
			ошибкаЗакрытияИсточника := источникФайла.Close()
			if ошибкаКопирования != nil {
				return "", "", счётчик, ошибкаКопирования
			}
			if ошибкаЗакрытияПриёмника != nil {
				return "", "", счётчик, ошибкаЗакрытияПриёмника
			}
			if ошибкаЗакрытияИсточника != nil {
				return "", "", счётчик, ошибкаЗакрытияИсточника
			}
			if первыйФайл == "" {
				первыйФайл = абсолютный
			}
			счётчик++
		}
	}

	if счётчик == 0 {
		return "", "", 0, nil
	}
	// Если загружена папка (webkitdirectory) — обрабатываем как каталог.
	// Если один файл — возвращаем его. Если несколько файлов без общей папки — каталог.
	if счётчик == 1 {
		return первыйФайл, кореньЗагрузок, счётчик, nil
	}
	return кореньЗагрузок, кореньЗагрузок, счётчик, nil
}

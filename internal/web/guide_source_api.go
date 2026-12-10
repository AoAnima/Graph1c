package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"graph1c/internal/qguide"
)

// ручкаИмпортаИсточникаГлавы принимает путь или загруженные файлы,
// определяет формат источника и импортирует справочник в граф.
func (п *Панель) ручкаИмпортаИсточникаГлавы(м *http.ServeMux) {
	м.HandleFunc("/api/guide-source/import", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "нужен POST", http.StatusMethodNotAllowed)
			return
		}

		// Без лимита по размеру (по договорённости). Multipart читает потоково в temp файлы.
		if err := r.ParseMultipartForm(32 << 20); err != nil && err != http.ErrNotMultipart {
			// Может быть JSON с путём.
			_ = err
		}

		путь := strings.TrimSpace(r.FormValue("path"))
		применить := strings.TrimSpace(r.FormValue("apply"))
		if применить == "" {
			применить = "1"
		}

		загруженныйПуть, загруженоФайлов, ошибкаЗагрузки := п.сохранитьЗагруженныеФайлыГлавы(r)
		if ошибкаЗагрузки != nil {
			отдать(w, map[string]any{"ok": false, "error": ошибкаЗагрузки.Error()})
			return
		}

		источник := путь
		if источник == "" {
			источник = загруженныйПуть
		}
		if источник == "" {
			отдать(w, map[string]any{"ok": false, "error": "нужно указать путь или выбрать файл/папку"})
			return
		}

		файл, формат, временныйКаталог, ошибкаРазрешения := qguide.РазрешитьИсточникГлавы(источник)
		if ошибкаРазрешения != nil {
			отдать(w, map[string]any{"ok": false, "error": ошибкаРазрешения.Error(), "source": источник})
			return
		}
		if временныйКаталог != "" {
			defer os.RemoveAll(временныйКаталог)
		}

		ответ := map[string]any{
			"ok":             true,
			"source":         источник,
			"resolvedFile":   файл,
			"detectedFormat": формат,
			"uploadedFiles":  загруженоФайлов,
			"processed":      false,
		}

		if применить != "1" && strings.ToLower(применить) != "true" {
			ответ["message"] = "Источник принят, импорт не выполнялся"
			отдать(w, ответ)
			return
		}

		сообщения := make([]string, 0, 16)
		журнал := func(форматСтроки string, аргументы ...any) {
			сообщения = append(сообщения, fmt.Sprintf(форматСтроки, аргументы...))
		}

		разделов, ошибкаЗаливки := qguide.Залить(п.к, файл, журнал)
		if ошибкаЗаливки != nil {
			отдать(w, map[string]any{"ok": false, "error": ошибкаЗаливки.Error(), "source": источник, "detectedFormat": формат, "resolvedFile": файл, "log": сообщения})
			return
		}
		связей, ошибкаСвязей := qguide.ПостроитьСвязи(п.к, журнал)
		if ошибкаСвязей != nil {
			отдать(w, map[string]any{"ok": false, "error": ошибкаСвязей.Error(), "source": источник, "detectedFormat": формат, "resolvedFile": файл, "sections": разделов, "log": сообщения})
			return
		}

		// Запоминаем источник для guide-load.
		п.путьИсточникаГлавы8 = источник
		if п.путьНастроек != "" {
			_ = СохранитьНастройкиПанели(п.путьНастроек, НастройкиПанели{
				ПутьВыгрузки:        п.выгрузка,
				ПутьПлатформыHBK:    п.каталогПлатформы,
				Сервер1С:            п.сервер1С,
				База1С:              п.база1С,
				Пользователь1С:      п.пользователь1С,
				ПутьКПлатформе1С:    п.путьКПлатформе1С,
				КаталогВыгрузки1С:   п.каталогВыгрузки1С,
				РежимВыгрузки1С:     п.режимВыгрузки1С,
				РежимОбновления1С:   п.режимОбновления1С,
				ПутьИсточникаГлавы8: п.путьИсточникаГлавы8,
			})
		}

		ответ["processed"] = true
		ответ["sections"] = разделов
		ответ["linksBuilt"] = связей
		ответ["log"] = сообщения
		ответ["message"] = fmt.Sprintf("Импортировано разделов: %d, построено связей: %d", разделов, связей)
		отдать(w, ответ)
	})
}

func (п *Панель) сохранитьЗагруженныеФайлыГлавы(r *http.Request) (string, int, error) {
	if r.MultipartForm == nil || len(r.MultipartForm.File) == 0 {
		return "", 0, nil
	}

	кореньЗагрузок := filepath.Join(filepath.Dir(п.путьНастроек), "data", "uploads", "guide-source", time.Now().Format("20060102-150405"))
	if п.путьНастроек == "" {
		кореньЗагрузок = filepath.Join("data", "uploads", "guide-source", time.Now().Format("20060102-150405"))
	}
	if err := os.MkdirAll(кореньЗагрузок, 0o755); err != nil {
		return "", 0, fmt.Errorf("создание каталога загрузок: %w", err)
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
				return "", счётчик, err
			}
			кореньАбс, err := filepath.Abs(кореньЗагрузок)
			if err != nil {
				return "", счётчик, err
			}
			if абсолютный != кореньАбс && !strings.HasPrefix(абсолютный, кореньАбс+string(os.PathSeparator)) {
				return "", счётчик, fmt.Errorf("небезопасное имя загруженного файла: %s", имя)
			}
			if err := os.MkdirAll(filepath.Dir(абсолютный), 0o755); err != nil {
				return "", счётчик, err
			}
			источник, err := заголовок.Open()
			if err != nil {
				return "", счётчик, err
			}
			приёмник, err := os.OpenFile(абсолютный, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				источник.Close()
				return "", счётчик, err
			}
			_, ошибкаКопирования := io.Copy(приёмник, источник)
			ошибкаЗакрытияПриёмника := приёмник.Close()
			ошибкаЗакрытияИсточника := источник.Close()
			if ошибкаКопирования != nil {
				return "", счётчик, ошибкаКопирования
			}
			if ошибкаЗакрытияПриёмника != nil {
				return "", счётчик, ошибкаЗакрытияПриёмника
			}
			if ошибкаЗакрытияИсточника != nil {
				return "", счётчик, ошибкаЗакрытияИсточника
			}
			if первыйФайл == "" {
				первыйФайл = абсолютный
			}
			счётчик++
		}
	}

	if счётчик == 0 {
		return "", 0, nil
	}
	// Если загружена папка (webkitdirectory) — обрабатываем как каталог.
	// Если один файл — возвращаем его. Если несколько файлов без общей папки — каталог.
	if счётчик == 1 {
		return первыйФайл, счётчик, nil
	}
	return кореньЗагрузок, счётчик, nil
}

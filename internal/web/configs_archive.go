package web

import (
	"archive/zip"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"graph1c/internal/configs"
)

// обработатьАрхивНовойКонфигурации принимает multipart-форму с ZIP-архивом
// XML-выгрузки, распаковывает его в управляемый каталог data\dumps и ставит
// задачу полной сборки графа.
func (п *Панель) обработатьАрхивНовойКонфигурации(w http.ResponseWriter, r *http.Request) {
	if п.менеджерКонфигураций == nil {
		http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
		return
	}
	поля, файл, очиститьФорму, err := разобратьФормуАрхива(r)
	if очиститьФорму != nil {
		defer очиститьФорму()
	}
	if err != nil {
		ошибка(w, err)
		return
	}
	id := strings.TrimSpace(поля["id"])
	if id == "" {
		ошибка(w, fmt.Errorf("укажите ID конфигурации"))
		return
	}
	if _, есть := п.менеджерКонфигураций.Получить(id); есть {
		ошибка(w, fmt.Errorf("конфигурация %q уже есть; используйте «Обновить из архива» или «Пересобрать из архива»", id))
		return
	}
	конфигурация := configs.Конфигурация{
		ID: id, Название: поля["title"], Пространство: поля["ns"],
	}
	корень, каталогАрхива, err := п.извлечьАрхивИзФормы(файл, id)
	if err != nil {
		ошибка(w, err)
		return
	}
	конфигурация.Выгрузка = корень
	сохранённая, err := п.менеджерКонфигураций.Добавить(конфигурация)
	if err != nil {
		_ = os.RemoveAll(каталогАрхива)
		ошибка(w, err)
		return
	}
	задача, err := п.менеджерКонфигураций.ПоставитьСборку(сохранённая.ID, ПараметрыСборки{Дамп: корень})
	if err != nil {
		// Запись уже добавлена, но задачу поставить не удалось: возвращаем
		// понятную ошибку, пользователь сможет запустить сборку повторно.
		ошибка(w, fmt.Errorf("архив распакован в %s, но задача сборки не поставлена: %w", корень, err))
		return
	}
	отдать(w, map[string]any{"ok": true, "config": сохранённая, "task": задача})
}

// обработатьАрхивКонфигурации обновляет существующую конфигурацию из
// загруженного ZIP-архива. Режим "update" запускает инкрементальный update,
// режим "rebuild" — полную сборку с предварительным сносом графа.
func (п *Панель) обработатьАрхивКонфигурации(w http.ResponseWriter, r *http.Request, id, режим string) {
	if п.менеджерКонфигураций == nil {
		http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
		return
	}
	существующая, есть := п.менеджерКонфигураций.Получить(id)
	if !есть {
		ошибка(w, fmt.Errorf("конфигурация %q не найдена", id))
		return
	}
	поля, файл, очиститьФорму, err := разобратьФормуАрхива(r)
	_ = поля
	if очиститьФорму != nil {
		defer очиститьФорму()
	}
	if err != nil {
		ошибка(w, err)
		return
	}
	корень, каталогАрхива, err := п.извлечьАрхивИзФормы(файл, id)
	if err != nil {
		ошибка(w, err)
		return
	}
	обновлённая, err := п.менеджерКонфигураций.ОбновитьВыгрузку(id, корень)
	if err != nil {
		_ = os.RemoveAll(каталогАрхива)
		ошибка(w, err)
		return
	}
	var задача *СтатусЗадачи
	if режим == "rebuild" {
		задача, err = п.менеджерКонфигураций.ПоставитьСборку(id, ПараметрыСборки{Дамп: корень})
	} else {
		задача, err = п.менеджерКонфигураций.ПоставитьЗадачу("update", id)
	}
	if err != nil {
		// Возвращаем прежний путь выгрузки, чтобы реестр не указывал на
		// архив, по которому задача так и не запустилась.
		_, _ = п.менеджерКонфигураций.ОбновитьВыгрузку(id, существующая.Выгрузка)
		_ = os.RemoveAll(каталогАрхива)
		ошибка(w, err)
		return
	}
	отдать(w, map[string]any{"ok": true, "config": обновлённая, "task": задача})
}

func разобратьФормуАрхива(r *http.Request) (поля map[string]string, файл *multipart.FileHeader, очистить func(), ошибка error) {
	if r.Method != http.MethodPost {
		return nil, nil, nil, fmt.Errorf("нужен POST")
	}
	if ошибка := r.ParseMultipartForm(32 << 20); ошибка != nil && ошибка != http.ErrNotMultipart {
		return nil, nil, nil, fmt.Errorf("разбор формы: %w", ошибка)
	}
	очистить = func() {}
	if r.MultipartForm != nil {
		форма := r.MultipartForm
		очистить = func() { _ = форма.RemoveAll() }
	}
	поля = map[string]string{}
	if r.MultipartForm != nil {
		for ключ, значения := range r.MultipartForm.Value {
			if len(значения) > 0 {
				поля[ключ] = значения[0]
			}
		}
		список := r.MultipartForm.File["archive"]
		if len(список) == 0 {
			список = r.MultipartForm.File["file"]
		}
		if len(список) > 0 {
			файл = список[0]
		}
	}
	if файл == nil {
		return поля, nil, очистить, fmt.Errorf("не выбран ZIP-архив с XML-выгрузкой")
	}
	имя := strings.ToLower(файл.Filename)
	if имя != "" && !strings.HasSuffix(имя, ".zip") {
		return поля, nil, очистить, fmt.Errorf("ожидался ZIP-архив, получен %q", файл.Filename)
	}
	return поля, файл, очистить, nil
}

// извлечьАрхивИзФормы сохраняет загруженный архив, безопасно распаковывает его
// в data\dumps\<id>\<метка> и возвращает корень XML-выгрузки и каталог архива
// (его можно удалить при ошибке сохранения конфигурации).
func (п *Панель) извлечьАрхивИзФормы(файл *multipart.FileHeader, id string) (корень string, каталогАрхива string, ошибка error) {
	база := filepath.Join("data", "dumps")
	if п.путьНастроек != "" {
		база = filepath.Join(filepath.Dir(п.путьНастроек), "data", "dumps")
	}
	родитель := filepath.Join(база, безопасноеИмяФайла(id))
	if ошибка := os.MkdirAll(родитель, 0o755); ошибка != nil {
		return "", "", fmt.Errorf("каталог загрузок: %w", ошибка)
	}
	временныйZip, ошибка := os.CreateTemp(родитель, "upload-*.zip")
	if ошибка != nil {
		return "", "", fmt.Errorf("временный архив: %w", ошибка)
	}
	путьZip := временныйZip.Name()
	удалитьZip := true
	defer func() {
		_ = временныйZip.Close()
		if удалитьZip {
			_ = os.Remove(путьZip)
		}
	}()

	источник, ошибка := файл.Open()
	if ошибка != nil {
		return "", "", fmt.Errorf("открытие архива: %w", ошибка)
	}
	_, ошибка = io.Copy(временныйZip, источник)
	_ = источник.Close()
	if ошибка != nil {
		return "", "", fmt.Errorf("сохранение архива: %w", ошибка)
	}
	if ошибка := временныйZip.Close(); ошибка != nil {
		return "", "", fmt.Errorf("сохранение архива: %w", ошибка)
	}

	временныйКаталог, ошибка := os.MkdirTemp(родитель, ".extract-*")
	if ошибка != nil {
		return "", "", fmt.Errorf("каталог распаковки: %w", ошибка)
	}
	удалитьКаталог := true
	defer func() {
		if удалитьКаталог {
			_ = os.RemoveAll(временныйКаталог)
		}
	}()
	if ошибка := распаковатьZipБезопасно(путьZip, временныйКаталог); ошибка != nil {
		return "", "", ошибка
	}
	найденныйКорень, ошибка := найтиКореньВыгрузки(временныйКаталог)
	if ошибка != nil {
		return "", "", ошибка
	}
	относительный, ошибка := filepath.Rel(временныйКаталог, найденныйКорень)
	if ошибка != nil {
		return "", "", ошибка
	}

	метка := time.Now().Format("20060102-150405")
	итоговый := filepath.Join(родитель, метка)
	for номер := 2; ; номер++ {
		if _, ошибка := os.Stat(итоговый); os.IsNotExist(ошибка) {
			break
		}
		итоговый = filepath.Join(родитель, fmt.Sprintf("%s-%d", метка, номер))
	}
	if ошибка := os.Rename(временныйКаталог, итоговый); ошибка != nil {
		return "", "", fmt.Errorf("перемещение распакованного архива: %w", ошибка)
	}
	удалитьКаталог = false
	корень = итоговый
	if относительный != "." && относительный != "" {
		корень = filepath.Join(итоговый, относительный)
	}
	return корень, итоговый, nil
}

func безопасноеИмяФайла(имя string) string {
	var б strings.Builder
	for _, с := range strings.TrimSpace(имя) {
		if (с >= 'a' && с <= 'z') || (с >= 'A' && с <= 'Z') || (с >= '0' && с <= '9') || с == '-' || с == '_' {
			б.WriteRune(с)
		} else {
			б.WriteByte('_')
		}
	}
	итог := б.String()
	if итог == "" {
		return "upload"
	}
	return итог
}

func распаковатьZipБезопасно(путьZip, каталогНазначения string) error {
	читатель, ошибка := zip.OpenReader(путьZip)
	if ошибка != nil {
		return fmt.Errorf("открытие ZIP-архива: %w", ошибка)
	}
	defer читатель.Close()
	корень, ошибка := filepath.Abs(каталогНазначения)
	if ошибка != nil {
		return ошибка
	}
	for _, файл := range читатель.File {
		if файл.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("ZIP-архив содержит символическую ссылку: %s", файл.Name)
		}
		имя := strings.ReplaceAll(файл.Name, "\\", "/")
		if имя == "" {
			continue
		}
		if strings.HasPrefix(имя, "/") || filepath.IsAbs(имя) || filepath.VolumeName(имя) != "" {
			return fmt.Errorf("ZIP-архив содержит небезопасный абсолютный путь: %s", файл.Name)
		}
		for _, часть := range strings.Split(имя, "/") {
			if часть == ".." {
				return fmt.Errorf("ZIP-архив содержит небезопасный путь: %s", файл.Name)
			}
		}
		назначение := filepath.Join(корень, filepath.FromSlash(имя))
		абсолютный, ошибка := filepath.Abs(назначение)
		if ошибка != nil {
			return ошибка
		}
		if абсолютный != корень && !strings.HasPrefix(абсолютный, корень+string(os.PathSeparator)) {
			return fmt.Errorf("ZIP-архив содержит небезопасный путь: %s", файл.Name)
		}
		if файл.FileInfo().IsDir() {
			if ошибка := os.MkdirAll(абсолютный, 0o755); ошибка != nil {
				return ошибка
			}
			continue
		}
		if ошибка := os.MkdirAll(filepath.Dir(абсолютный), 0o755); ошибка != nil {
			return ошибка
		}
		источник, ошибка := файл.Open()
		if ошибка != nil {
			return fmt.Errorf("чтение файла из ZIP: %w", ошибка)
		}
		приёмник, ошибка := os.OpenFile(абсолютный, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if ошибка != nil {
			_ = источник.Close()
			return ошибка
		}
		_, ошибкаКопирования := io.Copy(приёмник, источник)
		_ = приёмник.Close()
		_ = источник.Close()
		if ошибкаКопирования != nil {
			return fmt.Errorf("распаковка ZIP: %w", ошибкаКопирования)
		}
	}
	return nil
}

func найтиКореньВыгрузки(каталог string) (string, error) {
	корни := []string{}
	ошибка := filepath.WalkDir(каталог, func(путь string, запись os.DirEntry, ошибкаВхода error) error {
		if ошибкаВхода != nil {
			return ошибкаВхода
		}
		if запись.IsDir() {
			if strings.EqualFold(запись.Name(), "__MACOSX") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(запись.Name(), "Configuration.xml") {
			корни = append(корни, filepath.Dir(путь))
		}
		return nil
	})
	if ошибка != nil {
		return "", fmt.Errorf("поиск Configuration.xml в архиве: %w", ошибка)
	}
	if len(корни) == 0 {
		return "", fmt.Errorf("в ZIP-архиве не найден Configuration.xml — это не XML-выгрузка конфигурации 1С")
	}
	sort.Slice(корни, func(i, j int) bool {
		if len(корни[i]) != len(корни[j]) {
			return len(корни[i]) < len(корни[j])
		}
		return корни[i] < корни[j]
	})
	if len(корни) > 1 && len(корни[0]) == len(корни[1]) && корни[0] != корни[1] {
		return "", fmt.Errorf("в ZIP-архиве найдено несколько корней с Configuration.xml: %s и %s", корни[0], корни[1])
	}
	return корни[0], nil
}

// очиститьСтарыеВыгрузки удаляет предыдущие управляемые распаковки той же
// конфигурации в data\dumps\<id>, оставляя каталог текущей выгрузки.
func (м *МенеджерКонфигураций) очиститьСтарыеВыгрузки(текущая string, лог func(string, ...any)) {
	if strings.TrimSpace(текущая) == "" {
		return
	}
	чистая := filepath.Clean(текущая)
	слэш := filepath.ToSlash(чистая)
	маркер := "/data/dumps/"
	индекс := strings.LastIndex(слэш, маркер)
	префикс := ""
	остаток := ""
	if индекс >= 0 {
		префикс = слэш[:индекс]
		остаток = слэш[индекс+len(маркер):]
	} else if strings.HasPrefix(слэш, "data/dumps/") {
		остаток = strings.TrimPrefix(слэш, "data/dumps/")
	}
	if остаток == "" {
		return
	}
	части := strings.Split(остаток, "/")
	if len(части) < 2 || части[0] == "" || части[1] == "" {
		return
	}
	id := части[0]
	текущаяМетка := части[1]
	родитель := filepath.Join(префикс, filepath.FromSlash("data/dumps/"+id))
	if префикс == "" {
		родитель = filepath.Join("data", "dumps", id)
	}
	записи, ошибка := os.ReadDir(родитель)
	if ошибка != nil {
		return
	}
	for _, запись := range записи {
		if !запись.IsDir() || запись.Name() == текущаяМетка || strings.HasPrefix(запись.Name(), ".") {
			continue
		}
		путь := filepath.Join(родитель, запись.Name())
		if ошибка := os.RemoveAll(путь); ошибка == nil {
			лог("удалена старая распаковка выгрузки: %s", путь)
		}
	}
}

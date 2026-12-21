package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"graph1c/internal/configs"
)

func (п *Панель) УстановитьМенеджерКонфигураций(м *МенеджерКонфигураций) {
	п.менеджерКонфигураций = м
}

// применитьКонфигурациюЗапроса вызывается под п.контекстМьютекс: обработчики
// панели читают поля п.к/п.граф/п.индекс напрямую, поэтому контекст нельзя
// менять, пока запрос ещё не дочитал граф.
func (п *Панель) применитьКонфигурациюЗапроса(r *http.Request) error {
	if п.менеджерКонфигураций == nil {
		return nil
	}
	// Пустой реестр — нормальное состояние свежей базы. Панель продолжает
	// показывать служебное пространство graph1c и не засыпает журнал
	// ошибками раз в секунду. Явно заданный config_id всё равно должен
	// проверяться и давать честную ошибку.
	if configIDИзЗапроса(r) == "" && len(п.менеджерКонфигураций.Список()) == 0 {
		return nil
	}
	id, err := п.менеджерКонфигураций.РазрешитьID(configIDИзЗапроса(r))
	if err != nil {
		return err
	}
	к, err := п.менеджерКонфигураций.Контекст(id)
	if err != nil {
		return err
	}
	п.активнаяКонфигурация = id
	п.к = к.Хранилище
	if v := к.Граф.Load(); v != nil {
		п.граф.Store(v)
	} else {
		// Снимок строится из п.к, поэтому перечитывать его можно только после
		// подмены клиента. Иначе панель показывает граф старого пространства
		// graph1c, загруженный при старте, под видом выбранной конфигурации.
		п.граф.Store(nil)
		if err := п.перечитатьГраф(); err != nil {
			return fmt.Errorf("граф конфигурации %q: %w", id, err)
		}
	}
	if v := к.Индекс.Load(); v != nil {
		п.индекс.Store(v)
	} else {
		п.индекс.Store(nil)
	}
	return nil
}

func (п *Панель) сохранитьКонтекстКонфигурации() {
	if п.менеджерКонфигураций == nil || п.активнаяКонфигурация == "" {
		return
	}
	id := п.активнаяКонфигурация
	граф := п.граф.Load()
	индекс := п.индекс.Load()
	к, err := п.менеджерКонфигураций.Контекст(id)
	if err != nil {
		return
	}
	if граф != nil {
		к.Граф.Store(граф)
	}
	if индекс != nil {
		к.Индекс.Store(индекс)
	}
}

func (п *Панель) зарегистрироватьAPIКонфигураций(mux *http.ServeMux) {
	// «Построить граф»: записать конфигурацию в реестр, подготовить новое
	// пространство имён, накатить схему и поставить в очередь загрузку.
	mux.HandleFunc("/api/configs/build", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "нужен POST", http.StatusMethodNotAllowed)
			return
		}
		if п.менеджерКонфигураций == nil {
			http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
			return
		}
		var тело struct {
			ID         string `json:"id"`
			Title      string `json:"title"`
			Dump       string `json:"dump"`
			NS         string `json:"ns"`
			Server     string `json:"server"`
			Ref        string `json:"ref"`
			User1C     string `json:"user1c"`
			Password   string `json:"password1c"`
			V8Path     string `json:"v8path"`
			DumpDir    string `json:"dumpDir"`
			DumpMode   string `json:"dumpMode"`
			UpdateMode string `json:"updateMode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&тело); err != nil {
			ошибка(w, fmt.Errorf("не удалось разобрать запрос: %w", err))
			return
		}
		if strings.TrimSpace(тело.ID) == "" {
			ошибка(w, fmt.Errorf("укажите ID конфигурации"))
			return
		}
		// Имя базы из панели не принимаем: новая конфигурация получает базу
		// по имени своего пространства, а существующая сохраняет прежнюю.
		конфигурация := configs.Конфигурация{
			ID: тело.ID, Название: тело.Title, Пространство: тело.NS, Выгрузка: тело.Dump,
		}
		if _, есть := п.менеджерКонфигураций.Получить(конфигурация.ID); есть {
			var err error
			конфигурация, err = п.менеджерКонфигураций.Изменить(конфигурация)
			if err != nil {
				ошибка(w, err)
				return
			}
		} else {
			var err error
			конфигурация, err = п.менеджерКонфигураций.Добавить(конфигурация)
			if err != nil {
				ошибка(w, err)
				return
			}
		}
		задача, err := п.менеджерКонфигураций.ПоставитьСборку(конфигурация.ID, ПараметрыСборки{
			Дамп:              тело.Dump,
			Сервер1С:          тело.Server,
			База1С:            тело.Ref,
			Пользователь1С:    тело.User1C,
			Пароль1С:          тело.Password,
			ПутьКПлатформе1С:  тело.V8Path,
			КаталогВыгрузки1С: тело.DumpDir,
			РежимВыгрузки1С:   тело.DumpMode,
			РежимОбновления1С: тело.UpdateMode,
		})
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, map[string]any{"ok": true, "config": конфигурация, "task": задача})
	})

	// «Построить граф из ZIP-архива»: загрузить архив с компьютера, распаковать
	// в data\dumps\<id> и поставить задачу полной сборки.
	mux.HandleFunc("/api/configs/archive", п.обработатьАрхивНовойКонфигурации)

	mux.HandleFunc("/api/configs", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			п.обработатьСписокКонфигураций(w, r)
		case http.MethodPost:
			п.обработатьДобавитьКонфигурацию(w, r)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/api/configs/", func(w http.ResponseWriter, r *http.Request) {
		путь := strings.TrimPrefix(r.URL.Path, "/api/configs/")
		части := strings.Split(strings.Trim(путь, "/"), "/")
		if len(части) == 0 || части[0] == "" {
			http.NotFound(w, r)
			return
		}
		id := части[0]
		действие := ""
		if len(части) > 1 {
			действие = части[1]
		}
		switch {
		case r.Method == http.MethodDelete && действие == "":
			п.обработатьУдалитьКонфигурацию(w, r, id)
		case r.Method == http.MethodPost && действие == "load":
			п.обработатьЗадачуКонфигурации(w, r, id, "load")
		case r.Method == http.MethodPost && действие == "update":
			п.обработатьЗадачуКонфигурации(w, r, id, "update")
		case r.Method == http.MethodPost && действие == "update-archive":
			п.обработатьАрхивКонфигурации(w, r, id, "update")
		case r.Method == http.MethodPost && действие == "rebuild-archive":
			п.обработатьАрхивКонфигурации(w, r, id, "rebuild")
		case r.Method == http.MethodPost && действие == "rename":
			п.обработатьПереименоватьКонфигурацию(w, r, id)
		case r.Method == http.MethodPost && действие == "select":
			п.обработатьВыбратьКонфигурацию(w, r, id)
		case r.Method == http.MethodPost && действие == "default":
			п.обработатьКонфигурациюПоУмолчанию(w, r, id)
		case r.Method == http.MethodGet && действие == "status":
			п.обработатьСтатусКонфигурации(w, r, id)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/api/tasks/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/tasks/")
		id = strings.Trim(id, "/")
		if id == "" {
			http.NotFound(w, r)
			return
		}
		if п.менеджерКонфигураций == nil {
			http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
			return
		}
		задача, ok := п.менеджерКонфигураций.СтатусЗадачи(id)
		if !ok {
			http.NotFound(w, r)
			return
		}
		отдать(w, задача)
	})
}

func (п *Панель) обработатьСписокКонфигураций(w http.ResponseWriter, r *http.Request) {
	if п.менеджерКонфигураций == nil {
		отдать(w, map[string]any{"configs": []any{}, "active": "", "default": ""})
		return
	}
	список := п.менеджерКонфигураций.Список()
	поУмолчанию := п.менеджерКонфигураций.ПоУмолчанию()
	результат := make([]map[string]any, 0, len(список))
	for _, к := range список {
		статус := п.менеджерКонфигураций.СтатусКонфигурации(к.ID)
		результат = append(результат, map[string]any{
			"id":       к.ID,
			"title":    к.Название,
			"ns":       к.Пространство,
			"db":       к.База,
			"dump":     к.Выгрузка,
			"panel":    к.Панель,
			"loadedAt": к.Загружено,
			"objects":  к.Объектов,
			"edges":    к.Связей,
			"calls":    к.Вызовов,
			"task":     статус,
			"default":  к.ID == поУмолчанию,
		})
	}
	отдать(w, map[string]any{
		"configs": результат,
		"active":  п.менеджерКонфигураций.Активный(),
		"default": поУмолчанию,
	})
}

func (п *Панель) обработатьДобавитьКонфигурацию(w http.ResponseWriter, r *http.Request) {
	if п.менеджерКонфигураций == nil {
		http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
		return
	}
	var тело struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Dump  string `json:"dump"`
		NS    string `json:"ns"`
	}
	if err := json.NewDecoder(r.Body).Decode(&тело); err != nil {
		ошибка(w, fmt.Errorf("не удалось разобрать запрос: %w", err))
		return
	}
	к, err := п.менеджерКонфигураций.Добавить(configs.Конфигурация{
		ID: тело.ID, Название: тело.Title, Выгрузка: тело.Dump, Пространство: тело.NS,
	})
	if err != nil {
		ошибка(w, err)
		return
	}
	отдать(w, к)
}

func (п *Панель) обработатьУдалитьКонфигурацию(w http.ResponseWriter, r *http.Request, id string) {
	if п.менеджерКонфигураций == nil {
		http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
		return
	}
	if err := п.менеджерКонфигураций.Удалить(id); err != nil {
		ошибка(w, err)
		return
	}
	отдать(w, map[string]any{"ok": true, "id": id})
}

func (п *Панель) обработатьЗадачуКонфигурации(w http.ResponseWriter, r *http.Request, id, вид string) {
	if п.менеджерКонфигураций == nil {
		http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
		return
	}
	задача, err := п.менеджерКонфигураций.ПоставитьЗадачу(вид, id)
	if err != nil {
		ошибка(w, err)
		return
	}
	отдать(w, задача)
}

// обработатьПереименоватьКонфигурацию меняет только отображаемое название.
func (п *Панель) обработатьПереименоватьКонфигурацию(w http.ResponseWriter, r *http.Request, id string) {
	if п.менеджерКонфигураций == nil {
		http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
		return
	}
	var тело struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&тело); err != nil {
		ошибка(w, fmt.Errorf("не удалось разобрать запрос: %w", err))
		return
	}
	конфигурация, err := п.менеджерКонфигураций.Переименовать(id, тело.Title)
	if err != nil {
		ошибка(w, err)
		return
	}
	отдать(w, map[string]any{"ok": true, "config": конфигурация})
}

// обработатьВыбратьКонфигурацию переключает только активную для просмотра
// конфигурацию. Флаг «по умолчанию» для MCP остаётся тем, что записан в
// реестре, — его меняет отдельный обработчик /default.
func (п *Панель) обработатьВыбратьКонфигурацию(w http.ResponseWriter, r *http.Request, id string) {
	if п.менеджерКонфигураций == nil {
		http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
		return
	}
	if err := п.менеджерКонфигураций.УстановитьАктивный(id); err != nil {
		ошибка(w, err)
		return
	}
	отдать(w, map[string]any{
		"ok":      true,
		"active":  id,
		"default": п.менеджерКонфигураций.ПоУмолчанию(),
	})
}

// обработатьКонфигурациюПоУмолчанию ставит или снимает флаг «по умолчанию»
// для MCP. Тело: {"default": true} — пометить id, {"default": false} — снять
// флаг, только если по умолчанию сейчас именно id. Активную конфигурацию
// панели это не меняет.
func (п *Панель) обработатьКонфигурациюПоУмолчанию(w http.ResponseWriter, r *http.Request, id string) {
	if п.менеджерКонфигураций == nil {
		http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
		return
	}
	if _, ok := п.менеджерКонфигураций.Получить(id); !ok {
		ошибка(w, fmt.Errorf("конфигурация %q не найдена", id))
		return
	}
	var тело struct {
		Default *bool `json:"default"`
	}
	if err := json.NewDecoder(r.Body).Decode(&тело); err != nil {
		ошибка(w, fmt.Errorf("не удалось разобрать запрос: %w", err))
		return
	}
	if тело.Default == nil {
		ошибка(w, fmt.Errorf("нужно поле default: true или false"))
		return
	}
	if *тело.Default {
		if err := п.менеджерКонфигураций.УстановитьПоУмолчанию(id); err != nil {
			ошибка(w, err)
			return
		}
	} else if п.менеджерКонфигураций.ПоУмолчанию() == id {
		if err := п.менеджерКонфигураций.УстановитьПоУмолчанию(""); err != nil {
			ошибка(w, err)
			return
		}
	}
	отдать(w, map[string]any{
		"ok":      true,
		"default": п.менеджерКонфигураций.ПоУмолчанию(),
	})
}

func (п *Панель) обработатьСтатусКонфигурации(w http.ResponseWriter, r *http.Request, id string) {
	if п.менеджерКонфигураций == nil {
		http.Error(w, "менеджер конфигураций не настроен", http.StatusServiceUnavailable)
		return
	}
	к, ok := п.менеджерКонфигураций.Получить(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	отдать(w, map[string]any{"config": к, "task": п.менеджерКонфигураций.СтатусКонфигурации(id)})
}

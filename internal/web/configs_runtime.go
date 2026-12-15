package web

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"graph1c/internal/configs"
	"graph1c/internal/ingest"
	"graph1c/internal/store"
	"graph1c/internal/update"
)

// КонтекстКонфигурации хранит runtime одной конфигурации.
type КонтекстКонфигурации struct {
	Конфигурация     configs.Конфигурация
	Хранилище        *store.Клиент
	ПутьКонфигурации string
	Граф             atomic.Pointer[снимокГрафа]
	Индекс           atomic.Pointer[индексМетодов]
}

// СтатусЗадачи описывает фоновую загрузку/обновление/удаление.
type СтатусЗадачи struct {
	ID        string    `json:"id"`
	ConfigID  string    `json:"config_id"`
	Вид       string    `json:"kind"`
	Состояние string    `json:"state"` // queued|running|done|error
	Этап      string    `json:"stage,omitempty"`
	Сообщение string    `json:"message,omitempty"`
	Ошибка    string    `json:"error,omitempty"`
	Создана   time.Time `json:"created_at"`
	Начата    time.Time `json:"started_at,omitempty"`
	Завершена time.Time `json:"finished_at,omitempty"`
}

// МенеджерКонфигураций управляет реестром, контекстами и очередью задач.
type МенеджерКонфигураций struct {
	мьютекс             sync.Mutex
	путьРеестра         string
	реестр              configs.Реестр
	контексты           map[string]*КонтекстКонфигурации
	активныйID          string
	адрес               string
	пользователь        string
	пароль              string
	базаПоУмолчанию     string
	выгрузкаПоУмолчанию string
	очередь             chan *СтатусЗадачи
	задачи              map[string]*СтатусЗадачи
	последняяПоКонфигу  map[string]*СтатусЗадачи
	следующийID         int
}

func НовыйМенеджерКонфигураций(путьРеестра, адрес, пользователь, пароль, базаПоУмолчанию, выгрузкаПоУмолчанию string) (*МенеджерКонфигураций, error) {
	реестр, err := configs.Прочитать(путьРеестра)
	if err != nil {
		return nil, err
	}
	м := &МенеджерКонфигураций{
		путьРеестра:         путьРеестра,
		реестр:              реестр,
		контексты:           map[string]*КонтекстКонфигурации{},
		адрес:               адрес,
		пользователь:        пользователь,
		пароль:              пароль,
		базаПоУмолчанию:     базаПоУмолчанию,
		выгрузкаПоУмолчанию: выгрузкаПоУмолчанию,
		очередь:             make(chan *СтатусЗадачи, 64),
		задачи:              map[string]*СтатусЗадачи{},
		последняяПоКонфигу:  map[string]*СтатусЗадачи{},
	}
	м.активныйID = реестр.ПоУмолчанию
	go м.циклОчереди()
	return м, nil
}

func (м *МенеджерКонфигураций) Список() []configs.Конфигурация {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	копия := append([]configs.Конфигурация(nil), м.реестр.Конфигурации...)
	sort.Slice(копия, func(i, j int) bool { return копия[i].ID < копия[j].ID })
	return копия
}

func (м *МенеджерКонфигураций) Получить(id string) (configs.Конфигурация, bool) {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	return м.реестр.Найти(id)
}

func (м *МенеджерКонфигураций) Активный() string {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	return м.активныйID
}

func (м *МенеджерКонфигураций) УстановитьАктивный(id string) error {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	if id == "" {
		м.активныйID = ""
		return nil
	}
	if _, ok := м.реестр.Найти(id); !ok {
		return fmt.Errorf("конфигурация %q не найдена", id)
	}
	м.активныйID = id
	м.реестр.ПоУмолчанию = id
	return configs.Сохранить(м.путьРеестра, м.реестр)
}

func (м *МенеджерКонфигураций) РазрешитьID(id string) (string, error) {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	if id != "" {
		if _, ok := м.реестр.Найти(id); !ok {
			return "", fmt.Errorf("неизвестная конфигурация %q", id)
		}
		return id, nil
	}
	if м.активныйID != "" {
		return м.активныйID, nil
	}
	if len(м.реестр.Конфигурации) == 1 {
		return м.реестр.Конфигурации[0].ID, nil
	}
	if len(м.реестр.Конфигурации) == 0 {
		return "", fmt.Errorf("конфигурации не загружены: добавьте конфигурацию в панели")
	}
	ids := make([]string, 0, len(м.реестр.Конфигурации))
	for _, к := range м.реестр.Конфигурации {
		ids = append(ids, к.ID)
	}
	sort.Strings(ids)
	return "", fmt.Errorf("нужно указать config_id; доступные: %s", strings.Join(ids, ", "))
}

// РазрешитьДляMCP подбирает хранилище и каталог выгрузки для read-инструмента.
// В отличие от веб-панели, MCP не использует «текущую» конфигурацию: при
// нескольких загруженных конфигурациях caller обязан указать config_id.
func (м *МенеджерКонфигураций) РазрешитьДляMCP(id string) (*store.Клиент, string, error) {
	м.мьютекс.Lock()
	if id == "" {
		switch len(м.реестр.Конфигурации) {
		case 0:
			м.мьютекс.Unlock()
			return nil, "", fmt.Errorf("конфигурации не загружены: добавьте конфигурацию в панели")
		case 1:
			id = м.реестр.Конфигурации[0].ID
		default:
			ids := make([]string, 0, len(м.реестр.Конфигурации))
			for _, к := range м.реестр.Конфигурации {
				ids = append(ids, к.ID)
			}
			sort.Strings(ids)
			м.мьютекс.Unlock()
			return nil, "", fmt.Errorf("нужно указать config_id; доступные: %s", strings.Join(ids, ", "))
		}
	}
	_, ok := м.реестр.Найти(id)
	м.мьютекс.Unlock()
	if !ok {
		return nil, "", fmt.Errorf("неизвестная конфигурация %q", id)
	}
	контекст, ошибка := м.Контекст(id)
	if ошибка != nil {
		return nil, "", ошибка
	}
	return контекст.Хранилище, контекст.ПутьКонфигурации, nil
}

func (м *МенеджерКонфигураций) Контекст(id string) (*КонтекстКонфигурации, error) {
	м.мьютекс.Lock()
	к, ok := м.реестр.Найти(id)
	if !ok {
		м.мьютекс.Unlock()
		return nil, fmt.Errorf("конфигурация %q не найдена", id)
	}
	if существующий, есть := м.контексты[id]; есть {
		существующий.Конфигурация = к
		существующий.ПутьКонфигурации = к.Выгрузка
		м.мьютекс.Unlock()
		return существующий, nil
	}
	м.мьютекс.Unlock()

	база := к.База
	if база == "" {
		база = м.базаПоУмолчанию
	}
	хранилище := store.Создать(м.адрес, м.пользователь, м.пароль, к.Пространство, база)
	контекст := &КонтекстКонфигурации{Конфигурация: к, Хранилище: хранилище, ПутьКонфигурации: к.Выгрузка}

	м.мьютекс.Lock()
	if существующий, есть := м.контексты[id]; есть {
		м.мьютекс.Unlock()
		return существующий, nil
	}
	м.контексты[id] = контекст
	м.мьютекс.Unlock()
	return контекст, nil
}

func (м *МенеджерКонфигураций) Добавить(к configs.Конфигурация) (configs.Конфигурация, error) {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	к = configs.Нормализовать(к)
	if к.Выгрузка == "" {
		к.Выгрузка = м.выгрузкаПоУмолчанию
	}
	if к.Панель == "" {
		к.Панель = м.реестр.СледующийАдресПанели()
	}
	if err := м.реестр.Добавить(к); err != nil {
		return configs.Конфигурация{}, err
	}
	if err := configs.Сохранить(м.путьРеестра, м.реестр); err != nil {
		return configs.Конфигурация{}, err
	}
	if м.активныйID == "" {
		м.активныйID = к.ID
	}
	return к, nil
}

func (м *МенеджерКонфигураций) Удалить(id string) error {
	м.мьютекс.Lock()
	к, ok := м.реестр.Найти(id)
	if !ok {
		м.мьютекс.Unlock()
		return fmt.Errorf("конфигурация %q не найдена", id)
	}
	м.мьютекс.Unlock()

	хранилище := store.Создать(м.адрес, м.пользователь, м.пароль, к.Пространство, к.База)
	_, _ = хранилище.Выполнить("DELETE cfg_call; DELETE cfg_method; DELETE cfg_declaration; DELETE cfg_module; DELETE cfg_use; DELETE cfg_ref; DELETE cfg_property; DELETE cfg_right; DELETE cfg_form; DELETE cfg_object;")
	_, _ = хранилище.Выполнить("REMOVE NAMESPACE IF EXISTS `" + к.Пространство + "`;")

	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	delete(м.контексты, id)
	м.реестр.Удалить(id)
	if м.активныйID == id {
		м.активныйID = м.реестр.ПоУмолчанию
	}
	return configs.Сохранить(м.путьРеестра, м.реестр)
}

func (м *МенеджерКонфигураций) ПоставитьЗадачу(вид, configID string) (*СтатусЗадачи, error) {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	if _, ok := м.реестр.Найти(configID); !ok {
		return nil, fmt.Errorf("конфигурация %q не найдена", configID)
	}
	for _, з := range м.задачи {
		if з.ConfigID == configID && (з.Состояние == "queued" || з.Состояние == "running") {
			return nil, fmt.Errorf("для конфигурации %q уже выполняется задача %s (%s)", configID, з.ID, з.Состояние)
		}
	}
	м.следующийID++
	задача := &СтатусЗадачи{ID: fmt.Sprintf("task-%d", м.следующийID), ConfigID: configID, Вид: вид, Состояние: "queued", Создана: time.Now()}
	м.задачи[задача.ID] = задача
	м.последняяПоКонфигу[configID] = задача
	м.очередь <- задача
	return задача, nil
}

func (м *МенеджерКонфигураций) СтатусЗадачи(id string) (*СтатусЗадачи, bool) {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	з, ok := м.задачи[id]
	if !ok {
		return nil, false
	}
	копия := *з
	return &копия, true
}

func (м *МенеджерКонфигураций) СтатусКонфигурации(configID string) *СтатусЗадачи {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	з := м.последняяПоКонфигу[configID]
	if з == nil {
		return nil
	}
	копия := *з
	return &копия
}

func (м *МенеджерКонфигураций) циклОчереди() {
	for задача := range м.очередь {
		м.выполнитьЗадачу(задача)
	}
}

func (м *МенеджерКонфигураций) выполнитьЗадачу(задача *СтатусЗадачи) {
	м.мьютекс.Lock()
	задача.Состояние = "running"
	задача.Начата = time.Now()
	задача.Этап = "запуск"
	м.мьютекс.Unlock()

	err := м.выполнитьЗадачуВнутри(задача)

	м.мьютекс.Lock()
	задача.Завершена = time.Now()
	if err != nil {
		задача.Состояние = "error"
		задача.Ошибка = err.Error()
		задача.Сообщение = err.Error()
		log.Printf("задача %s (%s %s): ошибка: %v", задача.ID, задача.Вид, задача.ConfigID, err)
	} else {
		задача.Состояние = "done"
		задача.Сообщение = "готово"
		задача.Этап = "готово"
		log.Printf("задача %s (%s %s): готово", задача.ID, задача.Вид, задача.ConfigID)
	}
	м.мьютекс.Unlock()
}

func (м *МенеджерКонфигураций) выполнитьЗадачуВнутри(задача *СтатусЗадачи) error {
	м.мьютекс.Lock()
	к, ok := м.реестр.Найти(задача.ConfigID)
	м.мьютекс.Unlock()
	if !ok {
		return fmt.Errorf("конфигурация %q не найдена", задача.ConfigID)
	}
	хранилище := store.Создать(м.адрес, м.пользователь, м.пароль, к.Пространство, к.База)
	лог := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		log.Printf("[задача %s %s] %s", задача.ID, задача.ConfigID, msg)
		м.мьютекс.Lock()
		задача.Этап = msg
		задача.Сообщение = msg
		м.мьютекс.Unlock()
	}
	switch задача.Вид {
	case "load":
		if к.Выгрузка == "" {
			return fmt.Errorf("у конфигурации %q не задан путь выгрузки", к.ID)
		}
		if _, err := os.Stat(к.Выгрузка); err != nil {
			return fmt.Errorf("путь выгрузки недоступен: %w", err)
		}
		итог, err := ingest.Запустить(хранилище, к.Выгрузка, лог)
		if err != nil {
			return err
		}
		м.послеЗагрузки(к.ID, итог.Объектов, итог.Связей, итог.Вызовов)
		м.СброситьКонтекст(к.ID)
		return nil
	case "update":
		if к.Выгрузка == "" {
			return fmt.Errorf("у конфигурации %q не задан путь выгрузки", к.ID)
		}
		итог, err := update.Обновить(хранилище, к.Выгрузка, лог)
		if err != nil {
			return err
		}
		м.послеЗагрузки(к.ID, итог.Объектов, итог.Связей, итог.Вызовов)
		м.СброситьКонтекст(к.ID)
		return nil
	default:
		return fmt.Errorf("неизвестный вид задачи: %s", задача.Вид)
	}
}

func (м *МенеджерКонфигураций) послеЗагрузки(id string, объектов, рёбер, вызовов int) {
	м.мьютекс.Lock()
	defer м.мьютекс.Unlock()
	м.реестр.ОбновитьСтатистику(id, объектов, рёбер, вызовов)
	_ = configs.Сохранить(м.путьРеестра, м.реестр)
}

func (м *МенеджерКонфигураций) СброситьКонтекст(id string) {
	м.мьютекс.Lock()
	delete(м.контексты, id)
	м.мьютекс.Unlock()
}

// configIDИзЗапроса берёт config_id из query или заголовка.
func configIDИзЗапроса(r *http.Request) string {
	if r == nil {
		return ""
	}
	if v := strings.TrimSpace(r.URL.Query().Get("config_id")); v != "" {
		return v
	}
	return strings.TrimSpace(r.Header.Get("X-Graph1C-Config"))
}

// Package web — веб-панель графа конфигурации 1С.
//
// Панель и контракт API взяты из 1c-mcp-help (cmd/webgraph) без изменений:
// те же страницы и те же шесть ручек /api/summary, /api/search, /api/graph,
// /api/neighbors, /api/bsl, /api/object.
//
// Что изменено — способ хранения. Первая версия ходила в базу на каждый узел
// обхода и разбирала все 2909 XML-файлов на каждый клик по карточке: замер на
// 90 узлах — 6234 мс против 12 мс у оригинала. Здесь граф и разобранная
// выгрузка живут в памяти, база опрашивается трижды при старте.
package web

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"graph1c/internal/dbase"
	"graph1c/internal/ops"
	"graph1c/internal/paths"
	"graph1c/internal/store"
)

// Узел — объект конфигурации в графе. Форма ответа совпадает с оригиналом.
type Узел struct {
	Ключ      string   `json:"key"`
	Тип       string   `json:"type"`
	Имя       string   `json:"name"`
	Синоним   string   `json:"syn"`
	Путь      string   `json:"path"`
	Входящие  []string `json:"in"`
	Исходящие []string `json:"out"`
	Вх        int      `json:"inCount"`
	Исх       int      `json:"outCount"`
	Уровень   int      `json:"level"`
}

// Ребро — связь «объект ссылается на объект».
type Ребро struct {
	От    string   `json:"from"`
	К     string   `json:"to"`
	Через []string `json:"via"`
}

// ОтветГрафа — подграф вокруг корня.
type ОтветГрафа struct {
	Корень     string  `json:"root"`
	Узлы       []Узел  `json:"nodes"`
	Рёбра      []Ребро `json:"edges"`
	Всего      int     `json:"total"`
	ВсегоРёбер int     `json:"totalEdges"`
	Обрезан    bool    `json:"truncated"`
}

// ВидСводки — один вид объектов в сводке.
type ВидСводки struct {
	Тип       string `json:"type"`
	Всего     int    `json:"total"`
	СоСвязями int    `json:"linked"`
}

// Сводка — что лежит в графе.
type Сводка struct {
	Объектов  int         `json:"objects"`
	Рёбер     int         `json:"edges"`
	Виды      []ВидСводки `json:"kinds"`
	БезСвязей int         `json:"withoutLinks"`
}

// Описание — то, что нужно карточке соседа в фокусном режиме.
type Описание struct {
	Тип     string `json:"type"`
	Имя     string `json:"name"`
	Синоним string `json:"syn"`
	Вх      int    `json:"inCount"`
	Исх     int    `json:"outCount"`
}

// ОтветСоседей — входящие и исходящие связи узла. Поле total есть у оригинала
// и тоже считается от описаний, поэтому оно присутствует.
type ОтветСоседей struct {
	Ключ      string              `json:"key"`
	Входящие  []string            `json:"incoming"`
	Исходящие []string            `json:"outgoing"`
	Описания  map[string]Описание `json:"descriptions"`
	Всего     int                 `json:"total,omitempty"`
}

// записьОбъекта — узел в том виде, в каком он лежит в памяти.
type записьОбъекта struct {
	Ключ    string `json:"key"`
	Тип     string `json:"type"`
	Имя     string `json:"name"`
	Синоним string `json:"syn"`
	Путь    string `json:"path"`
	Вх      int    `json:"in_count"`
	Исх     int    `json:"out_count"`
}

// модульПо — модуль в памяти. Владелец хранится ключом объекта, а не
// идентификатором записи: по пути модуля объект не восстановить.
type модульПо struct {
	Имя      string `json:"name"`
	Путь     string `json:"path"`
	Вид      string `json:"kind"`
	Владелец string `json:"owner_key"`
}

// Панель — веб-сервер поверх графа, который целиком в памяти.
type Панель struct {
	к       *store.Клиент
	каталог string
	// выгрузка — каталог XML-выгрузки. Нужен ровно одной ручке, /api/source:
	// текст модулей в базе не хранится, и взять его больше неоткуда. Всё
	// остальное читает базу, как и раньше.
	выгрузка string

	объекты    map[string]записьОбъекта
	порядок    []string
	исход      map[string]map[string][]string // откуда → куда → «реквизит:член»
	входящ     map[string]map[string]bool     // куда → откуда
	всегоРёбер int
	модули     map[string]модульПо // идентификатор записи → модуль

	// руководитель ведёт прогоны операций из раздела «Операции». Панель
	// может запускать пересборку и переживает её: операция идёт в своей
	// горутине, а страница просто опрашивает журнал.
	руководитель *ops.Руководитель

	// Подключение хранится, чтобы операции шли теми же параметрами, что и
	// сама панель. Без этого «пересобрать» из браузера била бы в другую базу
	// — и выглядело бы это как «панель ничего не делает».
	адрес        string
	пользователь string
	пароль       string
	пространство string
	база         string

	// Параметры локальной SurrealDB для жёсткого пересоздания базы из панели.
	бинарьБД      string
	данныеБД      string
	движокБД      string
	журналБД      string
	управляемаяБД *dbase.УправляемаяБаза

	// каталогПлатформы — каталог bin установленной платформы с .hbk. Ищется
	// один раз при старте: пустая форма справки означала бы «нечем грузить»
	// там, где файлы на этой машине есть.
	каталогПлатформы string

	// Индекс методов ленивый: 38110 объявлений и 390558 вызовов читаются один
	// раз при первом обращении к /api/bsl, а не на каждый клик.
	индексГотов  bool
	частоты      map[string]int
	объявленияПо map[string][]объявлениеВсе
	вызовыПо     map[string][]вызовПо

	// обработчикMCP обслуживает MCP endpoint (/mcp) для агентов.
	обработчикMCP http.Handler
}

// Соединение — параметры доступа к базе. Панель держит их, чтобы операции
// из браузера шли туда же, куда смотрит сама панель.
type Соединение struct {
	Адрес        string
	Пользователь string
	Пароль       string
	Пространство string
	База         string

	// Необязательные параметры управляемой локальной SurrealDB.
	БинарьБД      string
	ДанныеБД      string
	ДвижокБД      string
	ЖурналБД      string
	УправляемаяБД *dbase.УправляемаяБаза
}

// Новая собирает панель и наполняет её из базы.
//
// выгрузка может быть пустым: без него ручка /api/source отвечает объяснением,
// всё остальное работает как и раньше. Панели не нужен каталог выгрузки ни
// для чего, кроме чтения текста метода, — всё, что она показывает, лежит в базе.
func Новая(к *store.Клиент, каталогWeb, выгрузка string, соединение Соединение) (*Панель, error) {
	п := &Панель{
		к: к, каталог: каталогWeb, выгрузка: выгрузка,
		объекты:          map[string]записьОбъекта{},
		исход:            map[string]map[string][]string{},
		входящ:           map[string]map[string]bool{},
		модули:           map[string]модульПо{},
		руководитель:     ops.НовыйРуководитель(),
		адрес:            соединение.Адрес,
		пользователь:     соединение.Пользователь,
		пароль:           соединение.Пароль,
		пространство:     соединение.Пространство,
		база:             соединение.База,
		бинарьБД:         соединение.БинарьБД,
		данныеБД:         соединение.ДанныеБД,
		движокБД:         соединение.ДвижокБД,
		журналБД:         соединение.ЖурналБД,
		управляемаяБД:    соединение.УправляемаяБД,
		каталогПлатформы: paths.Платформа(),
	}
	if err := п.загрузитьГраф(); err != nil {
		log.Printf("ВНИМАНИЕ: не удалось загрузить граф (БД пустая/недоступна?): %v", err)
		log.Printf("панель запущена в режиме ожидания — используйте /ops.html для пересоздания/загрузки базы")
	} else {
		log.Printf("граф в памяти: объектов %d, рёбер %d, модулей %d",
			len(п.объекты), п.всегоРёбер, len(п.модули))
	}
	return п, nil
}

// спросить выполняет один запрос и раскладывает ответ.
func (п *Панель) спросить(запрос string, куда any) error {
	ответы, err := п.к.Выполнить(запрос)
	if err != nil {
		return err
	}
	if len(ответы) == 0 {
		return nil
	}
	строка := strings.TrimSpace(string(ответы[0].Result))
	if строка == "[]" || строка == "null" {
		return nil
	}
	return json.Unmarshal([]byte(строка), куда)
}

// загрузитьГраф читает объекты, связи и модули тремя запросами при старте.
func (п *Панель) загрузитьГраф() error {
	var объекты []записьОбъекта
	err := п.спросить(
		"SELECT key, type, name, syn, path, in_count, out_count FROM cfg_object", &объекты)
	if err != nil {
		return fmt.Errorf("чтение объектов: %w", err)
	}
	for _, о := range объекты {
		п.объекты[о.Ключ] = о
		п.порядок = append(п.порядок, о.Ключ)
	}
	sort.Strings(п.порядок)

	var рёбра []struct {
		От    string `json:"from_key"`
		К     string `json:"to_key"`
		Через string `json:"via"`
		Член  string `json:"member"`
	}
	err = п.спросить(
		"SELECT in.key AS from_key, out.key AS to_key, via, name AS member FROM cfg_ref", &рёбра)
	if err != nil {
		return fmt.Errorf("чтение связей: %w", err)
	}
	for _, р := range рёбра {
		if р.От == "" || р.К == "" {
			continue
		}
		if п.исход[р.От] == nil {
			п.исход[р.От] = map[string][]string{}
		}
		п.исход[р.От][р.К] = append(п.исход[р.От][р.К], р.Через+":"+р.Член)
		if п.входящ[р.К] == nil {
			п.входящ[р.К] = map[string]bool{}
		}
		п.входящ[р.К][р.От] = true
		п.всегоРёбер++
	}

	// Связи по коду: объект вызывает метод другого объекта. Идут в те же
	// карты, но помечаются префиксом «вызов:», чтобы на экране и в ответе их
	// можно было отличить от связей по типам реквизитов: это разные
	// утверждения о конфигурации, смешивать их нельзя.
	var поКоду []struct {
		От    string `json:"from_key"`
		К     string `json:"to_key"`
		Через string `json:"via"`
		Места int    `json:"places"`
	}
	err = п.спросить(
		"SELECT in.key AS from_key, out.key AS to_key, via, places FROM cfg_use", &поКоду)
	if err != nil {
		return fmt.Errorf("чтение связей по коду: %w", err)
	}
	for _, в := range поКоду {
		if в.От == "" || в.К == "" {
			continue
		}
		if п.исход[в.От] == nil {
			п.исход[в.От] = map[string][]string{}
		}
		п.исход[в.От][в.К] = append(п.исход[в.От][в.К], "вызов:"+в.Через)
		if п.входящ[в.К] == nil {
			п.входящ[в.К] = map[string]bool{}
		}
		п.входящ[в.К][в.От] = true
		п.всегоРёбер++
	}
	log.Printf("связи по коду в графе: %d", len(поКоду))

	var модули []struct {
		Ид       string `json:"id"`
		Имя      string `json:"name"`
		Путь     string `json:"path"`
		Вид      string `json:"kind"`
		Владелец string `json:"owner_key"`
	}
	if err := п.спросить(
		"SELECT id, name, path, kind, owner.key AS owner_key FROM cfg_module", &модули); err != nil {
		return fmt.Errorf("чтение модулей: %w", err)
	}
	for _, м := range модули {
		п.модули[м.Ид] = модульПо{
			Имя: м.Имя, Путь: м.Путь, Вид: м.Вид, Владелец: м.Владелец,
		}
	}
	return nil
}

// УстановитьMCP подключает HTTP-обработчик MCP протокола (endpoint /mcp).
func (п *Панель) УстановитьMCP(обработчик http.Handler) {
	п.обработчикMCP = обработчик
}

// Обработчик собирает HTTP-маршруты.
func (п *Панель) Обработчик() http.Handler {
	м := http.NewServeMux()

	// Операции: список, запуск, журнал, остановка. Идут первыми, потому что
	// раздел операций — то, за чем панель открывают чаще всего.
	п.ручкиОпераций(м)

	// MCP endpoint для агентов (HTTP transport протокола MCP).
	м.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if п.обработчикMCP == nil {
			http.Error(w, "MCP endpoint не настроен", http.StatusServiceUnavailable)
			return
		}
		п.обработчикMCP.ServeHTTP(w, r)
	})

	м.HandleFunc("/api/summary", func(w http.ResponseWriter, r *http.Request) {
		отдать(w, п.сводка())
	})

	м.HandleFunc("/api/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		узлы := п.найти(q.Get("q"), q.Get("type"), число(q.Get("limit"), 60, 1, 500))
		отдать(w, map[string]any{"nodes": узлы, "total": len(узлы)})
	})

	м.HandleFunc("/api/graph", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		корень := q.Get("root")
		if корень == "" {
			ошибка(w, fmt.Errorf("нужен параметр root"))
			return
		}
		ответ, err := п.обход(корень, число(q.Get("depth"), 1, 1, 3), число(q.Get("max"), 150, 1, 400))
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, ответ)
	})

	м.HandleFunc("/api/neighbors", func(w http.ResponseWriter, r *http.Request) {
		ключ := r.URL.Query().Get("key")
		if ключ == "" {
			ошибка(w, fmt.Errorf("нужен параметр key"))
			return
		}
		о := п.соседи(ключ)
		о.Всего = len(о.Описания)
		отдать(w, о)
	})

	м.HandleFunc("/api/bsl", func(w http.ResponseWriter, r *http.Request) {
		ключ := r.URL.Query().Get("key")
		if ключ == "" {
			ошибка(w, fmt.Errorf("нужен параметр key"))
			return
		}
		о, err := п.модулиОбъекта(ключ, r.URL.Query().Get("form"))
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, о)
	})

	// Исходный текст метода с адресом объявления. Отдельная ручка, потому что
	// текст модулей в базе не хранится: cfg_module хранит путь и хеш, а тело
	// лежит только в выгрузке. Без неё карточка метода показывает имя и
	// номера строк, но открыть код нечем.
	м.HandleFunc("/api/source", func(w http.ResponseWriter, r *http.Request) {
		имя := r.URL.Query().Get("name")
		if имя == "" {
			ошибка(w, fmt.Errorf("нужен параметр name"))
			return
		}
		о, err := п.исходникМетода(имя, число(r.URL.Query().Get("around"), 300, 0, 2000))
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, о)
	})

	// Описание метода из справки платформы. Та же логика, что у /api/source:
	// справка лежит в help_doc, читать её оттуда напрямую.
	м.HandleFunc("/api/help", func(w http.ResponseWriter, r *http.Request) {
		имя := r.URL.Query().Get("name")
		if имя == "" {
			ошибка(w, fmt.Errorf("нужен параметр name"))
			return
		}
		о, err := п.справкаМетода(имя, число(r.URL.Query().Get("limit"), 5, 1, 20))
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, о)
	})

	// Связи метода: кто его вызывает и что вызывает он. Отдельная ручка, а не
	// поле в /api/bsl: спрашивают по карточке метода, а не по объекту.
	м.HandleFunc("/api/method", func(w http.ResponseWriter, r *http.Request) {
		имя := r.URL.Query().Get("name")
		if имя == "" {
			ошибка(w, fmt.Errorf("нужен параметр name"))
			return
		}
		о, err := п.связиМетода(имя, число(r.URL.Query().Get("limit"), 60, 1, 300))
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, о)
	})

	// Все места вызова метода — по одному на строку, а не сводкой по объекту.
	//
	// Отдельная ручка, а не поле в /api/method: там вызовы свернуты до объекта
	// («кто вызывает — двадцать раз»), а из тела кода нужен конкретный файл и
	// конкретная строка, чтобы открыть это место.
	м.HandleFunc("/api/calls", func(w http.ResponseWriter, r *http.Request) {
		имя := r.URL.Query().Get("name")
		if имя == "" {
			ошибка(w, fmt.Errorf("нужен параметр name"))
			return
		}
		о, err := п.местаВызова(имя, число(r.URL.Query().Get("limit"), 400, 1, 3000))
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, о)
	})

	// Фрагмент файла по пути и строке. Нужна для «показать все вхождения»:
	// /api/source открывает метод по имени, а здесь известен уже конкретный
	// модуль и номер строки вызова внутри него.
	м.HandleFunc("/api/file", func(w http.ResponseWriter, r *http.Request) {
		путь := r.URL.Query().Get("path")
		if путь == "" {
			ошибка(w, fmt.Errorf("нужен параметр path"))
			return
		}
		о, err := п.фрагментФайла(путь,
			число(r.URL.Query().Get("line"), 1, 1, 1000000),
			число(r.URL.Query().Get("around"), 40, 0, 2000))
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, о)
	})

	// Формы объекта — отдельная ручка, а не поле в /api/object: у формы своя
	// кнопка «методы», и список нужен отдельным запросом, а не вместе с
	// реквизитами.
	м.HandleFunc("/api/forms", func(w http.ResponseWriter, r *http.Request) {
		ключ := r.URL.Query().Get("key")
		if ключ == "" {
			ошибка(w, fmt.Errorf("нужен параметр key"))
			return
		}
		о, err := п.формы(ключ)
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, о)
	})

	// Состав объекта: реквизиты, измерения, ресурсы, табличные части.
	м.HandleFunc("/api/object", func(w http.ResponseWriter, r *http.Request) {
		ключ := r.URL.Query().Get("key")
		if ключ == "" {
			ошибка(w, fmt.Errorf("нужен параметр key"))
			return
		}
		о, err := п.подробности(ключ)
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, о)
	})

	// Заглушка на все ручки /api/.
	//
	// В Go маршрут "/" в ServeMux совпадает со ВСЕМИ путями, а не только с
	// корнем. Поэтому любая новая ручка /api/что-то, которой ещё нет в
	// работающем бинарнике, попадала в отдачу index.html — с кодом 200 и
	// HTML вместо JSON. На клиенте это выглядело как «данные не пришли», и
	// причину найти было негде: ни в сети, ни в консоли ошибки нет.
	//
	// Здесь любой незнакомый /api/ отвечает честным 404 с JSON.
	м.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		log.Printf("неизвестная ручка: %s", r.URL.Path)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":` +
			strconv.Quote("ручки нет: "+r.URL.Path) + `}`))
	})

	// Страницы: / — трёхмерная, /flat.html — плоская canvas 2D,
	// /flat_dom.html — плоская DOM 2D, /ops.html — операции над базой.
	for адрес, имя := range map[string]string{
		"/":              "flat_dom.html",
		"/index.html":    "index.html",
		"/flat.html":     "flat.html",
		"/flat_dom.html": "flat_dom.html",
		"/ops.html":      "ops.html",
		"/ops":           "ops.html",
	} {
		м.HandleFunc(адрес, п.отдатьФайл(имя))
	}
	м.HandleFunc("/web/", func(w http.ResponseWriter, r *http.Request) {
		п.отдатьФайл(strings.TrimPrefix(r.URL.Path, "/web/"))(w, r)
	})

	// three.js и OrbitControls подключаются страницей напрямую: importmap в
	// index.html указывает на «three», а OrbitControls импортируется как
	// «/OrbitControls.js». Без корневых маршрутов 3D-страница не загрузится.
	for имя, файл := range map[string]string{
		"/three.module.min.js": "three.module.min.js",
		"/OrbitControls.js":    "OrbitControls.js",
	} {
		м.HandleFunc(имя, п.отдатьФайл(файл))
	}
	return м
}

func отдать(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	данные, _ := json.Marshal(v)
	_, _ = w.Write(данные)
}

func ошибка(w http.ResponseWriter, err error) {
	log.Printf("запрос не выполнен: %v", err)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte(`{"error":` + strconv.Quote(err.Error()) + `}`))
}

func число(текст string, поУмолчанию, мин, макс int) int {
	n, err := strconv.Atoi(текст)
	if err != nil {
		return поУмолчанию
	}
	if n < мин {
		return мин
	}
	if n > макс {
		return макс
	}
	return n
}

// отдатьФайл отдаёт файл из каталога панели. Путь проверяется: без этого
// /web/../../секрет прочитал бы что угодно на диске.
//
// Кэширование запрещено намеренно. Панель — локальный инструмент, который
// перезапускают после каждой правки, а браузер держит HTML панели в памяти
// жёстко: F5 и даже перезапуск сервера оставляют старую верстку и скрипты.
// Выглядит при этом как «правка не сработала» — ровно то, что и случилось с
// меню по клику на метод: файл на диске новый, а вкладка старая, и клик
// ничего не делает.
//
// С меткой времени в адресе надёжнее только вручную — её надо помнить и
// вбивать. Заголовок делает это само и для всех, кто сюда зайдёт.
func (п *Панель) отдатьФайл(имя string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		чистый := filepath.Clean("/" + strings.TrimPrefix(имя, "/"))
		путь := filepath.Join(п.каталог, filepath.FromSlash(чистый))
		данные, err := os.ReadFile(путь)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		switch strings.ToLower(filepath.Ext(путь)) {
		case ".html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			данные = []byte(подставитьМетку(данные, путь))
		case ".js":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		}
		w.Header().Set("Cache-Control", "no-store, must-revalidate")
		_, _ = w.Write(данные)
	}
}

// подставитьМетка вписывает в страницу время правки файла вместо маркера
// {{МЕТКА}}.
//
// Метка нужна, чтобы отличить заевшую вкладку от свежей. Панель правят и
// перезапускают часто, а вкладка может остаться открытой со вчерашним
// скриптом: выглядит при этом как «правка не сработала», и по странице это
// никак не читается. С меткой видно сразу, какая версия на экране.
func подставитьМетку(данные []byte, путь string) string {
	страница := string(данные)
	if !strings.Contains(страница, "{{МЕТКА}}") {
		return страница
	}
	время := "время неизвестно"
	if сведения, err := os.Stat(путь); err == nil {
		время = сведения.ModTime().Format("02.01 15:04:05")
	}
	подпись := "<small>панель от " + время +
		" — если правка не видна, обнови вкладку (Ctrl+F5)</small>"
	return strings.Replace(страница, "{{МЕТКА}}", подпись, 1)
}

// кавычка экранирует значение для SurrealQL.
//
// Экранирование живёт в store.Кавычка: там описано, что в 3.3.0 одинарную
// кавычку надо экранировать обратным слэшем, а удвоение не разбирается.
func кавычка(s string) string {
	return store.Кавычка(s)
}

// вУзел превращает запись памяти в узел ответа.
func (п *Панель) вУзел(о записьОбъекта, уровень int) Узел {
	return Узел{
		Ключ: о.Ключ, Тип: о.Тип, Имя: о.Имя, Синоним: о.Синоним, Путь: о.Путь,
		Входящие: []string{}, Исходящие: []string{},
		Вх: о.Вх, Исх: о.Исх, Уровень: уровень,
	}
}

// сводка собирает счётчики по видам объектов.
func (п *Панель) сводка() *Сводка {
	с := &Сводка{Объектов: len(п.объекты), Рёбер: п.всегоРёбер, Виды: []ВидСводки{}}
	итого := map[string]*ВидСводки{}
	for _, ключ := range п.порядок {
		о := п.объекты[ключ]
		вид, есть := итого[о.Тип]
		if !есть {
			вид = &ВидСводки{Тип: о.Тип}
			итого[о.Тип] = вид
		}
		вид.Всего++
		if о.Вх > 0 || о.Исх > 0 {
			вид.СоСвязями++
		} else {
			с.БезСвязей++
		}
	}
	for _, вид := range итого {
		с.Виды = append(с.Виды, *вид)
	}
	sort.Slice(с.Виды, func(i, j int) bool { return с.Виды[i].Всего > с.Виды[j].Всего })
	return с
}

// найти ищет объекты по подстроке имени или синонима.
func (п *Панель) найти(запрос, вид string, сколько int) []Узел {
	узлы := make([]Узел, 0, сколько)
	нижний := strings.ToLower(запрос)
	for _, ключ := range п.порядок {
		if len(узлы) >= сколько {
			break
		}
		о := п.объекты[ключ]
		if вид != "" && о.Тип != вид {
			continue
		}
		if нижний != "" {
			совпало := strings.Contains(strings.ToLower(о.Имя), нижний) ||
				strings.Contains(strings.ToLower(о.Синоним), нижний)
			if !совпало {
				continue
			}
		}
		узлы = append(узлы, п.вУзел(о, 0))
	}
	// По алфавиту. Раньше было по убыванию связности, и это было неправильно для
	// поиска: человек ищет конкретный объект и читает выдачу сверху вниз, а
	// «самый связанный» первым стоял объект, которого он не искал.
	sort.SliceStable(узлы, func(i, j int) bool {
		if узлы[i].Имя == узлы[j].Имя {
			return узлы[i].Ключ < узлы[j].Ключ
		}
		return меньшеПоРусски(узлы[i].Имя, узлы[j].Имя)
	})
	if len(узлы) > сколько {
		узлы = узлы[:сколько]
	}
	return узлы
}

// меньшеПоРусски сравнивает строки так, как их ожидает русский глаз.
//
// Стандартный < сравнивает по кодам символов, а русский алфавит в нём разорван:
// «ё» (код 1105) стоит между «щ» и «ъ», а не после «е». Список, отсортированный
// таким сравнением, человек глазами не читает — искомое находится, но не там,
// где ждёшь. «ё» приравниваем к «е», так принято в русских списках.
func меньшеПоРусски(а, б string) bool {
	aa := []rune(нормаПоиска(а))
	bb := []rune(нормаПоиска(б))
	for i := 0; i < len(aa) && i < len(bb); i++ {
		if aa[i] != bb[i] {
			return aa[i] < bb[i]
		}
	}
	return len(aa) < len(bb)
}

// нормаПоиска приводит строку к виду, по которому ищем: нижний регистр и
// «ё» вместо «е».
func нормаПоиска(с string) string {
	return strings.ReplaceAll(strings.ToLower(с), "ё", "е")
}

// обход собирает подграф вокруг корня. Рёбра берутся в обе стороны: связь
// «документ → справочник» интересна и со стороны документа, и со стороны
// справочника, поэтому направление только добавляет шума.
func (п *Панель) обход(корень string, глубина, максимум int) (*ОтветГрафа, error) {
	ответ := &ОтветГрафа{Корень: корень, Узлы: []Узел{}, Рёбра: []Ребро{}}
	if _, есть := п.объекты[корень]; !есть {
		return nil, fmt.Errorf("объект %q не найден", корень)
	}

	уровеньУзла := map[string]int{корень: 0}
	фронт := []string{корень}
	обрезан := false

	// Счётчик шага обязан расти в самом цикле: без него обход не знает, где
	// остановиться, и поглощает всю связную компоненту целиком, а раскладка
	// по уровням ломается — все узлы получают уровень 1 и панель рисует их не
	// по той сетке. Из-за этого узлы вылезали за края.
	for шаг := 1; шаг <= глубина && len(фронт) > 0; шаг++ {
		var следующий []string
		for _, откуда := range фронт {
			for куда, реквизиты := range п.исход[откуда] {
				if _, было := уровеньУзла[куда]; !было {
					if len(уровеньУзла) >= максимум {
						обрезан = true
						break
					}
					уровеньУзла[куда] = шаг
					следующий = append(следующий, куда)
				}
				ответ.Рёбра = append(ответ.Рёбра, Ребро{От: откуда, К: куда, Через: реквизиты})
			}
			if обрезан {
				break
			}
		}
		if обрезан {
			break
		}
		фронт = следующий
	}

	for ключ, уровень := range уровеньУзла {
		ответ.Узлы = append(ответ.Узлы, п.вУзел(п.объекты[ключ], уровень))
	}
	сортироватьУзлы(ответ.Узлы)
	сортироватьРёбра(ответ.Рёбра)
	ответ.Всего = len(ответ.Узлы)
	ответ.ВсегоРёбер = len(ответ.Рёбра)
	ответ.Обрезан = обрезан
	return ответ, nil
}

// соседи отдаёт входящие и исходящие связи узла с описаниями.
func (п *Панель) соседи(ключ string) *ОтветСоседей {
	о := &ОтветСоседей{
		Ключ: ключ, Входящие: []string{}, Исходящие: []string{},
		Описания: map[string]Описание{},
	}
	for куда := range п.исход[ключ] {
		о.Исходящие = append(о.Исходящие, куда)
	}
	for откуда := range п.входящ[ключ] {
		о.Входящие = append(о.Входящие, откуда)
	}
	sort.Strings(о.Исходящие)
	sort.Strings(о.Входящие)

	добавить := func(к string) {
		if о_, есть := п.объекты[к]; есть {
			о.Описания[к] = Описание{
				Тип: о_.Тип, Имя: о_.Имя, Синоним: о_.Синоним, Вх: о_.Вх, Исх: о_.Исх,
			}
		}
	}
	for _, к := range о.Входящие {
		добавить(к)
	}
	for _, к := range о.Исходящие {
		добавить(к)
	}
	return о
}

// сортироватьУзлы делает порядок предсказуемым между запросами: без него
// страница получает разный порядок от запуска к запуску.
func сортироватьУзлы(узлы []Узел) {
	sort.Slice(узлы, func(i, j int) bool {
		if узлы[i].Уровень != узлы[j].Уровень {
			return узлы[i].Уровень < узлы[j].Уровень
		}
		return узлы[i].Ключ < узлы[j].Ключ
	})
}

func сортироватьРёбра(рёбра []Ребро) {
	sort.Slice(рёбра, func(i, j int) bool {
		if рёбра[i].От != рёбра[j].От {
			return рёбра[i].От < рёбра[j].От
		}
		return рёбра[i].К < рёбра[j].К
	})
}

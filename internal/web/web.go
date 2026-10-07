// Package web — веб-панель графа конфигурации 1С.
//
// Панель и её контракт API взяты из 1c-mcp-help (cmd/webgraph) без изменений:
// те же страницы index.html, flat.html, flat_dom.html и те же шесть ручек
// /api/summary, /api/search, /api/graph, /api/neighbors, /api/bsl, /api/object.
//
// Что изменено — только источник данных. Оригинал читает SQLite и строит
// граф в памяти, разбирая типы реквизитов на лету. Здесь источник SurrealDB,
// где рёбра уже посчитаны загрузкой и лежат в cfg_ref, поэтому обход сводится
// к запросам, а члены объектов для карточки берутся из выгрузки на диске.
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

	"graph1c/internal/store"
)

// Узел — объект конфигурации в графе. Форма ответа совпадает с оригиналом.
type Узел struct {
	Ключ     string   `json:"key"`
	Тип      string   `json:"type"`
	Имя      string   `json:"name"`
	Синоним  string   `json:"syn"`
	Путь     string   `json:"path"`
	Входящие []string `json:"in"`
	Исходящие []string `json:"out"`
	Вх       int      `json:"inCount"`
	Исх      int      `json:"outCount"`
	Уровень  int      `json:"level"`
}

// Ребро — связь «объект ссылается на объект».
type Ребро struct {
	От     string   `json:"from"`
	К      string   `json:"to"`
	Через  []string `json:"via"`
}

// ОтветГрафа — подграф вокруг корня.
type ОтветГрафа struct {
	Корень      string `json:"root"`
	Узлы        []Узел `json:"nodes"`
	Рёбра       []Ребро `json:"edges"`
	Всего       int    `json:"total"`
	ВсегоРёбер  int    `json:"totalEdges"`
	Обрезан     bool   `json:"truncated"`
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
	Тип      string `json:"type"`
	Имя      string `json:"name"`
	Синоним  string `json:"syn"`
	Вх       int    `json:"inCount"`
	Исх      int    `json:"outCount"`
}

// ОтветСоседей — входящие и исходящие связи узла.
type ОтветСоседей struct {
	Ключ        string               `json:"key"`
	Входящие    []string             `json:"incoming"`
	Исходящие   []string             `json:"outgoing"`
	Описания    map[string]Описание `json:"descriptions"`
}

// Панель — веб-сервер поверх клиента SurrealDB.
type Панель struct {
	к       *store.Клиент
	каталог string
	// корень выгрузки. Нужен для состава объекта: реквизиты, измерения,
	// ресурсы и табличные части в базе не хранятся, они читаются из XML.
	корень string
}

// Новая собирает панель.
func Новая(к *store.Клиент, каталогWeb, кореньВыгрузки string) *Панель {
	return &Панель{к: к, каталог: каталогWeb, корень: кореньВыгрузки}
}

// Обработчик собирает HTTP-маршруты.
func (п *Панель) Обработчик() http.Handler {
	м := http.NewServeMux()

	м.HandleFunc("/api/summary", func(w http.ResponseWriter, r *http.Request) {
		с, err := п.сводка()
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, с)
	})

	м.HandleFunc("/api/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		сколько := число(q.Get("limit"), 60, 1, 500)
		узлы, err := п.найти(q.Get("q"), q.Get("type"), сколько)
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, map[string]any{"nodes": узлы, "total": len(узлы)})
	})

	м.HandleFunc("/api/graph", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		корень := q.Get("root")
		if корень == "" {
			ошибка(w, fmt.Errorf("нужен параметр root"))
			return
		}
		глубина := число(q.Get("depth"), 1, 1, 3)
		максимум := число(q.Get("max"), 150, 1, 400)
		ответ, err := п.обход(корень, глубина, максимум)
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
		ответ, err := п.соседи(ключ)
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, ответ)
	})

	м.HandleFunc("/api/bsl", func(w http.ResponseWriter, r *http.Request) {
		ключ := r.URL.Query().Get("key")
		if ключ == "" {
			ошибка(w, fmt.Errorf("нужен параметр key"))
			return
		}
		ответ, err := п.модули(ключ)
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, ответ)
	})

	м.HandleFunc("/api/object", func(w http.ResponseWriter, r *http.Request) {
		ключ := r.URL.Query().Get("key")
		if ключ == "" {
			ошибка(w, fmt.Errorf("нужен параметр key"))
			return
		}
		ответ, err := п.подробности(ключ)
		if err != nil {
			ошибка(w, err)
			return
		}
		отдать(w, ответ)
	})

	// Страницы: / — трёхмерная, /flat.html — плоская canvas 2D,
	// /flat_dom.html — плоская DOM 2D.
	for адрес, имя := range map[string]string{
		"/":             "index.html",
		"/index.html":    "index.html",
		"/flat.html":     "flat.html",
		"/flat_dom.html": "flat_dom.html",
	} {
		м.HandleFunc(адрес, п.отдатьФайл(имя))
	}
	м.HandleFunc("/web/", func(w http.ResponseWriter, r *http.Request) {
		п.отдатьФайл(strings.TrimPrefix(r.URL.Path, "/web/"))(w, r)
	})

	// three.js и OrbitControls подключаются страницей напрямую: importmap в
	// index.html указывает на «three», а OrbitControls импортируется как
	// «/OrbitControls.js». Без корневых маршрутов 3D-страница не загрузится:
	// importmap ведёт в корень, а не в /web/.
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
	// Ответ идёт в UTF-8: в ключах и синонимах кириллица, и без заголовка
	// браузер разберёт её как Latin-1.
	данные, _ := json.Marshal(v)
	_, _ = w.Write(данные)
}

func ошибка(w http.ResponseWriter, err error) {
	// Лог обязателен: пустой ответ 400 невозможно отличить от сбоя сети,
	// и без лога причина теряется.
	log.Printf("запрос %s не выполнен: %v", w.Header().Get("X-Запрос"), err)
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
		case ".js":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		}
		_, _ = w.Write(данные)
	}
}

// сортировать делает порядок предсказуемым между запросами: без него
// агент и страница получают разный порядок от запуска к запуску.
func сортировать(узлы []Узел) {
	sort.Slice(узлы, func(i, j int) bool {
		if узлы[i].Уровень != узлы[j].Уровень {
			return узлы[i].Уровень < узлы[j].Уровень
		}
		return узлы[i].Ключ < узлы[j].Ключ
	})
}
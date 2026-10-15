// Package corpus превращает содержимое .hbk в модель справника 1С.
//
// Между байтами (.hbk) и индексом (SQLite) лежит эта прослойка: она строит
// дерево разделов, разбирает файлы __categories__ — собственный индекс 1С —
// и вытаскивает из них версию появления каждого элемента.
package corpus

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"graph1c/internal/hbk"
	"graph1c/internal/textproc"
)

// Kind — тип узла справки.
const (
	KindDoc        = "doc"        // .html — описание
	KindTemplate   = "template"   // .st — шаблон подписи
	KindCategories = "categories" // __categories__ — индекс каталога
	KindBinary     = "binary"     // картинка или иной нетекстовый файл
)

// binaryExt — расширения, содержимое которых заведомо не текст. В справке
// платформы есть картинки: 82 файла .png, .gif и .bmp. Прогонять их через
// HTML-очистку бессмысленно, а в базу попадает невалидный UTF-8, который потом
// ломает JSON в MCP-ответе.
var binaryExt = map[string]bool{
	"png": true, "gif": true, "jpg": true, "jpeg": true, "bmp": true,
	"ico": true, "svg": true, "wmf": true, "emf": true, "tif": true,
	"tiff": true, "ttf": true, "woff": true, "woff2": true, "cur": true,
}

// IsBinary сообщает, что содержимое документа — не текст. Проверяются и
// расширение, и валидность UTF-8.
//
// Проверять нужно целиком. Попытка сэмплировать хвост ради экономии памяти
// неверна: обрезка по произвольному байтовому смещению может разрезать
// многобайтовый символ пополам, и utf8.Valid честно вернёт false на вполне
// нормальном UTF-8. Именно так «бинарным» однажды признали LEFTJOIN —
// документ на 6 263 байта с русским текстом.
func IsBinary(name, ext string, content []byte) bool {
	if binaryExt[strings.ToLower(ext)] {
		return true
	}
	// BOM в начале — валидная последовательность UTF-8, мешать не должен.
	return !utf8.Valid(content)
}

// Node — один документ справки в дереве.
type Node struct {
	// Src — метка исходного файла, напр. shquery. Обязательна: одинаковые
	// внутренние пути встречаются в разных файлах справки.
	Src        string
	Path       string // путь внутри архива, напр. objects/catalog125.html
	ParentPath string // путь родительского каталога, напр. objects
	Depth      int
	Section    string // objects | tables | имя раздела в shquery
	Name       string // имя файла без каталога
	Doc        string // имя без расширения и без числового хвоста
	ID         string // числовой хвост из имени файла
	Ext        string // html | st | categories
	Kind       string
	Title      string // заголовок страницы
	Body       string // текст без разметки
	Size       int
}

// URI — адрес документа для MCP-ресурса.
func (n Node) URI() string { return "sprav://doc/" + n.Src + "/" + n.Path }

// Child — элемент, объявленный в файле __categories__.
type Child struct {
	Name  string // имя файла относительно каталога
	Since string // версия платформы, в которой появился элемент
}

// Categories — разобранный файл __categories__ одного каталога.
type Categories struct {
	Src     string // метка файла-источника
	Dir     string // каталог, который описывает
	Count   int    // объявлено элементов
	Version string // версия из заголовка самого файла
}

// reChild вытаскивает пары «файл — версия» из __categories__.
//
// Формат элемента: "Имя.html", 9, {"CONF_ENTERPRISE", …, "CONF_INTGR_ENTERPRISE",
// "8.0.4", "", ""} — восемь имён конфигураций, затем версия и две пустые строки.
var reChild = regexp.MustCompile(
	`"([^"]+\.(?:html|st))",\s*9,\s*\{[^}]*?"(\d+\.\d+(?:\.\d+)?)"`)

// reVersionAny ищет версию в свободном виде — для заголовка файла.
var reVersionAny = regexp.MustCompile(`\b(8\.\d+\.\d+)\b`)

// Corpus — разобранная справка целиком.
type Corpus struct {
	Nodes      []Node
	byKey      map[string]int
	Categories map[string]*Categories
	Since      map[string]string // "src/путь" -> версия, из __categories__
	Sources    []Source
	FileSize   int64
}

// Source — один файл справки.
type Source struct {
	Tag  string // короткая метка без расширения: shquery, shcntx
	File string // путь к .hbk
}

// TagOf возвращает метку файла: имя без каталога и без расширения.
//
// Именно filepath.Base, а не path.Base: в Windows путь к файлу разделён
// обратными слэшами, а path.Base их не видит и вернёт весь путь целиком.
func TagOf(file string) string {
	b := filepath.Base(file)
	return strings.TrimSuffix(b, filepath.Ext(b))
}

// Load читает один .hbk и строит модель справники.
func Load(file string) (*Corpus, error) {
	return LoadMany([]Source{{Tag: TagOf(file), File: file}})
}

// LoadMany читает несколько .hbk и строит общую модель.
//
// Один файл — плохой источник: shcntx покрывает типы и методы, но не ключевые
// слова языка запросов. Полный набор лежит в каталоге bin платформы и разложен
// по файлам shcntx, shquery, shlang, 1cv8 и модулей интерфейса.
func LoadMany(sources []Source) (*Corpus, error) {
	c := &Corpus{
		byKey:      make(map[string]int),
		Categories: make(map[string]*Categories),
		Since:      make(map[string]string),
		Sources:    sources,
	}

	for _, src := range sources {
		f, err := hbk.Open(src.File)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", src.Tag, err)
		}
		if c.FileSize == 0 {
			c.FileSize = f.Size()
		}

		entries := f.Entries()
		// Срез накапливается по всем источникам: пересоздавать его внутри
		// цикла нельзя, иначе останутся документы последнего файла.
		c.Nodes = append(c.Nodes, make([]Node, 0, len(entries))...)

		for _, e := range entries {
			raw, err := f.Open(e.Name)
			if err != nil {
				f.Close()
				return nil, fmt.Errorf("%s: прочитать %s: %w", src.Tag, e.Name, err)
			}
			n := Node{
				Src:        src.Tag,
				Path:       e.Name,
				ParentPath: parentOf(e.Name),
				Section:    sectionOf(e.Name),
				Name:       path.Base(e.Name),
				Doc:        e.Document,
				ID:         e.ID,
				Ext:        strings.TrimPrefix(path.Ext(e.Name), "."),
				Kind:       kindOf(e),
				Size:       int(e.UncompressedSize),
			}
			n.Depth = strings.Count(n.ParentPath, "/") + 1

			switch {
			case n.Name == "__categories__":
				n.Kind = KindCategories
				c.parseCategories(src.Tag, n.ParentPath, raw)
			case IsBinary(n.Name, n.Ext, raw):
				// Картинка или иной нетекстовый файл: оставляем узел в
				// дереве, но тело не извлекаем — иначе в базу попадёт
				// невалидный UTF-8.
				n.Kind = KindBinary
				n.Title, n.Body = "", ""
			case n.Ext == "st":
				n.Body = textproc.StripBOM(textproc.Text(raw))
			default:
				n.Title = textproc.StripBOM(textproc.Title(raw))
				n.Body = textproc.StripBOM(textproc.Text(raw))
			}

			c.byKey[n.Src+"/"+n.Path] = len(c.Nodes)
			c.Nodes = append(c.Nodes, n)
		}
		f.Close()
	}
	return c, nil
}

// parseCategories разбирает файл __categories__ и связывает его элементы с
// версиями появления.
func (c *Corpus) parseCategories(src, dir string, raw []byte) {
	txt := string(raw)

	cat := &Categories{Src: src, Dir: dir}
	for _, m := range reVersionAny.FindAllStringSubmatch(txt, 8) {
		if cat.Version == "" {
			cat.Version = m[1]
		}
	}
	for _, m := range reChild.FindAllStringSubmatch(txt, -1) {
		cat.Count++
		key := src + "/" + path.Join(dir, m[1])
		// первый источник побеждает: версия не должна перетираться
		// более поздним объявлением того же элемента
		if _, exists := c.Since[key]; !exists {
			c.Since[key] = m[2]
		}
	}
	c.Categories[src+"/"+dir] = cat
}

// SinceOf возвращает версию появления элемента, если она известна.
func (c *Corpus) SinceOf(src, p string) string { return c.Since[src+"/"+p] }

// Node возвращает узел по метке источника и пути.
func (c *Corpus) Node(src, p string) (*Node, bool) {
	i, ok := c.byKey[src+"/"+p]
	if !ok {
		return nil, false
	}
	return &c.Nodes[i], true
}

// Children возвращает элементы указанного каталога в алфавитном порядке.
// Каталог читается из его файла __categories__, а не из обхода файловой
// системы: так дерево совпадает с тем, что 1С показывает пользователю.
//
// dir задаётся как "метка/каталог", например "shquery" или "shcntx/objects".
func (c *Corpus) Children(dir string) ([]Child, error) {
	if dir == "" || dir == "." {
		return nil, fmt.Errorf("не указан каталог")
	}
	cat, ok := c.Categories[dir]
	if !ok {
		return nil, fmt.Errorf("у «%s» нет файла __categories__", dir)
	}
	prefix := dir + "/"
	out := make([]Child, 0, cat.Count)
	for key, since := range c.Since {
		if strings.HasPrefix(key, prefix) {
			out = append(out, Child{Name: path.Base(key), Since: since})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SourceDocs считает документы по каждому источнику.
func (c *Corpus) SourceDocs() map[string]int {
	m := make(map[string]int)
	for _, n := range c.Nodes {
		m[n.Src]++
	}
	return m
}

// Sections возвращает верхнеуровневые разделы с числом документов.
func (c *Corpus) Sections() map[string]int {
	m := make(map[string]int)
	for _, n := range c.Nodes {
		if n.Section != "" {
			m[n.Section]++
		}
	}
	return m
}

// kindOf определяет тип узла по признакам архива.
func kindOf(e hbk.Entry) string {
	if e.IsTemplate {
		return KindTemplate
	}
	return KindDoc
}

// parentOf возвращает каталог элемента.
func parentOf(p string) string {
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return ""
	}
	return p[:i]
}

// sectionOf возвращает верхний раздел архива.
func sectionOf(p string) string {
	i := strings.Index(p, "/")
	if i < 0 {
		return p
	}
	return p[:i]
}

// Exists сообщает, существует ли файл на диске по обычному пути.
func Exists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

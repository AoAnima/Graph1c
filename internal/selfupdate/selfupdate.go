// Package selfupdate проверяет наличие новых релизов Graph1c на GitHub,
// скачивает и безопасно распаковывает релизный архив, а также готовит план
// обновления для внешнего бинарника graph1c-updater.exe.
//
// Сам runner не заменяет собственный исполняемый файл: на Windows запущенный
// exe заблокирован. Поэтому проверка лишь находит релиз и запускает отдельный
// updater, который останавливает runner, делает резервные копии, заменяет
// файлы, перезапускает сервис и при неудаче откатывается.
package selfupdate

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ОшибкаСети оборачивает временные сетевые сбои при обращении к GitHub;
// фоновая служба по ней делает более раннюю повторную попытку.
var ОшибкаСети = errors.New("сетевая ошибка GitHub")

const (
	// РепозиторийПоУмолчанию — репозиторий, из релизов которого обновляется Graph1c.
	РепозиторийПоУмолчанию = "AoAnima/Graph1c"
	// APIПоУмолчанию — базовый адрес GitHub API.
	APIПоУмолчанию = "https://api.github.com"
	// ИнтервалПоУмолчанию — как часто проверять релизы, если не задано иное.
	ИнтервалПоУмолчанию = 6 * time.Hour

	СтатусВРаботе  = "running"
	СтатусУспех    = "ok"
	СтатусОшибка   = "failed"
	СтатусОткат    = "rolled_back"
	СтатусПрервано = "cancelled"
)

// Настройки — параметры проверки и установки обновлений.
type Настройки struct {
	Репозиторий     string        `json:"repo,omitempty"`
	Токен           string        `json:"-"`
	Авто            bool          `json:"auto"`
	Интервал        time.Duration `json:"-"`
	ИнтервалМинут   int           `json:"intervalMinutes,omitempty"`
	РезервнаяКопия  bool          `json:"backup"`
	ХранитьКопий    int           `json:"backupKeep,omitempty"`
	БазовыйURLAPI   string        `json:"-"`
	UserAgent       string        `json:"-"`
	ЗадержкаПовтора time.Duration `json:"-"`
}

// НормализоватьНастройки подставляет разумные значения по умолчанию.
func НормализоватьНастройки(н Настройки) Настройки {
	н.Репозиторий = НормализоватьРепозиторий(н.Репозиторий)
	if н.Репозиторий == "" {
		н.Репозиторий = РепозиторийПоУмолчанию
	}
	if н.Интервал <= 0 {
		if н.ИнтервалМинут > 0 {
			н.Интервал = time.Duration(н.ИнтервалМинут) * time.Minute
		} else {
			н.Интервал = ИнтервалПоУмолчанию
		}
	}
	if н.ИнтервалМинут <= 0 {
		н.ИнтервалМинут = int(н.Интервал / time.Minute)
		if н.ИнтервалМинут <= 0 {
			н.ИнтервалМинут = int(ИнтервалПоУмолчанию / time.Minute)
		}
	}
	if н.ХранитьКопий <= 0 {
		н.ХранитьКопий = 1
	}
	if н.ХранитьКопий > 20 {
		н.ХранитьКопий = 20
	}
	н.БазовыйURLAPI = strings.TrimRight(strings.TrimSpace(н.БазовыйURLAPI), "/")
	if н.БазовыйURLAPI == "" {
		н.БазовыйURLAPI = APIПоУмолчанию
	}
	if н.ЗадержкаПовтора <= 0 {
		н.ЗадержкаПовтора = 500 * time.Millisecond
	}
	return н
}

// НормализоватьРепозиторий принимает owner/name или URL GitHub и возвращает owner/name.
func НормализоватьРепозиторий(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, ".git")
	s = strings.TrimPrefix(s, "https://github.com/")
	s = strings.TrimPrefix(s, "http://github.com/")
	s = strings.Trim(s, "/")
	return s
}

// Релиз — минимально необходимое описание релиза GitHub.
type Релиз struct {
	Тег         string    `json:"tag_name"`
	Название    string    `json:"name"`
	URL         string    `json:"html_url"`
	Тело        string    `json:"body"`
	Опубликован time.Time `json:"published_at"`
	Черновик    bool      `json:"draft"`
	Пререлиз    bool      `json:"prerelease"`
	Активы      []Актив   `json:"assets"`
}

// Актив — файл релиза GitHub.
type Актив struct {
	ID     int64  `json:"id"`
	Имя    string `json:"name"`
	Размер int64  `json:"size"`
	URL    string `json:"url"`
	Ссылка string `json:"browser_download_url"`
	Digest string `json:"digest"`
}

// Версия возвращает версию релиза без ведущей буквы v.
func (р Релиз) Версия() string {
	return НормализоватьВерсию(р.Тег)
}

// НормализоватьВерсию убирает пробелы и ведущую v/V.
func НормализоватьВерсию(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

// СравнитьВерсии сравнивает версии по числовым и буквенным частям.
// Возвращает -1, если a < b; 0, если равны; 1, если a > b.
func СравнитьВерсии(a, b string) int {
	частиA := частиВерсии(a)
	частиB := частиВерсии(b)
	макс := len(частиA)
	if len(частиB) > макс {
		макс = len(частиB)
	}
	for i := 0; i < макс; i++ {
		if i >= len(частиA) {
			хвост := частиB[i:]
			if первыйЧисловойНенулевой(хвост) {
				return -1
			}
			return 1
		}
		if i >= len(частиB) {
			хвост := частиA[i:]
			if первыйЧисловойНенулевой(хвост) {
				return 1
			}
			return -1
		}
		if cmp := сравнитьЧастьВерсии(частиA[i], частиB[i]); cmp != 0 {
			return cmp
		}
	}
	return 0
}

// Новее сообщает, является ли доступная версия новее текущей.
// Сборка dev намеренно не обновляется автоматически.
func Новее(доступная, текущая string) bool {
	д := НормализоватьВерсию(доступная)
	т := НормализоватьВерсию(текущая)
	if д == "" || т == "" || т == "dev" {
		return false
	}
	return СравнитьВерсии(д, т) > 0
}

func частиВерсии(v string) []string {
	v = НормализоватьВерсию(v)
	части := make([]string, 0, 4)
	var токен strings.Builder
	сбросить := func() {
		if токен.Len() > 0 {
			части = append(части, токен.String())
			токен.Reset()
		}
	}
	for _, r := range v {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			токен.WriteRune(r)
		} else {
			сбросить()
		}
	}
	сбросить()
	return части
}

func первыйЧисловойНенулевой(части []string) bool {
	if len(части) == 0 {
		return false
	}
	if !этоЦифры(части[0]) {
		return false
	}
	норм := strings.TrimLeft(части[0], "0")
	return норм != ""
}

func этоЦифры(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func сравнитьЧастьВерсии(a, b string) int {
	цA, цB := этоЦифры(a), этоЦифры(b)
	if цA && цB {
		aa := strings.TrimLeft(a, "0")
		bb := strings.TrimLeft(b, "0")
		if aa == "" {
			aa = "0"
		}
		if bb == "" {
			bb = "0"
		}
		if len(aa) != len(bb) {
			if len(aa) < len(bb) {
				return -1
			}
			return 1
		}
		return strings.Compare(aa, bb)
	}
	if цA != цB {
		if цA {
			return 1
		}
		return -1
	}
	return strings.Compare(strings.ToLower(a), strings.ToLower(b))
}

// Клиент — минимальный клиент GitHub Releases API.
type Клиент struct {
	Репозиторий     string
	Токен           string
	БазовыйURL      string
	HTTP            *http.Client
	UserAgent       string
	ЗадержкаПовтора time.Duration
}

func (к *Клиент) базовыйURL() string {
	б := strings.TrimRight(strings.TrimSpace(к.БазовыйURL), "/")
	if б == "" {
		б = APIПоУмолчанию
	}
	return б
}

func (к *Клиент) httpКлиент() *http.Client {
	if к.HTTP != nil {
		return к.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

const попытокЗапроса = 3

func (к *Клиент) задержкаПовтора() time.Duration {
	if к.ЗадержкаПовтора > 0 {
		return к.ЗадержкаПовтора
	}
	return 500 * time.Millisecond
}

func подождатьПередПовтором(ctx context.Context, задержка time.Duration) bool {
	if задержка <= 0 {
		задержка = 10 * time.Millisecond
	}
	таймер := time.NewTimer(задержка)
	defer таймер.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-таймер.C:
		return true
	}
}

// нужноПовторить возвращает true для обрывов соединения и временных ответов
// GitHub (5xx, 429). Ошибки авторизации и 404 не повторяются.
func нужноПовторить(статус int, ошибка error) bool {
	if ошибка != nil {
		return true
	}
	return статус == http.StatusTooManyRequests || статус >= 500
}

func (к *Клиент) репозиторий() (string, error) {
	р := НормализоватьРепозиторий(к.Репозиторий)
	if р == "" {
		р = РепозиторийПоУмолчанию
	}
	части := strings.Split(р, "/")
	if len(части) != 2 || strings.TrimSpace(части[0]) == "" || strings.TrimSpace(части[1]) == "" ||
		strings.Contains(р, "..") || strings.ContainsAny(р, " \t\r\n?#") {
		return "", fmt.Errorf("неверный репозиторий GitHub %q: нужен формат owner/name", к.Репозиторий)
	}
	return р, nil
}

func (к *Клиент) добавитьЗаголовки(req *http.Request, accept string) {
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	uf := strings.TrimSpace(к.UserAgent)
	if uf == "" {
		uf = "graph1c-runner"
	}
	req.Header.Set("User-Agent", uf)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if т := strings.TrimSpace(к.Токен); т != "" {
		req.Header.Set("Authorization", "Bearer "+т)
	}
}

func ошибкаGitHub(resp *http.Response, тело []byte, токенЗадан bool) error {
	текст := strings.TrimSpace(string(тело))
	if len(текст) > 300 {
		текст = текст[:300] + "…"
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Errorf("GitHub отклонил токен (401): проверьте updateToken/GRAPH1C_UPDATE_TOKEN")
	case http.StatusForbidden:
		if strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0" {
			return fmt.Errorf("исчерпан лимит запросов к GitHub API; повторите позже")
		}
		return fmt.Errorf("GitHub запретил доступ (403): %s", текст)
	case http.StatusNotFound:
		if !токенЗадан {
			return fmt.Errorf("релиз не найден (404). Если репозиторий приватный, укажите токен GitHub в updateToken или GRAPH1C_UPDATE_TOKEN")
		}
		return fmt.Errorf("релиз не найден (404) или у токена нет доступа к репозиторию")
	default:
		return fmt.Errorf("GitHub вернул %d: %s", resp.StatusCode, текст)
	}
}

// ПоследнийРелиз запрашивает последний опубликованный релиз репозитория.
// Временные обрывы соединения и ответы 5xx/429 повторяются несколько раз.
func (к *Клиент) ПоследнийРелиз(ctx context.Context) (Релиз, error) {
	var релиз Релиз
	репо, ошибка := к.репозиторий()
	if ошибка != nil {
		return релиз, ошибка
	}
	адрес := к.базовыйURL() + "/repos/" + репо + "/releases/latest"
	var последняяОшибка error
	for попытка := 1; попытка <= попытокЗапроса; попытка++ {
		req, ошибкаЗапроса := http.NewRequestWithContext(ctx, http.MethodGet, адрес, nil)
		if ошибкаЗапроса != nil {
			return релиз, fmt.Errorf("запрос релиза: %w", ошибкаЗапроса)
		}
		к.добавитьЗаголовки(req, "application/vnd.github+json")
		resp, ошибкаЗапроса := к.httpКлиент().Do(req)
		if ошибкаЗапроса != nil {
			последняяОшибка = ошибкаЗапроса
			if попытка < попытокЗапроса && ctx.Err() == nil &&
				подождатьПередПовтором(ctx, к.задержкаПовтора()*time.Duration(попытка)) {
				continue
			}
			return релиз, fmt.Errorf("%w: запрос релиза GitHub: %w", ОшибкаСети, ошибкаЗапроса)
		}
		тело, ошибкаЧтения := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if ошибкаЧтения != nil {
			последняяОшибка = ошибкаЧтения
			if попытка < попытокЗапроса && ctx.Err() == nil &&
				подождатьПередПовтором(ctx, к.задержкаПовтора()*time.Duration(попытка)) {
				continue
			}
			return релиз, fmt.Errorf("%w: чтение ответа GitHub: %w", ОшибкаСети, ошибкаЧтения)
		}
		if resp.StatusCode != http.StatusOK {
			ошибкаGit := ошибкаGitHub(resp, тело, strings.TrimSpace(к.Токен) != "")
			if нужноПовторить(resp.StatusCode, nil) && попытка < попытокЗапроса && ctx.Err() == nil &&
				подождатьПередПовтором(ctx, к.задержкаПовтора()*time.Duration(попытка)) {
				continue
			}
			return релиз, ошибкаGit
		}
		if ошибка := json.Unmarshal(тело, &релиз); ошибка != nil {
			return релиз, fmt.Errorf("разбор ответа GitHub: %w", ошибка)
		}
		if релиз.Черновик {
			return релиз, fmt.Errorf("последний релиз — черновик, обновляться на него нельзя")
		}
		return релиз, nil
	}
	if последняяОшибка != nil {
		return релиз, fmt.Errorf("%w: %v", ОшибкаСети, последняяОшибка)
	}
	return релиз, fmt.Errorf("не удалось запросить релиз GitHub")
}

// АктивПакета выбирает ZIP-архив релиза. Предпочтение отдаётся имени с graph1c.
func АктивПакета(р Релиз) (Актив, error) {
	кандидаты := make([]Актив, 0, len(р.Активы))
	for _, а := range р.Активы {
		н := strings.ToLower(strings.TrimSpace(а.Имя))
		if !strings.HasSuffix(н, ".zip") {
			continue
		}
		кандидаты = append(кандидаты, а)
	}
	if len(кандидаты) == 0 {
		return Актив{}, fmt.Errorf("в релизе %s нет ZIP-архива для обновления", р.Тег)
	}
	sort.Slice(кандидаты, func(i, j int) bool {
		gi := strings.Contains(strings.ToLower(кандидаты[i].Имя), "graph1c")
		gj := strings.Contains(strings.ToLower(кандидаты[j].Имя), "graph1c")
		if gi != gj {
			return gi
		}
		return кандидаты[i].Имя < кандидаты[j].Имя
	})
	return кандидаты[0], nil
}

var хешSHA256 = regexp.MustCompile(`(?i)\b[0-9a-f]{64}\b`)

// КонтрольнаяСумма ищет SHA256 архива в поле digest или в соседнем .sha256-ассете.
// Пустая строка без ошибки означает, что релиз не опубликовал контрольную сумму.
func КонтрольнаяСумма(ctx context.Context, к *Клиент, р Релиз, архив Актив) (string, error) {
	if d := strings.TrimSpace(архив.Digest); d != "" {
		d = strings.TrimPrefix(strings.ToLower(d), "sha256:")
		if len(d) == 64 && хешSHA256.MatchString(d) {
			return strings.ToLower(d), nil
		}
	}
	база := strings.ToLower(архив.Имя)
	var файлСуммы *Актив
	for i := range р.Активы {
		имя := strings.ToLower(р.Активы[i].Имя)
		if имя == база+".sha256" || (strings.HasSuffix(имя, ".sha256") && strings.Contains(имя, strings.TrimSuffix(база, ".zip"))) {
			файлСуммы = &р.Активы[i]
			break
		}
	}
	if файлСуммы == nil {
		return "", nil
	}
	данные, ошибка := к.скачатьВПамять(ctx, *файлСуммы, 64<<10)
	if ошибка != nil {
		return "", fmt.Errorf("чтение файла контрольной суммы: %w", ошибка)
	}
	найдено := хешSHA256.FindString(string(данные))
	if найдено == "" {
		return "", fmt.Errorf("в файле %s не найден SHA256", файлСуммы.Имя)
	}
	return strings.ToLower(найдено), nil
}

func (к *Клиент) адресАктива(а Актив) string {
	if strings.TrimSpace(а.URL) != "" {
		return strings.TrimSpace(а.URL)
	}
	return strings.TrimSpace(а.Ссылка)
}

func (к *Клиент) скачатьВПамять(ctx context.Context, а Актив, лимит int64) ([]byte, error) {
	адрес := к.адресАктива(а)
	if адрес == "" {
		return nil, fmt.Errorf("у актива %q нет URL", а.Имя)
	}
	for попытка := 1; попытка <= попытокЗапроса; попытка++ {
		req, ошибкаЗапроса := http.NewRequestWithContext(ctx, http.MethodGet, адрес, nil)
		if ошибкаЗапроса != nil {
			return nil, ошибкаЗапроса
		}
		к.добавитьЗаголовки(req, "application/octet-stream")
		resp, ошибкаЗапроса := к.httpКлиент().Do(req)
		if ошибкаЗапроса != nil {
			if попытка < попытокЗапроса && ctx.Err() == nil &&
				подождатьПередПовтором(ctx, к.задержкаПовтора()*time.Duration(попытка)) {
				continue
			}
			return nil, fmt.Errorf("%w: %w", ОшибкаСети, ошибкаЗапроса)
		}
		тело, ошибкаЧтения := io.ReadAll(io.LimitReader(resp.Body, лимит))
		_ = resp.Body.Close()
		if ошибкаЧтения != nil {
			if попытка < попытокЗапроса && ctx.Err() == nil &&
				подождатьПередПовтором(ctx, к.задержкаПовтора()*time.Duration(попытка)) {
				continue
			}
			return nil, fmt.Errorf("%w: чтение ответа GitHub: %w", ОшибкаСети, ошибкаЧтения)
		}
		if resp.StatusCode != http.StatusOK {
			ошибкаGit := ошибкаGitHub(resp, тело, strings.TrimSpace(к.Токен) != "")
			if нужноПовторить(resp.StatusCode, nil) && попытка < попытокЗапроса && ctx.Err() == nil &&
				подождатьПередПовтором(ctx, к.задержкаПовтора()*time.Duration(попытка)) {
				continue
			}
			return nil, ошибкаGit
		}
		return тело, nil
	}
	return nil, fmt.Errorf("не удалось скачать актив %q", а.Имя)
}

// СкачатьАктив скачивает актив в файл и возвращает его SHA256 в hex.
func (к *Клиент) СкачатьАктив(ctx context.Context, а Актив, путь string) (string, error) {
	адрес := к.адресАктива(а)
	if адрес == "" {
		return "", fmt.Errorf("у актива %q нет URL", а.Имя)
	}
	if ошибка := os.MkdirAll(filepath.Dir(путь), 0o755); ошибка != nil {
		return "", fmt.Errorf("каталог загрузки: %w", ошибка)
	}
	for попытка := 1; попытка <= попытокЗапроса; попытка++ {
		req, ошибкаЗапроса := http.NewRequestWithContext(ctx, http.MethodGet, адрес, nil)
		if ошибкаЗапроса != nil {
			return "", ошибкаЗапроса
		}
		к.добавитьЗаголовки(req, "application/octet-stream")
		resp, ошибкаЗапроса := к.httpКлиент().Do(req)
		if ошибкаЗапроса != nil {
			if попытка < попытокЗапроса && ctx.Err() == nil &&
				подождатьПередПовтором(ctx, к.задержкаПовтора()*time.Duration(попытка)) {
				continue
			}
			return "", fmt.Errorf("%w: скачивание %s: %w", ОшибкаСети, а.Имя, ошибкаЗапроса)
		}
		if resp.StatusCode != http.StatusOK {
			тело, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			ошибкаGit := ошибкаGitHub(resp, тело, strings.TrimSpace(к.Токен) != "")
			if нужноПовторить(resp.StatusCode, nil) && попытка < попытокЗапроса && ctx.Err() == nil &&
				подождатьПередПовтором(ctx, к.задержкаПовтора()*time.Duration(попытка)) {
				continue
			}
			return "", ошибкаGit
		}
		файл, ошибкаФайла := os.Create(путь)
		if ошибкаФайла != nil {
			_ = resp.Body.Close()
			return "", fmt.Errorf("создание файла загрузки: %w", ошибкаФайла)
		}
		хеш := sha256.New()
		_, ошибкаКопии := io.Copy(io.MultiWriter(файл, хеш), resp.Body)
		ошибкаЗакрытия := файл.Close()
		_ = resp.Body.Close()
		if ошибкаКопии != nil {
			_ = os.Remove(путь)
			if попытка < попытокЗапроса && ctx.Err() == nil &&
				подождатьПередПовтором(ctx, к.задержкаПовтора()*time.Duration(попытка)) {
				continue
			}
			return "", fmt.Errorf("%w: скачивание %s: %w", ОшибкаСети, а.Имя, ошибкаКопии)
		}
		if ошибкаЗакрытия != nil {
			_ = os.Remove(путь)
			return "", fmt.Errorf("запись %s: %w", а.Имя, ошибкаЗакрытия)
		}
		return hex.EncodeToString(хеш.Sum(nil)), nil
	}
	return "", fmt.Errorf("не удалось скачать %s", а.Имя)
}

// РаспаковатьZipБезопасно распаковывает архив, отвергая абсолютные пути,
// переходы .., символические ссылки и слишком большие архивы.
func РаспаковатьZipБезопасно(путьZip, каталогНазначения string) error {
	читатель, ошибка := zip.OpenReader(путьZip)
	if ошибка != nil {
		return fmt.Errorf("открытие ZIP-архива: %w", ошибка)
	}
	defer читатель.Close()
	корень, ошибка := filepath.Abs(каталогНазначения)
	if ошибка != nil {
		return ошибка
	}
	if ошибка := os.MkdirAll(корень, 0o755); ошибка != nil {
		return fmt.Errorf("каталог распаковки: %w", ошибка)
	}
	const максимальныйРазмер = int64(2 << 30) // 2 ГБ распакованных данных
	var всего int64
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
		n, ошибкаКопии := io.Copy(приёмник, io.LimitReader(источник, максимальныйРазмер-всего+1))
		всего += n
		_ = приёмник.Close()
		_ = источник.Close()
		if ошибкаКопии != nil {
			return fmt.Errorf("распаковка ZIP: %w", ошибкаКопии)
		}
		if всего > максимальныйРазмер {
			return fmt.Errorf("ZIP-архив слишком большой после распаковки (больше 2 ГБ)")
		}
	}
	return nil
}

// НайтиКореньПакета находит каталог релизного пакета (с bin/graph1c-runner.exe,
// web и migrations) внутри распакованного архива.
func НайтиКореньПакета(каталог string) (string, error) {
	корни := map[string]bool{}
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
		if !strings.EqualFold(запись.Name(), "graph1c-runner.exe") {
			return nil
		}
		папка := filepath.Dir(путь)
		if !strings.EqualFold(filepath.Base(папка), "bin") {
			return nil
		}
		корень := filepath.Dir(папка)
		if проверитьКореньПакета(корень) == nil {
			корни[корень] = true
		}
		return nil
	})
	if ошибка != nil {
		return "", fmt.Errorf("поиск корня пакета в архиве: %w", ошибка)
	}
	if len(корни) == 0 {
		return "", fmt.Errorf("в архиве не найден релизный пакет Graph1c (bin\\graph1c-runner.exe, web, migrations)")
	}
	список := make([]string, 0, len(корни))
	for к := range корни {
		список = append(список, к)
	}
	sort.Slice(список, func(i, j int) bool {
		if len(список[i]) != len(список[j]) {
			return len(список[i]) < len(список[j])
		}
		return список[i] < список[j]
	})
	return список[0], nil
}

func проверитьКореньПакета(корень string) error {
	обязательные := []string{
		filepath.Join("bin", "graph1c-runner.exe"),
		"web",
		filepath.Join("migrations", "service"),
		filepath.Join("migrations", "graph"),
	}
	for _, отн := range обязательные {
		сведения, ошибка := os.Stat(filepath.Join(корень, отн))
		if ошибка != nil {
			return fmt.Errorf("в пакете нет %s", отн)
		}
		if отн == filepath.Join("bin", "graph1c-runner.exe") {
			if сведения.IsDir() {
				return fmt.Errorf("%s — каталог, а не файл", отн)
			}
		} else if !сведения.IsDir() {
			return fmt.Errorf("%s — не каталог", отн)
		}
	}
	return nil
}

// План — данные, которые runner передаёт внешнему graph1c-updater.exe.
// Токен в план не записывается: он передаётся через переменную окружения.
type План struct {
	ВерсияТекущая         string   `json:"current_version"`
	ВерсияНовая           string   `json:"new_version"`
	Тег                   string   `json:"tag"`
	Репозиторий           string   `json:"repo"`
	Токен                 string   `json:"-"`
	AssetID               int64    `json:"asset_id"`
	AssetName             string   `json:"asset_name"`
	AssetURL              string   `json:"asset_url"`
	SHA256                string   `json:"sha256,omitempty"`
	КаталогУстановки      string   `json:"install_dir"`
	ИсполняемыйФайл       string   `json:"runner_exe"`
	РабочийКаталог        string   `json:"work_dir"`
	Аргументы             []string `json:"runner_args"`
	PID                   int      `json:"runner_pid"`
	КаталогДанных         string   `json:"data_dir"`
	АдресБД               string   `json:"db_addr,omitempty"`
	КаталогРезервныхКопий string   `json:"backup_dir"`
	ДелатьРезервнуюКопию  bool     `json:"backup"`
	ХранитьКопий          int      `json:"backup_keep"`
	Журнал                string   `json:"log_path"`
	ПутьСтатуса           string   `json:"status_path"`
	URLПроверки           string   `json:"health_url"`
	ОжидатьСек            int      `json:"wait_timeout_seconds"`
	ТаймаутЗапускаСек     int      `json:"start_timeout_seconds"`
	БазовыйURLAPI         string   `json:"api_base,omitempty"`
}

// ЗаписатьПлан атомарно сохраняет план в JSON.
func ЗаписатьПлан(путь string, п План) error {
	данные, ошибка := json.MarshalIndent(п, "", "  ")
	if ошибка != nil {
		return ошибка
	}
	данные = append(данные, '\n')
	return атомарноЗаписать(путь, данные)
}

// ПрочитатьПлан читает план обновления.
func ПрочитатьПлан(путь string) (План, error) {
	var п План
	данные, ошибка := os.ReadFile(путь)
	if ошибка != nil {
		return п, fmt.Errorf("чтение плана обновления: %w", ошибка)
	}
	if ошибка := json.Unmarshal(данные, &п); ошибка != nil {
		return п, fmt.Errorf("разбор плана обновления: %w", ошибка)
	}
	if strings.TrimSpace(п.ВерсияНовая) == "" || strings.TrimSpace(п.КаталогУстановки) == "" ||
		strings.TrimSpace(п.ИсполняемыйФайл) == "" {
		return п, errors.New("план обновления неполный: нет новой версии, каталога установки или runner.exe")
	}
	return п, nil
}

// РезультатОбновления — состояние последней попытки установки обновления.
// Хранится рядом с данными runner, чтобы пережить перезапуск и откат.
type РезультатОбновления struct {
	Статус    string `json:"status"`
	Откуда    string `json:"from,omitempty"`
	Куда      string `json:"to,omitempty"`
	Тег       string `json:"tag,omitempty"`
	Время     string `json:"time,omitempty"`
	КогдаUnix int64  `json:"when_unix,omitempty"`
	Сообщение string `json:"message,omitempty"`
	Журнал    string `json:"log,omitempty"`
}

// ПрочитатьРезультат читает файл статуса обновления. Отсутствие файла — не ошибка.
func ПрочитатьРезультат(путь string) (РезультатОбновления, bool) {
	var р РезультатОбновления
	if strings.TrimSpace(путь) == "" {
		return р, false
	}
	данные, ошибка := os.ReadFile(путь)
	if ошибка != nil {
		return р, false
	}
	if ошибка := json.Unmarshal(данные, &р); ошибка != nil {
		return р, false
	}
	if р.Статус == "" {
		return р, false
	}
	return р, true
}

// ЗаписатьРезультат атомарно сохраняет статус обновления.
func ЗаписатьРезультат(путь string, р РезультатОбновления) error {
	if р.Время == "" {
		р.Время = time.Now().Format(time.RFC3339)
	}
	if р.КогдаUnix == 0 {
		р.КогдаUnix = time.Now().Unix()
	}
	данные, ошибка := json.MarshalIndent(р, "", "  ")
	if ошибка != nil {
		return ошибка
	}
	данные = append(данные, '\n')
	return атомарноЗаписать(путь, данные)
}

func атомарноЗаписать(путь string, данные []byte) error {
	if ошибка := os.MkdirAll(filepath.Dir(путь), 0o755); ошибка != nil {
		return ошибка
	}
	временный := путь + ".tmp-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if ошибка := os.WriteFile(временный, данные, 0o644); ошибка != nil {
		return ошибка
	}
	if ошибка := os.Rename(временный, путь); ошибка != nil {
		_ = os.Remove(временный)
		return ошибка
	}
	return nil
}

// КореньУстановки определяет корень распакованного пакета Graph1c по пути к exe.
// Для <корень>\bin\graph1c-runner.exe это <корень>; иначе каталог exe.
func КореньУстановки(путьКИсполняемому string) string {
	абс, ошибка := filepath.Abs(путьКИсполняемому)
	if ошибка == nil {
		путьКИсполняемому = абс
	}
	каталог := filepath.Dir(путьКИсполняемому)
	if strings.EqualFold(filepath.Base(каталог), "bin") {
		return filepath.Dir(каталог)
	}
	return каталог
}

// ПутьОбновлятора возвращает ожидаемый путь к graph1c-updater.exe рядом с runner.
func ПутьОбновлятора(путьКИсполняемому string) string {
	каталог := filepath.Dir(путьКИсполняемому)
	рядом := filepath.Join(каталог, "graph1c-updater.exe")
	if _, ошибка := os.Stat(рядом); ошибка == nil {
		return рядом
	}
	корень := КореньУстановки(путьКИсполняемому)
	вКорне := filepath.Join(корень, "graph1c-updater.exe")
	if _, ошибка := os.Stat(вКорне); ошибка == nil {
		return вКорне
	}
	return рядом
}

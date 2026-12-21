package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"graph1c/internal/reference"
	"graph1c/internal/store"
)

const (
	таблицаАдмина = "cfg_admin"
	cookieСессии  = "g1c_session"
	срокСессии    = 30 * 24 * time.Hour
	итерацийPBKDF = 120000
	логинПоУмолч  = "admin"
	парольПоУмолч = "P@sS"
)

// Администратор — единственная учётная запись панели (логин + пароль).
type Администратор struct {
	клиент  *store.Клиент
	мьютекс sync.Mutex

	// ограничение попыток входа: ip -> число неудач и окно.
	попытки map[string]попыткаВхода
}

type попыткаВхода struct {
	число int
	с     time.Time
}

type записьАдмина struct {
	Логин     string `json:"admin_login"`
	Хеш       string `json:"pass_hash"`
	Соль      string `json:"salt"`
	Итерации  int    `json:"iterations"`
	Обновлено string `json:"updated_at"`
}

// НовыйАдминистратор создаёт учётную запись admin/P@sS, если её ещё нет.
func НовыйАдминистратор(клиент *store.Клиент) (*Администратор, error) {
	а := &Администратор{клиент: клиент, попытки: map[string]попыткаВхода{}}
	if _, ошибка := клиент.Выполнить("DEFINE TABLE IF NOT EXISTS " + таблицаАдмина + ";"); ошибка != nil {
		return nil, fmt.Errorf("администратор: инициализация: %w", ошибка)
	}
	запись, есть, ошибка := а.прочитать()
	if ошибка != nil {
		return nil, ошибка
	}
	if !есть {
		if ошибка := а.записать(логинПоУмолч, парольПоУмолч); ошибка != nil {
			return nil, ошибка
		}
	} else {
		_ = запись
	}
	return а, nil
}

func (а *Администратор) прочитать() (записьАдмина, bool, error) {
	var записи []записьАдмина
	if ошибка := а.клиент.Значение("SELECT admin_login, pass_hash, salt, iterations, updated_at FROM "+таблицаАдмина+" LIMIT 1;", &записи); ошибка != nil {
		if strings.Contains(strings.ToLower(ошибка.Error()), "does not exist") {
			return записьАдмина{}, false, nil
		}
		return записьАдмина{}, false, fmt.Errorf("чтение администратора: %w", ошибка)
	}
	if len(записи) == 0 || записи[0].Логин == "" {
		return записьАдмина{}, false, nil
	}
	return записи[0], true, nil
}

func (а *Администратор) записать(логин, пароль string) error {
	соль := make([]byte, 16)
	if _, ошибка := rand.Read(соль); ошибка != nil {
		return fmt.Errorf("соль пароля: %w", ошибка)
	}
	хеш := pbkdf2SHA256([]byte(пароль), соль, итерацийPBKDF, 32)
	запрос := "DEFINE TABLE IF NOT EXISTS " + таблицаАдмина + "; DELETE " + таблицаАдмина +
		"; INSERT INTO " + таблицаАдмина +
		" (admin_login, pass_hash, salt, iterations, updated_at) VALUES (" +
		store.Кавычка(логин) + ", " + store.Кавычка(hex.EncodeToString(хеш)) + ", " +
		store.Кавычка(hex.EncodeToString(соль)) + ", " + fmt.Sprintf("%d", итерацийPBKDF) + ", " +
		store.Кавычка(time.Now().UTC().Format(time.RFC3339)) + ");"
	if _, ошибка := а.клиент.Выполнить(запрос); ошибка != nil {
		return fmt.Errorf("запись администратора: %w", ошибка)
	}
	return nil
}

// pbkdf2SHA256 — PBKDF2-HMAC-SHA256 на stdlib (без внешних зависимостей).
func pbkdf2SHA256(пароль, соль []byte, итераций, длина int) []byte {
	блоков := (длина + sha256.Size - 1) / sha256.Size
	итог := make([]byte, 0, блоков*sha256.Size)
	for б := 1; б <= блоков; б++ {
		mac := hmac.New(sha256.New, пароль)
		mac.Write(соль)
		mac.Write([]byte{byte(б >> 24), byte(б >> 16), byte(б >> 8), byte(б)})
		u := mac.Sum(nil)
		t := append([]byte(nil), u...)
		for i := 1; i < итераций; i++ {
			mac.Reset()
			mac.Write(u)
			u = mac.Sum(nil)
			for j := range t {
				t[j] ^= u[j]
			}
		}
		итог = append(итог, t...)
	}
	return итог[:длина]
}

func проверитьПароль(запись записьАдмина, пароль string) bool {
	соль, ошибка := hex.DecodeString(запись.Соль)
	if ошибка != nil {
		return false
	}
	итерации := запись.Итерации
	if итерации <= 0 {
		итерации = итерацийPBKDF
	}
	хеш := pbkdf2SHA256([]byte(пароль), соль, итерации, 32)
	ожидаемый, ошибка := hex.DecodeString(запись.Хеш)
	if ошибка != nil {
		return false
	}
	return subtle.ConstantTimeCompare(хеш, ожидаемый) == 1
}

// Войти проверяет логин и пароль с ограничением попыток по IP.
func (а *Администратор) Войти(логин, пароль, ip string) error {
	а.мьютекс.Lock()
	сейчас := time.Now()
	п := а.попытки[ip]
	if п.число > 0 && сейчас.Sub(п.с) > 5*time.Minute {
		delete(а.попытки, ip)
		п = попыткаВхода{}
	}
	if п.число >= 5 {
		а.мьютекс.Unlock()
		return fmt.Errorf("слишком много попыток входа, повторите через 5 минут")
	}
	а.мьютекс.Unlock()

	запись, есть, ошибка := а.прочитать()
	if ошибка != nil {
		return ошибка
	}
	if !есть || запись.Логин != strings.TrimSpace(логин) || !проверитьПароль(запись, пароль) {
		а.мьютекс.Lock()
		п = а.попытки[ip]
		п.число++
		п.с = сейчас
		а.попытки[ip] = п
		а.мьютекс.Unlock()
		return fmt.Errorf("неверный логин или пароль")
	}
	а.мьютекс.Lock()
	delete(а.попытки, ip)
	а.мьютекс.Unlock()
	return nil
}

// СменитьПароль меняет пароль после проверки текущего.
func (а *Администратор) СменитьПароль(логин, текущий, новый string) error {
	if len(новый) < 4 {
		return fmt.Errorf("пароль должен быть не короче 4 символов")
	}
	запись, есть, ошибка := а.прочитать()
	if ошибка != nil {
		return ошибка
	}
	if !есть || запись.Логин != логин || !проверитьПароль(запись, текущий) {
		return fmt.Errorf("неверный текущий пароль")
	}
	return а.записать(логин, новый)
}

type данныеСессии struct {
	Логин    string `json:"sub"`
	Истекает int64  `json:"exp"`
}

func ключСессии(запись записьАдмина) []byte {
	return []byte(запись.Хеш + ":" + запись.Соль)
}

// СоздатьСессию подписывает cookie значением на 30 дней.
func (а *Администратор) СоздатьСессию(логин string) (string, error) {
	запись, есть, ошибка := а.прочитать()
	if ошибка != nil {
		return "", ошибка
	}
	if !есть || запись.Логин != логин {
		return "", fmt.Errorf("администратор не найден")
	}
	payload, _ := json.Marshal(данныеСессии{Логин: логин, Истекает: time.Now().Add(срокСессии).Unix()})
	кодированный := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, ключСессии(запись))
	mac.Write([]byte(кодированный))
	подпись := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return кодированный + "." + подпись, nil
}

// ПроверитьСессию проверяет подпись, срок и что пароль не менялся.
func (а *Администратор) ПроверитьСессию(значение string) (string, bool) {
	части := strings.Split(значение, ".")
	if len(части) != 2 {
		return "", false
	}
	запись, есть, ошибка := а.прочитать()
	if ошибка != nil || !есть {
		return "", false
	}
	mac := hmac.New(sha256.New, ключСессии(запись))
	mac.Write([]byte(части[0]))
	ожидаемая := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(части[1]), []byte(ожидаемая)) != 1 {
		return "", false
	}
	payload, ошибка := base64.RawURLEncoding.DecodeString(части[0])
	if ошибка != nil {
		return "", false
	}
	var д данныеСессии
	if ошибка := json.Unmarshal(payload, &д); ошибка != nil {
		return "", false
	}
	if д.Логин != запись.Логин || time.Now().Unix() > д.Истекает {
		return "", false
	}
	return д.Логин, true
}

// УстановитьАдминистратора подключает проверку входа к панели.
func (п *Панель) УстановитьАдминистратора(а *Администратор) {
	п.администратор = а
}

// УстановитьМенеджерТокенов подключает управление токенами MCP.
func (п *Панель) УстановитьМенеджерТокенов(м *МенеджерТокенов) {
	п.токены = м
}

// УстановитьСправку подключает сервис автозагрузки справочников.
func (п *Панель) УстановитьСправку(с *reference.Служба) {
	п.справка = с
}

// обновитьПутиСправки передаёт сервису автозагрузки актуальные пути к .hbk
// и файлу главы из настроек панели.
func (п *Панель) обновитьПутиСправки(архивы string, обеЛокали bool, глава string) {
	if п.справка != nil {
		п.справка.УстановитьПути(архивы, обеЛокали, глава)
	}
}

func (п *Панель) ручкиАвторизации(м *http.ServeMux) {
	м.HandleFunc("/login", п.отдатьФайл("login.html"))
	м.HandleFunc("/login.html", п.отдатьФайл("login.html"))
	м.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "нужен POST", http.StatusMethodNotAllowed)
			return
		}
		if п.администратор == nil {
			http.Error(w, "вход не настроен", http.StatusServiceUnavailable)
			return
		}
		var тело struct {
			Логин  string `json:"login"`
			Пароль string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&тело); err != nil {
			ошибка(w, fmt.Errorf("плохой запрос: %w", err))
			return
		}
		ip := ipЗапроса(r)
		if err := п.администратор.Войти(тело.Логин, тело.Пароль, ip); err != nil {
			отдать(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		значение, err := п.администратор.СоздатьСессию(strings.TrimSpace(тело.Логин))
		if err != nil {
			ошибка(w, err)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: cookieСессии, Value: значение, Path: "/",
			MaxAge: int(срокСессии.Seconds()), Expires: time.Now().Add(срокСессии),
			HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil,
		})
		отдать(w, map[string]any{"ok": true, "login": strings.TrimSpace(тело.Логин)})
	})
	м.HandleFunc("/api/logout", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "нужен POST", http.StatusMethodNotAllowed)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: cookieСессии, Value: "", Path: "/", MaxAge: -1,
			Expires: time.Unix(0, 0), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil,
		})
		отдать(w, map[string]any{"ok": true})
	})
	м.HandleFunc("/api/session", func(w http.ResponseWriter, r *http.Request) {
		if п.администратор == nil {
			отдать(w, map[string]any{"authenticated": true, "login": ""})
			return
		}
		if c, err := r.Cookie(cookieСессии); err == nil {
			if логин, ok := п.администратор.ПроверитьСессию(c.Value); ok {
				отдать(w, map[string]any{"authenticated": true, "login": логин})
				return
			}
		}
		отдать(w, map[string]any{"authenticated": false})
	})
	м.HandleFunc("/api/admin/password", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "нужен POST", http.StatusMethodNotAllowed)
			return
		}
		if п.администратор == nil {
			http.Error(w, "вход не настроен", http.StatusServiceUnavailable)
			return
		}
		var тело struct {
			Текущий string `json:"current"`
			Новый   string `json:"new"`
		}
		if err := json.NewDecoder(r.Body).Decode(&тело); err != nil {
			ошибка(w, fmt.Errorf("плохой запрос: %w", err))
			return
		}
		логин := ""
		if c, err := r.Cookie(cookieСессии); err == nil {
			логин, _ = п.администратор.ПроверитьСессию(c.Value)
		}
		if логин == "" {
			http.Error(w, "нужен вход", http.StatusUnauthorized)
			return
		}
		if err := п.администратор.СменитьПароль(логин, тело.Текущий, тело.Новый); err != nil {
			ошибка(w, err)
			return
		}
		// Пароль сменился — старые сессии недействительны, выдаём новую.
		if значение, err := п.администратор.СоздатьСессию(логин); err == nil {
			http.SetCookie(w, &http.Cookie{
				Name: cookieСессии, Value: значение, Path: "/",
				MaxAge: int(срокСессии.Seconds()), Expires: time.Now().Add(срокСессии),
				HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil,
			})
		}
		отдать(w, map[string]any{"ok": true})
	})
}

func ipЗапроса(r *http.Request) string {
	хост, _, ошибка := net.SplitHostPort(r.RemoteAddr)
	if ошибка != nil {
		return r.RemoteAddr
	}
	return хост
}

// защитаПанели закрывает всё, кроме /mcp (у него своя проверка токена),
// страницы входа и ручек входа/выхода/сессии.
func (п *Панель) защитаПанели(следующий http.Handler) http.Handler {
	if п.администратор == nil {
		return следующий
	}
	открытые := map[string]bool{
		"/login": true, "/login.html": true,
		"/api/login": true, "/api/logout": true, "/api/session": true,
		"/api/health": true,
		"/mcp":        true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		путь := r.URL.Path
		if открытые[путь] {
			следующий.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !проверитьOrigin(r) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"запрос с чужого источника отклонён"}`))
				return
			}
		}
		логин := ""
		if c, err := r.Cookie(cookieСессии); err == nil {
			логин, _ = п.администратор.ПроверитьСессию(c.Value)
		}
		if логин == "" {
			if strings.HasPrefix(путь, "/api/") {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"нужен вход в панель"}`))
				return
			}
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		следующий.ServeHTTP(w, r)
	})
}

func проверитьOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

package selfupdate

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ПроверитьЗдоровье опрашивает /api/health перезапущенного runner и ждёт
// ожидаемую версию. Сертификат локального HTTPS самоподписанный, поэтому
// проверка TLS здесь намеренно отключена: запрос идёт на loopback.
func ПроверитьЗдоровье(адрес, ожидаемаяВерсия string, таймаут time.Duration) error {
	адрес = strings.TrimSpace(адрес)
	if адрес == "" {
		return fmt.Errorf("не задан адрес проверки /api/health")
	}
	if таймаут <= 0 {
		таймаут = 180 * time.Second
	}
	транспорт := http.DefaultTransport.(*http.Transport).Clone()
	транспорт.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // loopback-проверка собственного сервиса
	клиент := &http.Client{Transport: транспорт, Timeout: 5 * time.Second}
	дедлайн := time.Now().Add(таймаут)
	последняяОшибка := ""
	for {
		resp, ошибка := клиент.Get(адрес)
		if ошибка == nil {
			тело, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var ответ struct {
					OK      bool   `json:"ok"`
					Version string `json:"version"`
				}
				if json.Unmarshal(тело, &ответ) == nil && ответ.OK {
					if ожидаемаяВерсия == "" || ответ.Version == ожидаемаяВерсия {
						return nil
					}
					последняяОшибка = fmt.Sprintf("runner ответил версией %q, ожидалась %q", ответ.Version, ожидаемаяВерсия)
				} else {
					последняяОшибка = "неожиданный ответ /api/health: " + strings.TrimSpace(string(тело))
				}
			} else {
				последняяОшибка = fmt.Sprintf("/api/health вернул %d", resp.StatusCode)
			}
		} else {
			последняяОшибка = ошибка.Error()
		}
		if time.Now().After(дедлайн) {
			return fmt.Errorf("runner не поднялся за %v: %s", таймаут, последняяОшибка)
		}
		time.Sleep(time.Second)
	}
}

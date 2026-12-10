package ops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ПрогрессОперации описывает структурированный прогресс выполняемой операции.
type ПрогрессОперации struct {
	Фаза            string            `json:"phase"`
	ФазаНазвание    string            `json:"phaseLabel"`
	Текущее         int               `json:"current"`
	Всего           int               `json:"total"`
	ПроцентФазы     float64           `json:"percent"`
	ОбщийПроцент    float64           `json:"overallPercent"`
	Сообщение       string            `json:"message,omitempty"`
	Начало          string            `json:"startedAt,omitempty"`
	Обновлено       string            `json:"updatedAt,omitempty"`
	ПрошлоСекунд    int64             `json:"elapsedSeconds"`
	ЭТАСекунд       *int64            `json:"etaSeconds"`
	Счётчики        map[string]int    `json:"counters,omitempty"`
	Фазы            []СостояниеФазы   `json:"phases,omitempty"`
	Неопределённый  bool              `json:"indeterminate"`
}

// СостояниеФазы описывает состояние одной фазы.
type СостояниеФазы struct {
	Код       string `json:"code"`
	Название  string `json:"label"`
	Статус    string `json:"status"` // pending|running|done|error|skipped
	Текущее   int    `json:"current,omitempty"`
	Всего     int    `json:"total,omitempty"`
	Процент   float64 `json:"percent,omitempty"`
	Сообщение string `json:"message,omitempty"`
}

// ЗаписьИсторииОперации хранит итог завершённой операции.
type ЗаписьИсторииОперации struct {
	ID             string            `json:"id"`
	Операция       string            `json:"op"`
	Код            int               `json:"code"`
	Ошибка         string            `json:"error,omitempty"`
	Начало         string            `json:"started"`
	Конец          string            `json:"finished"`
	ДлительностьС  int64             `json:"durationSeconds"`
	Счётчики       map[string]int    `json:"counters,omitempty"`
	ОбщийПроцент   float64           `json:"overallPercent"`
	Фаза           string            `json:"phase,omitempty"`
}

// ХранилищеИсторииОпераций хранит историю прогонов в JSON-файле.
type ХранилищеИсторииОпераций struct {
	путь string
	mu   sync.Mutex
}

func НовоеХранилищеИсторииОпераций(путь string) *ХранилищеИсторииОпераций {
	return &ХранилищеИсторииОпераций{путь: путь}
}

func (х *ХранилищеИсторииОпераций) Добавить(запись ЗаписьИсторииОперации) {
	if х == nil || stringsTrim(х.путь) == "" {
		return
	}
	х.mu.Lock()
	defer х.mu.Unlock()
	список := х.прочитатьБезБлокировки()
	список = append([]ЗаписьИсторииОперации{запись}, список...)
	if len(список) > 100 {
		список = список[:100]
	}
	_ = os.MkdirAll(filepath.Dir(х.путь), 0o755)
	данные, ошибка := json.MarshalIndent(список, "", "  ")
	if ошибка != nil {
		return
	}
	_ = os.WriteFile(х.путь, данные, 0o644)
}

func (х *ХранилищеИсторииОпераций) Список(лимит int) []ЗаписьИсторииОперации {
	if х == nil || stringsTrim(х.путь) == "" {
		return nil
	}
	х.mu.Lock()
	defer х.mu.Unlock()
	список := х.прочитатьБезБлокировки()
	if лимит > 0 && len(список) > лимит {
		список = список[:лимит]
	}
	return список
}

func (х *ХранилищеИсторииОпераций) прочитатьБезБлокировки() []ЗаписьИсторииОперации {
	данные, ошибка := os.ReadFile(х.путь)
	if ошибка != nil || len(данные) == 0 {
		return nil
	}
	var список []ЗаписьИсторииОперации
	if json.Unmarshal(данные, &список) != nil {
		return nil
	}
	return список
}

func stringsTrim(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\n' || s[0] == '\r' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 {
		c := s[len(s)-1]
		if c == ' ' || c == '\n' || c == '\r' || c == '\t' {
			s = s[:len(s)-1]
			continue
		}
		break
	}
	return s
}

// НовыйПрогрессОперации создаёт прогресс с набором фаз.
func НовыйПрогрессОперации(фазы []СостояниеФазы) *ПрогрессОперации {
	теперь := time.Now()
	копия := make([]СостояниеФазы, len(фазы))
	copy(копия, фазы)
	return &ПрогрессОперации{
		Начало:       теперь.Format(time.RFC3339),
		Обновлено:    теперь.Format(time.RFC3339),
		Счётчики:     map[string]int{},
		Фазы:         копия,
		ОбщийПроцент: 0,
	}
}

func (п *ПрогрессОперации) отметитьОбновление() {
	if п == nil {
		return
	}
	теперь := time.Now()
	п.Обновлено = теперь.Format(time.RFC3339)
	if начало, err := time.Parse(time.RFC3339, п.Начало); err == nil {
		п.ПрошлоСекунд = int64(теперь.Sub(начало).Seconds())
		if п.ОбщийПроцент > 0.5 && п.ОбщийПроцент < 99.5 {
			осталось := float64(п.ПрошлоСекунд) * (100 - п.ОбщийПроцент) / п.ОбщийПроцент
			сек := int64(осталось)
			п.ЭТАСекунд = &сек
		} else {
			п.ЭТАСекунд = nil
		}
	}
}

func (п *ПрогрессОперации) УстановитьФазу(код string, текущие int, всего int, сообщение string) {
	if п == nil {
		return
	}
	п.Фаза = код
	п.Текущее = текущие
	п.Всего = всего
	п.Сообщение = сообщение
	п.Неопределённый = всего <= 0
	еслиВсего := 0.0
	if всего > 0 {
		еслиВсего = float64(текущие) * 100 / float64(всего)
		if еслиВсего > 100 {
			еслиВсего = 100
		}
	}
	п.ПроцентФазы = еслиВсего
	for i := range п.Фазы {
		фаза := &п.Фазы[i]
		if фаза.Код == код {
			фаза.Статус = "running"
			фаза.Текущее = текущие
			фаза.Всего = всего
			фаза.Процент = еслиВсего
			фаза.Сообщение = сообщение
			п.ФазаНазвание = фаза.Название
		} else if фаза.Статус == "running" {
			фаза.Статус = "done"
			if фаза.Всего > 0 {
				фаза.Текущее = фаза.Всего
				фаза.Процент = 100
			}
		}
	}
	п.пересчитатьОбщий()
	п.отметитьОбновление()
}

func (п *ПрогрессОперации) ЗавершитьФазу(код string, сообщение string) {
	if п == nil {
		return
	}
	for i := range п.Фазы {
		фаза := &п.Фазы[i]
		if фаза.Код == код {
			фаза.Статус = "done"
			if фаза.Всего > 0 {
				фаза.Текущее = фаза.Всего
			}
			фаза.Процент = 100
			if сообщение != "" {
				фаза.Сообщение = сообщение
			}
		}
	}
	п.пересчитатьОбщий()
	п.отметитьОбновление()
}

func (п *ПрогрессОперации) ОшибкаФазы(код string, сообщение string) {
	if п == nil {
		return
	}
	for i := range п.Фазы {
		фаза := &п.Фазы[i]
		if фаза.Код == код {
			фаза.Статус = "error"
			фаза.Сообщение = сообщение
		}
	}
	п.Фаза = код
	п.Сообщение = сообщение
	п.отметитьОбновление()
}

func (п *ПрогрессОперации) УстановитьСчётчик(имя string, значение int) {
	if п == nil {
		return
	}
	if п.Счётчики == nil {
		п.Счётчики = map[string]int{}
	}
	п.Счётчики[имя] = значение
	п.отметитьОбновление()
}

func (п *ПрогрессОперации) пересчитатьОбщий() {
	if len(п.Фазы) == 0 {
		return
	}
	сумма := 0.0
	for _, фаза := range п.Фазы {
		switch фаза.Статус {
		case "done", "skipped":
			сумма += 100
		case "running":
			if фаза.Всего > 0 {
				сумма += фаза.Процент
			} else {
				сумма += 10 // indeterminate: небольшая доля, чтобы не врать "0" и не врать "100"
			}
		default:
			сумма += 0
		}
	}
	п.ОбщийПроцент = сумма / float64(len(п.Фазы))
	if п.ОбщийПроцент > 100 {
		п.ОбщийПроцент = 100
	}
}

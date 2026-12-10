package web

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// НастройкиПанели хранит пути и параметры подключения 1С, которые удобно помнить между запусками runner.
// Пароль 1С намеренно не хранится.
type НастройкиПанели struct {
	ПутьВыгрузки      string `json:"cfg"`
	ПутьПлатформыHBK  string `json:"hbk"`
	Сервер1С          string `json:"server,omitempty"`
	База1С            string `json:"ref,omitempty"`
	Пользователь1С    string `json:"user,omitempty"`
	ПутьКПлатформе1С  string `json:"v8path,omitempty"`
	КаталогВыгрузки1С string `json:"dumpDir,omitempty"`
	РежимВыгрузки1С   string `json:"dumpMode,omitempty"`
	РежимОбновления1С string `json:"updateMode,omitempty"`
	ПутьИсточникаГлавы8 string `json:"guideSource,omitempty"`
}

// ПутьНастроекРядомСБинарём возвращает путь к JSON-файлу настроек рядом с исполняемым файлом.
func ПутьНастроекРядомСБинарём() (string, error) {
	путьИсполняемого, ошибка := os.Executable()
	if ошибка != nil {
		return "", ошибка
	}
	return filepath.Join(filepath.Dir(путьИсполняемого), "graph1c-runner.settings.json"), nil
}

// ПрочитатьНастройкиПанели читает настройки панели из JSON-файла.
// Отсутствующий файл не считается ошибкой.
func ПрочитатьНастройкиПанели(путь string) (НастройкиПанели, error) {
	данные, ошибка := os.ReadFile(путь)
	if ошибка != nil {
		if os.IsNotExist(ошибка) {
			return НастройкиПанели{}, nil
		}
		return НастройкиПанели{}, ошибка
	}
	var настройки НастройкиПанели
	if ошибка := json.Unmarshal(данные, &настройки); ошибка != nil {
		return НастройкиПанели{}, ошибка
	}
	return настройки, nil
}

// СохранитьНастройкиПанели атомарно сохраняет настройки панели в JSON-файл.
func СохранитьНастройкиПанели(путь string, настройки НастройкиПанели) error {
	данные, ошибка := json.MarshalIndent(настройки, "", "  ")
	if ошибка != nil {
		return ошибка
	}
	данные = append(данные, '\n')
	временный := путь + ".tmp"
	if ошибка := os.WriteFile(временный, данные, 0o644); ошибка != nil {
		return ошибка
	}
	return os.Rename(временный, путь)
}

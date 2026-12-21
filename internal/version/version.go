// Package version хранит версию бинаря. Значение подставляется при сборке:
//
//	go build -ldflags "-X graph1c/internal/version.Version=20261218-1200"
//
// Без -ldflags версия остаётся «dev» — этого достаточно для разработки, но
// в релизном пакете версия обязана быть, иначе невозможно понять, какой
// именно бинарь стоит на удалённом сервере.
package version

// Version — версия сборки. Задаётся через -ldflags -X.
var Version = "dev"

// Значение возвращает версию для показа в панели, /api/health и журнале.
func Значение() string {
	if Version == "" {
		return "dev"
	}
	return Version
}

// Command graph1c наполняет SurrealDB графом конфигурации 1С и обновляет его.
//
//	graph1c apply    -cfg <выгрузка>            применить схему
//	graph1c ingest   -cfg <выгрузка>            загрузить всё заново
//	graph1c update   -cfg <выгрузка>            обновить по новой выгрузке
//	graph1c verify                            сверить счётчики с фактами
//	graph1c probe                              что лежит в базе
//
// Индекс — производный артефакт: он целиком пересобирается из выгрузки и
// руками не правится.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"graph1c/internal/ingest"
	"graph1c/internal/store"
	"graph1c/internal/update"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	команда := os.Args[1]
	флаги := flag.NewFlagSet(команда, flag.ExitOnError)

	адрес := флаги.String("addr", "127.0.0.1:8000", "адрес SurrealDB")
	пользователь := флаги.String("user", "root", "пользователь SurrealDB")
	пароль := флаги.String("pass", "root", "пароль SurrealDB")
	пространство := флаги.String("ns", "graph1c", "пространство")
	база := флаги.String("db", "graph1c", "база")
	выгрузка := флаги.String("cfg", "", "каталог XML-выгрузки конфигурации")
	_ = флаги.Parse(os.Args[2:])

	журнал := func(формат string, аргументы ...any) {
		fmt.Printf(time.Now().Format("15:04:05")+" "+формат+"\n", аргументы...)
	}

	switch команда {
	case "apply":
		нужноCfg(выгрузка, флаги)
		if err := применитьСхему(*адрес, *пользователь, *пароль, *пространство, *база, журнал); err != nil {
			умереть(err)
		}

	case "ingest":
		нужноCfg(выгрузка, флаги)
		к := подключить(флаги, *адрес, *пользователь, *пароль, *пространство, *база)
		// Полная загрузка начинается с чистых таблиц: снос идёт мгновенно,
		// а удаление по 5000 записей шло со скоростью 66 записей в секунду.
		журнал("сношу таблицы и накатываю схему")
		if err := снестиТаблицы(к); err != nil {
			умереть(err)
		}
		if err := накатитьСхему(к, журнал); err != nil {
			умереть(err)
		}
		итог, err := ingest.Запустить(к, *выгрузка, журнал)
		отчитаться(итог, err, журнал)

	case "update":
		нужноCfg(выгрузка, флаги)
		к := подключить(флаги, *адрес, *пользователь, *пароль, *пространство, *база)
		итог, err := update.Обновить(к, *выгрузка, журнал)
		отчитаться(итог, err, журнал)

	case "counters":
		к := подключить(флаги, *адрес, *пользователь, *пароль, *пространство, *база)
		if err := ingest.ПересчитатьПроизводные(к, журнал); err != nil {
			умереть(err)
		}

	case "verify":
		к := подключить(флаги, *адрес, *пользователь, *пароль, *пространство, *база)
		if err := update.Сверить(к, журнал); err != nil {
			умереть(err)
		}

	case "probe":
		к := подключить(флаги, *адрес, *пользователь, *пароль, *пространство, *база)
		if err := probe(к, журнал); err != nil {
			умереть(err)
		}

	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintln(os.Stderr, "неизвестная команда:", команда)
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `graph1c — граф конфигурации 1С в SurrealDB

  apply   -cfg <выгрузка>   применить schema.surql
  ingest  -cfg <выгрузка>   загрузить всё заново
  update  -cfg <выгрузка>   обновить по новой выгрузке, трогая изменившееся
  counters                 пересчитать частоты и счётчики (быстро)
  verify                   сверить счётчики с фактами
  probe                    что лежит в базе

Общие флаги: -addr -user -pass -ns -db -cfg
`)
}

func нужноCfg(выгрузка *string, флаги *flag.FlagSet) {
	if *выгрузка == "" {
		fmt.Fprintln(os.Stderr, "нужен флаг -cfg: каталог XML-выгрузки конфигурации")
		os.Exit(2)
	}
	if сведения, err := os.Stat(*выгрузка); err != nil || !сведения.IsDir() {
		fmt.Fprintln(os.Stderr, "каталог выгрузки не найден:", *выгрузка)
		os.Exit(1)
	}
	_ = флаги
}

func подключить(флаги *flag.FlagSet, адрес, пользователь, пароль, пространство, база string) *store.Клиент {
	_ = флаги
	return store.Создать(адрес, пользователь, пароль, пространство, база)
}

func отчитаться(итог ingest.Итог, err error, журнал func(string, ...any)) {
	if err != nil {
		умереть(err)
	}
	журнал("готово: объектов %d, связей %d, модулей %d, объявлений %d, узлов методов %d, мест вызова %d",
		итог.Объектов, итог.Связей, итог.Модулей, итог.Объявлений, итог.Методов, итог.Вызовов)
	if итог.БитыхСсылок > 0 {
		журнал("ВНИМАНИЕ: ссылок на несуществующие объекты: %d", итог.БитыхСсылок)
	}
	if итог.БезВладельца > 0 {
		журнал("ВНИМАНИЕ: модулей без объекта-владельца: %d (обычно это модули самой конфигурации)",
			итог.БезВладельца)
	}
}

func умереть(err error) {
	fmt.Fprintln(os.Stderr, "ошибка:", err)
	os.Exit(1)
}

// применитьСхему накатывает schema.surql на базу.
//
// Таблицы сначала удаляются, и это не перестраховка, а необходимость:
// DEFINE FIELD OVERWRITE переопределяет названные поля, но НЕ удаляет поля,
// которых в новой схеме уже нет. После правки схемы в таблице оставался хвост
// от прежней версии, и загрузка падала на «Expected int but found NONE».
func применитьСхему(адрес, пользователь, пароль, пространство, база string, журнал func(string, ...any)) error {
	к := store.Создать(адрес, пользователь, пароль, пространство, база)
	if err := снестиТаблицы(к); err != nil {
		return err
	}
	return накатитьСхему(к, func(формат string, аргументы ...any) {
		fmt.Printf(time.Now().Format("15:04:05")+" "+формат+"\n", аргументы...)
	})
}

// накатитьСхему применяет schema.surql к уже очищенной базе.
func накатитьСхему(к *store.Клиент, журнал func(string, ...any)) error {
	данные, err := os.ReadFile(filepath.Join("schema.surql"))
	if err != nil {
		return fmt.Errorf("читаю schema.surql: %w", err)
	}
	ответы, err := к.Выполнить(string(данные))
	if err != nil {
		return fmt.Errorf("применение схемы: %w", err)
	}
	журнал("схема применена: операторов %d", len(ответы))
	return nil
}

// таблицы — полный перечень собственных таблиц Graph1c.
var таблицы = []string{
	"cfg_call", "cfg_call_freq", "cfg_declaration", "cfg_method",
	"cfg_module", "cfg_ref", "cfg_use", "cfg_member", "cfg_object",
	"help_doc", "cfg_alias", "cfg_meta",
}

// снестиТаблицы удаляет таблицы вместе с определениями. Это нужно перед
// применением схемы: DELETE чистит записи, но поля, убранные из schema.surql,
// в таблице остаются, и загрузка падает на «Expected int but found NONE».
func снестиТаблицы(к *store.Клиент) error {
	for _, таблица := range таблицы {
		if _, err := к.Выполнить("REMOVE TABLE IF EXISTS " + таблица + ";"); err != nil {
			return fmt.Errorf("удаление таблицы %s: %w", таблица, err)
		}
	}
	return nil
}

// очиститьТаблицы готовит базу к полной пересборке: сборка идёт в пустую базу,
// иначе повторный прогон удваивает записи. Определения таблиц при этом
// сохраняются — схема уже применена.
//
// Удаление идёт порциями по 5000 идентификаторов. Разовый DELETE на таблице из
// 390 тысяч рёбер не проходит: сервер отвечает «Memtable arena is full» —
// транзакция не влезает в memtable. DELETE … LIMIT в 3.3.0 не поддерживается,
// поэтому порция выбирается запросом и удаляется списком идентификаторов.
func очиститьТаблицы(к *store.Клиент) error {
	const порция = 5000
	for _, таблица := range таблицы {
		for {
			var записи []struct {
				ИД string `json:"id"`
			}
			if err := к.Значение(
				"SELECT string::concat(id) AS id FROM "+таблица+" LIMIT "+strconv.Itoa(порция)+";",
				&записи); err != nil || len(записи) == 0 {
				break
			}
			список := make([]string, 0, len(записи))
			for _, з := range записи {
				список = append(список, з.ИД)
			}
			_, err := к.Выполнить("DELETE " + таблица + " WHERE id IN [" +
				strings.Join(список, ", ") + "];")
			if err != nil {
				return fmt.Errorf("очистка %s: %w", таблица, err)
			}
		}
	}
	return nil
}

// probe показывает, что лежит в базе.
func probe(к *store.Клиент, журнал func(string, ...any)) error {
	for _, таблица := range []string{
		"cfg_object", "cfg_ref", "cfg_module", "cfg_method",
		"cfg_declaration", "cfg_call", "cfg_call_freq", "help_doc",
	} {
		var строки []struct {
			N int `json:"n"`
		}
		err := к.Значение("SELECT count() AS n FROM "+таблица+" GROUP ALL;", &строки)
		if err != nil {
			журнал("%-16s — %v", таблица, err)
			continue
		}
		количество := 0
		if len(строки) == 1 {
			количество = строки[0].N
		}
		журнал("%-16s — %d", таблица, количество)
	}
	return nil
}
# SurrealQL для графа конфигурации 1С

Инструкция на будущее: как писать запросы к SurrealDB 3.3.0 в этом проекте,
как обходить граф рекурсивно и как хранить метаданные конфигурации.

Всё здесь проверено на живом сервере 3.3.0 (`surrealkv:data/db`, пространство и
база `graph1c`). Формы, которые выглядят разумно, но не работают, вынесены в
раздел «Что не работает» — чтобы их не пробовали снова.

---

## 1. Подключение

```
POST http://localhost:8000/sql
Заголовки:
  Authorization: Basic base64(root:root)
  surreal-ns:    graph1c
  surreal-db:    graph1c
  Content-Type:  text/plain; charset=utf-8
  Accept:        application/json
Тело: SurrealQL текстом
```

Ответ — массив по числу операторов:

```json
[{"result": [...], "status": "OK", "time": "22ms"}]
```

**Тело обязано уходить байтами UTF-8.** Отправишь строку как есть из
PowerShell — кириллица в запросе разобьётся, и запрос молча вернёт пусто.
`store.Клиент` это учитывает.

---

## 2. Документы и записи

Запись — это документ: произвольный JSON с полями любой вложенности.

```sql
CREATE person:анна SET name = 'Анна', age = 30,
  address = { city: 'Москва' };
```

```sql
-- вложенные объекты и массивы хранятся как есть
SELECT address.city FROM person;
-- [{ address: { city: 'Москва' } }]

SELECT address.city AS город FROM person;
```

**Идентификаторы.** Детерминированные нужны всегда: при них повторная загрузка
обновляет запись, а не плодит новые. В этом проекте:

```sql
type::record('cfg_object', 'Документ.ЗаказПокупателя')
```

### Экранирование — обязательное

Внутри одинарных кавычек обратный слэш экранирует следующий символ, поэтому
значения с ним надо готовить заранее:

```go
ст := strings.ReplaceAll(значение, `\`, `\\`)   // сначала слеши
ст  = strings.ReplaceAll(ст,      `'`, `''`)   // потом кавычки
```

Без этого `Плательщик\Получатель` роняет запрос с `Invalid escape sequence`.
Порядок важен: удвоение кавычек делается **после** того, как слеши защищены.

### Пакетная запись с идемпотентностью

```sql
INSERT INTO cfg_object (id, key, type) VALUES
  (type::record('cfg_object','Справочник.Валюты'), 'Справочник.Валюты', 'Справочник'),
  (type::record('cfg_object','Справочник.Склады'), 'Справочник.Склады', 'Справочник')
ON DUPLICATE KEY UPDATE key = $input.key, type = $input.type;
```

`UPSERT` с массивами и объектами в 3.3.0 нестабилен — работает только форма с
явным списком колонок. Паковать по 200 строк: длинная вставка не помещается в
одну транзакцию.

---

## 3. Схема

```sql
DEFINE TABLE OVERWRITE cfg_object SCHEMAFULL;
DEFINE FIELD OVERWRITE key ON cfg_object TYPE string;
DEFINE INDEX  OVERWRITE cfg_object_name ON cfg_object FIELDS name;

-- ребро: обязательно TYPE RELATION IN … OUT …
DEFINE TABLE OVERWRITE cfg_ref TYPE RELATION IN cfg_object OUT cfg_object SCHEMAFULL;
DEFINE FIELD  OVERWRITE via ON cfg_ref TYPE string;
DEFINE INDEX  OVERWRITE cfg_ref_in ON cfg_ref FIELDS in;
DEFINE INDEX  OVERWRITE cfg_ref_out ON cfg_ref FIELDS out;
```

Сторожевые места:

- **`TYPE RELATION` обязателен.** Объявишь таблицу обычной, а писать будешь через
  `RELATE` — записи создадутся с полями `in`/`out`, объявленных полей на них
  нет, и обход графа вернёт пустоту. Выглядит как «связей нет».
- **`SCHEMAFULL` означает строгость.** Запись без обязательного поля падает с
  `Expected string but found NONE` — даже если запись уже есть и обновляется.
  Отсюда правило: пишем **все** колонки, а не только изменяемые.
- **`DEFINE FIELD OVERWRITE` не удаляет старые поля.** После правки схемы нужен
  `REMOVE TABLE`, что `apply` и `ingest` делают сами.

Посмотреть, что реально объявлено: `INFO FOR TABLE cfg_object;`

---

## 4. Обход графа

### Один шаг — стрелки

```sql
SELECT key FROM Документ:ЗаказПокупателя ->cfg_ref ->cfg_object;
SELECT key FROM type::record('cfg_object','Документ.ЗаказПокупателя')
  ->cfg_ref->cfg_object;                                  -- исходящие
SELECT key FROM type::record('cfg_object','Документ.ЗаказПокупателя')
  <-cfg_ref<-cfg_object;                                  -- входящие
```

### Рекурсия — `@.{глубина}`

**Рабочая форма для 3.3.0** (проверено):

```sql
SELECT @.{2}->cfg_ref->cfg_object AS nodes
FROM ONLY type::record('cfg_object','Документ.ЗаказПокупателя');
```

Псевдоним колонки — **только латиницей**: `AS узлы` даёт `Parse error`.
Кириллица допустима в значениях и в именах, объявленных схемой, но не здесь.

Возвращает все узлы на глубине до 2. Отдавать сразу поля объекта:

```sql
SELECT VALUE @.{3}->cfg_ref->cfg_object->cfg_object
FROM ONLY type::record('cfg_object','Документ.ЗаказПокупателя');
```

Вариант от записи, без `SELECT`:

```sql
RETURN type::record('cfg_object','Документ.ЗаказПокупателя').{2}->cfg_ref->cfg_object;
```

### Что работает, а что нет

| Форма | Результат в 3.3.0 |
|---|---|
| `SELECT @.{N}->edge->table FROM ONLY <rec>` | ✅ работает |
| `RETURN <rec>.{N}->edge->table;` | ✅ работает |
| `<rec>.{N}.{ key }` — проекция внутри рекурсии | ❌ `Expected a record ID` |
| `SELECT @.{2}+collect(...)` | ❌ `Invalid function/constant path` |
| `SELECT … RECURSIVE ->edge->table` | ❌ `Parse error` |
| Два пути через запятую в одном `@.{N}` | ❌ запрос отваливается целиком |

**Практический вывод:** `@.{N}` берёт один путь. Обе стороны — два отдельных
запроса, склеить ответы в приложении. Глубину указывать числом, не диапазоном:
`@.{1..3}` не разбирается.

Глубина узлов из рекурсивного запроса не приходит — расстояние считается в
приложении обходом в ширину по уже полученному подграфу. Для 150 узлов это
мгновенно, а лишний запрос не нужен.

---

## 5. Отборы и запросы

### Голые имена полей

```sql
-- работает
SELECT key FROM cfg_object WHERE key = 'Справочник.Валюты';
-- молча возвращает пусто, без всякой ошибки
SELECT key FROM cfg_object WHERE cfg_object.key = 'Справочник.Валюты';
```

**Префикс таблицы перед полем в `WHERE` и в проекциях ломает запрос.** Это самая
дорогая ошибка: нет исключения, просто ноль строк.

Префикс нужен **только** в сравнении с идентификатором присоединяемой таблицы.

### Соединения разных таблиц бесполезны

```sql
-- поля разных таблиц не различаются, приходит null
SELECT cfg_module.path, cfg_declaration.line
FROM cfg_declaration, cfg_module
WHERE cfg_declaration.module = cfg_module.id;
```

Связи собираются в приложении: сначала одна таблица, потом по её ключам вторая.

### Отбор по записи

```sql
SELECT in.key AS owner, via, name AS member
FROM cfg_ref
WHERE out = type::record('cfg_object','Справочник.Номенклатура');

-- список записей: обязательно type::record, строки не подойдут
SELECT path FROM cfg_module
WHERE owner IN [type::record('cfg_object','Документ.ЗаказПокупателя')];
```

### GROUP BY

```sql
SELECT out.key AS k, count() AS n FROM cfg_ref GROUP BY k ORDER BY n DESC LIMIT 10;
```

Группировать по полю записи можно, вернётся `cfg_module:\`путь\`` — обёртку надо
снять. **Перед выражением нельзя ставить префикс таблицы:** `cfg_ref.out.key`
возвращает `null`, голое `out.key` работает.

### Агрегаты

`sum()` **не существует**:

```sql
SELECT math::sum(total) FROM cfg_call_freq GROUP ALL;   -- ✅
SELECT sum(total) FROM cfg_call_freq GROUP ALL;        -- ❌ Invalid function/constant path
```

### Разбор ответа

`GROUP ALL` и запросы с условием отдают **массив объектов** `[{колонка: значение}]`,
а не голое число:

```go
var строки []map[string]any
json.Unmarshal(ответ, &строки)   // потом строки[0]
```

Разбор прямо в `int` падает с `cannot unmarshal array into Go value of type int`.

### Ещё не работает в 3.3.0

| Что | Чем заменить |
|---|---|
| `WHERE text ~ "привет"` | `string::contains(text, 'привет')` — оператора `~` нет вообще |
| `WHERE text LIKE '%привет%'` | `string::contains` либо `string::matches` (регулярка) |
| начало строки | `string::starts_with(text, '…')`, конец — `string::ends_with` |
| `UNION ALL` без скобок | отдельные операторы в одном теле |
| `count(DISTINCT поле)` | `SELECT … GROUP BY поле` и считать в приложении |
| подзапросы в `FROM` | два запроса или `IN [список]` |
| `$this`, `$parent` | нет аналога, связи строит приложение |
| кириллица в идентификаторах | `SELECT … AS caller` вместо `AS вызывает` |
| `version()` | заголовок ответа: `surreal-version: surrealdb/3.3.0` |
| `DELETE … LIMIT` | `REMOVE TABLE` или `DELETE` без `LIMIT` |

Кириллица в **значениях** работает. Запрещена только в именах полей и таблиц,
которые объявляет запрос.

### Про `~` и `LIKE` — проверено на 3.3.0

Оператора `~` в SurrealQL нет: парсер отдаёт `Parse error: Unexpected token
'~', expected Eof`. `LIKE` тоже не разобран. Работают только функции:

```sql
SELECT count() AS n FROM cfg_module WHERE string::contains(path,'Forms') GROUP ALL;
SELECT count() AS n FROM cfg_module WHERE string::matches(path,'/Forms/') GROUP ALL;
SELECT count() AS n FROM cfg_module WHERE string::starts_with(path,'Documents/ЗаказПокупателя') GROUP ALL;
```

Проверено на 671 / 599 / 9. `string::matches` — регулярное выражение,
`string::contains` — вхождение подстроки.

---

## 6. Как хранится метаданные конфигурации

Девять таблиц, `schema.surql` — единственный источник имён.

| Таблица | Что | Записей |
|---|---|---|
| `cfg_object` | объекты метаданных, ключ `Вид.Имя` | 2905 |
| `cfg_member` | реквизиты, измерения, ресурсы, ТЧ, значения перечислений, формы | 14472 |
| `cfg_ref` | связи по типам реквизитов (RELATION) | 3560 |
| `cfg_module` | модули `.bsl` с путём, видом и хешем | 2147 |
| `cfg_method` | узлы методов, поле `calls` | 27009 |
| `cfg_declaration` | объявления методов | 38110 |
| `cfg_call` | рёбра вызовов (RELATION) | 390558 |
| `cfg_call_freq` | итог вызовов по методу | 19119 |
| `help_doc`, `cfg_alias`, `cfg_meta` | справка и служебное | — |

### Ключевое решение: состав лежит в базе, а не в XML

`cfg_member` появилась не сразу, и из-за этого ушло полдня на обходные пути.

Первая версия читала реквизиты из XML-выгрузки **в веб-сервере** на каждый
клик. Это стоило 447 МБ XML, ~210 МБ памяти и 1,4 с на первый запрос, и
нарушало главное правило: **выгрузка нужна только при загрузке**.

Правильная схема: парсер читает XML → пишет в базу → всё остальное читает базу.

```sql
SELECT kind, name, type FROM cfg_member
WHERE object = type::record('cfg_object','Документ.ЗаказПокупателя')
ORDER BY kind, name;
```

Состав объекта отдельными записями, а не JSON в колонке: карточку и поиск по
реквизитам дешевле делать обычным отбором.

### Идентификаторы детерминированы

```go
cfg_member: "Документ.ЗаказПокупателя|Реквизит|ВалютаДокумента"
```

Составной ключ из объекта, вида и имени. Повторная загрузка обновляет запись,
а не плодит дубликаты.

### Как читать реквизиты дальше

```sql
-- реквизиты-ссылки: найти все объекты, у которых есть поле ссылочного типа
SELECT object.key FROM cfg_member WHERE type = 'СправочникСсылка.Валюты';

-- что ссылается на объект
SELECT in.key AS owner, via, name AS member FROM cfg_ref
WHERE out = type::record('cfg_object','Справочник.Номенклатура');

-- методы объекта: от записи объекта к его модулям
SELECT path, kind FROM cfg_module
WHERE owner = type::record('cfg_object','Документ.ЗаказПокупателя');

-- где вызывается метод
SELECT module, count() AS call_sites FROM cfg_call
WHERE in = type::record('cfg_method','ЗаполнитьЗначенияСвойств') GROUP BY module;

-- объявления в модуле конкретной формы (колонка называется method, не name)
SELECT method, kind, line FROM cfg_declaration
WHERE module.path = 'Documents/ЗаказПокупателя/Forms/ФормаДокументаУФ/Ext/Form/Module.bsl'
ORDER BY line;

-- сколько методов в каждой форме объекта: путь модуля и есть связь
SELECT kind, name, type FROM cfg_member
WHERE object = type::record('cfg_object','Документ.ЗаказПокупателя')
  AND kind = 'Форма' ORDER BY name;
```

---

## 7. Проверка согласованности

Каждая сверка — на двух независимых источниках правды. Сверка величины с самой
собой не значит ничего: прежняя версия `verify` сравнивала `count()` с тем же
`count()` и была зелёной всегда, в том числе на пустой базе.

```
рёбра cfg_call против суммы частот       факт 390558, ожидалось 390558
объявления против суммы declared         факт  38110, ожидалось  38110
сумма calls узлов против рёбер cfg_call  факт 390558, ожидалось 390558
сумма out_count против рёбер cfg_ref     факт   3560, ожидалось   3560
сумма in_count против рёбер cfg_ref      факт   3560, ожидалось   3560
cfg_ref с несуществующим концом                0
cfg_call без начала / без конца                0
```

Проверки целостности ловят то, чего не видно по счётчикам: ребро может
формально существовать, указывая на запись, которой нет — `out.key` окажется
пустым.

---

## 8. Правила, которые нельзя нарушать

1. **Запрос, вернувший пусто, не считается успешным.** Ошибки нет, `ok: true`,
   данных нет — так ведёт себя префикс таблицы перед полем.
2. **Писать все колонки записи.** `SCHEMAFULL` не прощает частичных обновлений.
3. **Сверять запись фактом.** Пустой ответ при вставке выглядит как успех.
4. **Следить за типом ответа.** Массив объектов, а не число.
5. **Выгрузка — только для загрузки.** Всё остальное читает базу.
6. **Не ходить по узлам по одному.** Брать уровень целиком через `IN [список]`
   или рекурсией `@.{N}`.
7. **Правка схемы требует `REMOVE TABLE`.** `DEFINE FIELD OVERWRITE` старые поля
   не убирает.
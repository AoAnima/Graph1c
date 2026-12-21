-- Графовая часть схемы Graph1c: объекты метаданных, состав, связи, модули,
-- объявления, вызовы и рабочие запросы конфигурации. Применяется к базе
-- каждой конфигурации отдельно.
--
-- Миграция идемпотентна: IF NOT EXISTS не пересоздаёт таблицы и не трогает
-- уже загруженные данные. Версия и контрольная сумма фиксируются в cfg_meta
-- после успешного применения.
--
-- help_doc, cfg_alias и cfg_query_doc в графовую часть не входят: они лежат
-- только в служебной базе graph1c/graph1c.

-- Полнотекстовый анализатор. Объявляется один раз на базу.
DEFINE ANALYZER IF NOT EXISTS graph1c_ru TOKENIZERS blank FILTERS lowercase;

-- ─────────────────────────────────── Служебное ───────────────────────────────

DEFINE TABLE IF NOT EXISTS cfg_meta SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS k ON cfg_meta TYPE string;
DEFINE FIELD IF NOT EXISTS v ON cfg_meta TYPE string;
DEFINE INDEX IF NOT EXISTS cfg_meta_k ON cfg_meta FIELDS k UNIQUE;

-- ──────────────────────────────── Узел графа ────────────────────────────────

DEFINE TABLE IF NOT EXISTS cfg_object SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS key        ON cfg_object TYPE string;         -- Справочник.Организации
DEFINE FIELD IF NOT EXISTS type       ON cfg_object TYPE string;         -- Справочник
DEFINE FIELD IF NOT EXISTS name       ON cfg_object TYPE string;         -- Организации
DEFINE FIELD IF NOT EXISTS syn        ON cfg_object TYPE string   DEFAULT '';
DEFINE FIELD IF NOT EXISTS kind       ON cfg_object TYPE string   DEFAULT '';  -- подвид: Валюты, Договоры
DEFINE FIELD IF NOT EXISTS path       ON cfg_object TYPE string   DEFAULT '';  -- Catalogs/Организации.xml
DEFINE FIELD IF NOT EXISTS hash       ON cfg_object TYPE string   DEFAULT '';  -- хеш содержимого модулей: для обновления
DEFINE FIELD IF NOT EXISTS props      ON cfg_object TYPE string   DEFAULT '';  -- JSON ключевых свойств метаданных (Иерархия, Владельцы, ВидРегистра...)
DEFINE FIELD IF NOT EXISTS in_count   ON cfg_object TYPE int      DEFAULT 0;
DEFINE FIELD IF NOT EXISTS out_count  ON cfg_object TYPE int      DEFAULT 0;
DEFINE FIELD IF NOT EXISTS modules    ON cfg_object TYPE int      DEFAULT 0;   -- модулей в конфигурации
DEFINE FIELD IF NOT EXISTS defined    ON cfg_object TYPE int      DEFAULT 0;   -- объявлено методов
DEFINE FIELD IF NOT EXISTS calls      ON cfg_object TYPE int      DEFAULT 0;   -- мест вызова в модулях
DEFINE INDEX IF NOT EXISTS cfg_object_key ON cfg_object FIELDS key UNIQUE;
DEFINE INDEX IF NOT EXISTS cfg_object_name ON cfg_object FIELDS name;
DEFINE INDEX IF NOT EXISTS cfg_object_type ON cfg_object FIELDS type;

-- Ссылка одного объекта на другой: реквизит, измерение, ресурс, табличная часть.
DEFINE TABLE IF NOT EXISTS cfg_ref TYPE RELATION IN cfg_object OUT cfg_object SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS via  ON cfg_ref TYPE string;   -- Реквизит | Измерение | Ресурс | ТабличнаяЧасть
DEFINE FIELD IF NOT EXISTS name ON cfg_ref TYPE string;   -- имя реквизита
DEFINE INDEX IF NOT EXISTS cfg_ref_in   ON cfg_ref FIELDS in;
DEFINE INDEX IF NOT EXISTS cfg_ref_out  ON cfg_ref FIELDS out;
DEFINE INDEX IF NOT EXISTS cfg_ref_via  ON cfg_ref FIELDS via;

-- Использование: объект вызывает метод другого объекта.
DEFINE TABLE IF NOT EXISTS cfg_use TYPE RELATION IN cfg_object OUT cfg_object SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS via    ON cfg_use TYPE string;   -- имя вызываемого метода
DEFINE FIELD IF NOT EXISTS places ON cfg_use TYPE int;      -- сколько раз вызывается
DEFINE INDEX IF NOT EXISTS cfg_use_in  ON cfg_use FIELDS in;
DEFINE INDEX IF NOT EXISTS cfg_use_out ON cfg_use FIELDS out;

-- Состав объекта: реквизиты, измерения, ресурсы, табличные части, значения
-- перечислений.
DEFINE TABLE IF NOT EXISTS cfg_member SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS object  ON cfg_member TYPE record<cfg_object>;
DEFINE FIELD IF NOT EXISTS kind    ON cfg_member TYPE string;             -- Реквизит | Измерение | Ресурс | ТабличнаяЧасть | ЗначениеПеречисления
DEFINE FIELD IF NOT EXISTS name    ON cfg_member TYPE string;
DEFINE FIELD IF NOT EXISTS syn     ON cfg_member TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS type    ON cfg_member TYPE string DEFAULT '';  -- СправочникСсылка.Валюты
DEFINE FIELD IF NOT EXISTS comment ON cfg_member TYPE string DEFAULT '';
DEFINE INDEX IF NOT EXISTS cfg_member_object ON cfg_member FIELDS object;
DEFINE INDEX IF NOT EXISTS cfg_member_name   ON cfg_member FIELDS name;

-- События, команды и реквизиты управляемых (Form.xml) и обычных (Form.bin) форм.
DEFINE TABLE IF NOT EXISTS cfg_form_event SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS object  ON cfg_form_event TYPE record<cfg_object>;
DEFINE FIELD IF NOT EXISTS form    ON cfg_form_event TYPE string;
DEFINE FIELD IF NOT EXISTS module  ON cfg_form_event TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS kind    ON cfg_form_event TYPE string;
DEFINE FIELD IF NOT EXISTS element ON cfg_form_event TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS event   ON cfg_form_event TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS handler ON cfg_form_event TYPE string DEFAULT '';
DEFINE INDEX IF NOT EXISTS cfg_form_event_obj     ON cfg_form_event FIELDS object;
DEFINE INDEX IF NOT EXISTS cfg_form_event_handler ON cfg_form_event FIELDS handler;

-- Права ролей (Roles/*/Ext/Rights.xml) и ограничения доступа на уровне записей (RLS).
DEFINE TABLE IF NOT EXISTS cfg_right SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS role        ON cfg_right TYPE record<cfg_object>;
DEFINE FIELD IF NOT EXISTS role_name   ON cfg_right TYPE string;
DEFINE FIELD IF NOT EXISTS object      ON cfg_right TYPE string;
DEFINE FIELD IF NOT EXISTS object_key  ON cfg_right TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS set_for_new ON cfg_right TYPE bool DEFAULT false;
DEFINE FIELD IF NOT EXISTS rights      ON cfg_right TYPE array DEFAULT [];
DEFINE FIELD IF NOT EXISTS rights.*    ON cfg_right TYPE string;
DEFINE FIELD IF NOT EXISTS denied      ON cfg_right TYPE array DEFAULT [];
DEFINE FIELD IF NOT EXISTS denied.*    ON cfg_right TYPE string;
DEFINE FIELD IF NOT EXISTS rls         ON cfg_right TYPE array DEFAULT [];
DEFINE FIELD IF NOT EXISTS rls.*       ON cfg_right TYPE string;
DEFINE INDEX IF NOT EXISTS cfg_right_role   ON cfg_right FIELDS role;
DEFINE INDEX IF NOT EXISTS cfg_right_objkey ON cfg_right FIELDS object_key;

-- ──────────────────────────────── Модули и код ──────────────────────────────

-- Один файл .bsl из выгрузки конфигурации.
DEFINE TABLE IF NOT EXISTS cfg_module SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS path  ON cfg_module TYPE string;                          -- Documents/Заказ/Ext/ObjectModule.bsl
DEFINE FIELD IF NOT EXISTS name  ON cfg_module TYPE string;                          -- ObjectModule.bsl
DEFINE FIELD IF NOT EXISTS kind  ON cfg_module TYPE string;                          -- ObjectModule | ManagerModule | FormModule | CommandModule | RecordSetModule
DEFINE FIELD IF NOT EXISTS owner ON cfg_module TYPE option<record<cfg_object>>;
DEFINE FIELD IF NOT EXISTS hash  ON cfg_module TYPE string DEFAULT '';              -- для точечного обновления
DEFINE INDEX IF NOT EXISTS cfg_module_path ON cfg_module FIELDS path UNIQUE;
DEFINE INDEX IF NOT EXISTS cfg_module_owner ON cfg_module FIELDS owner;

-- Узел метода: одноимённые объявления разных модулей схлопываются в один узел.
-- builtin = true — метод не объявлен в конфигурации, это вызов платформы.
DEFINE TABLE IF NOT EXISTS cfg_method SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS name       ON cfg_method TYPE string;              -- Вставить, СтрНайти
DEFINE FIELD IF NOT EXISTS kind       ON cfg_method TYPE string DEFAULT '';   -- Процедура | Функция
DEFINE FIELD IF NOT EXISTS builtin    ON cfg_method TYPE bool   DEFAULT false;
DEFINE FIELD IF NOT EXISTS calls      ON cfg_method TYPE int    DEFAULT 0;    -- мест вызова во всей конфигурации
DEFINE FIELD IF NOT EXISTS declared   ON cfg_method TYPE int    DEFAULT 0;    -- объявлений в конфигурации
DEFINE FIELD IF NOT EXISTS help       ON cfg_method TYPE option<record<help_doc>> DEFAULT NONE; -- описание в справке
DEFINE FIELD IF NOT EXISTS body       ON cfg_method TYPE string DEFAULT '';  -- тело метода (из очищенного BSL)
DEFINE INDEX IF NOT EXISTS cfg_method_name ON cfg_method FIELDS name UNIQUE;
DEFINE INDEX IF NOT EXISTS cfg_method_help ON cfg_method FIELDS help;
DEFINE INDEX IF NOT EXISTS cfg_method_body_fts ON cfg_method FIELDS body
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

-- Где объявлен метод: по строке на объявление. Отдельно от узла, потому что
-- одноимённый метод может быть объявлен в нескольких модулях, и карточка
-- показывает все места.
DEFINE TABLE IF NOT EXISTS cfg_declaration SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS method      ON cfg_declaration TYPE record<cfg_method>;
DEFINE FIELD IF NOT EXISTS module      ON cfg_declaration TYPE record<cfg_module>;
DEFINE FIELD IF NOT EXISTS kind        ON cfg_declaration TYPE string;                  -- Процедура | Функция
DEFINE FIELD IF NOT EXISTS line        ON cfg_declaration TYPE int;                     -- номер строки в файле выгрузки
DEFINE FIELD IF NOT EXISTS end_line    ON cfg_declaration TYPE int           DEFAULT 0; -- строка КонецПроцедуры/КонецФункции
DEFINE FIELD IF NOT EXISTS lines       ON cfg_declaration TYPE int           DEFAULT 0; -- размер метода в строках
DEFINE FIELD IF NOT EXISTS export      ON cfg_declaration TYPE bool          DEFAULT false;
DEFINE FIELD IF NOT EXISTS directive   ON cfg_declaration TYPE string        DEFAULT ''; -- &НаСервере и т.д.
DEFINE FIELD IF NOT EXISTS doc_comment ON cfg_declaration TYPE string        DEFAULT ''; -- 1–3 строки комментария над методом
DEFINE FIELD IF NOT EXISTS tasks       ON cfg_declaration TYPE array<string> DEFAULT []; -- метки #задача внутри метода
DEFINE INDEX IF NOT EXISTS cfg_decl_method ON cfg_declaration FIELDS method;
DEFINE INDEX IF NOT EXISTS cfg_decl_module ON cfg_declaration FIELDS module;

-- Место вызова: ребро вызывающий → вызываемый.
DEFINE TABLE IF NOT EXISTS cfg_call TYPE RELATION IN cfg_method OUT cfg_method SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS line   ON cfg_call TYPE int;                  -- строка вызова
DEFINE FIELD IF NOT EXISTS module ON cfg_call TYPE record<cfg_module>;    -- модуль, где вызвали
DEFINE FIELD IF NOT EXISTS full   ON cfg_call TYPE string;               -- написание вызова: Модуль.Метод
DEFINE INDEX IF NOT EXISTS cfg_call_in     ON cfg_call FIELDS in;
DEFINE INDEX IF NOT EXISTS cfg_call_out    ON cfg_call FIELDS out;
DEFINE INDEX IF NOT EXISTS cfg_call_module ON cfg_call FIELDS module;
-- Составной индекс для быстрого поиска пар (кто вызывает кого)
DEFINE INDEX IF NOT EXISTS cfg_call_pair   ON cfg_call FIELDS in, out;

-- Частоты вызовов: производная величина от cfg_call, пересчитывается при сборке
-- и никогда не пишется руками.
DEFINE TABLE IF NOT EXISTS cfg_call_freq SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS name   ON cfg_call_freq TYPE string;
DEFINE FIELD IF NOT EXISTS total  ON cfg_call_freq TYPE int;
DEFINE FIELD IF NOT EXISTS method ON cfg_call_freq TYPE record<cfg_method>;
DEFINE INDEX IF NOT EXISTS cfg_call_freq_name ON cfg_call_freq FIELDS name UNIQUE;

-- ─────────────────────── Рабочие запросы конфигурации ────────────────────────
--
-- 10 056 текстов запросов из .bsl выгрузки. Это корпус рекомендаций: справка
-- описывает грамматику, а здесь — то, как запросы пишут в этой конфигурации.
-- Загружается командой queries-load, apply её не сносит.
DEFINE TABLE IF NOT EXISTS cfg_query_text SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS id       ON cfg_query_text TYPE string;   -- путь:строка
DEFINE FIELD IF NOT EXISTS module   ON cfg_query_text TYPE string;   -- Documents/Заказ/Ext/ObjectModule.bsl
DEFINE FIELD IF NOT EXISTS line     ON cfg_query_text TYPE int;      -- строка начала запроса
DEFINE FIELD IF NOT EXISTS text     ON cfg_query_text TYPE string;   -- текст запроса
DEFINE FIELD IF NOT EXISTS lines    ON cfg_query_text TYPE int;      -- строк в тексте
DEFINE FIELD IF NOT EXISTS chars    ON cfg_query_text TYPE int;      -- символов в тексте
DEFINE FIELD IF NOT EXISTS has_temp ON cfg_query_text TYPE bool DEFAULT false;  -- ПОМЕСТИТЬ
DEFINE FIELD IF NOT EXISTS has_sub  ON cfg_query_text TYPE bool DEFAULT false;  -- вложенный запрос
DEFINE FIELD IF NOT EXISTS has_uni  ON cfg_query_text TYPE bool DEFAULT false;  -- ОБЪЕДИНИТЬ
DEFINE FIELD IF NOT EXISTS assembled ON cfg_query_text TYPE bool DEFAULT false;
DEFINE FIELD IF NOT EXISTS tables   ON cfg_query_text TYPE array<string> DEFAULT [];
DEFINE FIELD IF NOT EXISTS source   ON cfg_query_text TYPE string DEFAULT 'bsl';
DEFINE FIELD IF NOT EXISTS owner    ON cfg_query_text TYPE option<record<cfg_object>> DEFAULT NONE;
DEFINE FIELD IF NOT EXISTS mod      ON cfg_query_text TYPE option<record<cfg_module>>;
DEFINE INDEX IF NOT EXISTS cfg_query_text_module ON cfg_query_text FIELDS module;
DEFINE INDEX IF NOT EXISTS cfg_query_text_owner  ON cfg_query_text FIELDS owner;
DEFINE INDEX IF NOT EXISTS cfg_query_text_tables ON cfg_query_text FIELDS tables;
-- tables — массив имён таблиц, FULLTEXT по нему не строится: поиск по нему
-- идёт предикатом tables CONTAINS, а полнотекст — только по тексту запроса.
DEFINE INDEX IF NOT EXISTS cfg_query_text_text_fts ON cfg_query_text FIELDS text
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

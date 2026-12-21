-- Справочная сводка схемы Graph1c (для чтения человеком).
--
-- Рабочие определения схемы теперь лежат внешними версионированными
-- миграциями в каталоге migrations/ (файлы migrations/service/*.surql и
-- migrations/graph/*.surql) и читаются runner'ом при запуске. Этот файл
-- оставлен для справки и в работе не используется.
--
-- Ключевые решения, из которых потом растут остальные:
--
--   1. Ключ объекта — строка «Тип.Имя» (Справочник.Организации). Он же
--      человекочитаемый идентификатор в интерфейсе и в URL.
--
--   2. Связь — ребро графа (TYPE RELATION), а не запись с полями владельца и
--      цели. Связь в SurrealDB и есть отношение.
--
--   3. Узел метода — ИМЯ, а не объявление. Одноимённые методы разных модулей
--      агрегируются в один узел, и оба конца ребра вызова известны по имени
--      без единой карты соответствия. Где метод объявлен — в cfg_declaration.
--
--   4. Идентификаторы записей детерминированы и равны ключу, кириллица в них
--      допустима. Проверено на 3.3.0, синтаксисы различаются тонко:
--        m:`Вставить`      — обратные кавычки, работает;
--        m:⟨Вставить⟩      — угловые скобки, работает, это ТА ЖЕ запись;
--        m:['Вставить']    — квадратные скобки: запись создаётся, но ключом
--                             становится строка "['Вставить']" вместе со
--                             скобками — тихая порча ключа;
--        m:'Вставить'      — одинарные кавычки, ошибка разбора.
--      В загрузчике используются обратные кавычки со сдвигом на случай
--      обратной кавычки внутри ключа (см. К-27 контракта).
--
--   5. Производные величины (частоты, счётчики на объектах) считаются из
--      фактов при сборке и проверяются против них.

-- ──────────────────────────────── Узел графа ────────────────────────────────

DEFINE TABLE OVERWRITE cfg_object SCHEMAFULL;
DEFINE FIELD OVERWRITE key        ON cfg_object TYPE string;         -- Справочник.Организации
DEFINE FIELD OVERWRITE type       ON cfg_object TYPE string;         -- Справочник
DEFINE FIELD OVERWRITE name       ON cfg_object TYPE string;         -- Организации
DEFINE FIELD OVERWRITE syn        ON cfg_object TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE kind       ON cfg_object TYPE string   DEFAULT '';  -- подвид: Валюты, Договоры
DEFINE FIELD OVERWRITE path       ON cfg_object TYPE string   DEFAULT '';  -- Catalogs/Организации.xml
DEFINE FIELD OVERWRITE hash       ON cfg_object TYPE string   DEFAULT '';  -- хеш содержимого модулей: для обновления
DEFINE FIELD OVERWRITE props      ON cfg_object TYPE string   DEFAULT '';  -- JSON ключевых свойств метаданных (Иерархия, Владельцы, ВидРегистра...)
DEFINE FIELD OVERWRITE in_count   ON cfg_object TYPE int      DEFAULT 0;
DEFINE FIELD OVERWRITE out_count  ON cfg_object TYPE int      DEFAULT 0;
DEFINE FIELD OVERWRITE modules    ON cfg_object TYPE int      DEFAULT 0;   -- модулей в конфигурации
DEFINE FIELD OVERWRITE defined    ON cfg_object TYPE int      DEFAULT 0;   -- объявлено методов
DEFINE FIELD OVERWRITE calls      ON cfg_object TYPE int      DEFAULT 0;   -- мест вызова в модулях
DEFINE INDEX OVERWRITE cfg_object_key ON cfg_object FIELDS key UNIQUE;
DEFINE INDEX OVERWRITE cfg_object_name ON cfg_object FIELDS name;
DEFINE INDEX OVERWRITE cfg_object_type ON cfg_object FIELDS type;

-- Ссылка одного объекта на другой: реквизит, измерение, ресурс, табличная часть.
--
-- Проверено на 3.3.0: -> / <- / <-> РАБОТАЮТ на TYPE RELATION таблицах.
-- Ранее считалось, что не работают — это было ошибкой (тестирование на 3.3.0 подтвердило).
-- Нативный обход быстрее подзапросов в 136 раз для 2-шагового обхода.
DEFINE TABLE OVERWRITE cfg_ref TYPE RELATION IN cfg_object OUT cfg_object SCHEMAFULL;
DEFINE FIELD OVERWRITE via  ON cfg_ref TYPE string;   -- Реквизит | Измерение | Ресурс | ТабличнаяЧасть
DEFINE FIELD OVERWRITE name ON cfg_ref TYPE string;   -- имя реквизита
DEFINE INDEX OVERWRITE cfg_ref_in   ON cfg_ref FIELDS in;
DEFINE INDEX OVERWRITE cfg_ref_out  ON cfg_ref FIELDS out;
DEFINE INDEX OVERWRITE cfg_ref_via  ON cfg_ref FIELDS via;

-- Использование: объект вызывает метод другого объекта.
--
-- Отдельная таблица, а не ещё одна разновидность cfg_ref, потому что ребро
-- здесь значит другое. cfg_ref отвечает на вопрос «какой реквизит связывает
-- эти объекты» и строится по типам реквизитов. cfg_use отвечает на «кто вызывает
-- код этого объекта» и строится по разбору модулей.
--
-- Зачем: без неё 470 общих модулей выглядят одинокими, хотя вызываются
-- отовсюду. Рёбер cfg_ref у них нет и быть не может — у модуля нет реквизитов.
DEFINE TABLE OVERWRITE cfg_use TYPE RELATION IN cfg_object OUT cfg_object SCHEMAFULL;
DEFINE FIELD OVERWRITE via    ON cfg_use TYPE string;   -- имя вызываемого метода
DEFINE FIELD OVERWRITE places ON cfg_use TYPE int;      -- сколько раз вызывается
DEFINE INDEX OVERWRITE cfg_use_in  ON cfg_use FIELDS in;
DEFINE INDEX OVERWRITE cfg_use_out ON cfg_use FIELDS out;

-- Состав объекта: реквизиты, измерения, ресурсы, табличные части, значения
-- перечислений. Без этой таблицы карточку объекта нельзя показать из базы —
-- приходится разбирать XML-выгрузку прямо в веб-сервере, а это сотни
-- мегабайт и две с половиной секунды на первый запрос. Выгрузка нужна только
-- при загрузке: она наполняет базу, дальше читают из базы.
DEFINE TABLE OVERWRITE cfg_member SCHEMAFULL;
DEFINE FIELD OVERWRITE object  ON cfg_member TYPE record<cfg_object>;
DEFINE FIELD OVERWRITE kind    ON cfg_member TYPE string;             -- Реквизит | Измерение | Ресурс | ТабличнаяЧасть | ЗначениеПеречисления
DEFINE FIELD OVERWRITE name    ON cfg_member TYPE string;
DEFINE FIELD OVERWRITE syn     ON cfg_member TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE type    ON cfg_member TYPE string DEFAULT '';  -- СправочникСсылка.Валюты
DEFINE FIELD OVERWRITE comment ON cfg_member TYPE string DEFAULT '';
DEFINE INDEX OVERWRITE cfg_member_object ON cfg_member FIELDS object;
DEFINE INDEX OVERWRITE cfg_member_name   ON cfg_member FIELDS name;

-- События, команды и реквизиты управляемых (Form.xml) и обычных (Form.bin) форм.
DEFINE TABLE OVERWRITE cfg_form_event SCHEMAFULL;
DEFINE FIELD OVERWRITE object  ON cfg_form_event TYPE record<cfg_object>;
DEFINE FIELD OVERWRITE form    ON cfg_form_event TYPE string;
DEFINE FIELD OVERWRITE module  ON cfg_form_event TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE kind    ON cfg_form_event TYPE string;
DEFINE FIELD OVERWRITE element ON cfg_form_event TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE event   ON cfg_form_event TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE handler ON cfg_form_event TYPE string DEFAULT '';
DEFINE INDEX OVERWRITE cfg_form_event_obj     ON cfg_form_event FIELDS object;
DEFINE INDEX OVERWRITE cfg_form_event_handler ON cfg_form_event FIELDS handler;

-- Права ролей (Roles/*/Ext/Rights.xml) и ограничения доступа на уровне записей (RLS).
DEFINE TABLE OVERWRITE cfg_right SCHEMAFULL;
DEFINE FIELD OVERWRITE role        ON cfg_right TYPE record<cfg_object>;
DEFINE FIELD OVERWRITE role_name   ON cfg_right TYPE string;
DEFINE FIELD OVERWRITE object      ON cfg_right TYPE string;
DEFINE FIELD OVERWRITE object_key  ON cfg_right TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE set_for_new ON cfg_right TYPE bool DEFAULT false;
DEFINE FIELD OVERWRITE rights      ON cfg_right TYPE array DEFAULT [];
DEFINE FIELD OVERWRITE rights.*    ON cfg_right TYPE string;
DEFINE FIELD OVERWRITE denied      ON cfg_right TYPE array DEFAULT [];
DEFINE FIELD OVERWRITE denied.*    ON cfg_right TYPE string;
DEFINE FIELD OVERWRITE rls         ON cfg_right TYPE array DEFAULT [];
DEFINE FIELD OVERWRITE rls.*       ON cfg_right TYPE string;
DEFINE INDEX OVERWRITE cfg_right_role   ON cfg_right FIELDS role;
DEFINE INDEX OVERWRITE cfg_right_objkey ON cfg_right FIELDS object_key;

-- ──────────────────────────────── Модули и код ──────────────────────────────

-- Один файл .bsl из выгрузки конфигурации.
DEFINE TABLE OVERWRITE cfg_module SCHEMAFULL;
DEFINE FIELD OVERWRITE path  ON cfg_module TYPE string;                          -- Documents/Заказ/Ext/ObjectModule.bsl
DEFINE FIELD OVERWRITE name  ON cfg_module TYPE string;                          -- ObjectModule.bsl
DEFINE FIELD OVERWRITE kind  ON cfg_module TYPE string;                          -- ObjectModule | ManagerModule | FormModule | CommandModule | RecordSetModule
DEFINE FIELD OVERWRITE owner ON cfg_module TYPE option<record<cfg_object>>;
DEFINE FIELD OVERWRITE hash  ON cfg_module TYPE string DEFAULT '';              -- для точечного обновления
DEFINE INDEX OVERWRITE cfg_module_path ON cfg_module FIELDS path UNIQUE;
DEFINE INDEX OVERWRITE cfg_module_owner ON cfg_module FIELDS owner;

-- Узел метода: одноимённые объявления разных модулей схлопываются в один узел.
-- builtin = true — метод не объявлен в конфигурации, это вызов платформы.
DEFINE TABLE OVERWRITE cfg_method SCHEMAFULL;
DEFINE FIELD OVERWRITE name       ON cfg_method TYPE string;              -- Вставить, СтрНайти
DEFINE FIELD OVERWRITE kind       ON cfg_method TYPE string DEFAULT '';   -- Процедура | Функция
DEFINE FIELD OVERWRITE builtin    ON cfg_method TYPE bool   DEFAULT false;
DEFINE FIELD OVERWRITE calls      ON cfg_method TYPE int    DEFAULT 0;    -- мест вызова во всей конфигурации
DEFINE FIELD OVERWRITE declared   ON cfg_method TYPE int    DEFAULT 0;    -- объявлений в конфигурации
DEFINE FIELD OVERWRITE help       ON cfg_method TYPE option<record<help_doc>> DEFAULT NONE; -- описание в справке
DEFINE FIELD OVERWRITE body       ON cfg_method TYPE string DEFAULT '';  -- тело метода (из очищенного BSL)
DEFINE INDEX OVERWRITE cfg_method_name ON cfg_method FIELDS name UNIQUE;
DEFINE INDEX OVERWRITE cfg_method_help ON cfg_method FIELDS help;
DEFINE ANALYZER OVERWRITE graph1c_ru TOKENIZERS blank FILTERS lowercase;
DEFINE INDEX OVERWRITE cfg_method_body_fts ON cfg_method FIELDS body
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

-- Где объявлен метод: по строке на объявление. Отдельно от узла, потому что
-- одноимённый метод может быть объявлен в нескольких модулях, и карточка
-- показывает все места.
DEFINE TABLE OVERWRITE cfg_declaration SCHEMAFULL;
DEFINE FIELD OVERWRITE method      ON cfg_declaration TYPE record<cfg_method>;
DEFINE FIELD OVERWRITE module      ON cfg_declaration TYPE record<cfg_module>;
DEFINE FIELD OVERWRITE kind        ON cfg_declaration TYPE string;                  -- Процедура | Функция
DEFINE FIELD OVERWRITE line        ON cfg_declaration TYPE int;                     -- номер строки в файле выгрузки
DEFINE FIELD OVERWRITE end_line    ON cfg_declaration TYPE int           DEFAULT 0; -- строка КонецПроцедуры/КонецФункции
DEFINE FIELD OVERWRITE lines       ON cfg_declaration TYPE int           DEFAULT 0; -- размер метода в строках
DEFINE FIELD OVERWRITE export      ON cfg_declaration TYPE bool          DEFAULT false;
DEFINE FIELD OVERWRITE directive   ON cfg_declaration TYPE string        DEFAULT ''; -- &НаСервере и т.д.
DEFINE FIELD OVERWRITE doc_comment ON cfg_declaration TYPE string        DEFAULT ''; -- 1–3 строки комментария над методом
DEFINE FIELD OVERWRITE tasks       ON cfg_declaration TYPE array<string> DEFAULT []; -- метки #задача внутри метода
DEFINE INDEX OVERWRITE cfg_decl_method ON cfg_declaration FIELDS method;
DEFINE INDEX OVERWRITE cfg_decl_module ON cfg_declaration FIELDS module;

-- Место вызова: ребро вызывающий → вызываемый.
--
-- Нативный -> РАБОТАЕТ на TYPE RELATION в 3.3.0 (проверено). Ранее считалось,
-- что не работает — это было ошибкой. Обход: ->cfg_call->cfg_method.
DEFINE TABLE OVERWRITE cfg_call TYPE RELATION IN cfg_method OUT cfg_method SCHEMAFULL;
DEFINE FIELD OVERWRITE line   ON cfg_call TYPE int;                  -- строка вызова
DEFINE FIELD OVERWRITE module ON cfg_call TYPE record<cfg_module>;    -- модуль, где вызвали
DEFINE FIELD OVERWRITE full   ON cfg_call TYPE string;               -- написание вызова: Модуль.Метод
DEFINE INDEX OVERWRITE cfg_call_in     ON cfg_call FIELDS in;
DEFINE INDEX OVERWRITE cfg_call_out    ON cfg_call FIELDS out;
DEFINE INDEX OVERWRITE cfg_call_module ON cfg_call FIELDS module;
-- Составной индекс для быстрого поиска пар (кто вызывает кого)
DEFINE INDEX OVERWRITE cfg_call_pair   ON cfg_call FIELDS in, out;

-- Частоты вызовов: производная величина от cfg_call, пересчитывается при сборке
-- и никогда не пишется руками.
--
-- Замерено на живом сервере, 500 методов и 50 000 рёбер:
--   агрегат на лету, все частоты     213 мс
--   агрегат на лету, 60 строк        196 мс
--   вызовы одного метода              93 мс
--   чтение готовой таблицы, 60 строк  38 мс
--   поиск одного метода               36 мс
-- Разница в пять раз. На реальном объёме — 390 558 рёбер, это в 8 раз больше —
-- агрегат на лету означает ожидание больше секунды на каждый клик.
DEFINE TABLE OVERWRITE cfg_call_freq SCHEMAFULL;
DEFINE FIELD OVERWRITE name   ON cfg_call_freq TYPE string;
DEFINE FIELD OVERWRITE total  ON cfg_call_freq TYPE int;
DEFINE FIELD OVERWRITE method ON cfg_call_freq TYPE record<cfg_method>;
DEFINE INDEX OVERWRITE cfg_call_freq_name ON cfg_call_freq FIELDS name UNIQUE;

-- ──────────────────────────────── Справка платформы ─────────────────────────

-- 53 203 документа из .hbk: 26 510 документов, 22 773 шаблона, 3 838 разделов.
-- Заливается командой help-load из docs.db сборки 1c-mcp-help. К загрузке
-- конфигурации отношения не имеет: update её не трогает, apply не сносит.
DEFINE TABLE OVERWRITE help_doc SCHEMAFULL;
DEFINE FIELD OVERWRITE src     ON help_doc TYPE string;   -- shcntx | 1cv8 | shquery | shlang
DEFINE FIELD OVERWRITE path    ON help_doc TYPE string;
DEFINE FIELD OVERWRITE parent  ON help_doc TYPE string DEFAULT '';   -- родитель в дереве справки
DEFINE FIELD OVERWRITE depth   ON help_doc TYPE int    DEFAULT 0;
DEFINE FIELD OVERWRITE section ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE name    ON help_doc TYPE string;
DEFINE FIELD OVERWRITE title   ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE kind    ON help_doc TYPE string   DEFAULT '';  -- doc | template | categories
DEFINE FIELD OVERWRITE since   ON help_doc TYPE string   DEFAULT '';  -- версия платформы, с которой доступно
DEFINE FIELD OVERWRITE body    ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE kw      ON help_doc TYPE string   DEFAULT '';  -- body + подслова идентификаторов
DEFINE INDEX OVERWRITE help_doc_src    ON help_doc FIELDS src;
DEFINE INDEX OVERWRITE help_doc_path   ON help_doc FIELDS path;
DEFINE INDEX OVERWRITE help_doc_parent ON help_doc FIELDS parent;
DEFINE INDEX OVERWRITE help_doc_name   ON help_doc FIELDS name;

-- Полнотекстовый поиск. Отличия от привычного синтаксиса, все — особенность
-- SurrealDB 3.x, проверено на сервере 3.3.0:
--   * FULLTEXT ANALYZER, а не SEARCH ANALYZER;
--   * один индекс — одно поле, перечисление полей даёт ошибку разбора;
--   * ngram требует пары параметров: ngram(3) — ошибка разбора.
--
-- ngram(3, 3) УБРАН: с ним полнотекстовый поиск не находит ничего. Проверено
-- перебором на двух записях — class+lowercase и blank+lowercase находят, а
-- class+lowercase,ngram(3,3) и blank+lowercase,ngram(3,3) возвращают пусто при
-- status OK. Индексы были объявлены, но не работали, и это было молча.
-- Горбатые комбинации токенизатор не делит — за них отвечает колонка kw.
DEFINE ANALYZER OVERWRITE graph1c_ru TOKENIZERS blank FILTERS lowercase;
DEFINE INDEX OVERWRITE help_doc_name_fts  ON help_doc FIELDS name  FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE help_doc_title_fts ON help_doc FIELDS title FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE help_doc_kw_fts    ON help_doc FIELDS kw    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE help_doc_body_fts  ON help_doc FIELDS body  FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

-- Псевдонимы: resolve() находит по полному имени, синониму и хвосту после точки.
-- Сюда же ведут имена методов платформы: member — имя метода, doc — документ,
-- который его описывает. Один документ описывают несколько псевдонимов (с пустым
-- base и с base «Глобальный контекст»), а одно имя — несколько документов:
-- «ПриОткрытии» есть и у Формы, и у ФормыКлиентскогоПриложения.
DEFINE TABLE OVERWRITE cfg_alias SCHEMAFULL;
DEFINE FIELD OVERWRITE space  ON cfg_alias TYPE string;   -- platform | config
DEFINE FIELD OVERWRITE name   ON cfg_alias TYPE string;
DEFINE FIELD OVERWRITE base   ON cfg_alias TYPE string DEFAULT '';  -- хозяин: Форма, Глобальный контекст
DEFINE FIELD OVERWRITE member ON cfg_alias TYPE string DEFAULT '';  -- имя метода внутри хозяина
DEFINE FIELD OVERWRITE title  ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE path   ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE src    ON cfg_alias TYPE string DEFAULT '';  -- корпус: shcntx_ru, shquery_ru
DEFINE FIELD OVERWRITE since  ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE doc    ON cfg_alias TYPE option<record<help_doc>> DEFAULT NONE;
DEFINE INDEX OVERWRITE cfg_alias_name   ON cfg_alias FIELDS name;
DEFINE INDEX OVERWRITE cfg_alias_base   ON cfg_alias FIELDS base;
DEFINE INDEX OVERWRITE cfg_alias_member ON cfg_alias FIELDS member;
DEFINE INDEX OVERWRITE cfg_alias_space  ON cfg_alias FIELDS space;
DEFINE INDEX OVERWRITE cfg_alias_doc    ON cfg_alias FIELDS doc;

-- ─────────────────────────────────── Служебное ───────────────────────────────

DEFINE TABLE OVERWRITE cfg_meta SCHEMAFULL;
DEFINE FIELD OVERWRITE k ON cfg_meta TYPE string;
DEFINE FIELD OVERWRITE v ON cfg_meta TYPE string;
DEFINE INDEX OVERWRITE cfg_meta_k ON cfg_meta FIELDS k UNIQUE;

-- ─────────────────────── Глава 8 «Работа с запросами» ────────────────────────
--
-- Методика из документации 8.3.16, которой нет в корпусе справки: там только
-- грамматика (128 документов), а здесь — классы таблиц, виртуальные поля,
-- работа с временными таблицами и пакетными запросами.
--
-- Источник — один HTML-файл в корне проекта, кодировка windows-1251.
-- Загружается командой guide-load, apply её не сносит.
DEFINE TABLE OVERWRITE cfg_query_doc SCHEMAFULL;
DEFINE FIELD OVERWRITE id         ON cfg_query_doc TYPE string;   -- 8.4.9.1.2
DEFINE FIELD OVERWRITE number     ON cfg_query_doc TYPE string;   -- 8.4.9.1.2.
DEFINE FIELD OVERWRITE title      ON cfg_query_doc TYPE string;
DEFINE FIELD OVERWRITE depth      ON cfg_query_doc TYPE int;      -- 1..5
DEFINE FIELD OVERWRITE parent     ON cfg_query_doc TYPE option<record<cfg_query_doc>>;
DEFINE FIELD OVERWRITE body       ON cfg_query_doc TYPE string;   -- текст раздела
DEFINE FIELD OVERWRITE code       ON cfg_query_doc TYPE string DEFAULT '';  -- примеры через \n%%%\n
DEFINE FIELD OVERWRITE code_count ON cfg_query_doc TYPE int DEFAULT 0;
DEFINE FIELD OVERWRITE words      ON cfg_query_doc TYPE int DEFAULT 0;
-- Связь с грамматикой: если раздел документирует то же, что и документ справки,
-- ставится ссылка — агент видит оба описания сразу.
DEFINE FIELD OVERWRITE ref        ON cfg_query_doc TYPE option<record<help_doc>>;
-- По одному индексу на поле: в 3.3.0 FULLTEXT-индекс обслуживает ровно одну
-- колонку, и FIELDS title, body, code падает с «Expected one column».
DEFINE INDEX OVERWRITE cfg_query_doc_title_fts ON cfg_query_doc FIELDS title
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE cfg_query_doc_body_fts  ON cfg_query_doc FIELDS body
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE cfg_query_doc_code_fts  ON cfg_query_doc FIELDS code
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

-- ─────────────────────── Рабочие запросы конфигурации ────────────────────────
--
-- 10 056 текстов запросов из .bsl выгрузки. Это корпус рекомендаций: справка
-- описывает грамматику, а здесь — то, как запросы пишут в этой конфигурации.
-- Загружается командой queries-load, apply её не сносит.
DEFINE TABLE OVERWRITE cfg_query_text SCHEMAFULL;
DEFINE FIELD OVERWRITE id       ON cfg_query_text TYPE string;   -- путь:строка
DEFINE FIELD OVERWRITE module   ON cfg_query_text TYPE string;   -- Documents/Заказ/Ext/ObjectModule.bsl
DEFINE FIELD OVERWRITE line     ON cfg_query_text TYPE int;      -- строка начала запроса
DEFINE FIELD OVERWRITE text     ON cfg_query_text TYPE string;   -- текст запроса
DEFINE FIELD OVERWRITE lines    ON cfg_query_text TYPE int;      -- строк в тексте
DEFINE FIELD OVERWRITE chars    ON cfg_query_text TYPE int;      -- символов в тексте
DEFINE FIELD OVERWRITE has_temp ON cfg_query_text TYPE bool DEFAULT false;  -- ПОМЕСТИТЬ
DEFINE FIELD OVERWRITE has_sub  ON cfg_query_text TYPE bool DEFAULT false;  -- вложенный запрос
DEFINE FIELD OVERWRITE has_uni  ON cfg_query_text TYPE bool DEFAULT false;  -- ОБЪЕДИНИТЬ
-- Текст собран конкатенацией: «Документ.» + ИмяТаблицы. Имена таблиц в нём
-- потеряны, поэтому такие записи помечены и не годятся для поиска примеров.
DEFINE FIELD OVERWRITE assembled ON cfg_query_text TYPE bool DEFAULT false;
-- Таблицы-источники, которые использует запрос: Справочник.Товары,
-- РегистрНакопления.ТоварыВРезервеНаСкладах.Остатки и т. п.
DEFINE FIELD OVERWRITE tables   ON cfg_query_text TYPE array<string> DEFAULT [];
-- Источник запроса: bsl (из .bsl) или skd (из схемы компоновки данных Template.xml).
DEFINE FIELD OVERWRITE source   ON cfg_query_text TYPE string DEFAULT 'bsl';
-- Связь с объектом-владельцем (для обоих источников bsl и skd).
DEFINE FIELD OVERWRITE owner    ON cfg_query_text TYPE option<record<cfg_object>> DEFAULT NONE;
-- Связь с модулем-владельцем: идентификатор cfg_module совпадает с путём,
-- поэтому связь точная и ищется обычным выбором.
DEFINE FIELD OVERWRITE mod      ON cfg_query_text TYPE option<record<cfg_module>>;
DEFINE INDEX OVERWRITE cfg_query_text_module ON cfg_query_text FIELDS module;
DEFINE INDEX OVERWRITE cfg_query_text_owner  ON cfg_query_text FIELDS owner;
DEFINE INDEX OVERWRITE cfg_query_text_tables ON cfg_query_text FIELDS tables;
-- tables — массив имён таблиц, FULLTEXT по нему не строится: поиск по нему
-- идёт предикатом tables CONTAINS, а полнотекст — только по тексту запроса.
DEFINE INDEX OVERWRITE cfg_query_text_text_fts ON cfg_query_text FIELDS text
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
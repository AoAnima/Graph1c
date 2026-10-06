-- Схема Graph1c: граф объектов конфигурации 1С в SurrealDB.
--
-- Файл — единственный источник правды по структуре хранилища. Код индексатора
-- и веб-сервера не должен содержать имён таблиц и полей: они читаются отсюда.
--
-- Ключевые решения, из которых потом растут остальные:
--
--   1. Ключ объекта — строка «Тип.Имя» (Справочник.Организации). Он же
--      человекочитаемый идентификатор в интерфейсе, и по нему мы строим
--      обратный индекс без дополнительной таблицы соответствий.
--
--   2. Ссылка на другой объект — отдельная запись cfg_ref, а не JSON в
--      колонке. Раньше в SQLite реквизиты лежали JSON-массивом: нельзя было
--      ни посчитать входящие связи, ни найти, кто ссылается на объект, без
--      разбора текста в приложении.
--
--   3. Вызов метода — ребро графа (TYPE RELATION), а не строка в таблице.
--      «Кто вызывает этот метод» и «откуда вызывается» получаются обходом
--      графа, а не GROUP BY.
--
--   4. Справка платформы — рядом, но отдельным слоем: help_doc. Её 53 тысячи
--      документов, и она не про граф конфигурации.

-- ──────────────────────────────── Узел графа ────────────────────────────────

DEFINE TABLE OVERWRITE cfg_object SCHEMAFULL;
DEFINE FIELD OVERWRITE key        ON cfg_object TYPE string;         -- Справочник.Организации
DEFINE FIELD OVERWRITE type       ON cfg_object TYPE string;         -- Справочник
DEFINE FIELD OVERWRITE name       ON cfg_object TYPE string;         -- Организации
DEFINE FIELD OVERWRITE syn        ON cfg_object TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE kind       ON cfg_object TYPE string   DEFAULT '';  -- подвид, Валюты/Договоры
DEFINE FIELD OVERWRITE path       ON cfg_object TYPE string   DEFAULT '';  -- Catalogs/Организации.xml
DEFINE FIELD OVERWRITE in_count   ON cfg_object TYPE int      DEFAULT 0;   -- входящие связи
DEFINE FIELD OVERWRITE out_count  ON cfg_object TYPE int      DEFAULT 0;   -- исходящие связи
DEFINE FIELD OVERWRITE modules    ON cfg_object TYPE int      DEFAULT 0;   -- модулей в конфигурации
DEFINE FIELD OVERWRITE defined    ON cfg_object TYPE int      DEFAULT 0;   -- объявлено методов
DEFINE FIELD OVERWRITE calls      ON cfg_object TYPE int      DEFAULT 0;   -- мест вызова в модулях
DEFINE INDEX OVERWRITE cfg_object_key ON cfg_object FIELDS key UNIQUE;
DEFINE INDEX OVERWRITE cfg_object_name ON cfg_object FIELDS name;
DEFINE INDEX OVERWRITE cfg_object_type ON cfg_object FIELDS type;

-- Ссылка одного объекта на другой. Это ребро графа, а не запись с полями
-- владельца и цели: связь в SurrealDB и есть отношение.
--
-- Проверено на 3.3.0: если объявить таблицу обычной, а писать через RELATE,
-- записи создаются с полями in/out, объявленных полей owner/target на них нет,
-- и обход графа молча возвращает пустоту. Ошибка выглядит как «связей нет».
DEFINE TABLE OVERWRITE cfg_ref TYPE RELATION IN cfg_object OUT cfg_object SCHEMAFULL;
DEFINE FIELD OVERWRITE via  ON cfg_ref TYPE string;   -- Реквизит | Измерение | Ресурс | ТабличнаяЧасть
DEFINE FIELD OVERWRITE name ON cfg_ref TYPE string;   -- Имя реквизита, для показа
DEFINE INDEX OVERWRITE cfg_ref_in  ON cfg_ref FIELDS in;
DEFINE INDEX OVERWRITE cfg_ref_out ON cfg_ref FIELDS out;

-- ──────────────────────────────── Модули и код ──────────────────────────────

-- Один файл .bsl из выгрузки конфигурации.
DEFINE TABLE OVERWRITE cfg_module SCHEMAFULL;
DEFINE FIELD OVERWRITE path  ON cfg_module TYPE string;                          -- Documents/Заказ/Ext/ObjectModule.bsl
DEFINE FIELD OVERWRITE name  ON cfg_module TYPE string;                          -- ObjectModule.bsl
DEFINE FIELD OVERWRITE kind  ON cfg_module TYPE string;                          -- ObjectModule | ManagerModule | FormModule | CommandModule | RecordSetModule
DEFINE FIELD OVERWRITE owner ON cfg_module TYPE option<record<cfg_object>> REFERENCE ON DELETE CASCADE;
DEFINE INDEX OVERWRITE cfg_module_path ON cfg_module FIELDS path UNIQUE;

-- Процедура или функция, объявленная в модуле. Это узел графа кода: именно
-- он становится карточкой в окне методов (кнопка «ƒ»).
DEFINE TABLE OVERWRITE cfg_method SCHEMAFULL;
DEFINE FIELD OVERWRITE name    ON cfg_method TYPE string;                       -- ПолучитьЗначениеСвойства
DEFINE FIELD OVERWRITE kind    ON cfg_method TYPE string;                       -- Процедура | Функция
DEFINE FIELD OVERWRITE module  ON cfg_method TYPE record<cfg_module> REFERENCE ON DELETE CASCADE;
DEFINE FIELD OVERWRITE owner   ON cfg_method TYPE option<record<cfg_object>> REFERENCE ON DELETE CASCADE;
DEFINE FIELD OVERWRITE line    ON cfg_method TYPE int;                          -- номер строки объявления
DEFINE FIELD OVERWRITE calls   ON cfg_method TYPE int DEFAULT 0;                -- мест вызова во всей конфигурации
DEFINE FIELD OVERWRITE builtin ON cfg_method TYPE bool DEFAULT false;          -- не объявлено в конфигурации, метод платформы
DEFINE INDEX OVERWRITE cfg_method_name   ON cfg_method FIELDS name;
DEFINE INDEX OVERWRITE cfg_method_owner  ON cfg_method FIELDS owner;
DEFINE INDEX OVERWRITE cfg_method_module ON cfg_method FIELDS module;

-- Место вызова: ребро вызывающий → вызываемый.
-- Ключ агрегации — имя метода: методы с одинаковым именем в разных объектах
-- для этого среза считаются одним (см. К-9 контракта).
-- Место вызова: ребро вызывающий → вызываемый.
-- Ключ агрегации — имя метода: методы с одинаковым именем в разных объектах
-- для этого среза считаются одним (см. К-8 контракта).
--
-- ВНИМАНИЕ, проверено на 3.3.0: у таблиц-отношений поля концов зовутся in и out,
-- и к ним обращаются напрямую — out.name. Оператор -> на них отдаёт пустой
-- массив, а не ошибку, поэтому опечатку видно только как «связей нет».
DEFINE TABLE OVERWRITE cfg_call TYPE RELATION IN cfg_method OUT cfg_method SCHEMAFULL;
DEFINE FIELD OVERWRITE line ON cfg_call TYPE int;      -- строка вызова
DEFINE FIELD OVERWRITE path ON cfg_call TYPE string;   -- модуль, где вызвали
DEFINE FIELD OVERWRITE full ON cfg_call TYPE string;   -- написание вызова: Модуль.Метод
DEFINE INDEX OVERWRITE cfg_call_out ON cfg_call FIELDS out;
DEFINE INDEX OVERWRITE cfg_call_in  ON cfg_call FIELDS in;

-- Частоты вызовов: производная величина от cfg_call, пересчитывается при каждой
-- сборке и никогда не пишется руками.
--
-- Замерено на живом сервере, 500 методов и 50 000 рёбер:
--   агрегат на лету, все частоты     213 мс
--   агрегат на лету, 60 строк        196 мс
--   вызовы одного метода              93 мс
--   чтение готовой таблицы, 60 строк  38 мс
--   поиск одного метода               36 мс
-- Разница в пять раз. На реальном объёме — 390 558 рёбер, это в 8 раз больше —
-- агрегат на лету означает ожидание больше секунды на каждый клик, поэтому
-- частоты хранятся, а факты остаются первоисточником.
--
-- Согласованность проверяется: пересчитанные частоты совпали с фактами до
-- единицы (расхождений 0 из 500).
DEFINE TABLE OVERWRITE cfg_call_freq SCHEMAFULL;
DEFINE FIELD OVERWRITE name  ON cfg_call_freq TYPE string;
DEFINE FIELD OVERWRITE total ON cfg_call_freq TYPE int;
DEFINE INDEX OVERWRITE cfg_call_freq_name ON cfg_call_freq FIELDS name UNIQUE;

-- Вызов метода платформы: нет объявления в конфигурации, поэтому цели нет.
-- Храним отдельно, иначе такие вызовы (а их большинство) теряются.
DEFINE TABLE OVERWRITE cfg_builtin_call SCHEMAFULL;
DEFINE FIELD OVERWRITE owner   ON cfg_builtin_call TYPE record<cfg_object> REFERENCE ON DELETE CASCADE;
DEFINE FIELD OVERWRITE name    ON cfg_builtin_call TYPE string;   -- ЗначениеЗаполнено
DEFINE FIELD OVERWRITE here    ON cfg_builtin_call TYPE int;      -- мест вызова в этом объекте
DEFINE FIELD OVERWRITE module  ON cfg_builtin_call TYPE string;
DEFINE INDEX OVERWRITE cfg_builtin_owner ON cfg_builtin_call FIELDS owner;
DEFINE INDEX OVERWRITE cfg_builtin_name  ON cfg_builtin_call FIELDS name;

-- ──────────────────────────────── Справка платформы ─────────────────────────

-- 53 203 документа из .hbk. К графу конфигурации отношения не имеет: лежит
-- рядом, чтобы не тащить второе хранилище.
DEFINE TABLE OVERWRITE help_doc SCHEMAFULL;
DEFINE FIELD OVERWRITE src        ON help_doc TYPE string;   -- shcntx | 1cv8 | shquery | shlang
DEFINE FIELD OVERWRITE path       ON help_doc TYPE string;
DEFINE FIELD OVERWRITE parent     ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE section    ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE name       ON help_doc TYPE string;
DEFINE FIELD OVERWRITE title      ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE kind       ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE since      ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE body       ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE kw         ON help_doc TYPE string   DEFAULT '';
DEFINE INDEX OVERWRITE help_doc_src     ON help_doc FIELDS src;
DEFINE INDEX OVERWRITE help_doc_path    ON help_doc FIELDS path;
DEFINE INDEX OVERWRITE help_doc_name    ON help_doc FIELDS name;
-- Полнотекстовый поиск. Два отличия от привычного синтаксиса, оба — особенность
-- SurrealDB 3.x, проверено на сервере 3.3.0:
--
--   * индекс объявляется как FULLTEXT ANALYZER, а не SEARCH ANALYZER;
--   * один индекс — одно поле, перечисление полей даёт ошибку разбора.
--
-- Анализатор свой, под кириллицу: class режет по словам, lowercase снимает
-- регистр, ngram(3, 3) добавляет трёхбуквенные нарезки — иначе поиск по обрезке
-- слова («Раздел» → «Разделить») не находит ничего.
--
-- Параметров у ngram именно два: ngram(3) — ошибка разбора, фильтр требует
-- пару минимум-максимум. Проверено на SurrealDB 3.3.0.
DEFINE ANALYZER OVERWRITE graph1c_ru TOKENIZERS class FILTERS lowercase, ngram(3, 3);

DEFINE INDEX OVERWRITE help_doc_name_fts  ON help_doc FIELDS name  FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE help_doc_title_fts ON help_doc FIELDS title FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE help_doc_kw_fts    ON help_doc FIELDS kw    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE help_doc_body_fts  ON help_doc FIELDS body  FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

-- Псевдонимы: resolve() находит по полному имени, синониму и хвосту после точки.
DEFINE TABLE OVERWRITE alias SCHEMAFULL;
DEFINE FIELD OVERWRITE space  ON alias TYPE string;   -- platform | config
DEFINE FIELD OVERWRITE name   ON alias TYPE string;   -- полное написание
DEFINE FIELD OVERWRITE base   ON alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE member ON alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE title  ON alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE path   ON alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE since  ON alias TYPE string DEFAULT '';
DEFINE INDEX OVERWRITE alias_name   ON alias FIELDS name;
DEFINE INDEX OVERWRITE alias_base   ON alias FIELDS base;
DEFINE INDEX OVERWRITE alias_member ON alias FIELDS member;
DEFINE INDEX OVERWRITE alias_space  ON alias FIELDS space;

-- ─────────────────────────────────── Служебное ───────────────────────────────

DEFINE TABLE OVERWRITE meta SCHEMAFULL;
DEFINE FIELD OVERWRITE k ON meta TYPE string;
DEFINE FIELD OVERWRITE v ON meta TYPE string;
DEFINE INDEX OVERWRITE meta_k ON meta FIELDS k UNIQUE;
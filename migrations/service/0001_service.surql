-- Сервисная часть схемы Graph1c: справка платформы, псевдонимы и
-- справочник главы 8. Живёт только в служебной базе graph1c/graph1c и не
-- привязана к конфигурациям.
--
-- Миграция идемпотентна: IF NOT EXISTS не пересоздаёт таблицы и не трогает
-- уже загруженные данные. Версия и контрольная сумма фиксируются в cfg_meta
-- после успешного применения.

-- Полнотекстовый анализатор. Объявляется один раз на базу.
DEFINE ANALYZER IF NOT EXISTS graph1c_ru TOKENIZERS blank FILTERS lowercase;

-- ─────────────────────────────────── Служебное ───────────────────────────────

DEFINE TABLE IF NOT EXISTS cfg_meta SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS k ON cfg_meta TYPE string;
DEFINE FIELD IF NOT EXISTS v ON cfg_meta TYPE string;
DEFINE INDEX IF NOT EXISTS cfg_meta_k ON cfg_meta FIELDS k UNIQUE;

-- ──────────────────────────────── Справка платформы ─────────────────────────

-- 53 203 документа из .hbk: 26 510 документов, 22 773 шаблона, 3 838 разделов.
-- Заливается командой help-build из docs.db сборки 1c-mcp-help. К загрузке
-- конфигурации отношения не имеет: update её не трогает, apply не сносит.
DEFINE TABLE IF NOT EXISTS help_doc SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS src     ON help_doc TYPE string;   -- shcntx | 1cv8 | shquery | shlang
DEFINE FIELD IF NOT EXISTS path    ON help_doc TYPE string;
DEFINE FIELD IF NOT EXISTS parent  ON help_doc TYPE string DEFAULT '';   -- родитель в дереве справки
DEFINE FIELD IF NOT EXISTS depth   ON help_doc TYPE int    DEFAULT 0;
DEFINE FIELD IF NOT EXISTS section ON help_doc TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS name    ON help_doc TYPE string;
DEFINE FIELD IF NOT EXISTS title   ON help_doc TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS kind    ON help_doc TYPE string DEFAULT '';  -- doc | template | categories
DEFINE FIELD IF NOT EXISTS since   ON help_doc TYPE string DEFAULT '';  -- версия платформы, с которой доступно
DEFINE FIELD IF NOT EXISTS body    ON help_doc TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS kw      ON help_doc TYPE string DEFAULT '';  -- body + подслова идентификаторов
DEFINE INDEX IF NOT EXISTS help_doc_src    ON help_doc FIELDS src;
DEFINE INDEX IF NOT EXISTS help_doc_path   ON help_doc FIELDS path;
DEFINE INDEX IF NOT EXISTS help_doc_parent ON help_doc FIELDS parent;
DEFINE INDEX IF NOT EXISTS help_doc_name   ON help_doc FIELDS name;

-- Полнотекстовый поиск. Отличия от привычного синтаксиса, все — особенность
-- SurrealDB 3.x, проверено на сервере 3.3.0:
--   * FULLTEXT ANALYZER, а не SEARCH ANALYZER;
--   * один индекс — одно поле, перечисление полей даёт ошибку разбора;
--   * ngram требует пары параметров: ngram(3) — ошибка разбора.
--
-- ngram(3, 3) УБРАН: с ним полнотекстовый поиск не находит ничего.
DEFINE INDEX IF NOT EXISTS help_doc_name_fts  ON help_doc FIELDS name  FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX IF NOT EXISTS help_doc_title_fts ON help_doc FIELDS title FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX IF NOT EXISTS help_doc_kw_fts    ON help_doc FIELDS kw    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX IF NOT EXISTS help_doc_body_fts  ON help_doc FIELDS body  FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

-- Псевдонимы: resolve() находит по полному имени, синониму и хвосту после точки.
-- Сюда же ведут имена методов платформы: member — имя метода, doc — документ,
-- который его описывает.
DEFINE TABLE IF NOT EXISTS cfg_alias SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS space  ON cfg_alias TYPE string;   -- platform | config
DEFINE FIELD IF NOT EXISTS name   ON cfg_alias TYPE string;
DEFINE FIELD IF NOT EXISTS base   ON cfg_alias TYPE string DEFAULT '';  -- хозяин: Форма, Глобальный контекст
DEFINE FIELD IF NOT EXISTS member ON cfg_alias TYPE string DEFAULT '';  -- имя метода внутри хозяина
DEFINE FIELD IF NOT EXISTS title  ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS path   ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS src    ON cfg_alias TYPE string DEFAULT '';  -- корпус: shcntx_ru, shquery_ru
DEFINE FIELD IF NOT EXISTS since  ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD IF NOT EXISTS doc    ON cfg_alias TYPE option<record<help_doc>> DEFAULT NONE;
DEFINE INDEX IF NOT EXISTS cfg_alias_name   ON cfg_alias FIELDS name;
DEFINE INDEX IF NOT EXISTS cfg_alias_base   ON cfg_alias FIELDS base;
DEFINE INDEX IF NOT EXISTS cfg_alias_member ON cfg_alias FIELDS member;
DEFINE INDEX IF NOT EXISTS cfg_alias_space  ON cfg_alias FIELDS space;
DEFINE INDEX IF NOT EXISTS cfg_alias_doc    ON cfg_alias FIELDS doc;

-- ─────────────────────── Глава 8 «Работа с запросами» ────────────────────────
--
-- Методика из документации 8.3.16, которой нет в корпусе справки: там только
-- грамматика (128 документов), а здесь — классы таблиц, виртуальные поля,
-- работа с временными таблицами и пакетными запросами.
--
-- Источник — один HTML-файл в корне проекта, кодировка windows-1251.
-- Загружается командой guide-load, apply её не сносит.
DEFINE TABLE IF NOT EXISTS cfg_query_doc SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS id         ON cfg_query_doc TYPE string;   -- 8.4.9.1.2
DEFINE FIELD IF NOT EXISTS number     ON cfg_query_doc TYPE string;   -- 8.4.9.1.2.
DEFINE FIELD IF NOT EXISTS title      ON cfg_query_doc TYPE string;
DEFINE FIELD IF NOT EXISTS depth      ON cfg_query_doc TYPE int;      -- 1..5
DEFINE FIELD IF NOT EXISTS parent     ON cfg_query_doc TYPE option<record<cfg_query_doc>>;
DEFINE FIELD IF NOT EXISTS body       ON cfg_query_doc TYPE string;   -- текст раздела
DEFINE FIELD IF NOT EXISTS code       ON cfg_query_doc TYPE string DEFAULT '';  -- примеры через \n%%%\n
DEFINE FIELD IF NOT EXISTS code_count ON cfg_query_doc TYPE int DEFAULT 0;
DEFINE FIELD IF NOT EXISTS words      ON cfg_query_doc TYPE int DEFAULT 0;
-- Связь с грамматикой: если раздел документирует то же, что и документ справки,
-- ставится ссылка — агент видит оба описания сразу.
DEFINE FIELD IF NOT EXISTS ref        ON cfg_query_doc TYPE option<record<help_doc>>;
-- По одному индексу на поле: в 3.3.0 FULLTEXT-индекс обслуживает ровно одну
-- колонку, и FIELDS title, body, code падает с «Expected one column».
DEFINE INDEX IF NOT EXISTS cfg_query_doc_title_fts ON cfg_query_doc FIELDS title
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX IF NOT EXISTS cfg_query_doc_body_fts  ON cfg_query_doc FIELDS body
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX IF NOT EXISTS cfg_query_doc_code_fts  ON cfg_query_doc FIELDS code
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

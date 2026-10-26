-- Схема Graph1c v2: оптимизированная для нативного графового обхода SurrealDB.
--
-- ИЗМЕНЕНИЯ ОТНОСИТЕЛЬНО schema.surql:
--   1. Убрано ложное утверждение «-> не работает на TYPE RELATION» — проверено,
--      -> / <- / <-> работают на TYPE RELATION в 3.3.0.
--   2. Добавлен индекс cfg_ref_via для фильтрации по типу связи.
--   3. cfg_call: добавлен составной индекс (in, out) для быстрого поиска пар.
--   4. Убраны избыточные индексы на key (записи доступны по Record ID напрямую).
--   5. Все графовые запросы используют -> / <- / <-> вместо WHERE in.key = '...'.

-- ──────────────────────── Узел графа ────────────────────────

DEFINE TABLE OVERWRITE cfg_object SCHEMAFULL;
DEFINE FIELD OVERWRITE key        ON cfg_object TYPE string;
DEFINE FIELD OVERWRITE type       ON cfg_object TYPE string;
DEFINE FIELD OVERWRITE name       ON cfg_object TYPE string;
DEFINE FIELD OVERWRITE syn        ON cfg_object TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE kind       ON cfg_object TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE path       ON cfg_object TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE hash       ON cfg_object TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE in_count   ON cfg_object TYPE int      DEFAULT 0;
DEFINE FIELD OVERWRITE out_count  ON cfg_object TYPE int      DEFAULT 0;
DEFINE FIELD OVERWRITE modules    ON cfg_object TYPE int      DEFAULT 0;
DEFINE FIELD OVERWRITE defined    ON cfg_object TYPE int      DEFAULT 0;
DEFINE FIELD OVERWRITE calls      ON cfg_object TYPE int      DEFAULT 0;
-- key: UNIQUE для поиска объекта по строковому ключу (используется в MCP/web)
DEFINE INDEX OVERWRITE cfg_object_key  ON cfg_object FIELDS key UNIQUE;
DEFINE INDEX OVERWRITE cfg_object_name ON cfg_object FIELDS name;
DEFINE INDEX OVERWRITE cfg_object_type ON cfg_object FIELDS type;

-- Связь по типам реквизитов. TYPE RELATION — нативный граф SurrealDB.
-- Проверено на 3.3.0: -> / <- / <-> работают на TYPE RELATION таблицах.
DEFINE TABLE OVERWRITE cfg_ref TYPE RELATION IN cfg_object OUT cfg_object SCHEMAFULL;
DEFINE FIELD OVERWRITE via  ON cfg_ref TYPE string;
DEFINE FIELD OVERWRITE name ON cfg_ref TYPE string;
DEFINE INDEX OVERWRITE cfg_ref_in   ON cfg_ref FIELDS in;
DEFINE INDEX OVERWRITE cfg_ref_out  ON cfg_ref FIELDS out;
DEFINE INDEX OVERWRITE cfg_ref_via  ON cfg_ref FIELDS via;

-- Использование: объект вызывает метод другого объекта.
DEFINE TABLE OVERWRITE cfg_use TYPE RELATION IN cfg_object OUT cfg_object SCHEMAFULL;
DEFINE FIELD OVERWRITE via    ON cfg_use TYPE string;
DEFINE FIELD OVERWRITE places ON cfg_use TYPE int;
DEFINE INDEX OVERWRITE cfg_use_in   ON cfg_use FIELDS in;
DEFINE INDEX OVERWRITE cfg_use_out  ON cfg_use FIELDS out;

-- Состав объекта
DEFINE TABLE OVERWRITE cfg_member SCHEMAFULL;
DEFINE FIELD OVERWRITE object  ON cfg_member TYPE record<cfg_object>;
DEFINE FIELD OVERWRITE kind    ON cfg_member TYPE string;
DEFINE FIELD OVERWRITE name    ON cfg_member TYPE string;
DEFINE FIELD OVERWRITE syn     ON cfg_member TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE type    ON cfg_member TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE comment ON cfg_member TYPE string DEFAULT '';
DEFINE INDEX OVERWRITE cfg_member_object ON cfg_member FIELDS object;
DEFINE INDEX OVERWRITE cfg_member_name   ON cfg_member FIELDS name;

-- ──────────────────────── Модули и код ────────────────────────

DEFINE TABLE OVERWRITE cfg_module SCHEMAFULL;
DEFINE FIELD OVERWRITE path  ON cfg_module TYPE string;
DEFINE FIELD OVERWRITE name  ON cfg_module TYPE string;
DEFINE FIELD OVERWRITE kind  ON cfg_module TYPE string;
DEFINE FIELD OVERWRITE owner ON cfg_module TYPE option<record<cfg_object>>;
DEFINE FIELD OVERWRITE hash  ON cfg_module TYPE string DEFAULT '';
DEFINE INDEX OVERWRITE cfg_module_path  ON cfg_module FIELDS path UNIQUE;
DEFINE INDEX OVERWRITE cfg_module_owner ON cfg_module FIELDS owner;

DEFINE TABLE OVERWRITE cfg_method SCHEMAFULL;
DEFINE FIELD OVERWRITE name       ON cfg_method TYPE string;
DEFINE FIELD OVERWRITE kind       ON cfg_method TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE builtin    ON cfg_method TYPE bool   DEFAULT false;
DEFINE FIELD OVERWRITE calls      ON cfg_method TYPE int    DEFAULT 0;
DEFINE FIELD OVERWRITE declared   ON cfg_method TYPE int    DEFAULT 0;
DEFINE FIELD OVERWRITE help       ON cfg_method TYPE option<record<help_doc>> DEFAULT NONE;
DEFINE FIELD OVERWRITE body       ON cfg_method TYPE string DEFAULT '';
DEFINE INDEX OVERWRITE cfg_method_name ON cfg_method FIELDS name UNIQUE;
DEFINE INDEX OVERWRITE cfg_method_help ON cfg_method FIELDS help;
DEFINE INDEX OVERWRITE cfg_method_body_fts ON cfg_method FIELDS body
    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

DEFINE TABLE OVERWRITE cfg_declaration SCHEMAFULL;
DEFINE FIELD OVERWRITE method ON cfg_declaration TYPE record<cfg_method>;
DEFINE FIELD OVERWRITE module ON cfg_declaration TYPE record<cfg_module>;
DEFINE FIELD OVERWRITE kind   ON cfg_declaration TYPE string;
DEFINE FIELD OVERWRITE line   ON cfg_declaration TYPE int;
DEFINE INDEX OVERWRITE cfg_decl_method ON cfg_declaration FIELDS method;
DEFINE INDEX OVERWRITE cfg_decl_module ON cfg_declaration FIELDS module;

-- Место вызова: ребро вызывающий → вызываемый.
-- Нативный -> работает на TYPE RELATION в 3.3.0.
DEFINE TABLE OVERWRITE cfg_call TYPE RELATION IN cfg_method OUT cfg_method SCHEMAFULL;
DEFINE FIELD OVERWRITE line   ON cfg_call TYPE int;
DEFINE FIELD OVERWRITE module ON cfg_call TYPE record<cfg_module>;
DEFINE FIELD OVERWRITE full   ON cfg_call TYPE string;
DEFINE INDEX OVERWRITE cfg_call_in     ON cfg_call FIELDS in;
DEFINE INDEX OVERWRITE cfg_call_out    ON cfg_call FIELDS out;
DEFINE INDEX OVERWRITE cfg_call_module ON cfg_call FIELDS module;
-- Составной индекс для быстрого поиска пар (кто вызывает кого)
DEFINE INDEX OVERWRITE cfg_call_pair   ON cfg_call FIELDS in, out;

DEFINE TABLE OVERWRITE cfg_call_freq SCHEMAFULL;
DEFINE FIELD OVERWRITE name   ON cfg_call_freq TYPE string;
DEFINE FIELD OVERWRITE total  ON cfg_call_freq TYPE int;
DEFINE FIELD OVERWRITE method ON cfg_call_freq TYPE record<cfg_method>;
DEFINE INDEX OVERWRITE cfg_call_freq_name ON cfg_call_freq FIELDS name UNIQUE;

-- ──────────────────────── Справка платформы ────────────────────────

DEFINE TABLE OVERWRITE help_doc SCHEMAFULL;
DEFINE FIELD OVERWRITE src     ON help_doc TYPE string;
DEFINE FIELD OVERWRITE path    ON help_doc TYPE string;
DEFINE FIELD OVERWRITE parent  ON help_doc TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE depth   ON help_doc TYPE int    DEFAULT 0;
DEFINE FIELD OVERWRITE section ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE name    ON help_doc TYPE string;
DEFINE FIELD OVERWRITE title   ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE kind    ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE since   ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE body    ON help_doc TYPE string   DEFAULT '';
DEFINE FIELD OVERWRITE kw      ON help_doc TYPE string   DEFAULT '';
DEFINE INDEX OVERWRITE help_doc_src    ON help_doc FIELDS src;
DEFINE INDEX OVERWRITE help_doc_path   ON help_doc FIELDS path;
DEFINE INDEX OVERWRITE help_doc_parent ON help_doc FIELDS parent;
DEFINE INDEX OVERWRITE help_doc_name   ON help_doc FIELDS name;

DEFINE ANALYZER OVERWRITE graph1c_ru TOKENIZERS blank FILTERS lowercase;
DEFINE INDEX OVERWRITE help_doc_name_fts  ON help_doc FIELDS name  FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE help_doc_title_fts ON help_doc FIELDS title FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE help_doc_kw_fts    ON help_doc FIELDS kw    FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE help_doc_body_fts  ON help_doc FIELDS body  FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

DEFINE TABLE OVERWRITE cfg_alias SCHEMAFULL;
DEFINE FIELD OVERWRITE space  ON cfg_alias TYPE string;
DEFINE FIELD OVERWRITE name   ON cfg_alias TYPE string;
DEFINE FIELD OVERWRITE base   ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE member ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE title  ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE path   ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE src    ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE since  ON cfg_alias TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE doc    ON cfg_alias TYPE option<record<help_doc>> DEFAULT NONE;
DEFINE INDEX OVERWRITE cfg_alias_name   ON cfg_alias FIELDS name;
DEFINE INDEX OVERWRITE cfg_alias_base   ON cfg_alias FIELDS base;
DEFINE INDEX OVERWRITE cfg_alias_member ON cfg_alias FIELDS member;
DEFINE INDEX OVERWRITE cfg_alias_space  ON cfg_alias FIELDS space;
DEFINE INDEX OVERWRITE cfg_alias_doc    ON cfg_alias FIELDS doc;

DEFINE TABLE OVERWRITE cfg_meta SCHEMAFULL;
DEFINE FIELD OVERWRITE k ON cfg_meta TYPE string;
DEFINE FIELD OVERWRITE v ON cfg_meta TYPE string;
DEFINE INDEX OVERWRITE cfg_meta_k ON cfg_meta FIELDS k UNIQUE;

DEFINE TABLE OVERWRITE cfg_query_doc SCHEMAFULL;
DEFINE FIELD OVERWRITE id         ON cfg_query_doc TYPE string;
DEFINE FIELD OVERWRITE number     ON cfg_query_doc TYPE string;
DEFINE FIELD OVERWRITE title      ON cfg_query_doc TYPE string;
DEFINE FIELD OVERWRITE depth      ON cfg_query_doc TYPE int;
DEFINE FIELD OVERWRITE parent     ON cfg_query_doc TYPE option<record<cfg_query_doc>>;
DEFINE FIELD OVERWRITE body       ON cfg_query_doc TYPE string;
DEFINE FIELD OVERWRITE code       ON cfg_query_doc TYPE string DEFAULT '';
DEFINE FIELD OVERWRITE code_count ON cfg_query_doc TYPE int DEFAULT 0;
DEFINE FIELD OVERWRITE words      ON cfg_query_doc TYPE int DEFAULT 0;
DEFINE FIELD OVERWRITE ref        ON cfg_query_doc TYPE option<record<help_doc>>;
DEFINE INDEX OVERWRITE cfg_query_doc_title_fts ON cfg_query_doc FIELDS title FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE cfg_query_doc_body_fts  ON cfg_query_doc FIELDS body  FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
DEFINE INDEX OVERWRITE cfg_query_doc_code_fts  ON cfg_query_doc FIELDS code  FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;

DEFINE TABLE OVERWRITE cfg_query_text SCHEMAFULL;
DEFINE FIELD OVERWRITE id       ON cfg_query_text TYPE string;
DEFINE FIELD OVERWRITE module   ON cfg_query_text TYPE string;
DEFINE FIELD OVERWRITE line     ON cfg_query_text TYPE int;
DEFINE FIELD OVERWRITE text     ON cfg_query_text TYPE string;
DEFINE FIELD OVERWRITE lines    ON cfg_query_text TYPE int;
DEFINE FIELD OVERWRITE chars    ON cfg_query_text TYPE int;
DEFINE FIELD OVERWRITE has_temp ON cfg_query_text TYPE bool DEFAULT false;
DEFINE FIELD OVERWRITE has_sub  ON cfg_query_text TYPE bool DEFAULT false;
DEFINE FIELD OVERWRITE has_uni  ON cfg_query_text TYPE bool DEFAULT false;
DEFINE FIELD OVERWRITE assembled ON cfg_query_text TYPE bool DEFAULT false;
DEFINE FIELD OVERWRITE tables   ON cfg_query_text TYPE array<string> DEFAULT [];
DEFINE FIELD OVERWRITE mod      ON cfg_query_text TYPE option<record<cfg_module>>;
DEFINE INDEX OVERWRITE cfg_query_text_module ON cfg_query_text FIELDS module;
DEFINE INDEX OVERWRITE cfg_query_text_tables ON cfg_query_text FIELDS tables;
DEFINE INDEX OVERWRITE cfg_query_text_text_fts ON cfg_query_text FIELDS text FULLTEXT ANALYZER graph1c_ru BM25 HIGHLIGHTS;
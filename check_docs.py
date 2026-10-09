"""Сверка чисел в документации Graph1c с живой базой SurrealDB."""
import json
import sys
import urllib.request
import urllib.error
from pathlib import Path

ROOT = Path(__file__).resolve().parent
NS, DB = "graph1c", "graph1c"
AUTH = "Basic cm9vdDpyb290"  # root:root


def q(sql: str):
    req = urllib.request.Request(
        "http://127.0.0.1:8000/sql",
        data=sql.encode("utf-8"),
        headers={
            "Accept": "application/json",
            "Content-Type": "text/plain",
            "Authorization": AUTH,
            "surreal-ns": NS,
            "surreal-db": DB,
        },
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        payload = json.load(resp)
    if not payload or payload[0]["status"] != "OK":
        raise RuntimeError(payload[0].get("information", "?")[:200])
    return payload[0]["result"]


def count(table: str, where: str = "") -> int:
    sql = f"SELECT count() AS n FROM {table}" + (f" WHERE {where}" if where else "") + " GROUP ALL"
    return q(sql)[0]["n"]


# Проверяем, что ожидаемое в документации число совпадает с тем, что в базе.
ЗАДАЧИ = [
    ("cfg_object",        "",          2905),
    ("cfg_member",        "",          14472),
    ("cfg_ref",           "",          3560),
    ("cfg_use",           "",          7705),
    ("cfg_module",        "",          2147),
    ("cfg_declaration",   "",          38110),
    ("cfg_method",        "",          27009),
    ("cfg_method",  "builtin = true",  1635),
    ("cfg_call",          "",          388502),
    ("cfg_call_freq",     "",          19067),
    ("help_doc",          "",          53201),
    ("cfg_alias",         "",          148733),
]

ЗАПРЕЩЁННЫЕ = ["390558", "390 558", "19119", "203530", "91350", "11325", "27010"]
ФАЙЛЫ = ["ARCHITECTURE.md", "INSTRUCTIONS.md", "README.md", "SURREALQL.md",
         "plan.md", "MCP.md", "АГЕНТ.md"]

плохо = 0

print("=== числа в базе против документации ===")
for таблица, где, ожидаемое in ЗАДАЧИ:
    факт = count(таблица, где)
    метка = f"{таблица}{' где ' + где if где else ''}"
    if факт == ожидаемое:
        print(f"  сходится  {метка:38} {факт}")
    else:
        print(f"  РАСХОЖДЕНИЕ {метка:36} в базе {факт}, в документации {ожидаемое}")
        плохо += 1

print("\n=== устаревшие числа в тексте ===")
for имя in ФАЙЛЫ:
    путь = ROOT / имя
    if not путь.exists():
        print(f"  {имя}: нет файла")
        плохо += 1
        continue
    текст = путь.read_text(encoding="utf-8")
    найдено = [w for w in ЗАПРЕЩЁННЫЕ if w in текст]
    if найдено:
        for w in найдено:
            print(f"  {имя}: осталось '{w}'")
    else:
        print(f"  {имя}: чисто")

print(f"\nитого замечаний: {плохо}")
sys.exit(1 if плохо else 0)
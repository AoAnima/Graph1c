"""Проверка бинаря graph1c-mcp без перезапуска работающего сервера.

Зачем. Перезапуск чата процесс MCP не поднимает: он живёт отдельно и держит
в памяти тот бинарь, с которым стартовал. Поэтому после пересборки новые
инструменты и правки остаются невидимыми, пока процесс не поднят заново.

Как. Поднимается отдельный экземпляр сервера — свой stdin и stdout, рабочие
процессы не трогаются. Спрашивается tools/list, затем делаются боевые вызовы
tools/call.

Режим обмена — бинарный, без text=True. На Windows текстовый буфер после
чтения из stdout ломает запись в stdin с OSError: Invalid argument, и скрипт
падает на втором сообщении, выдавая это за поломку сервера.

Запуск: python check_mcp_tools.py
"""
import json
import subprocess
import sys
from pathlib import Path

try:
    sys.stdout.reconfigure(encoding="utf-8")
except AttributeError:
    pass

КОРЕНЬ = Path(__file__).resolve().parent
EXE = КОРЕНЬ / "bin" / "graph1c-mcp.exe"
CFG = КОРЕНЬ.parent / "Конфигурации" / "1С_Конфигурация_УТ10Монарх09-10-2026-m16"

ВЫЗОВЫ = [
    ("query_guide", {"section": "8.2.", "limit": 1},
     ["Источники данных", "виртуальные"]),
    ("query_examples", {"table": "РегистрНакопления.ТоварыНаСкладах", "limit": 1},
     ["ВЫБРАТЬ", ".bsl"]),
    # Поиск конструкции по кодовому имени латиницей. Это единственный путь к
    # LEFTJOIN и подобным: по-русски в kw их нет, в теле документа латинского
    # кода тоже нет. Раньше where=имена подставлял kw и возвращал пустоту.
    ("help_search", {"q": "LEFTJOIN", "src": "shquery_ru", "where": "имена", "limit": 3},
     ["LEFTJOIN"]),
    ("help_search", {"q": "ISNULL", "src": "shquery_ru", "where": "имена", "limit": 3},
     ["ISNULL"]),
]


def отправить(p, obj):
    p.stdin.write((json.dumps(obj) + "\n").encode("utf-8"))
    p.stdin.flush()


def ждать(p, wanted):
    """Читает строки, пока не найдёт ответ с нужным id."""
    while True:
        line = p.stdout.readline()
        if not line:
            return None
        msg = json.loads(line.decode("utf-8"))
        if msg.get("id") == wanted:
            return msg


def main():
    if not EXE.exists():
        print(f"нет бинаря: {EXE}")
        return 1

    p = subprocess.Popen(
        [str(EXE), "-addr", "127.0.0.1:8000", "-ns", "graph1c", "-db", "graph1c",
         "-cfg", str(CFG)],
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
    )
    код = 0
    try:
        отправить(p, {"jsonrpc": "2.0", "id": 1, "method": "initialize",
                      "params": {"protocolVersion": "2024-11-05", "capabilities": {},
                                 "clientInfo": {"name": "proverka", "version": "1"}}})
        ждать(p, 1)
        отправить(p, {"jsonrpc": "2.0", "method": "notifications/initialized"})

        отправить(p, {"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {}})
        msg = ждать(p, 2)
        if msg is None:
            print("сервер не ответил на tools/list")
            return 1
        инструменты = sorted(t["name"] for t in msg["result"]["tools"])
        print(f"инструментов в бинаре: {len(инструменты)}")
        print("   " + ", ".join(инструменты))

        for имя in ("query_guide", "query_examples"):
            if имя not in инструменты:
                print(f"НЕТ ИНСТРУМЕНТА {имя}")
                код = 1

        for i, (имя, аргументы, ожидаем) in enumerate(ВЫЗОВЫ, start=10):
            отправить(p, {"jsonrpc": "2.0", "id": i, "method": "tools/call",
                          "params": {"name": имя, "arguments": аргументы}})
            ответ = ждать(p, i)
            if ответ is None:
                print(f"  НЕТ ОТВЕТА {имя} {аргументы}")
                код = 1
                continue
            if "error" in ответ:
                print(f"  ОШИБКА {имя} {аргументы}: {str(ответ['error'])[:200]}")
                код = 1
                continue
            res = ответ["result"]
            текст = "".join(c.get("text", "") for c in res.get("content", []))
            if res.get("isError", False):
                print(f"  ОТКАЗ {имя} {аргументы}: {текст[:160]}")
                код = 1
                continue
            print(f"  ок  {имя} {аргументы} - {len(текст)} символов")
            for надо in ожидаем:
                if надо not in текст:
                    print(f"      НЕТ {надо!r}")
                    код = 1
    finally:
        p.terminate()
        try:
            p.wait(timeout=5)
        except subprocess.TimeoutExpired:
            p.kill()
    return код


if __name__ == "__main__":
    sys.exit(main())
"""Боевой вызов новых инструментов через MCP.

Поднимает отдельный экземпляр сервера и дёргает tools/call — так же, как
это делает агент. Проверяет не список, а фактический ответ.
"""
import json
import subprocess
import sys

EXE = r"C:\Users\Пользователь\Desktop\В работе\Graph1c\bin\graph1c-mcp.exe"
CFG = r"C:\Users\Пользователь\Desktop\В работе\1С_Конфигурация_УТ10Монарх09-10-2026-m16"

ВЫЗОВЫ = [
    ("query_guide", {"section": "8.2.", "limit": 1},
     ["Источники данных", "виртуальные"]),
    ("query_guide", {"section": "8.4.14."}, ["grammar"]),
    ("query_examples", {"table": "РегистрНакопления.ТоварыНаСкладах", "limit": 1},
     ["ВЫБРАТЬ", ".bsl"]),
    ("query_examples", {"feature": "temp", "limit": 1}, ["ВЫБРАТЬ"]),
]


def отправить(p, obj):
    p.stdin.write(json.dumps(obj) + "\n")
    p.stdin.flush()


def ждать(p, wanted):
    """Читает строки, пока не найдёт ответ с нужным id."""
    while True:
        line = p.stdout.readline()
        if not line:
            return None
        msg = json.loads(line)
        if msg.get("id") == wanted:
            return msg


def main():
    p = subprocess.Popen(
        [EXE, "-addr", "127.0.0.1:8000", "-ns", "graph1c", "-db", "graph1c", "-cfg", CFG],
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        text=True, encoding="utf-8", bufsize=1,
    )
    код = 0
    try:
        отправить(p, {"jsonrpc": "2.0", "id": 1, "method": "initialize",
                      "params": {"protocolVersion": "2024-11-05", "capabilities": {},
                                 "clientInfo": {"name": "proverka", "version": "1"}}})
        ждать(p, 1)
        отправить(p, {"jsonrpc": "2.0", "method": "notifications/initialized"})

        for i, (имя, аргументы, ожидаем) in enumerate(ВЫЗОВЫ, start=10):
            отправить(p, {"jsonrpc": "2.0", "id": i, "method": "tools/call",
                          "params": {"name": имя, "arguments": аргументы}})
            msg = ждать(p, i)
            if msg is None:
                print(f"  {имя} {аргументы}: НЕТ ОТВЕТА")
                код = 1
                continue
            if "error" in msg:
                print(f"  {имя} {аргументы}: ОШИБКА {str(msg['error'])[:200]}")
                код = 1
                continue
            res = msg["result"]
            текст = "".join(c.get("text", "") for c in res.get("content", []))
            ошибка = res.get("isError", False)
            метка = "ОШИБКА" if ошибка else "ок"
            print(f"  {метка:7} {имя} {аргументы} → {len(текст)} символов")
            if ошибка:
                print(f"          {текст[:160]}")
                код = 1
                continue
            for надо in ожидаем:
                if надо not in текст:
                    print(f"          НЕТ {надо!r}")
                    код = 1
    finally:
        p.terminate()
        try:
            p.wait(timeout=5)
        except subprocess.TimeoutExpired:
            p.kill()
    return код


sys.exit(main())
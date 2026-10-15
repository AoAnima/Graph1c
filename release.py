"""
Скрипт сборки релиз-пакета graph1c.

Собирает из проекта архив, который разворачивается на другой машине: три
бинаря, схема базы, конфигурация MCP, инструкции и скрипты запуска.

Почему скрипт на Python, а не на PowerShell. PowerShell ломает кириллицу
в путях и в escape-последовательностях при передаче через -Command, а в пакете
почти все имена файлов кириллические. Python пишет UTF-8 без сюрпризов.

Что НЕ попадает в пакет и почему:

    data/          хранилище SurrealDB, 11 ГБ. Это данные, а не программа;
                   переносить нужно через дамп, а не копированием папки.
    surrealdb/     сам SurrealDB, 300 МБ. Чужая программа со своей лицензией
                   и своим циклом обновлений. Кладётся только по -С SurrealDb.
    bin/           пересобирается из исходников скриптом, чтобы в пакет не
                   попали .exe~ и прочий мусор от неудачных сборок.
    *.out, *.err   логи прошлых прогонов, к проекту отношения не имеют.

Запуск:

    python release.py                      собрать пакет
    python release.py --out D:\\передача    собрать в другое место
    python release.py --with-surrealdb     положить рядом и SurrealDB
    python release.py --with-source        добавить исходники Go
    python release.py --skip-build         не пересобирать бинари
    python release.py --build-tries 10     дольше терпеть блокировку антивируса

Что делать, если сборка падает с «Access is denied»

Линкер Go сначала собирает программу во временном каталоге, и лишь потом
копирует её в -o. Антивирус на этой машине (Kaspersky) периодически
перехватывает новый .exe во временном каталоге, и сборка падает с отказом в
доступе — при полностью верном исходнике. Скрипт отличает это от настоящей
ошибки и повторяет сборку. Если не помогло, добавьте проект в исключения
антивируса.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import shutil
import subprocess
import sys
import time
import zipfile
from datetime import datetime, timezone
from pathlib import Path

# Каталог проекта — тот, где лежит скрипт.
ПРОЕКТ = Path(__file__).resolve().parent
ПОУТОЛЧУ = "C:\\go\\bin\\go.exe"

# Три программы пакета: имя исходника и имя бинаря.
ПРОГРАММЫ = (
    ("graph1c", "cmd\\graph1c"),
    ("graph1c-mcp", "cmd\\graph1c-mcp"),
    ("graph1c-web", "cmd\\graph1c-web"),
    ("graph1c-watch", "cmd\\graph1c-watch"),
)

# Документация, которая едет вместе с программами.
ДОКУМЕНТЫ = (
    "README.md",
    "MCP.md",
    "CONTRACT.md",
    "ARCHITECTURE.md",
    "INSTRUCTIONS.md",
    "УСТАНОВКА.md",
    "АНТИГРАВИТИ.md",
    "БАЗА.md",
    "АГЕНТ.md",
    "ЗАПРОСЫ.md",
    "СЛЕЖЕНИЕ.md",
    "SURREALQL.md",
    "HELP-PLAN.md",
)

# Файлы, без которых пакет не запустится или потеряет смысл.
ОБЯЗАТЕЛЬНЫЕ = (
    "schema.surql",
    "graph1c.ps1",
    "Makefile",
    "go.mod",
    "go.sum",
)

# Главу документации 1С: без неё справочник запросов не наполнится.
ГЛАВА_ШАБЛОН = "*Работа с запросами*.htm*"


def найти_go() -> str:
    """Отдаёт путь к go.exe: сначала стандартное место, потом PATH."""
    путь_go = Path(ПОУТОЛЧУ)
    if путь_go.exists():
        return str(путь_go)
    найдено = shutil.which("go")
    if найдено:
        return найдено
    print("НЕ НАЙДЕН go.exe: нет ни C:\\go\\bin\\go.exe, ни go в PATH", file=sys.stderr)
    print("Поставьте Go или укажите путь переменной окружения PATH", file=sys.stderr)
    sys.exit(2)


def похоже_на_внешнюю_блокировку(вывод: str) -> bool:
    """Отличает блокировку файла извне от настоящей ошибки сборки.

    Линкер Go сначала собирает программу во временном каталоге и лишь потом
    копирует в -o. Если временный каталог перехватывает антивирус, ошибка
    выглядит как «Access is denied» на пути в %TEMP%, и никакого отношения к
    исходнику не имеет. На этой машине так ведёт себя Kaspersky: пять сборок
    подряд отказали, шестая прошла без изменений в коде.
    """
    признаки = (
        "Access is denied",
        "Permission denied",
        "being used by another process",
        "Access is denied by another process",
    )
    return any(признак in вывод for признак in признаки)


def собрать_бинари(каталог: Path, go: str, пропустить: bool, попыток: int) -> None:
    """Собирает все программы пакета в каталог.

    Сборка повторяется: блокировка антивирусом длится секунды, и одна повторная
    попытка через паузу снимает её. Без повторов сборка пакета зависит от того,
    что в этот момент антивирус занят чем-то другим.
    """
    if пропустить:
        print("сборка пропущена (-SkipBuild), беру текущие бинари")
        return

    каталог.mkdir(parents=True, exist_ok=True)
    print(f"собираю программы в {каталог}")
    for имя, исходник in ПРОГРАММЫ:
        цель = каталог / f"{имя}.exe"
        команда = [go, "build", "-o", str(цель), f".\\{исходник}"]

        for попытка in range(1, попыток + 1):
            итог = subprocess.run(команда, cwd=ПРОЕКТ, capture_output=True,
                                  text=True, encoding="utf-8", errors="replace")
            if итог.returncode == 0:
                if попытка > 1:
                    print(f"  {имя} — собрана с {попытка}-й попытки")
                else:
                    print(f"  {имя}", flush=True)
                break

            вывод = (итог.stdout or "") + (итог.stderr or "")
            последняя = попытка == попыток
            if последняя:
                print(итог.stdout)
                print(итог.stderr, file=sys.stderr)
                print(f"СБОРКА {имя} НЕ УДАЛАСЬ", file=sys.stderr)
                sys.exit(3)

            if похоже_на_внешнюю_блокировку(вывод):
                пауза = 5 * попытка
                print(f"  {имя}: файл перехватывает антивирус, жду {пауза} с "
                      f"и повторяю ({попытка}/{попыток})", flush=True)
            else:
                # Настоящая ошибка исходника: повтор её не исправит.
                print(итог.stdout)
                print(итог.stderr, file=sys.stderr)
                print(f"СБОРКА {имя} НЕ УДАЛАСЬ", file=sys.stderr)
                sys.exit(3)
            time.sleep(пауза)


def положить_исходник(имя: str) -> Path:
    """Отдаёт путь к файлу проекта либо сообщает, что его нет."""
    путь = ПРОЕКТ / имя
    if не_путь_существует(путь):
        return путь
    print(f"ПРЕДУПРЕЖДЕНИЕ: нет файла {имя}, в пакет он не попал", file=sys.stderr)
    return None  # type: ignore[return-value]


def не_путь_существует(путь: Path) -> bool:
    return путь.is_file()


def найти_главу() -> Path | None:
    """Ищет HTML-файл главы про запросы."""
    кандидаты = sorted(ПРОЕКТ.glob(ГЛАВА_ШАБЛОН))
    if not кандидаты:
        return None
    return кандидаты[0]


def собрать_состав(каталог: Path, с_surrealdb: bool, с_исходниками: bool) -> tuple[list[str], list[str]]:
    """Копирует в каталог всё, что должно уехать.

    Отдаёт пару: замечания и критичное. Критичное означает, что пакет
    нерабочий — его надо не собирать вовсе, а не отправлять с пометкой.
    """
    замечания: list[str] = []
    критичное: list[str] = []
    корень = каталог / "graph1c"
    корень.mkdir(parents=True, exist_ok=True)

    # Программы.
    #
    # Копируются только .exe. Рядом с ними может лежать graph1c-watch.state —
    # отпечаток выгрузки той машины, где пакет собирался. В пакет ему нельзя:
    # получитель развернул бы пакет, watcher увидел бы «эта выгрузка уже
    # разобрана» и молчал бы, а база на его машине пуста.
    папка_программ = корень / "bin"
    папка_программ.mkdir(parents=True, exist_ok=True)
    for имя, _ in ПРОГРАММЫ:
        цель = папка_программ / f"{имя}.exe"
        if not цель.exists():
            критичное.append(f"НЕТ БИНАРЯ {имя}.exe")

    # Обязательные файлы: без схемы базы разбору некуда писать.
    for имя in ОБЯЗАТЕЛЬНЫЕ:
        источник = положить_исходник(имя)
        if источник:
            shutil.copy2(источник, корень / имя)
        else:
            критичное.append(f"НЕТ ОБЯЗАТЕЛЬНОГО ФАЙЛА {имя}")

    # Документация: отсутствие — замечание, но не причина отказа.
    for имя in ДОКУМЕНТЫ:
        источник = положить_исходник(имя)
        if источник:
            shutil.copy2(источник, корень / имя)
        else:
            замечания.append(f"нет документации {имя}")

    # Глава документации 1С: без неё `guide-load` не наполнит справочник.
    справка = корень / "справка"
    справка.mkdir(parents=True, exist_ok=True)
    глава = найти_главу()
    if глава:
        shutil.copy2(глава, справка / глава.name)
        # Копия рядом с папкой _files: HTML хранит ресурсы относительно себя.
        файлы = глава.parent / f"{глава.stem}_files"
        if файлы.is_dir():
            shutil.copytree(файлы, справка / файлы.name, dirs_exist_ok=True)
        else:
            замечания.append(
                f"нет папки {файлы.name} рядом с главой — картинки и оглавление не переедут")
    else:
        замечания.append("не найдена глава «Работа с запросами» — справочник запросов не наполнится")

    # SurrealDB по требованию.
    if с_surrealdb:
        база = ПРОЕКТ / "surrealdb"
        exe = база / "surreal-v3.3.0.windows-amd64.exe"
        если_найден = sorted(база.glob("surreal-*.exe"))
        if если_найден:
            папка = корень / "surrealdb"
            папка.mkdir(parents=True, exist_ok=True)
            shutil.copy2(если_найден[0], папка / если_найден[0].name)
        elif exe.exists():
            shutil.copy2(exe, корень / "surrealdb" / exe.name)
        else:
            замечания.append(f"не найден SurrealDB в {база}")

    # Исходники по требованию.
    if с_исходниками:
        shutil.copytree(ПРОЕКТ / "internal", корень / "internal", dirs_exist_ok=True,
                        ignore=shutil.ignore_patterns("*.exe", "*.test"))
        shutil.copytree(ПРОЕКТ / "cmd", корень / "cmd", dirs_exist_ok=True,
                        ignore=shutil.ignore_patterns("*.exe", "*.test"))
        shutil.copytree(ПРОЕКТ / "web", корень / "web", dirs_exist_ok=True)

    return замечания, критичное


def хеши(каталог: Path) -> dict[str, str]:
    """Считает SHA-256 по всем файлам каталога."""
    итог: dict[str, str] = {}
    for путь in sorted(каталог.rglob("*")):
        if not путь.is_file():
            continue
        относительный = путь.relative_to(каталог).as_posix()
        итог[относительный] = hashlib.sha256(путь.read_bytes()).hexdigest()
    return итог


def сведения(каталог_состава: Path, замечания: list[str], с_surrealdb: bool,
             с_исходниками: bool) -> dict:
    """Собирает манифест пакета."""
    состав = корень_состава(каталог_состава)
    размеры = {п.relative_to(состав).as_posix(): п.stat().st_size
               for п in состав.rglob("*") if п.is_file()}
    return {
        "имя": "graph1c",
        "собрано": datetime.now(timezone.utc).astimezone().isoformat(timespec="seconds"),
        "машина": __import__("platform").node(),
        "версия_go": версия_go(),
        "внутри": {
            "программы": [имя for имя, _ in ПРОГРАММЫ],
            "схема": "schema.surql",
            "с_surrealdb": с_surrealdb,
            "с_исходниками": с_исходниками,
        },
        "файлов": len(размеры),
        "байтов": sum(размеры.values()),
        "замечания": замечания,
    }


def корень_состава(каталог: Path) -> Path:
    """Отдаёт каталог с файлами пакета."""
    внутренний = каталог / "graph1c"
    return внутренний if внутренний.is_dir() else каталог


def версия_go() -> str:
    """Отдаёт версию Go или пустую строку."""
    try:
        итог = subprocess.run([найти_go(), "version"], capture_output=True,
                              text=True, encoding="utf-8", timeout=30)
        return итог.stdout.strip() or "неизвестно"
    except Exception:  # noqa: BLE001 - версия не должна ломать сборку пакета
        return "неизвестно"


def записать_манифест(каталог: Path, манифест: dict) -> None:
    """Пишет манифест и файл хешей рядом с составом."""
    корень = корень_состава(каталог)
    (каталог / "МАНИФЕСТ.json").write_text(
        json.dumps(манифест, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    хеши_словарь = хеши(корень)
    (корень / "ХЕШИ.txt").write_text(
        "".join(f"{h}  {путь}\n" for путь, h in хеши_словарь.items()), encoding="utf-8")


def упаковать(каталог: Path, цель: Path) -> None:
    """Упаковывает состав в zip."""
    цель.parent.mkdir(parents=True, exist_ok=True)
    if цель.exists():
        цель.unlink()
    print(f"упаковываю в {цель}")
    with zipfile.ZipFile(цель, "w", zipfile.ZIP_DEFLATED, compresslevel=6) as архив:
        for путь in sorted(каталог.rglob("*")):
            if путь.is_file():
                архив.write(путь, путь.relative_to(каталог))


def главная() -> int:
    разбор = argparse.ArgumentParser(
        description="Сборка релиз-пакета graph1c",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog=__doc__)
    разбор.add_argument("--out", default=str(ПРОЕКТ / "dist"),
                        help="куда положить пакет (по умолчанию dist в корне проекта)")
    разбор.add_argument("--with-surrealdb", action="store_true",
                        help="положить рядом и SurrealDB (~300 МБ)")
    разбор.add_argument("--with-source", action="store_true",
                        help="добавить исходники Go")
    разбор.add_argument("--skip-build", action="store_true",
                        help="не пересобирать бинари, взять текущие")
    разбор.add_argument("--build-tries", type=int, default=5,
                        help="сколько раз повторять сборку при блокировке антивирусом")
    разбор.add_argument("--keep", action="store_true",
                        help="не удалять распакованный состав, только архив")
    аргументы = разбор.parse_args()

    go = найти_go()
    выходной = Path(аргументы.out).resolve()
    метка = datetime.now().strftime("%Y%m%d-%H%M")
    рабочий = выходной / f"graph1c-{метка}"

    print(f"проект:   {ПРОЕКТ}")
    print(f"сборка:   {рабочий}")
    print("")

    состав = рабочий / "состав"
    состав.mkdir(parents=True, exist_ok=True)

    # Бинари собираются сразу внутрь состава, а не в отдельную папку: иначе
    # шаг копирования ищет их не там, где они лежат, и пакет уезжает без
    # программ — причём с предупреждением в конце, когда уже поздно.
    папка_программ = состав / "graph1c" / "bin"
    собрать_бинари(папка_программ, go, аргументы.skip_build, аргументы.build_tries)

    замечания, критичное = собрать_состав(
        состав, аргументы.with_surrealdb, аргументы.with_source)

    # Пакет без программ или без схемы не развернуть. Собирать архив и
    # подписывать его «готово» в таких случаях нельзя: получатель откроет
    # архив, запустить будет нечем, а причина будет не в заметке, а в молчании.
    if критичное:
        print("")
        print("ПАКЕТ НЕ СОБРАН — не хватает обязательного:", file=sys.stderr)
        for строка in критичное:
            print(f"  - {строка}", file=sys.stderr)
        sys.exit(4)

    манифест = сведения(состав, замечания, аргументы.with_surrealdb, аргументы.with_source)
    записать_манифест(состав, манифест)

    архив = выходной / f"graph1c-{метка}.zip"
    упаковать(рабочий, архив)

    # Распакованный состав на 4 бинаря смысла не имеет — только архив.
    if not аргументы.keep:
        shutil.rmtree(состав, ignore_errors=True)

    print("")
    print(f"ГОТОВО: {архив}")
    print(f"  файлов:  {манифест['файлов']}")
    print(f"  размер:  {манифест['байтов'] / 1048576:.1f} МБ")
    print(f"  архив:   {архив.stat().st_size / 1048576:.1f} МБ")
    print(f"  go:      {манифест['версия_go']}")

    if замечания:
        print("")
        print("ЗАМЕЧАНИЯ (пакет собран, но неполон):")
        for строка in замечания:
            print(f"  - {строка}")
    else:
        print("  замечаний нет")

    return 0


if __name__ == "__main__":
    sys.exit(главная())

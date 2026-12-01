"""Pobieranie i mapowanie frekwencji (port plugin/collect.js)."""

from __future__ import annotations

import locale
import re
import time
from dataclasses import dataclass
from datetime import date, timedelta
from decimal import ROUND_HALF_UP, Decimal
from html.parser import HTMLParser

ATTENDANCES_PATH = "/gateway/api/2.0/Attendances?showPresences=true"
TIMETABLES_PATH = "/gateway/api/2.0/Timetables?weekStart="
NAMES_PATH = "/przegladaj_nb/uczen"

TYPES = {
    "100": "present",
    "2": "late",
    "3": "excused",
    "1": "absent",
    "4": "exempt",
}

_POLISH_COLLATE = False
try:
    locale.setlocale(locale.LC_COLLATE, "pl_PL")
    _POLISH_COLLATE = True
except locale.Error:
    pass


def _name_key(name: str):
    if _POLISH_COLLATE:
        try:
            return locale.strxfrm(name)
        except (locale.Error, ValueError):
            pass
    return name.casefold()


@dataclass
class Row:
    name: str
    present: int = 0
    late: int = 0
    excused: int = 0
    absent: int = 0
    exempt: int = 0
    unknown: int = 0


@dataclass
class Report:
    rows: list[Row]
    total: Row
    warnings: list[str]
    dates: list[str]
    raw_count: int


def percent(row: Row, late_as_present: bool = True, exempt_as_absent: bool = False) -> str:
    numerator = row.present + (row.late if late_as_present else 0)
    denominator = (
        row.present
        + row.late
        + row.excused
        + row.absent
        + (row.exempt if exempt_as_absent else 0)
    )
    if not denominator:
        return "—"
    # Intl.NumberFormat w JS zaokrągla połówki od zera, Python domyślnie do parzystej.
    value = Decimal(numerator) * 100 / Decimal(denominator)
    rounded = value.quantize(Decimal("0.1"), rounding=ROUND_HALF_UP)
    return f"{rounded}".replace(".", ",") + "%"


def _dict(value):
    return value if isinstance(value, dict) else {}


def _lesson_id(record) -> object:
    return _dict(record.get("Lesson")).get("Id")


class _AnchorParser(HTMLParser):
    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.found: list[tuple[str, str]] = []

    def handle_starttag(self, tag, attrs):
        if tag != "a":
            return
        attributes = dict(attrs)
        classes = (attributes.get("class") or "").split()
        title = attributes.get("title")
        onclick = attributes.get("onclick")
        if "ocena" in classes and title and onclick:
            self.found.append((title, onclick))


def _add_names_from_html(html: str, by_id, add) -> None:
    parser = _AnchorParser()
    parser.feed(html)
    for title, onclick in parser.found:
        match = re.search(r"przegladaj_nb/szczegoly/(\d+)", onclick)
        if not match:
            continue
        entry = by_id.get(match.group(1))
        if entry is None:
            continue
        text = re.sub(r"<[^>]*>", "", title)
        name_match = re.search(r"Lekcja:\s*(.*?)\s*Temat zajęć:", text, re.S)
        if name_match:
            add(_lesson_id(entry), name_match.group(1))


def _monday(value: str) -> str:
    day = date.fromisoformat(value)
    return (day - timedelta(days=day.weekday())).isoformat()


def collect(http) -> Report:
    data = http.get_json(ATTENDANCES_PATH)
    if not isinstance(data, dict) or not isinstance(data.get("Attendances"), list):
        raise RuntimeError("Brak listy Attendances. Zaloguj się ponownie.")
    records = data["Attendances"]

    names: dict[str, str] = {}
    conflicts: set[str] = set()
    warnings: list[str] = []

    def add(lesson_id, name) -> None:
        if lesson_id is None or not name:
            return
        key = str(lesson_id)
        cleaned = str(name).strip()
        if not cleaned:
            return
        if key in names and names[key] != cleaned:
            conflicts.add(key)
        else:
            names[key] = cleaned

    by_id = {str(record.get("Id")): record for record in records}

    try:
        _add_names_from_html(http.get(NAMES_PATH), by_id, add)
    except Exception:
        warnings.append("Nie udało się odczytać nazw z HTML.")

    week_dates = set()
    for record in records:
        raw = record.get("Date")
        if isinstance(raw, str) and re.fullmatch(r"\d{4}-\d{2}-\d{2}", raw):
            try:
                week_dates.add(_monday(raw))
            except ValueError:
                pass
    weeks = sorted(week_dates, reverse=True)

    for week in weeks:
        if all(str(_lesson_id(record)) in names for record in records):
            break
        try:
            timetable = http.get_json(TIMETABLES_PATH + week).get("Timetable") or {}
            for slots in timetable.values():
                if not isinstance(slots, list):
                    continue
                for entry in slots:
                    for item in entry if isinstance(entry, list) else [entry]:
                        item = _dict(item)
                        add(_lesson_id(item), _dict(item.get("Subject")).get("Name"))
        except Exception:
            warnings.append(f"Nie udało się pobrać planu: {week}")
            break
        time.sleep(0.25)

    unique = {}
    ambiguous = set()
    for record in records:
        key = (
            f"{record.get('Date')}|{record.get('LessonNo')}|"
            f"{_lesson_id(record)}"
        )
        if (
            key in unique
            and str(_dict(unique[key].get("Type")).get("Id"))
            != str(_dict(record.get("Type")).get("Id"))
        ):
            ambiguous.add(key)
        else:
            unique[key] = record

    rows: dict[str, Row] = {}
    total = Row("Ogółem")
    for key, record in unique.items():
        lesson_id = str(_lesson_id(record))
        if lesson_id in names and lesson_id not in conflicts:
            name = names[lesson_id]
        else:
            name = f"Nieznany przedmiot ({lesson_id})"
        row = rows.setdefault(name, Row(name))
        kind = (
            "unknown"
            if key in ambiguous
            else TYPES.get(str(_dict(record.get("Type")).get("Id")), "unknown")
        )
        setattr(row, kind, getattr(row, kind) + 1)
        setattr(total, kind, getattr(total, kind) + 1)

    if len(records) != len(unique):
        warnings.append(f"Pominięte powtórzenia: {len(records) - len(unique)}.")
    if ambiguous:
        warnings.append(f"Sprzeczne wpisy: {len(ambiguous)}. Wyłączono z procentu.")
    if total.unknown:
        warnings.append("Nieznane lub sprzeczne typy wyłączono z procentu.")
    if any(name.startswith("Nieznany przedmiot") for name in rows):
        warnings.append(
            "Nie wszystkie ID udało się przypisać do nazw. Są uwzględnione w sumie."
        )

    dates = sorted(record.get("Date") for record in records if record.get("Date"))
    ordered = sorted(rows.values(), key=lambda row: _name_key(row.name))
    return Report(ordered, total, warnings, dates, len(records))

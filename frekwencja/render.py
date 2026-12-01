"""Renderowanie raportu w terminalu."""

from __future__ import annotations

import os
import sys

from .collect import Report, Row, percent

_RESET = "\x1b[0m"
_BOLD = "\x1b[1m"
_GREEN = "\x1b[32m"
_YELLOW = "\x1b[33m"
_RED = "\x1b[31m"

HEADERS = ["Przedmiot", "Ob.", "SP", "U", "NU", "ZW", "%"]
FOOTER = (
    "Wynik na podstawie wpisów API, nie oficjalnych statystyk szkoły. "
    "Brak wpisu nie jest liczony jako obecność."
)


def configure_stdout() -> None:
    if os.name == "nt":
        try:
            import ctypes

            ctypes.windll.kernel32.SetConsoleOutputCP(65001)
        except Exception:
            pass
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8", errors="replace")
        except Exception:
            pass


def _enable_vt() -> None:
    if os.name != "nt":
        return
    try:
        import ctypes

        kernel32 = ctypes.windll.kernel32
        handle = kernel32.GetStdHandle(-11)
        mode = ctypes.c_uint32()
        if kernel32.GetConsoleMode(handle, ctypes.byref(mode)):
            kernel32.SetConsoleMode(handle, mode.value | 0x0004)
    except Exception:
        pass


def _paint(text: str, shade: str | None, enabled: bool) -> str:
    if enabled and shade:
        return f"{shade}{text}{_RESET}"
    return text


def _percent_color(value: str) -> str | None:
    try:
        number = float(value.rstrip("%").replace(",", "."))
    except (AttributeError, ValueError):
        return None
    if number >= 90:
        return _GREEN
    if number >= 75:
        return _YELLOW
    return _RED


def _percent_text(row: Row, late_as_present: bool, exempt_as_absent: bool) -> str:
    return percent(row, late_as_present, exempt_as_absent)


def render(
    report: Report,
    *,
    late_as_present: bool,
    exempt_as_absent: bool,
    color: bool,
) -> str:
    if color:
        _enable_vt()

    total = report.total
    total_percent = _percent_text(total, late_as_present, exempt_as_absent)

    lines = [
        "Frekwencja ogólna: "
        + _paint(total_percent, _percent_color(total_percent), color),
        f"{total.present} obecności · {total.late} spóźnień · "
        f"{total.excused + total.absent} nieobecności · {total.exempt} zwolnień",
    ]
    if report.dates:
        lines.append(
            f"{report.dates[0]} – {report.dates[-1]} · {report.raw_count} wpisów API"
        )
    else:
        lines.append("Brak wpisów")
    lines.append("")

    body = [
        [
            row.name,
            str(row.present),
            str(row.late),
            str(row.excused),
            str(row.absent),
            str(row.exempt),
            _percent_text(row, late_as_present, exempt_as_absent),
        ]
        for row in report.rows
    ]
    total_cells = [
        "Ogółem",
        str(total.present),
        str(total.late),
        str(total.excused),
        str(total.absent),
        str(total.exempt),
        total_percent,
    ]

    widths = [
        max(len(HEADERS[index]), *(len(cells[index]) for cells in body + [total_cells]))
        for index in range(len(HEADERS))
    ]

    def format_row(cells: list[str], bold: bool = False) -> str:
        parts = []
        for index, (cell, width) in enumerate(zip(cells, widths)):
            if index == 0:
                parts.append(cell.ljust(width))
            elif index == len(HEADERS) - 1:
                parts.append(_paint(cell.rjust(width), _percent_color(cell), color))
            else:
                parts.append(cell.rjust(width))
        line = "  ".join(parts)
        return _paint(line, _BOLD, bold and color)

    rule_char = "─"
    try:
        rule_char.encode(sys.stdout.encoding or "utf-8")
    except (LookupError, UnicodeEncodeError):
        rule_char = "-"
    rule = rule_char * (sum(widths) + 2 * (len(widths) - 1))
    lines.append(format_row(HEADERS))
    lines.append(rule)
    lines.extend(format_row(cells) for cells in body)
    lines.append(rule)
    lines.append(format_row(total_cells, bold=True))

    if report.warnings:
        lines.append("")
        lines.extend(_paint(warning, _YELLOW, color) for warning in report.warnings)

    lines.append("")
    lines.append(FOOTER)
    return "\n".join(lines) + "\n"

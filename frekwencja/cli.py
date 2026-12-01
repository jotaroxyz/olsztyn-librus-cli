"""Punkt wejścia CLI."""

from __future__ import annotations

import argparse
import os
import sys

from .collect import collect
from .render import configure_stdout, render
from .session import Http, authenticate, save_state


def main(argv=None) -> int:
    configure_stdout()
    parser = argparse.ArgumentParser(
        prog="frekwencja",
        description="Frekwencja z Librusa (synergia.edukacja.olsztyn.eu) w terminalu.",
    )
    parser.add_argument(
        "--no-late",
        action="store_true",
        help="Nie licz spóźnień jako obecności (domyślnie liczone).",
    )
    parser.add_argument(
        "--exempt",
        action="store_true",
        help="Licz zwolnienia jako nieobecność (domyślnie pomijane).",
    )
    parser.add_argument("--no-color", action="store_true", help="Wyłącz kolory.")
    args = parser.parse_args(argv)

    late_as_present = not args.no_late
    exempt_as_absent = args.exempt
    color = (
        sys.stdout.isatty()
        and not os.environ.get("NO_COLOR")
        and not args.no_color
    )

    try:
        from playwright.sync_api import sync_playwright
    except ImportError:
        print(
            "Błąd: brak pakietu playwright. Zainstaluj: pip install playwright",
            file=sys.stderr,
        )
        print(
            "Następnie pobierz przeglądarkę: python -m playwright install chromium",
            file=sys.stderr,
        )
        return 1

    try:
        with sync_playwright() as playwright:
            browser = None
            context = None
            try:
                browser, context = authenticate(playwright)
                print("Pobieranie danych…", file=sys.stderr)
                report = collect(Http(context.request))
                try:
                    save_state(context)
                except Exception as exc:
                    print(
                        f"Ostrzeżenie: nie udało się zapisać sesji: {exc}",
                        file=sys.stderr,
                    )
                sys.stdout.write(
                    render(
                        report,
                        late_as_present=late_as_present,
                        exempt_as_absent=exempt_as_absent,
                        color=color,
                    )
                )
                sys.stdout.flush()
            finally:
                for resource in (context, browser):
                    if resource is not None:
                        try:
                            resource.close()
                        except Exception:
                            pass
    except KeyboardInterrupt:
        return 130
    except Exception as exc:
        message = str(exc)
        print(f"Błąd: {message}", file=sys.stderr)
        if "Executable doesn't exist" in message or "playwright install" in message:
            print(
                "Zainstaluj przeglądarkę: python -m playwright install chromium",
                file=sys.stderr,
            )
        return 1
    return 0

"""Sesja Playwright i prosty klient HTTP tej samej domeny."""

from __future__ import annotations

import json
import os
import sys
import time
from pathlib import Path
from urllib.parse import urlsplit

BASE_URL = "https://synergia.edukacja.olsztyn.eu"

ATTENDANCES_PATH = "/gateway/api/2.0/Attendances?showPresences=true"
STATE = Path(os.environ.get("LOCALAPPDATA") or Path.home()) / "frekwencja" / "session.json"

USER_AGENT = (
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) "
    "AppleWebKit/537.36 (KHTML, like Gecko) "
    "Chrome/124.0.0.0 Safari/537.36"
)
CONTEXT_OPTIONS = {
    "user_agent": USER_AGENT,
    "locale": "pl-PL",
    "timezone_id": "Europe/Warsaw",
    "extra_http_headers": {"Accept-Language": "pl-PL,pl;q=0.9,en;q=0.8"},
}


def _ensure_state_dir() -> None:
    try:
        STATE.parent.mkdir(parents=True, exist_ok=True)
    except OSError as exc:
        raise RuntimeError(f"Nie można utworzyć katalogu sesji: {STATE.parent}") from exc


def _close(resource) -> None:
    try:
        resource.close()
    except Exception:
        pass


def save_state(context) -> None:
    _ensure_state_dir()
    context.storage_state(path=str(STATE))
    try:
        os.chmod(STATE, 0o600)
    except OSError:
        pass


def _session_ok(context) -> bool:
    try:
        response = context.request.get(BASE_URL + ATTENDANCES_PATH, timeout=30000)
    except Exception as exc:
        raise RuntimeError(f"Nie można połączyć się z Librusem: {exc}") from exc
    if response.status in (401, 403):
        return False
    if response.status != 200:
        raise RuntimeError(f"HTTP {response.status}: {ATTENDANCES_PATH}")
    try:
        data = response.json()
    except Exception:
        return False
    if not isinstance(data, dict):
        return False
    return isinstance(data.get("Attendances"), list)


def _new_context(browser, storage_state=None):
    options = dict(CONTEXT_OPTIONS)
    if storage_state is not None:
        options["storage_state"] = storage_state
    return browser.new_context(**options)


def _try_saved(playwright):
    try:
        state = json.loads(STATE.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None, None

    browser = playwright.chromium.launch(headless=True)
    try:
        context = _new_context(browser, state)
    except Exception:
        _close(browser)
        return None, None

    try:
        ok = _session_ok(context)
    except Exception:
        _close(context)
        _close(browser)
        raise

    if ok:
        print("Używam zapisanej sesji.", file=sys.stderr)
        return browser, context

    _close(context)
    _close(browser)
    print("Zapisana sesja wygasła.", file=sys.stderr)
    return None, None


def _login(playwright):
    print(
        "Otwieram okno logowania... Zaloguj się, aplikacja wykryje sesję automatycznie.",
        file=sys.stderr,
    )
    browser = playwright.chromium.launch(headless=False)
    try:
        context = _new_context(browser)
        page = context.new_page()
        # Wejście przez Librusa daje świeży token SSO i wraca do synergii; stary link logowania niesie wygasły wct.
        page.goto(BASE_URL + "/", wait_until="domcontentloaded")
        page.bring_to_front()

        deadline = time.monotonic() + 300
        last_error = None
        while time.monotonic() < deadline:
            time.sleep(1.5)
            if not browser.is_connected():
                raise RuntimeError(
                    "Okno przeglądarki zostało zamknięte przed zalogowaniem."
                )
            if all(p.is_closed() for p in context.pages):
                raise RuntimeError(
                    "Okno przeglądarki zostało zamknięte przed zalogowaniem."
                )
            try:
                ok = _session_ok(context)
            except RuntimeError as exc:
                last_error = exc
                continue
            if ok:
                save_state(context)
                print("Sesja zapisana.", file=sys.stderr)
                return browser, context

        message = "Nie wykryto zalogowanej sesji w ciągu 5 minut. Spróbuj ponownie."
        if last_error is not None:
            message += f" Ostatni błąd: {last_error}"
        raise RuntimeError(message)
    except Exception:
        _close(browser)
        raise


def authenticate(playwright):
    """Zwraca (browser, context) z zapisaną albo świeżo zalogowaną sesją."""
    _ensure_state_dir()
    if STATE.exists():
        browser, context = _try_saved(playwright)
        if browser is not None:
            return browser, context
    return _login(playwright)


class Http:
    """GET-y wyłącznie do BASE_URL, z sesją przeglądarki."""

    def __init__(self, request):
        self._request = request

    def get(self, path: str) -> str:
        if not path.startswith("/"):
            raise ValueError(f"Nieprawidłowa ścieżka: {path}")
        url = BASE_URL + path
        parts = urlsplit(url)
        if f"{parts.scheme}://{parts.netloc}" != BASE_URL:
            raise ValueError(f"Nieprawidłowy adres: {path}")
        response = self._request.get(url, timeout=30000)
        if response.status != 200:
            raise RuntimeError(f"HTTP {response.status}: {path}")
        return response.text()

    def get_json(self, path: str):
        return json.loads(self.get(path))

    json = get_json

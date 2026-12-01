# frekwencja

Statystyki frekwencji z Librusa (`synergia.edukacja.olsztyn.eu`) w terminalu. Port logiki dodatku z `plugin/` (sam dodatek pozostaje bez zmian).

## Wymagania

- Python 3.10+
- Playwright + Chromium

```sh
python -m pip install -r requirements.txt
python -m playwright install chromium
```

## Uruchomienie

```sh
python -m frekwencja
```

Po instalacji pakietu działa też skrót:

```sh
pip install .
frekwencja
```

### Pierwsze uruchomienie

Aplikacja otwiera widoczne okno przeglądarki na stronie logowania. Zaloguj się ręcznie (hasło, login.gov.pl albo SSO szkoły) — program nie pyta o dane i ich nie zapisuje. Gdy sesja będzie ważna, aplikacja zapisze ją i pobierze dane.

Kolejne uruchomienia korzystają z zapisanej sesji w trybie headless. Jeśli sesja wygasła, okno logowania otworzy się ponownie. Na wykrycie logowania jest 5 minut.

### Opcje

| Opcja | Znaczenie |
|---|---|
| `--no-late` | Spóźnienia nie są liczone jako obecność (domyślnie są). |
| `--exempt` | Zwolnienia są liczone jako nieobecność (domyślnie są pomijane). |
| `--no-color` | Wyłącza kolory (przydatne przy przekierowaniu). |
| `--help` | Pomoc. |

Kolory włączają się tylko, gdy wyjście jest terminalem i nie ustawiono `NO_COLOR`.

Domyślnie procent to `(obecności + spóźnienia) / (obecności + spóźnienia + nieobecności U i NU)`. Zwolnienia nie wchodzą do mianownika. Wpisy o nieznanych lub sprzecznych typach są poza procentem.

## Sesja

Plik sesji:

```
%LOCALAPPDATA%\frekwencja\session.json
```

Gdy `LOCALAPPDATA` nie jest ustawione: `~/frekwencja/session.json`. Katalog jest tworzony automatycznie, plik dostaje uprawnienia `0600`, jeśli system na to pozwala.

**Ostrzeżenie:** plik sesji zawiera cookies i dane localStorage. Traktuj go jak hasło — nie udostępniaj go i nie wrzucaj do repozytorium. Aby wylogować aplikację, usuń plik:

```bat
del "%LOCALAPPDATA%\frekwencja\session.json"
```

## Tabela

Kolumny: `Przedmiot`, `Ob.` (obecności), `SP` (spóźnienia), `U` (usprawiedliwione), `NU` (nieusprawiedliwione), `ZW` (zwolnienia), `%`.

**Dane nie są oficjalne.** Wynik powstaje z wpisów API Librusa, a nie z oficjalnych statystyk szkoły. Brak wpisu nie jest liczony jako obecność — API może nie obejmować wszystkich zrealizowanych zajęć.

## Problemy

- `Executable doesn't exist` — brak przeglądarki: `python -m playwright install chromium`.
- `HTTP 401` / `HTTP 403` — sesja wygasła: usuń plik sesji i uruchom ponownie.
- Brak wykrycia logowania przez 5 minut — okno zostało zamknięte albo logowanie nie zostało ukończone; uruchom ponownie.

## Testy

```sh
python -m unittest discover -s tests -v
```

Testy nie otwierają przeglądarki i nie łączą się z Librusem.

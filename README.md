# librus

Nieoficjalne CLI do Librusa dla wariantu olsztyńskiego (`synergia.edukacja.olsztyn.eu`).

## Wymagania

Windows 10/11 i Microsoft Edge. Zainstalowany program nie wymaga Pythona ani Go.

## Instalacja

Uruchom `librus-setup.exe`. Instalator:

- instaluje program w `%LOCALAPPDATA%\librus-cli`,
- dodaje ten katalog do PATH użytkownika,
- nie wymaga uprawnień administratora.

Po instalacji otwórz **nowy** terminal — dopiero wtedy zadziała `librus`.

## Użycie

```sh
librus login
librus frekwencja
librus frekwencja --m listopad
librus frekwencja --m november
librus frekwencja --m 11
librus frekwencja --m listopad --year 2026
librus logout
librus uninstall
```

`librus login` otwiera widoczne okno Edge na stronie logowania. Zaloguj się ręcznie; program nie pyta o hasło i go nie zapisuje. Po wykryciu sesji okno się zamyka, a sesja zostaje zapisana.

Pozostałe polecenia wymagają zapisanej sesji. Jeśli jej nie ma albo wygasła, program powie: `Uruchom: librus login`. `librus frekwencja` nigdy nie otwiera przeglądarki sam.

`--m` przyjmuje polskie i angielskie nazwy miesięcy, skróty oraz liczby 1–12. `--year` jest opcjonalny; bez niego liczy się każdy pasujący miesiąc w pobranych danych.

`librus logout` usuwa zapisaną sesję.

`librus uninstall` usuwa program, wpis PATH i wszystkie dane: sesję oraz starą sesję z `%LOCALAPPDATA%\frekwencja`. Domyślnie pyta o potwierdzenie; `--yes` pomija pytanie. Deinstalator uruchamia się po zakończeniu polecenia i może potrwać kilka sekund.

Deinstalacja przez Ustawienia Windows usuwa program i wpis PATH, ale zostawia `session.dat`. Użyj `librus uninstall`, jeśli chcesz usunąć również dane. Jeśli uruchamiasz `dist\librus.exe` bez instalatora, polecenie usunie dane, ale plik exe trzeba usunąć ręcznie.

## Sesja

Plik sesji:

```
%LOCALAPPDATA%\librus-cli\session.dat
```

Sesja jest zaszyfrowana przez Windows DPAPI i powiązana z bieżącym kontem Windows. Nie zawiera hasła, tylko ciasteczka sesji. Inny użytkownik ani inny komputer nie odszyfruje pliku.

**Nie udostępniaj `session.dat`** — to odpowiednik zalogowanej przeglądarki. `librus logout` usuwa plik.

Przy pierwszym uruchomieniu stara sesja z `%LOCALAPPDATA%\frekwencja\session.json` jest przenoszona automatycznie i usuwana.

## Dane

Wynik powstaje z wpisów API Librusa, nie z oficjalnych statystyk szkoły. API może nie obejmować wszystkich zrealizowanych zajęć, więc procent nie jest oficjalny. Brak wpisu nie jest liczony jako obecność.

Domyślnie: `(obecności + spóźnienia) / (obecności + spóźnienia + nieobecności U i NU)`. Zwolnienia są poza procentem.

## Budowanie

Wymagania: Go 1.27+ i Inno Setup 6.

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1 -Version 1.2.0
```

Wynik:

```
dist\librus.exe
dist\librus-setup.exe
```

Testy:

```sh
go test ./...
```

## Wydania

Wersja aplikacji jest w `internal/version/version.go`. Po podniesieniu wersji i pushu na `main` workflow `.github/workflows/release.yml` sprawdza, czy istnieje release `v<wersja>`. Jeśli nie, buduje `dist/librus-setup.exe`, tworzy tag i publikuje release z automatycznie wygenerowanymi notatkami. Jeśli release już istnieje, workflow nic nie robi. Pierwszy push po dodaniu workflow opublikuje bieżącą wersję, jeśli nie ma dla niej release.

Workflow można też uruchomić ręcznie (`workflow_dispatch`) z gałęzi `main`. Wersja z `internal/version/version.go` jest przekazywana do `build.ps1` i instalatora, więc to ona jest źródłem prawdy.

## Problemy

- `nie znaleziono Microsoft Edge` — zainstaluj Edge.
- `Sesja wygasła` — uruchom `librus login`.
- `librus` nie jest rozpoznawane — otwórz nowy terminal po instalacji.
- SmartScreen — instalator i program nie są podpisane certyfikatem; Windows może pokazać ostrzeżenie.

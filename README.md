# librus-cli

[![Downloads](https://img.shields.io/github/downloads/jotaroxyz/olsztyn-librus-cli/total?style=for-the-badge&logo=github)](https://github.com/jotaroxyz/olsztyn-librus-cli/releases/latest)
[![Release](https://img.shields.io/github/v/release/jotaroxyz/olsztyn-librus-cli?style=for-the-badge&logo=github)](https://github.com/jotaroxyz/olsztyn-librus-cli/releases/latest/)

[![Ko-fi](https://img.shields.io/badge/Ko--fi-support-FF5E5B?logo=kofi&logoColor=white&style=for-the-badge)](https://ko-fi.com/jotaroxyz)

Nieoficjalne CLI do Librusa dla wariantu olsztyńskiego (`synergia.edukacja.olsztyn.eu`).

## Wymagania

Windows 10/11 i Microsoft Edge albo inną przeglądarkę opartą na Chromium ustawioną jako domyślną. Zainstalowany program nie wymaga Go.

## Instalacja

Uruchom `librus-setup.exe`. Instalator:

- instaluje program w `%LOCALAPPDATA%\jotaroxyz\librus-cli`,
- dodaje ten katalog do PATH użytkownika,
- nie wymaga uprawnień administratora.

Po instalacji otwórz **nowy** terminal — dopiero wtedy zadziała `librus`.

## Użycie

| Polecenie | Działanie |
| --- | --- |
| `librus login` | Otwiera Edge, a gdy go nie ma — domyślną przeglądarkę opartą na Chromium, i zapisuje sesję. |
| `librus frekwencja` | Pokazuje wszystkie wpisy frekwencji zwrócone przez API, także starsze. |
| `librus frekwencja --m listopad` | Ogranicza wynik do wybranego miesiąca roku szkolnego klasy. |
| `librus frekwencja --semestr 1` | Ogranicza wynik do wybranego semestru klasy. |
| `librus grades` | Pokazuje wszystkie oceny zwrócone przez API; w terminalu otwiera interaktywny wykaz. |
| `librus grades --average` | Liczy nieoficjalne średnie ważone według wag kategorii i ustawień oceniania. |
| `librus timetable [--tomorrow \| --d DATA]` | Pokazuje plan na bieżący tydzień od poniedziałku do niedzieli lub zakres do 5 dni; `--tomorrow` pokazuje jutro (także w weekend), według czasu w Warszawie. |
| `librus exams` | Pokazuje terminy od dziś (czasu warszawskiego); rozpoznaje sprawdziany i egzaminy po słowach w kategorii lub treści. |
| `librus homework` | Pokazuje zadania według terminu oddania, bez terminu na końcu. Nie pobiera załączników. |
| `librus logout` | Usuwa zapisaną sesję i zapamiętane dane logowania. |
| `librus update` | Sprawdza w GitHubie, czy jest nowsza wersja, pobiera ją i uruchamia instalator. |
| `librus uninstall` | Usuwa program, wpis PATH i wszystkie dane. |
| `librus --convert` | Przenosi sesję ze starej instalacji i usuwa jej wpisy PATH. |

Przykłady:

```sh
librus login
librus frekwencja
librus frekwencja --m listopad
librus frekwencja --m november
librus frekwencja --m 11
librus frekwencja --semestr 1
librus frekwencja --semestr 2
librus grades
librus grades --average
librus timetable
librus timetable --d 3/4/2026
librus timetable --d 2026-03-03-2026-03-07
librus logout
librus uninstall
librus --convert
```

**konwersja instalacji.** Jeśli program wykryje jednocześnie starą i nową instalację w PATH, zablokuje działanie. Uruchom `librus --convert`, aby przenieść zapisaną sesję, usunąć starą instalację i jej wpisy PATH. Po zakończeniu otwórz nowy terminal, aby używać nowej ścieżki PATH.

**oceny.** `librus grades` grupuje oceny według przedmiotów w obramowanej tabeli. Oceny są wyświetlane w kwadratowych polach: czerwone oznaczają 1–2, żółte 3, zielone 4–6, a szare wartości neutralne, np. bz i np. Strzałki wybierają ocenę, Enter otwiera okno szczegółów na tabeli, a Esc je zamyka. Q kończy widok i przywraca terminal. Nauczyciel i komentarze są pobierane dopiero po otwarciu szczegółów; nieudane pobieranie można ponowić, otwierając ocenę ponownie. Średnie ważone oblicza `librus grades --average`; brak wyniku lub błąd pobierania średnich nie ukrywa ocen. Przekierowanie wejścia lub wyjścia zachowuje dotychczasową listę bez interakcji i dodatkowego pobierania średnich lub szczegółów.

**plan lekcji.** `librus timetable` otwiera w terminalu obramowany plan bieżącego tygodnia; w widoku interaktywnym pokazywane są dni od poniedziałku do piątku. `--tomorrow` pokazuje jedną kolumnę z jutrzejszym dniem, także w weekend. `--d` przyjmuje dokładną datę lub inkluzywny zakres do 5 dni w granicach roku szkolnego klasy zalogowanego ucznia, np. `--d 3/4/2026` albo `--d 2026-03-03-2026-03-07`; obsługuje formaty D/M/YY/YYYY, D.M.YY/YYYY, D-M-YY/YYYY i ISO `YYYY-MM-DD`. Daty liczbowe są domyślnie interpretowane jako dzień/miesiąc/rok; miesiąc/dzień jest używany tylko wtedy, gdy dzień/miesiąc jest niemożliwy. Dwucyfrowe lata oznaczają 2000–2099. `--d` i `--tomorrow` się wykluczają. E przechodzi do następnego tygodnia, W do poprzedniego; oba przesuwają cały widoczny zakres o 7 dni, a przy `--d` pozostają w granicach tego samego roku szkolnego. Bloki lekcji mają odstępy wewnętrzne i zewnętrzne; każdy przedmiot otrzymuje własny kolor tła RGB. Wydarzenia (np. sprawdzian, kartkówka lub zadanie) mają osobno wybierane karty obok lekcji; niedopasowane wydarzenia są pod planem dnia. ↑ ↓ wybierają kartę w tej samej kolumnie, a ← → przechodzą między lekcją i wydarzeniem, następnie do najbliższej karty w kolejnym dniu z wpisami. Enter otwiera okno z pełną nazwą przedmiotu, dniem i datą, numerem lekcji, godzinami, salą, nauczycielem i statusem. Jeśli blok łączy lekcję odwołaną z zastępstwem, okno pokazuje dane obu. Enter na karcie wydarzenia pokazuje pełny typ, opis, datę, godzinę i znany przedmiot. ↑ ↓ przewijają szczegóły, Esc zamyka okno, a Q przywraca terminal. PgUp/PgDn i Home/End przewijają plan. Długie nazwy przedmiotów są skracane do wielkich liter początkowych, a powtórzenia rozwijane. Przekierowanie wejścia lub wyjścia albo `TERM=dumb` zachowuje zwykłą listę lekcji. `NO_COLOR` wyłącza kolory. Odwołane lekcje mają ciemnoszare tło i przekreśloną nazwę. Przekreślenie działa w Windows Terminal, ale starsza konsola może go nie wyświetlać.

**Logowanie.** `librus login` otwiera widoczne okno Edge albo, gdy Edge nie jest zainstalowany, domyślnej przeglądarki opartej na Chromium. Zaloguj się ręcznie. Po udanym logowaniu lokalnym formularzem program pyta, czy zapamiętać użyty login i hasło do automatycznego logowania po wygaśnięciu sesji. Wpisz `t` lub `tak`, aby się zgodzić; domyślnie zapisuje się tylko sesja. Nie trzeba ponownie wpisywać hasła. Logowanie przez zewnętrznego dostawcę zapisuje tylko sesję. Nowe logowanie bez zgody na zapamiętanie usuwa wcześniej zapamiętane dane logowania.

**Sesja.** `frekwencja`, `grades`, `timetable`, `exams` i `homework` korzystają z tej samej zapisanej sesji. Gdy dostęp do API wygaśnie, polecenie najpierw próbuje raz go odnowić, jeśli sesja w portalu jest nadal aktywna. Tak odnowiony dostęp jest używany tylko w bieżącym poleceniu. Jeśli to nie wystarczy i zapamiętano dane logowania, program może raz otworzyć widoczne okno Edge albo domyślnej przeglądarki opartej na Chromium, zalogować się automatycznie i zapisać nową sesję na kolejne uruchomienia. Dodatkowa weryfikacja lub odrzucenie danych przez dostawcę może nadal wymagać ręcznego `librus login`.

**Filtry.** Daty roku szkolnego i koniec pierwszego semestru pochodzą z kalendarza klasy zalogowanego ucznia w Librusie. `--m` przyjmuje polskie i angielskie nazwy miesięcy, skróty oraz liczby 1–12. Uwzględnia tylko dni od początku do końca roku szkolnego włącznie. `--semestr 1` obejmuje dni od początku roku szkolnego do końca pierwszego semestru włącznie. `--semestr 2` zaczyna się następnego dnia i trwa do końca roku szkolnego włącznie. Filtry wykluczają się i pomijają wpisy z nieczytelną datą.

**Deinstalacja.** `librus uninstall` usuwa program, wpis PATH i wszystkie dane: sesję, pamięć podręczną aktualizacji oraz starą sesję z `%LOCALAPPDATA%\frekwencja`. Domyślnie pyta o potwierdzenie; `--yes` pomija pytanie. Deinstalator uruchamia się po zakończeniu polecenia i może potrwać kilka sekund.

Deinstalacja przez Ustawienia Windows usuwa program i wpis PATH, ale zostawia `session.dat`. Użyj `librus uninstall`, jeśli chcesz usunąć również dane. Jeśli uruchamiasz `dist\librus.exe` bez instalatora, polecenie usunie dane, ale plik exe trzeba usunąć ręcznie.

## Sesja

Plik sesji:

```
%LOCALAPPDATA%\jotaroxyz\librus-cli\session.dat
```

Sesja jest zaszyfrowana przez Windows DPAPI i powiązana z bieżącym kontem Windows. Zawiera ciasteczka sesji oraz login i hasło wyłącznie po zgodzie na ich zapamiętanie. Dane logowania są szyfrowane w tym samym pliku. Inny użytkownik ani inny komputer nie odszyfruje pliku.

**Nie udostępniaj `session.dat`** — zawiera dane dostępu do konta. `librus logout` usuwa sesję i zapamiętane dane logowania; `librus uninstall` również usuwa ten plik.

Przy pierwszym uruchomieniu stara sesja z `%LOCALAPPDATA%\frekwencja\session.json` jest przenoszona automatycznie i usuwana.

## Dane

Wynik powstaje z wpisów zwróconych przez API frekwencji Librusa. Nawet bez filtra API może nie zwrócić pełnej historii ani wpisów ze wszystkich zrealizowanych zajęć. Program nie uzupełnia braków planem lekcji: brak wpisu nie jest liczony jako obecność. Procent nie jest oficjalną statystyką szkoły.

Nazwy przedmiotów pochodzą z `Lessons` i `Subjects`. Plan lekcji w formacie JSON służy tylko do ustalenia brakujących nazw, nie frekwencji.

Domyślnie: `(obecności + spóźnienia) / (obecności + spóźnienia + nieobecności U i NU)`. Zwolnienia są poza procentem.

## Aktualizacje

`librus update` sprawdza najnowsze wydanie w GitHubie bez logowania i bez użycia pamięci podręcznej. Jeśli jest nowsza wersja, pobiera jej plik `librus-setup.exe` do osobnego katalogu tymczasowego i uruchamia instalator po zakończeniu polecenia. Instalator pokazuje postęp, zastępuje poprzednią instalację i zachowuje zapisaną sesję. Nie wymaga uprawnień administratora, nie zamyka automatycznie aplikacji ani nie uruchamia ponownie komputera. Po zakończeniu instalatora pliki tymczasowe są usuwane. Jeśli pobranie lub uruchomienie się nie powiedzie, program wypisze link do ręcznej instalacji.

Automatyczne sprawdzanie odbywa się najwyżej raz na 15 minut i nigdy nie instaluje aktualizacji. Powiadomienie zawiera link do pobrania. Pomoc globalna, `update`, `uninstall` i przerwane polecenia pomijają automatyczne sprawdzanie. Pomoc dla innych poleceń i błędne opcje mogą wyświetlić powiadomienie. Błędy automatycznego sprawdzania nie przerywają polecenia.

## Build

Wymagania: Windows, Go 1.27+ i Inno Setup 6.

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1
```

Uruchomienie polecenia z wersji przenośnej instaluje program w `%LOCALAPPDATA%\librus-cli`. Przenośny plik `librus.exe` pozostaje w dotychczasowym katalogu.

Wersja pochodzi z `internal/version/version.go`.

Wynik:

```
dist\librus.exe
dist\librus-setup.exe
```

Testy:

```sh
go test ./...
```

## Common issues

- `nie znaleziono przeglądarki do logowania` — zainstaluj Microsoft Edge albo ustaw zainstalowaną przeglądarkę opartą na Chromium jako domyślną.
- `Sesja wygasła` — uruchom `librus login`.
- `librus` nie jest rozpoznawane — otwórz nowy terminal po instalacji.
- SmartScreen — instalator i program nie są podpisane certyfikatem; Windows może pokazać ostrzeżenie.

## Licencja

Kod i oryginalne materiały: © 2026 Ren. Projekt jest udostępniany na licencji [MIT](LICENSE); informacje o zależnościach i znakach towarowych są w [NOTICE.md](NOTICE.md). Program można pobierać i używać bezpłatnie, ale informacja o prawach autorskich musi pozostać.

Wkład w projekt: [CONTRIBUTING.md](CONTRIBUTING.md).

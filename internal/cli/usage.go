//go:build windows

package cli

import (
	"fmt"
	"io"
)

var usageTexts = map[string]string{
	"login":  "Użycie: librus login\n",
	"logout": "Użycie: librus logout\n",
	"frekwencja": `Użycie: librus frekwencja [--m MIESIĄC | --semestr 1|2]

  Bez filtra: wszystkie wpisy zwrócone przez API.
  --m MIESIĄC      Wybrany miesiąc roku szkolnego, np. listopad, november, lis, 11.
  --semestr N      Semestr 1 lub 2 według kalendarza klasy.
  --m i --semestr wykluczają się.
`,
	"grades": `Użycie: librus grades [--average]

  Wszystkie oceny z podstawowego wykazu zwróconego przez API.
  --average    Pokaż nieoficjalne średnie ważone według ustawień oceniania.
  W terminalu: strzałki wybierają ocenę, Enter otwiera szczegóły, Esc zamyka okno, Q kończy widok.
  Po przekierowaniu wejścia lub wyjścia: zwykła lista ocen.
`,
	"timetable": `Użycie: librus timetable [--tomorrow | --d DATA]

  Bieżący tydzień od poniedziałku do niedzieli według czasu w Warszawie.
  --tomorrow    Pokaż tylko jutro, także w weekend; wyklucza się z --d.
  --d DATA      Pokaż datę lub zakres do 5 dni w roku szkolnym Twojej klasy; formaty D/M/RRRR, RRRR-MM-DD.
  W terminalu: E następny tydzień, W poprzedni; strzałki wybierają lekcję lub wydarzenie, Enter otwiera szczegóły, Esc zamyka okno, Q kończy widok.
  Wydarzenia mają osobne karty obok lekcji; niedopasowane są pod planem dnia.
  PgUp/PgDn i Home/End przewijają plan; ↑ ↓ przewijają szczegóły.
  Po przekierowaniu wejścia lub wyjścia albo przy TERM=dumb: zwykła lista lekcji.
`,
	"exams":    "Użycie: librus exams\n\n  Nadchodzące sprawdziany i egzaminy, włącznie z dzisiejszymi.\n",
	"homework": "Użycie: librus homework\n\n  Zadania według terminu oddania, bez terminu na końcu. Bez załączników.\n",
	"update": `Użycie: librus update

  Sprawdza w GitHubie, czy jest nowsza wersja, pobiera ją i uruchamia instalator
  po zakończeniu polecenia. Instalator pokazuje postęp i zachowuje sesję.
`,
	"uninstall": `Użycie: librus uninstall [--yes]

  --yes, -y    Nie pytaj o potwierdzenie.
`,
	"--convert": "Użycie: librus --convert\n",
}

func usage(w io.Writer) {
	fmt.Fprint(w, "Użycie: librus <polecenie> [opcje]\n\nPolecenia:\n")
	listCommands(w, false)
	fmt.Fprint(w, `
Opcje frekwencji:
  --m MIESIĄC      Wybrany miesiąc roku szkolnego (listopad, november, 11)
  --semestr N      Semestr 1 lub 2 według kalendarza klasy

Globalne:
`)
	listCommands(w, true)
}

func listCommands(w io.Writer, global bool) {
	for _, cmd := range commands {
		if cmd.global == global {
			fmt.Fprintf(w, "  %-13s%s\n", cmd.name, cmd.summary)
		}
	}
}

//go:build windows

package cli

import (
	"fmt"
	"io"
)

// plainUsage writes the usage line of a command without options.
func plainUsage(name string) func(io.Writer) {
	return func(w io.Writer) { fmt.Fprintln(w, "Użycie: librus "+name) }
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

func updateUsage(w io.Writer) {
	fmt.Fprint(w, `Użycie: librus update

  Sprawdza w GitHubie, czy jest nowsza wersja, pobiera ją i uruchamia instalator
  po zakończeniu polecenia. Instalator pokazuje postęp i zachowuje sesję.
`)
}

func uninstallUsage(w io.Writer) {
	fmt.Fprint(w, `Użycie: librus uninstall [--yes]

  --yes, -y    Nie pytaj o potwierdzenie.
`)
}

func frekwencjaUsage(w io.Writer) {
	fmt.Fprint(w, `Użycie: librus frekwencja [--m MIESIĄC | --semestr 1|2]

  Bez filtra: wszystkie wpisy zwrócone przez API.
  --m MIESIĄC      Wybrany miesiąc roku szkolnego, np. listopad, november, lis, 11.
  --semestr N      Semestr 1 lub 2 według kalendarza klasy.
  --m i --semestr wykluczają się.
`)
}

// schoolUsageArgs is the options part of a school command's usage line.
var schoolUsageArgs = map[string]string{
	"grades":    " [--average]",
	"timetable": " [--tomorrow | --d DATA]",
}

func schoolUsage(w io.Writer, command string) {
	fmt.Fprintf(w, "Użycie: librus %s%s\n\n", command, schoolUsageArgs[command])
	switch command {
	case "grades":
		fmt.Fprintln(w, "  Wszystkie oceny z podstawowego wykazu zwróconego przez API.")
		fmt.Fprintln(w, "  --average    Pokaż nieoficjalne średnie ważone według ustawień oceniania.")
		fmt.Fprintln(w, "  W terminalu: strzałki wybierają ocenę, Enter otwiera szczegóły, Esc zamyka okno, Q kończy widok.")
		fmt.Fprintln(w, "  Po przekierowaniu wejścia lub wyjścia: zwykła lista ocen.")
	case "timetable":
		fmt.Fprintln(w, "  Bieżący tydzień od poniedziałku do niedzieli według czasu w Warszawie.")
		fmt.Fprintln(w, "  --tomorrow    Pokaż tylko jutro, także w weekend; wyklucza się z --d.")
		fmt.Fprintln(w, "  --d DATA      Pokaż datę lub zakres do 5 dni w roku szkolnym Twojej klasy; formaty D/M/RRRR, RRRR-MM-DD.")
		fmt.Fprintln(w, "  W terminalu: E następny tydzień, W poprzedni; strzałki wybierają lekcję lub wydarzenie, Enter otwiera szczegóły, Esc zamyka okno, Q kończy widok.")
		fmt.Fprintln(w, "  Wydarzenia mają osobne karty obok lekcji; niedopasowane są pod planem dnia.")
		fmt.Fprintln(w, "  PgUp/PgDn i Home/End przewijają plan; ↑ ↓ przewijają szczegóły.")
		fmt.Fprintln(w, "  Po przekierowaniu wejścia lub wyjścia albo przy TERM=dumb: zwykła lista lekcji.")
	case "exams":
		fmt.Fprintln(w, "  Nadchodzące sprawdziany i egzaminy, włącznie z dzisiejszymi.")
	case "homework":
		fmt.Fprintln(w, "  Zadania według terminu oddania, bez terminu na końcu. Bez załączników.")
	}
}

//go:build windows

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	_ "time/tzdata" // Windows may not have an IANA time zone database.

	"librus/internal/librus"
	"librus/internal/render"
)

func runSchool(ctx context.Context, command string, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags(command)
	var tomorrow bool
	var average bool
	if command == "grades" {
		flags.BoolVar(&average, "average", false, "")
	}
	if command == "timetable" {
		flags.BoolVar(&tomorrow, "tomorrow", false, "")
	}
	if done, code := parseFlags(flags, args, func(w io.Writer) { schoolUsage(w, command) }, out, errOut); done {
		return code
	}

	client, code := schoolClient(ctx, deps, errOut)
	if code != 0 {
		return code
	}
	var day time.Time
	if command == "timetable" || command == "exams" {
		if deps.Now == nil {
			return missingDependency(errOut, "zegar")
		}
		warsaw, err := time.LoadLocation("Europe/Warsaw")
		if err != nil {
			return fail(errOut, "nie można wczytać strefy czasowej Europe/Warsaw: "+err.Error(), nil)
		}
		day = deps.Now().In(warsaw)
		if tomorrow {
			day = day.AddDate(0, 0, 1)
		}
	}

	var writeReport func() error
	var err error
	switch command {
	case "grades":
		if average {
			var rows []librus.SubjectAverage
			rows, err = client.Averages(ctx)
			writeReport = func() error { return render.Averages(out, rows) }
			break
		}
		var rows []librus.GradeRow
		rows, err = client.Grades(ctx)
		writeReport = func() error { return render.Grades(out, rows) }
		input := deps.Stdin
		if input == nil {
			input = os.Stdin
		}
		if err == nil && render.InteractiveGrades(input, out) {
			var averages []librus.SubjectAverage
			var averageErr error
			if len(rows) > 0 {
				averages, averageErr = client.Averages(ctx)
			}
			if errors.Is(averageErr, context.Canceled) {
				err = averageErr
			}
			writeReport = func() error {
				if averageErr != nil {
					fmt.Fprint(errOut, "Średnie niedostępne. ")
					reportError(errOut, averageErr)
				}
				return render.GradesView(ctx, input, out, rows, averages, averageErr == nil, client.GradeDetails)
			}
		}
	case "timetable":
		var days []librus.PlanDay
		days, err = client.Schedule(ctx, day, tomorrow)
		input := deps.Stdin
		if input == nil {
			input = os.Stdin
		}
		writeReport = func() error { return render.TimetableView(ctx, input, out, days) }
	case "exams":
		var items []librus.Exam
		items, err = client.Exams(ctx, day)
		writeReport = func() error { return render.Exams(out, items) }
	case "homework":
		var items []librus.Assignment
		items, err = client.Homework(ctx)
		writeReport = func() error { return render.Homework(out, items) }
	}
	if ctx.Err() == context.Canceled {
		return ExitInterrupted
	}
	if err != nil {
		return reportError(errOut, err)
	}
	err = writeReport()
	if ctx.Err() == context.Canceled {
		return ExitInterrupted
	}
	return reportRenderError(errOut, err)
}

func schoolClient(ctx context.Context, deps Deps, errOut io.Writer) (*librus.Client, int) {
	if err := ctx.Err(); err != nil {
		return nil, reportError(errOut, err)
	}
	if deps.Store == nil {
		return nil, missingDependency(errOut, "sesja")
	}
	state, err := loadSession(deps)
	if err != nil {
		return nil, reportSessionError(errOut, err)
	}
	if deps.NewClient == nil {
		return nil, missingDependency(errOut, "klient API")
	}
	client := deps.NewClient(state)
	fmt.Fprintln(errOut, "Pobieranie danych…")
	return client, 0
}

func reportRenderError(errOut io.Writer, err error) int {
	if err != nil {
		fmt.Fprintln(errOut, "Błąd wyświetlania:", err)
		return 1
	}
	return 0
}

func schoolUsage(w io.Writer, command string) {
	fmt.Fprintf(w, "Użycie: librus %s", command)
	if command == "grades" {
		fmt.Fprint(w, " [--average]")
	}
	if command == "timetable" {
		fmt.Fprint(w, " [--tomorrow]")
	}
	fmt.Fprint(w, "\n\n")
	switch command {
	case "grades":
		fmt.Fprintln(w, "  Wszystkie oceny z podstawowego wykazu zwróconego przez API.")
		fmt.Fprintln(w, "  --average    Pokaż nieoficjalne średnie ważone według ustawień oceniania.")
		fmt.Fprintln(w, "  W terminalu: strzałki wybierają ocenę, Enter otwiera szczegóły, Esc zamyka okno, Q kończy widok.")
		fmt.Fprintln(w, "  Po przekierowaniu wejścia lub wyjścia: zwykła lista ocen.")
	case "timetable":
		fmt.Fprintln(w, "  Bieżący tydzień od poniedziałku do piątku według czasu w Warszawie.")
		fmt.Fprintln(w, "  --tomorrow    Pokaż tylko jutro, także w weekend.")
		fmt.Fprintln(w, "  W terminalu: strzałki wybierają lekcję, Enter otwiera szczegóły, Esc zamyka okno, Q kończy widok.")
		fmt.Fprintln(w, "  PgUp/PgDn i Home/End przewijają plan; ↑ ↓ przewijają szczegóły.")
		fmt.Fprintln(w, "  Po przekierowaniu wejścia lub wyjścia albo przy TERM=dumb: zwykła lista lekcji.")
	case "exams":
		fmt.Fprintln(w, "  Nadchodzące sprawdziany i egzaminy, włącznie z dzisiejszymi.")
	case "homework":
		fmt.Fprintln(w, "  Zadania według terminu oddania, bez terminu na końcu. Bez załączników.")
	}
}

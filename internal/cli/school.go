//go:build windows

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
	_ "time/tzdata" // Windows may not have an IANA time zone database.

	"librus/internal/librus"
	"librus/internal/render"
	"librus/internal/session"
)

func runSchool(ctx context.Context, command string, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags(command)
	var tomorrow bool
	var dateArg string
	var average bool
	if command == "grades" {
		flags.BoolVar(&average, "average", false, "")
	}
	if command == "timetable" {
		flags.BoolVar(&tomorrow, "tomorrow", false, "")
		flags.StringVar(&dateArg, "d", "", "")
	}
	if done, code := parseFlags(flags, args, func(w io.Writer) { schoolUsage(w, command) }, out, errOut); done {
		return code
	}

	dateSpecified := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "d" {
			dateSpecified = true
		}
	})
	var first, last time.Time
	if command == "timetable" {
		if dateSpecified && tomorrow {
			return fail(errOut, "opcje --d i --tomorrow wykluczają się", func(w io.Writer) { schoolUsage(w, command) })
		}
		if dateSpecified {
			warsaw, err := time.LoadLocation("Europe/Warsaw")
			if err != nil {
				return fail(errOut, "nie można wczytać strefy czasowej Europe/Warsaw: "+err.Error(), nil)
			}
			first, last, err = parseTimetableDateRange(dateArg, warsaw)
			if err != nil {
				return fail(errOut, err.Error(), func(w io.Writer) { schoolUsage(w, command) })
			}
		}
	}

	client, code := schoolClient(ctx, deps, errOut)
	if code != 0 {
		return code
	}
	var day time.Time
	if command == "timetable" {
		if !dateSpecified {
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
			first = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, warsaw)
			last = first
		}
	} else if command == "exams" {
		if deps.Now == nil {
			return missingDependency(errOut, "zegar")
		}
		warsaw, err := time.LoadLocation("Europe/Warsaw")
		if err != nil {
			return fail(errOut, "nie można wczytać strefy czasowej Europe/Warsaw: "+err.Error(), nil)
		}
		day = deps.Now().In(warsaw)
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
		var year *librus.SchoolYear
		if dateSpecified {
			year, err = client.SchoolYear(ctx)
			if err != nil {
				return reportError(errOut, err)
			}
		}
		load := func(ctx context.Context, from, to time.Time) ([]librus.PlanDay, error) {
			return loadTimetable(ctx, client, year, from, to, !dateSpecified && !tomorrow)
		}
		var days []librus.PlanDay
		days, err = load(ctx, first, last)
		input := deps.Stdin
		if input == nil {
			input = os.Stdin
		}
		writeReport = func() error { return render.TimetableView(ctx, input, out, days, load) }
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

func loadTimetable(ctx context.Context, client *librus.Client, year *librus.SchoolYear, first, last time.Time, weekly bool) ([]librus.PlanDay, error) {
	if year != nil && (!year.IncludesDate(first) || !year.IncludesDate(last)) {
		return nil, errors.New("daty planu muszą mieścić się w roku szkolnym Twojej klasy")
	}
	var days []librus.PlanDay
	var err error
	if weekly {
		days, err = client.Schedule(ctx, first, false)
	} else {
		days, err = client.ScheduleRange(ctx, first, last)
	}
	if err != nil {
		return nil, err
	}
	return client.EnrichSchedule(ctx, days)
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
	credentials := state.Credentials
	if credentials != nil && credentials.Username != "" && credentials.Password != "" && deps.LoginWithCredentials == nil {
		return nil, missingDependency(errOut, "automatyczne logowanie")
	}
	client := deps.NewClient(state)
	if credentials != nil && credentials.Username != "" && credentials.Password != "" {
		saved := *credentials
		client.Reauthenticate = func(ctx context.Context) (*session.State, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			fmt.Fprintln(errOut, "Sesja wygasła. Loguję ponownie w oknie przeglądarki…")
			copy := saved
			fresh, err := deps.LoginWithCredentials(ctx, &copy)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(err, context.Canceled) {
				return nil, context.Canceled
			}
			if err != nil || fresh == nil || !usableCookies(fresh.Cookies) {
				return nil, errors.New("nie udało się automatycznie zalogować; uruchom librus login")
			}
			replacement := *fresh
			remembered := saved
			replacement.Credentials = &remembered
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := deps.Store.Save(&replacement); err != nil {
				return nil, fmt.Errorf("nie można zapisać odnowionej sesji: %w", err)
			}
			return &replacement, nil
		}
	}
	fmt.Fprintln(errOut, "Pobieranie danych…")
	return client, 0
}

func usableCookies(cookies []session.Cookie) bool {
	for _, cookie := range cookies {
		if cookie.Name != "" && cookie.Value != "" && cookie.Domain != "" {
			return true
		}
	}
	return false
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
		fmt.Fprint(w, " [--tomorrow | --d DATA]")
	}
	fmt.Fprint(w, "\n\n")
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

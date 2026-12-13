//go:build windows

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"
	_ "time/tzdata" // Windows may not have an IANA time zone database.

	"librus/internal/librus"
	"librus/internal/render"
	"librus/internal/session"
)

func runGrades(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags(cmd.name)
	average := flags.Bool("average", false, "")
	if done, code := parseFlags(flags, args, cmd.usage, out, errOut); done {
		return code
	}

	client, code := authClient(ctx, deps, errOut)
	if code != 0 {
		return code
	}
	if *average {
		rows, err := client.Averages(ctx)
		return finishSchool(ctx, errOut, err, func() error { return render.Averages(out, rows) })
	}
	book, err := client.GradesBook(ctx)
	rows := book.Rows
	if err != nil || !render.Interactive(deps.stdin(), out) {
		return finishSchool(ctx, errOut, err, func() error { return render.Grades(out, rows) })
	}
	var averages []librus.SubjectAverage
	var averageErr error
	if len(rows) > 0 {
		averages, averageErr = client.AveragesFor(ctx, book)
	}
	if errors.Is(averageErr, context.Canceled) {
		return ExitInterrupted
	}
	if averageErr != nil {
		fmt.Fprint(errOut, "Średnie niedostępne. ")
		reportError(errOut, averageErr)
	}
	return finishSchool(ctx, errOut, nil, func() error {
		return render.GradesView(ctx, deps.stdin(), out, rows, averages, averageErr == nil, func(ctx context.Context, id librus.FlexID) (librus.GradeDetails, error) {
			return client.GradeDetails(ctx, book, id)
		})
	})
}

func runTimetableCmd(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags(cmd.name)
	tomorrow := flags.Bool("tomorrow", false, "")
	dateArg := flags.String("d", "", "")
	if done, code := parseFlags(flags, args, cmd.usage, out, errOut); done {
		return code
	}

	dateSpecified := false
	flags.Visit(func(f *flag.Flag) { dateSpecified = dateSpecified || f.Name == "d" })
	if dateSpecified && *tomorrow {
		return fail(errOut, "opcje --d i --tomorrow wykluczają się", cmd.usage)
	}
	warsaw, code := warsawLocation(errOut)
	if code != 0 {
		return code
	}
	var first, last time.Time
	if dateSpecified {
		var err error
		first, last, err = parseTimetableDateRange(*dateArg, warsaw)
		if err != nil {
			return fail(errOut, err.Error(), cmd.usage)
		}
	}

	client, code := authClient(ctx, deps, errOut)
	if code != 0 {
		return code
	}
	if !dateSpecified {
		if deps.Now == nil {
			return missingDependency(errOut, "zegar")
		}
		day := deps.Now().In(warsaw)
		if *tomorrow {
			day = day.AddDate(0, 0, 1)
		}
		first = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, warsaw)
		last = first
	}

	var year *librus.SchoolYear
	if dateSpecified {
		var err error
		year, err = client.SchoolYear(ctx)
		if err != nil {
			return reportError(errOut, err)
		}
	}
	load := func(ctx context.Context, from, to time.Time) ([]librus.PlanDay, error) {
		return loadTimetable(ctx, client, year, from, to, !dateSpecified && !*tomorrow)
	}
	days, err := load(ctx, first, last)
	return finishSchool(ctx, errOut, err, func() error { return render.TimetableView(ctx, deps.stdin(), out, days, load) })
}

func runExams(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	if done, code := parseFlags(commandFlags(cmd.name), args, cmd.usage, out, errOut); done {
		return code
	}

	client, code := authClient(ctx, deps, errOut)
	if code != 0 {
		return code
	}
	if deps.Now == nil {
		return missingDependency(errOut, "zegar")
	}
	warsaw, code := warsawLocation(errOut)
	if code != 0 {
		return code
	}
	items, err := client.Exams(ctx, deps.Now().In(warsaw))
	return finishSchool(ctx, errOut, err, func() error { return render.Exams(out, items) })
}

func runHomework(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	if done, code := parseFlags(commandFlags(cmd.name), args, cmd.usage, out, errOut); done {
		return code
	}

	client, code := authClient(ctx, deps, errOut)
	if code != 0 {
		return code
	}
	items, err := client.Homework(ctx)
	return finishSchool(ctx, errOut, err, func() error { return render.Homework(out, items) })
}

func finishSchool(ctx context.Context, errOut io.Writer, err error, writeReport func() error) int {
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

func warsawLocation(errOut io.Writer) (*time.Location, int) {
	location, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		return nil, fail(errOut, "nie można wczytać strefy czasowej Europe/Warsaw: "+err.Error(), nil)
	}
	return location, 0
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

func authClient(ctx context.Context, deps Deps, errOut io.Writer) (*librus.Client, int) {
	if err := ctx.Err(); err != nil {
		return nil, reportError(errOut, err)
	}
	if deps.Store == nil {
		return nil, missingDependency(errOut, "sesja")
	}
	state, err := deps.Store.Load()
	if err != nil {
		return nil, reportSessionError(errOut, err)
	}
	if !state.Usable() {
		return nil, reportSessionError(errOut, session.ErrNoSession)
	}
	if deps.NewClient == nil {
		return nil, missingDependency(errOut, "klient API")
	}
	credentials := state.Credentials
	remembered := credentials != nil && credentials.Username != "" && credentials.Password != ""
	if remembered && deps.LoginWithCredentials == nil {
		return nil, missingDependency(errOut, "automatyczne logowanie")
	}
	client := deps.NewClient(state)
	if remembered {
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
			if err != nil || !fresh.Usable() {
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

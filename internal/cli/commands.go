//go:build windows

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"librus/internal/librus"
	"librus/internal/render"
)

func runLogin(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	if done, code := parseFlags(commandFlags(cmd.name), args, cmd.usage, out, errOut); done {
		return code
	}
	if deps.Store == nil || deps.Login == nil {
		return missingDependency(errOut, "logowanie")
	}
	fmt.Fprintln(errOut, "Otwieram okno logowania... Zaloguj się, aplikacja wykryje sesję automatycznie.")
	state, err := deps.Login(ctx)
	if errors.Is(err, context.Canceled) {
		return ExitInterrupted
	}
	if err != nil {
		fmt.Fprintln(errOut, "Błąd:", err)
		return 1
	}
	if state == nil {
		fmt.Fprintln(errOut, "Błąd: nie udało się odczytać sesji.")
		return 1
	}
	candidate := state.Credentials
	state.Credentials = nil
	available := candidate != nil && candidate.Username != "" && candidate.Password != ""
	if available && confirm(ctx, deps.stdin(), errOut, "Zapisać login i hasło, aby automatycznie logować się po wygaśnięciu sesji? [t/N] ", "t", "tak") {
		remembered := *candidate
		state.Credentials = &remembered
	}
	if ctx.Err() != nil {
		state.Credentials = nil
		return ExitInterrupted
	}
	if err := deps.Store.Save(state); err != nil {
		fmt.Fprintln(errOut, "Błąd zapisu sesji:", err)
		return 1
	}
	fmt.Fprintln(out, "Zalogowano. Sesja zapisana.")
	if !available {
		fmt.Fprintln(out, "Dane logowania niedostępne do zapamiętania. Zapisano tylko sesję.")
	}
	return 0
}

// confirm writes prompt to promptTo and reports whether one line read from
// input is in accepted. prompts keep their historical streams: login asks on
// errOut, uninstall on out. a nil ctx reads synchronously; a non-nil ctx stops
// waiting on cancellation and leaves the blocked read behind.
func confirm(ctx context.Context, input io.Reader, promptTo io.Writer, prompt string, accepted ...string) bool {
	fmt.Fprint(promptTo, prompt)
	if ctx == nil {
		ctx = context.Background()
	}
	answer := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 256), 1024)
		value := ""
		if scanner.Scan() {
			value = strings.ToLower(strings.TrimSpace(scanner.Text()))
		}
		answer <- value
	}()
	select {
	case <-ctx.Done():
		return false
	case value := <-answer:
		return ctx.Err() == nil && slices.Contains(accepted, value)
	}
}

func runLogout(cmd commandDescriptor, _ context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	if done, code := parseFlags(commandFlags(cmd.name), args, cmd.usage, out, errOut); done {
		return code
	}
	if deps.Store == nil {
		return missingDependency(errOut, "sesja")
	}
	if err := deps.Store.Delete(); err != nil {
		fmt.Fprintln(errOut, "Błąd usuwania sesji:", err)
		return 1
	}
	fmt.Fprintln(out, "Wylogowano.")
	return 0
}

func runFrekwencja(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags(cmd.name)
	monthArg := flags.String("m", "", "")
	semesterArg := flags.String("semestr", "", "")
	if done, code := parseFlags(flags, args, cmd.usage, out, errOut); done {
		return code
	}

	if *monthArg != "" && *semesterArg != "" {
		return fail(errOut, "--m i --semestr wykluczają się.", cmd.usage)
	}
	var f filter
	if *monthArg != "" {
		month, err := librus.ParseMonth(*monthArg)
		if err != nil {
			return fail(errOut, err.Error(), cmd.usage)
		}
		f.month, f.scope = month, librus.MonthNamePL(month)
	}
	if *semesterArg != "" {
		semester, err := librus.ParseSemester(*semesterArg)
		if err != nil {
			return fail(errOut, err.Error(), cmd.usage)
		}
		f.semester, f.scope = semester, librus.SemesterLabel(semester)
	}

	client, code := authClient(ctx, deps, errOut)
	if code != 0 {
		return code
	}
	var year *librus.SchoolYear
	if f.month != 0 || f.semester != 0 {
		var err error
		year, err = client.SchoolYear(ctx)
		if err != nil {
			return reportError(errOut, err)
		}
	}
	if f.month != 0 && !year.IncludesMonth(f.month) {
		if err := ctx.Err(); err != nil {
			return reportError(errOut, err)
		}
		fmt.Fprintf(out, "Brak wpisów: %s.\n", f.scope)
		return 0
	}
	records, err := client.Attendances(ctx)
	if err != nil {
		return reportError(errOut, err)
	}

	if year != nil {
		if f.month != 0 {
			records = year.FilterMonth(records, f.month)
		} else {
			records = year.FilterSemester(records, f.semester)
		}
		if len(records) == 0 {
			fmt.Fprintf(out, "Brak wpisów: %s.\n", f.scope)
			return 0
		}
	}

	report, err := librus.Collect(ctx, client, records, librus.DefaultDelay)
	if err != nil {
		return reportError(errOut, err)
	}
	return reportRenderError(errOut, render.Attendance(out, report, f.scope, colorEnabled(out)))
}

func runUpdate(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	if done, code := parseFlags(commandFlags(cmd.name), args, cmd.usage, out, errOut); done {
		return code
	}
	if ctx.Err() != nil {
		return ExitInterrupted
	}
	if deps.Update == nil {
		return missingDependency(errOut, "aktualizacja")
	}

	fmt.Fprintln(errOut, "Sprawdzanie i pobieranie aktualizacji…")
	url, err := deps.Update(ctx)
	switch {
	case url != "" && err == nil:
		fmt.Fprintln(out, "Uruchomiono aktualizację. Instalator rozpocznie pracę po zakończeniu polecenia.")
	case ctx.Err() != nil || errors.Is(err, context.Canceled):
		return ExitInterrupted
	case err != nil && url != "":
		fmt.Fprintf(errOut, "Błąd: nie udało się pobrać lub uruchomić instalatora. Pobierz i uruchom instalator ręcznie: %s\n", url)
		return 1
	case err != nil:
		fmt.Fprintln(errOut, "Błąd: nie udało się odczytać poprawnych danych o najnowszym wydaniu z GitHuba.")
		return 1
	default:
		fmt.Fprintln(out, "Brak nowszej wersji.")
	}
	return 0
}

func runUninstall(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags(cmd.name)
	yes := flags.Bool("yes", false, "")
	flags.BoolVar(yes, "y", false, "")
	if done, code := parseFlags(flags, args, cmd.usage, out, errOut); done {
		return code
	}

	if !*yes && !confirm(nil, deps.stdin(), out, "To usunie program librus i wszystkie jego dane (sesję). Kontynuować? [t/N] ", "t", "tak", "y", "yes") {
		fmt.Fprintln(out, "Anulowano.")
		return 0
	}

	if deps.Uninstall == nil {
		return missingDependency(errOut, "deinstalator")
	}
	fmt.Fprintln(errOut, "Usuwanie programu i danych...")
	if err := deps.Uninstall(ctx, deps.Store); err != nil {
		if errors.Is(err, context.Canceled) {
			return ExitInterrupted
		}
		fmt.Fprintln(errOut, "Błąd:", err)
		return 1
	}
	fmt.Fprintln(out, "Uruchomiono deinstalator. Program i dane zostaną usunięte.")
	return 0
}

// filter narrows the attendance records; zero values mean no filter.
type filter struct {
	month    time.Month
	semester int
	scope    string
}

// colorEnabled reports whether w is a terminal that should get ANSI colours.
func colorEnabled(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && render.ColorEnabled(file)
}

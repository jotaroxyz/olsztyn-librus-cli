//go:build windows

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"librus/internal/librus"
	"librus/internal/render"
	"librus/internal/session"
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
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return ExitInterrupted
		}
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
	if available {
		input := deps.Stdin
		if input == nil {
			input = os.Stdin
		}
		if confirm(ctx, input, errOut, "Zapisać login i hasło, aby automatycznie logować się po wygaśnięciu sesji? [t/N] ", "t", "tak") {
			copy := *candidate
			state.Credentials = &copy
		}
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

// prompts keep their historical streams: login asks on errOut, uninstall on
// out; confirm writes the prompt to the writer the caller passes and reads
// one line. ctx != nil reads cancellably (login); ctx == nil reads
// synchronously (uninstall), as before.
func confirm(ctx context.Context, input io.Reader, promptTo io.Writer, prompt string, accepted ...string) bool {
	fmt.Fprint(promptTo, prompt)
	acceptedValue := func(value string) bool {
		for _, candidate := range accepted {
			if value == candidate {
				return true
			}
		}
		return false
	}
	if ctx == nil {
		answer, _ := bufio.NewReader(input).ReadString('\n')
		return acceptedValue(strings.ToLower(strings.TrimSpace(answer)))
	}
	answer := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 256), 1024)
		yes := false
		if scanner.Scan() {
			yes = scanner.Err() == nil && acceptedValue(strings.ToLower(strings.TrimSpace(scanner.Text())))
		}
		answer <- yes
	}()
	select {
	case <-ctx.Done():
		return false
	case yes := <-answer:
		return ctx.Err() == nil && yes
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

	f, err := parseFilter(*monthArg, *semesterArg)
	if err != nil {
		return fail(errOut, err.Error(), cmd.usage)
	}
	client, code := authClient(ctx, deps, errOut)
	if code != 0 {
		return code
	}
	var year *librus.SchoolYear
	if f.month != 0 || f.semester != 0 {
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

	if !*yes {
		input := deps.Stdin
		if input == nil {
			input = os.Stdin
		}
		if !confirm(nil, input, out, "To usunie program librus i wszystkie jego dane (sesję). Kontynuować? [t/N] ", "t", "tak", "y", "yes") {
			fmt.Fprintln(out, "Anulowano.")
			return 0
		}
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

// parseFilter resolves --m/--semestr, which are mutually exclusive.
func parseFilter(monthArg, semesterArg string) (filter, error) {
	if monthArg != "" && semesterArg != "" {
		return filter{}, errors.New("--m i --semestr wykluczają się.")
	}
	var f filter
	if monthArg != "" {
		month, err := librus.ParseMonth(monthArg)
		if err != nil {
			return filter{}, err
		}
		f.month = month
		f.scope = librus.MonthNamePL(month)
	}
	if semesterArg != "" {
		semester, err := librus.ParseSemester(semesterArg)
		if err != nil {
			return filter{}, err
		}
		f.semester = semester
		f.scope = librus.SemesterLabel(semester)
	}
	return f, nil
}

// loadSession returns the saved session or a typed session error.
func loadSession(deps Deps) (*session.State, error) {
	state, err := deps.Store.Load()
	if err != nil {
		return nil, err
	}
	if !state.Usable() {
		return nil, session.ErrNoSession
	}
	return state, nil
}

// colorEnabled reports whether w is a terminal that should get ANSI colours.
func colorEnabled(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && render.ColorEnabled(file)
}

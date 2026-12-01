//go:build windows

package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"librus/internal/librus"
	"librus/internal/render"
	"librus/internal/session"
	"librus/internal/version"
)

// Deps keeps the command layer testable: main supplies the real browser login
// and API client, tests can supply fakes.
type Deps struct {
	Store     *session.Store
	Login     func(context.Context) (*session.State, error)
	NewClient func(*session.State) *librus.Client
	Uninstall func(context.Context, *session.Store) error
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
}

func Run(ctx context.Context, args []string, deps Deps) int {
	out := deps.Stdout
	if out == nil {
		out = os.Stdout
	}
	errOut := deps.Stderr
	if errOut == nil {
		errOut = os.Stderr
	}

	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage(out)
		return 0
	}
	if args[0] == "--version" || args[0] == "-version" {
		fmt.Fprintf(out, "librus %s\n", version.Version)
		return 0
	}

	command, rest := args[0], args[1:]
	switch command {
	case "login":
		if hasHelp(rest) {
			fmt.Fprintln(out, "Użycie: librus login")
			return 0
		}
		if len(rest) > 0 {
			return fail(errOut, "nieoczekiwany argument: "+rest[0], nil)
		}
		return runLogin(ctx, deps, out, errOut)
	case "logout":
		if hasHelp(rest) {
			fmt.Fprintln(out, "Użycie: librus logout")
			return 0
		}
		if len(rest) > 0 {
			return fail(errOut, "nieoczekiwany argument: "+rest[0], nil)
		}
		return runLogout(deps, out, errOut)
	case "frekwencja":
		if hasHelp(rest) {
			frekwencjaUsage(out)
			return 0
		}
		return runFrekwencja(ctx, deps, rest, out, errOut)
	case "uninstall":
		if hasHelp(rest) {
			uninstallUsage(out)
			return 0
		}
		return runUninstall(ctx, deps, rest, out, errOut)
	default:
		fmt.Fprintf(errOut, "Błąd: nieznane polecenie %q.\n\n", command)
		usage(errOut)
		return 1
	}
}

func runLogin(ctx context.Context, deps Deps, out, errOut io.Writer) int {
	if deps.Store == nil || deps.Login == nil {
		fmt.Fprintln(errOut, "Błąd: aplikacja nie ma skonfigurowanego logowania.")
		return 1
	}
	fmt.Fprintln(errOut, "Otwieram okno logowania... Zaloguj się, aplikacja wykryje sesję automatycznie.")
	state, err := deps.Login(ctx)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return 130
		}
		fmt.Fprintln(errOut, "Błąd:", err)
		return 1
	}
	if state == nil {
		fmt.Fprintln(errOut, "Błąd: nie udało się odczytać sesji.")
		return 1
	}
	if err := deps.Store.Save(state); err != nil {
		fmt.Fprintln(errOut, "Błąd zapisu sesji:", err)
		return 1
	}
	fmt.Fprintln(out, "Zalogowano. Sesja zapisana.")
	return 0
}

func runLogout(deps Deps, out, errOut io.Writer) int {
	if deps.Store == nil {
		fmt.Fprintln(errOut, "Błąd: aplikacja nie ma skonfigurowanej sesji.")
		return 1
	}
	if err := deps.Store.Delete(); err != nil {
		fmt.Fprintln(errOut, "Błąd usuwania sesji:", err)
		return 1
	}
	fmt.Fprintln(out, "Wylogowano.")
	return 0
}

func runFrekwencja(ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("frekwencja", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	monthArg := flags.String("m", "", "")
	semesterArg := flags.String("semestr", "", "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			frekwencjaUsage(out)
			return 0
		}
		return fail(errOut, "nieprawidłowe opcje: "+err.Error(), frekwencjaUsage)
	}
	if flags.NArg() > 0 {
		return fail(errOut, "nieoczekiwany argument: "+flags.Arg(0), frekwencjaUsage)
	}
	if *monthArg != "" && *semesterArg != "" {
		return fail(errOut, "--m i --semestr wykluczają się.", frekwencjaUsage)
	}
	var month time.Month
	if *monthArg != "" {
		parsed, err := librus.ParseMonth(*monthArg)
		if err != nil {
			return fail(errOut, err.Error(), frekwencjaUsage)
		}
		month = parsed
	}
	var semester int
	if *semesterArg != "" {
		parsed, err := librus.ParseSemester(*semesterArg)
		if err != nil {
			return fail(errOut, err.Error(), frekwencjaUsage)
		}
		semester = parsed
	}

	if deps.Store == nil {
		fmt.Fprintln(errOut, "Błąd: aplikacja nie ma skonfigurowanej sesji.")
		return 1
	}
	state, err := deps.Store.Load()
	if errors.Is(err, session.ErrNoSession) || (err == nil && (state == nil || len(state.Cookies) == 0)) {
		fmt.Fprintln(errOut, "Nie jesteś zalogowany. Uruchom: librus login.")
		return 1
	}
	if err != nil {
		fmt.Fprintf(errOut, "Nie można odczytać sesji: %v\nUruchom: librus login.\n", err)
		return 1
	}
	if deps.NewClient == nil {
		fmt.Fprintln(errOut, "Błąd: aplikacja nie ma skonfigurowanego klienta.")
		return 1
	}

	client := deps.NewClient(state)
	fmt.Fprintln(errOut, "Pobieranie danych…")
	records, err := client.Attendances(ctx)
	if err != nil {
		return reportError(ctx, err, errOut)
	}

	scope := ""
	switch {
	case *monthArg != "":
		records = librus.FilterMonth(records, month)
		scope = librus.MonthNamePL(month)
	case *semesterArg != "":
		records = librus.FilterSemester(records, semester)
		scope = librus.SemesterLabel(semester)
	}
	if scope != "" && len(records) == 0 {
		fmt.Fprintf(out, "Brak wpisów: %s.\n", scope)
		return 0
	}

	report, err := librus.Collect(ctx, client, records, librus.DefaultDelay)
	if err != nil {
		return reportError(ctx, err, errOut)
	}

	if scope != "" {
		fmt.Fprintf(out, "Frekwencja — %s\n\n", scope)
	}
	color := false
	if file, ok := out.(*os.File); ok {
		color = render.ColorEnabled(file)
	}
	if err := render.Render(out, report, color); err != nil {
		fmt.Fprintln(errOut, "Błąd wyświetlania:", err)
		return 1
	}
	return 0
}

func runUninstall(ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	yes := flags.Bool("yes", false, "")
	flags.BoolVar(yes, "y", false, "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			uninstallUsage(out)
			return 0
		}
		return fail(errOut, "nieprawidłowe opcje: "+err.Error(), uninstallUsage)
	}
	if flags.NArg() > 0 {
		return fail(errOut, "nieoczekiwany argument: "+flags.Arg(0), uninstallUsage)
	}

	if !*yes {
		fmt.Fprint(out, "To usunie program librus i wszystkie jego dane (sesję). Kontynuować? [t/N] ")
		input := deps.Stdin
		if input == nil {
			input = os.Stdin
		}
		answer, _ := bufio.NewReader(input).ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "t", "tak", "y", "yes":
		default:
			fmt.Fprintln(out, "Anulowano.")
			return 0
		}
	}

	if deps.Uninstall == nil {
		fmt.Fprintln(errOut, "Błąd: aplikacja nie ma skonfigurowanego deinstalatora.")
		return 1
	}
	fmt.Fprintln(errOut, "Usuwanie programu i danych...")
	if err := deps.Uninstall(ctx, deps.Store); err != nil {
		if errors.Is(err, context.Canceled) {
			return 130
		}
		fmt.Fprintln(errOut, "Błąd:", err)
		return 1
	}
	fmt.Fprintln(out, "Uruchomiono deinstalator. Program i dane zostaną usunięte.")
	return 0
}

func reportError(ctx context.Context, err error, errOut io.Writer) int {
	if errors.Is(err, context.Canceled) {
		return 130
	}
	if errors.Is(err, librus.ErrUnauthorized) {
		fmt.Fprintln(errOut, "Sesja wygasła. Uruchom: librus login.")
		return 1
	}
	fmt.Fprintln(errOut, "Błąd pobierania danych:", err)
	return 1
}

func hasHelp(args []string) bool {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

func fail(w io.Writer, message string, usage func(io.Writer)) int {
	fmt.Fprintln(w, "Błąd:", message)
	if usage != nil {
		fmt.Fprintln(w)
		usage(w)
	}
	return 1
}

func usage(w io.Writer) {
	fmt.Fprint(w, `Użycie: librus <polecenie> [opcje]

Polecenia:
  login        Zaloguj się przez przeglądarkę i zapisz sesję
  logout       Usuń zapisaną sesję
  frekwencja   Pokaż frekwencję
  uninstall    Usuń program i wszystkie dane
  help         Pokaż tę pomoc

Opcje frekwencji:
  --m MIESIĄC      Tylko wybrany miesiąc (listopad, november, 11)
  --semestr N      Tylko wybrany semestr: 1 (wrzesień–styczeń), 2 (luty–czerwiec)

Globalne:
  --version    Pokaż wersję
  --help       Pokaż pomoc
`)
}

func uninstallUsage(w io.Writer) {
	fmt.Fprint(w, `Użycie: librus uninstall [--yes]

  --yes, -y    Nie pytaj o potwierdzenie.
`)
}

func frekwencjaUsage(w io.Writer) {
	fmt.Fprint(w, `Użycie: librus frekwencja [--m MIESIĄC | --semestr 1|2]

  --m MIESIĄC      Tylko wybrany miesiąc, np. listopad, pazdziernik, november, lis, 11.
  --semestr N      Tylko wybrany semestr: 1 (wrzesień–styczeń), 2 (luty–czerwiec).
  --m i --semestr wykluczają się.
`)
}

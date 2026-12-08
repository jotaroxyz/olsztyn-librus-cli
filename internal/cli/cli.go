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

// ExitInterrupted is the exit code of a cancelled command.
const ExitInterrupted = 130

// Deps keeps the command layer testable: main supplies the real dependencies,
// tests can supply fakes.
type Deps struct {
	Store                *session.Store
	Login                func(context.Context) (*session.State, error)
	LoginWithCredentials func(context.Context, *session.Credentials) (*session.State, error)
	NewClient            func(*session.State) *librus.Client
	Now                  func() time.Time
	Uninstall            func(context.Context, *session.Store) error
	Update               func(context.Context) (string, error)
	NotifyUpdate         func(context.Context, io.Writer)
	CheckInstallConflict func() (bool, error)
	ConvertInstallation  func(context.Context) error
	Stdin                io.Reader
	Stdout               io.Writer
	Stderr               io.Writer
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

	if len(args) > 0 && args[0] == "--convert" {
		return runConvert(ctx, deps, args[1:], out, errOut)
	}
	if deps.CheckInstallConflict != nil {
		conflict, err := deps.CheckInstallConflict()
		if err != nil {
			fmt.Fprintln(errOut, "Nie można sprawdzić wpisów PATH:", err)
			return 1
		}
		if conflict {
			fmt.Fprintln(errOut, "Wykryto starą i nową instalację librus-cli. Uruchom: librus --convert.")
			return 1
		}
	}

	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage(out)
		return 0
	}

	command, rest := args[0], args[1:]
	code := dispatch(ctx, command, rest, deps, out, errOut)
	if code != ExitInterrupted && command != "update" && command != "uninstall" && deps.NotifyUpdate != nil {
		deps.NotifyUpdate(ctx, errOut)
	}
	return code
}

func dispatch(ctx context.Context, command string, rest []string, deps Deps, out, errOut io.Writer) int {
	switch command {
	case "--version", "-version":
		fmt.Fprintf(out, "librus %s\n", version.Version)
		return 0
	case "login":
		return runLogin(ctx, deps, rest, out, errOut)
	case "logout":
		return runLogout(deps, rest, out, errOut)
	case "frekwencja":
		return runFrekwencja(ctx, deps, rest, out, errOut)
	case "grades", "timetable", "exams", "homework":
		return runSchool(ctx, command, deps, rest, out, errOut)
	case "update":
		return runUpdate(ctx, deps, rest, out, errOut)
	case "uninstall":
		return runUninstall(ctx, deps, rest, out, errOut)
	default:
		fmt.Fprintf(errOut, "Błąd: nieznane polecenie %q.\n\n", command)
		usage(errOut)
		return 1
	}
}

func runConvert(ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	if done, code := parseFlags(commandFlags("convert"), args, convertUsage, out, errOut); done {
		return code
	}
	if deps.ConvertInstallation == nil {
		return missingDependency(errOut, "konwersja instalacji")
	}
	if err := deps.ConvertInstallation(ctx); err != nil {
		if errors.Is(err, context.Canceled) {
			return ExitInterrupted
		}
		fmt.Fprintln(errOut, "Nie można usunąć starej instalacji:", err)
		return 1
	}
	fmt.Fprintln(out, "Usunięto ślady starej instalacji.")
	return 0
}

func runLogin(ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	if done, code := parseFlags(commandFlags("login"), args, loginUsage, out, errOut); done {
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
		fmt.Fprint(errOut, "Zapisać login i hasło, aby automatycznie logować się po wygaśnięciu sesji? [t/N] ")
		if rememberCredentials(ctx, input) {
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

func rememberCredentials(ctx context.Context, input io.Reader) bool {
	answer := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 256), 1024)
		yes := false
		if scanner.Scan() {
			value := strings.ToLower(strings.TrimSpace(scanner.Text()))
			yes = scanner.Err() == nil && (value == "t" || value == "tak")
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

func runLogout(deps Deps, args []string, out, errOut io.Writer) int {
	if done, code := parseFlags(commandFlags("logout"), args, logoutUsage, out, errOut); done {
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

func runFrekwencja(ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags("frekwencja")
	monthArg := flags.String("m", "", "")
	semesterArg := flags.String("semestr", "", "")
	if done, code := parseFlags(flags, args, frekwencjaUsage, out, errOut); done {
		return code
	}

	f, err := parseFilter(*monthArg, *semesterArg)
	if err != nil {
		return fail(errOut, err.Error(), frekwencjaUsage)
	}
	client, code := schoolClient(ctx, deps, errOut)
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
	var records []librus.Attendance
	if f.month != 0 && !year.IncludesMonth(f.month) {
		if err := ctx.Err(); err != nil {
			return reportError(errOut, err)
		}
	} else {
		records, err = client.Attendances(ctx)
		if err != nil {
			return reportError(errOut, err)
		}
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

	return reportRenderError(errOut, render.Render(out, report, f.scope, colorEnabled(out)))
}

func runUpdate(ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	if done, code := parseFlags(commandFlags("update"), args, updateUsage, out, errOut); done {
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

func runUninstall(ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags("uninstall")
	yes := flags.Bool("yes", false, "")
	flags.BoolVar(yes, "y", false, "")
	if done, code := parseFlags(flags, args, uninstallUsage, out, errOut); done {
		return code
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
	if state == nil || len(state.Cookies) == 0 {
		return nil, session.ErrNoSession
	}
	return state, nil
}

// reportSessionError turns a session error into one Polish line and an exit code.
func reportSessionError(errOut io.Writer, err error) int {
	switch {
	case errors.Is(err, session.ErrNoSession):
		fmt.Fprintln(errOut, "Nie jesteś zalogowany. Uruchom: librus login.")
	case errors.Is(err, session.ErrSessionCorrupt):
		fmt.Fprintln(errOut, "Nie można odszyfrować zapisanej sesji. Uruchom: librus login.")
	case errors.Is(err, session.ErrSessionVersion):
		fmt.Fprintln(errOut, "Zapisana sesja ma nieobsługiwany format. Uruchom: librus login.")
	default:
		fmt.Fprintf(errOut, "Nie można odczytać sesji: %v\nUruchom: librus login.\n", err)
	}
	return 1
}

// colorEnabled reports whether w is a terminal that should get ANSI colours.
func colorEnabled(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && render.ColorEnabled(file)
}

func reportError(errOut io.Writer, err error) int {
	switch {
	case errors.Is(err, context.Canceled):
		return ExitInterrupted
	case errors.Is(err, librus.ErrUnauthorized):
		fmt.Fprintln(errOut, "Sesja wygasła. Uruchom: librus login.")
	case errors.Is(err, librus.ErrGradingSystem):
		fmt.Fprintln(errOut, "Brak wiarygodnych ustawień oceniania potrzebnych do obliczenia średniej.")
	case errors.Is(err, librus.ErrNoAttendances):
		fmt.Fprintln(errOut, "Brak danych frekwencji. Uruchom: librus login.")
	case errors.Is(err, librus.ErrSchoolCalendar):
		fmt.Fprintln(errOut, "Brak poprawnego kalendarza roku szkolnego dla Twojej klasy.")
	default:
		fmt.Fprintln(errOut, "Błąd pobierania danych:", err)
	}
	return 1
}

// missingDependency reports a dependency that main.go failed to wire.
func missingDependency(errOut io.Writer, what string) int {
	fmt.Fprintf(errOut, "Błąd: brak konfiguracji: %s.\n", what)
	return 1
}

// commandFlags returns a FlagSet that reports errors through parseFlags.
func commandFlags(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags
}

// parseFlags handles --help and usage errors for one command. done reports
// that the caller should return code.
func parseFlags(flags *flag.FlagSet, args []string, usage func(io.Writer), out, errOut io.Writer) (done bool, code int) {
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			usage(out)
			return true, 0
		}
		return true, fail(errOut, "nieprawidłowe opcje: "+err.Error(), usage)
	}
	if flags.NArg() > 0 {
		return true, fail(errOut, "nieoczekiwany argument: "+flags.Arg(0), usage)
	}
	return false, 0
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
  grades       Pokaż oceny
  timetable    Pokaż plan tygodnia (z --tomorrow: jutro, z --d: wybrany zakres)
  exams        Pokaż nadchodzące sprawdziany i egzaminy
  homework     Pokaż zadania domowe według terminu oddania
  update       Pobierz i zainstaluj nowszą wersję
  uninstall    Usuń program i wszystkie dane
  help         Pokaż tę pomoc

Opcje frekwencji:
  --m MIESIĄC      Wybrany miesiąc roku szkolnego (listopad, november, 11)
  --semestr N      Semestr 1 lub 2 według kalendarza klasy

Globalne:
  --version    Pokaż wersję
  --convert    Usuń starą instalację i jej wpisy PATH
  --help       Pokaż pomoc
`)
}

func convertUsage(w io.Writer) {
	fmt.Fprintln(w, "Użycie: librus --convert")
}

func loginUsage(w io.Writer) {
	fmt.Fprintln(w, "Użycie: librus login")
}

func logoutUsage(w io.Writer) {
	fmt.Fprintln(w, "Użycie: librus logout")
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

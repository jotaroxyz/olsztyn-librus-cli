//go:build windows

package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"librus/internal/librus"
	"librus/internal/render"
	"librus/internal/session"
	"librus/internal/version"
)

const ExitInterrupted = 130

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
	Stdout, Stderr       io.Writer
}

type commandDescriptor struct {
	name                string
	aliases             []string
	summary             string
	global              bool
	beforeConflictCheck bool
	skipsUpdateNotice   bool
	handler             commandHandler
}

type commandHandler func(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int

type errorMessage struct {
	target error
	text   string
}

var commands []commandDescriptor

var sessionErrorMessages = []errorMessage{
	{session.ErrNoSession, "Nie jesteś zalogowany. Uruchom: librus login."},
	{session.ErrSessionCorrupt, "Nie można odszyfrować zapisanej sesji. Uruchom: librus login."},
	{session.ErrSessionVersion, "Zapisana sesja ma nieobsługiwany format. Uruchom: librus login."},
}

var fetchErrorMessages = []errorMessage{
	{librus.ErrUnauthorized, render.SessionExpired},
	{librus.ErrGradingSystem, "Brak wiarygodnych ustawień oceniania potrzebnych do obliczenia średniej."},
	{librus.ErrNoAttendances, "Brak danych frekwencji. Uruchom: librus login."},
	{librus.ErrSchoolCalendar, "Brak poprawnego kalendarza roku szkolnego dla Twojej klasy."},
}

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

func (d Deps) stdin() io.Reader { return cmp.Or[io.Reader](d.Stdin, os.Stdin) }

func Run(ctx context.Context, args []string, deps Deps) int {
	out := cmp.Or[io.Writer](deps.Stdout, os.Stdout)
	errOut := cmp.Or[io.Writer](deps.Stderr, os.Stderr)
	if len(args) > 0 {
		if cmd, ok := lookupCommand(args[0]); ok && cmd.beforeConflictCheck {
			return cmd.handler(cmd, ctx, deps, args[1:], out, errOut)
		}
	}
	if deps.CheckInstallConflict != nil {
		conflict, err := deps.CheckInstallConflict()
		if err != nil {
			return failErr(errOut, "Nie można sprawdzić wpisów PATH:", err)
		}
		if conflict {
			fmt.Fprintln(errOut, "Wykryto starą i nową instalację librus-cli. Uruchom: librus --convert.")
			return 1
		}
	}
	if len(args) == 0 {
		usage(out)
		return 0
	}
	cmd, known := lookupCommand(args[0])
	code := 1
	if known {
		code = cmd.handler(cmd, ctx, deps, args[1:], out, errOut)
	} else {
		fmt.Fprintf(errOut, "Błąd: nieznane polecenie %q.\n\n", args[0])
		usage(errOut)
	}
	if code != ExitInterrupted && !cmd.skipsUpdateNotice && deps.NotifyUpdate != nil {
		deps.NotifyUpdate(ctx, errOut)
	}
	return code
}

func (c commandDescriptor) usage(w io.Writer) { fmt.Fprint(w, usageTexts[c.name]) }

func init() {
	commands = []commandDescriptor{
		{name: "login", summary: "Zaloguj się przez przeglądarkę i zapisz sesję", handler: flagless(runLogin)},
		{name: "logout", summary: "Usuń zapisaną sesję", handler: flagless(runLogout)},
		{name: "frekwencja", summary: "Pokaż frekwencję", handler: runFrekwencja},
		{name: "grades", summary: "Pokaż oceny", handler: runGrades},
		{name: "timetable", summary: "Pokaż plan tygodnia (z --tomorrow: jutro, z --d: wybrany zakres)", handler: runTimetableCmd},
		{name: "exams", summary: "Pokaż nadchodzące sprawdziany i egzaminy", handler: flagless(runExams)},
		{name: "homework", summary: "Pokaż zadania domowe według terminu oddania", handler: flagless(runHomework)},
		{name: "update", summary: "Pobierz i zainstaluj nowszą wersję", skipsUpdateNotice: true, handler: flagless(runUpdate)},
		{name: "uninstall", summary: "Usuń program i wszystkie dane", skipsUpdateNotice: true, handler: runUninstall},
		{name: "help", summary: "Pokaż tę pomoc", skipsUpdateNotice: true, handler: runHelp},
		{name: "--version", aliases: []string{"-version"}, summary: "Pokaż wersję", global: true, handler: runVersion},
		{name: "--convert", summary: "Usuń starą instalację i jej wpisy PATH", global: true, beforeConflictCheck: true, skipsUpdateNotice: true, handler: flagless(runConvert)},
		{name: "--help", aliases: []string{"-h"}, summary: "Pokaż pomoc", global: true, skipsUpdateNotice: true, handler: runHelp},
	}
}

func lookupCommand(name string) (commandDescriptor, bool) {
	if i := slices.IndexFunc(commands, func(cmd commandDescriptor) bool { return cmd.name == name || slices.Contains(cmd.aliases, name) }); i >= 0 {
		return commands[i], true
	}
	return commandDescriptor{}, false
}

func flagless(handler commandHandler) commandHandler {
	return func(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
		if done, code := parseFlags(commandFlags(cmd.name), args, cmd.usage, out, errOut); done {
			return code
		}
		return handler(cmd, ctx, deps, nil, out, errOut)
	}
}

func runVersion(_ commandDescriptor, _ context.Context, _ Deps, _ []string, out, _ io.Writer) int {
	fmt.Fprintf(out, "librus %s\n", version.Version)
	return 0
}

func runHelp(_ commandDescriptor, _ context.Context, _ Deps, _ []string, out, _ io.Writer) int {
	usage(out)
	return 0
}

func runConvert(_ commandDescriptor, ctx context.Context, deps Deps, _ []string, out, errOut io.Writer) int {
	if deps.ConvertInstallation == nil {
		return missingDependency(errOut, "konwersja instalacji")
	} else if err := deps.ConvertInstallation(ctx); err != nil {
		if errors.Is(err, context.Canceled) {
			return ExitInterrupted
		}
		return failErr(errOut, "Nie można usunąć starej instalacji:", err)
	}
	fmt.Fprintln(out, "Usunięto ślady starej instalacji.")
	return 0
}

func commandFlags(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags
}

func parseFlags(flags *flag.FlagSet, args []string, usage func(io.Writer), out, errOut io.Writer) (done bool, code int) {
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			usage(out)
			return true, 0
		}
		return true, failUsage(errOut, "nieprawidłowe opcje: "+err.Error(), usage)
	} else if flags.NArg() > 0 {
		return true, failUsage(errOut, "nieoczekiwany argument: "+flags.Arg(0), usage)
	}
	return false, 0
}

func fail(w io.Writer, message string) int {
	fmt.Fprintln(w, "Błąd:", message)
	return 1
}

func failUsage(w io.Writer, message string, usage func(io.Writer)) int {
	fail(w, message)
	fmt.Fprintln(w)
	usage(w)
	return 1
}

func failErr(w io.Writer, prefix string, err error) int {
	fmt.Fprintln(w, prefix, err)
	return 1
}

func missingDependency(w io.Writer, what string) int { return fail(w, "brak konfiguracji: "+what+".") }

func reportMapped(errOut io.Writer, err error, messages []errorMessage, fallbackFormat string) int {
	for _, message := range messages {
		if errors.Is(err, message.target) {
			fmt.Fprintln(errOut, message.text)
			return 1
		}
	}
	fmt.Fprintf(errOut, fallbackFormat, err)
	return 1
}

func reportSessionError(errOut io.Writer, err error) int {
	return reportMapped(errOut, err, sessionErrorMessages, "Nie można odczytać sesji: %v\nUruchom: librus login.\n")
}

func reportError(errOut io.Writer, err error) int {
	if errors.Is(err, context.Canceled) {
		return ExitInterrupted
	}
	return reportMapped(errOut, err, fetchErrorMessages, "Błąd pobierania danych: %v\n")
}

func reportRenderError(errOut io.Writer, err error) int {
	if err != nil {
		return failErr(errOut, "Błąd wyświetlania:", err)
	}
	return 0
}

func confirm(ctx context.Context, input io.Reader, promptTo io.Writer, prompt string, accepted ...string) bool {
	fmt.Fprint(promptTo, prompt)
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

func noEntries(w io.Writer, s string) int {
	fmt.Fprintf(w, "Brak wpisów: %s.\n", s)
	return 0
}

func runLogin(_ commandDescriptor, ctx context.Context, deps Deps, _ []string, out, errOut io.Writer) int {
	if deps.Store == nil || deps.Login == nil {
		return missingDependency(errOut, "logowanie")
	}
	fmt.Fprintln(errOut, "Otwieram okno logowania... Zaloguj się, aplikacja wykryje sesję automatycznie.")
	state, err := deps.Login(ctx)
	if errors.Is(err, context.Canceled) {
		return ExitInterrupted
	} else if err != nil {
		return fail(errOut, fmt.Sprint(err))
	} else if state == nil {
		return fail(errOut, "nie udało się odczytać sesji.")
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
	} else if err := deps.Store.Save(state); err != nil {
		return failErr(errOut, "Błąd zapisu sesji:", err)
	}
	fmt.Fprintln(out, "Zalogowano. Sesja zapisana.")
	if !available {
		fmt.Fprintln(out, "Dane logowania niedostępne do zapamiętania. Zapisano tylko sesję.")
	}
	return 0
}

func runLogout(_ commandDescriptor, _ context.Context, deps Deps, _ []string, out, errOut io.Writer) int {
	if deps.Store == nil {
		return missingDependency(errOut, "sesja")
	} else if err := deps.Store.Delete(); err != nil {
		return failErr(errOut, "Błąd usuwania sesji:", err)
	}
	fmt.Fprintln(out, "Wylogowano.")
	return 0
}

func runFrekwencja(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags(cmd.name)
	monthArg, semesterArg := flags.String("m", "", ""), flags.String("semestr", "", "")
	month, semester, scope := time.Month(0), 0, ""
	var year *librus.SchoolYear
	if done, code := parseFlags(flags, args, cmd.usage, out, errOut); done {
		return code
	} else if *monthArg != "" && *semesterArg != "" {
		return failUsage(errOut, "--m i --semestr wykluczają się.", cmd.usage)
	} else if *monthArg != "" {
		if parsed, err := librus.ParseMonth(*monthArg); err != nil {
			return failUsage(errOut, err.Error(), cmd.usage)
		} else {
			month, scope = parsed, librus.MonthNamePL(parsed)
		}
	} else if *semesterArg != "" {
		if parsed, err := librus.ParseSemester(*semesterArg); err != nil {
			return failUsage(errOut, err.Error(), cmd.usage)
		} else {
			semester, scope = parsed, librus.SemesterLabel(parsed)
		}
	}
	client, code := authClient(ctx, deps, errOut)
	if code != 0 {
		return code
	} else if month != 0 || semester != 0 {
		var err error
		if year, err = client.SchoolYear(ctx); err != nil {
			return reportError(errOut, err)
		}
	}
	if month != 0 && !year.IncludesMonth(month) {
		if err := ctx.Err(); err != nil {
			return reportError(errOut, err)
		}
		return noEntries(out, scope)
	}
	records, err := client.Attendances(ctx)
	if err != nil {
		return reportError(errOut, err)
	} else if year != nil {
		if month != 0 {
			records = year.FilterMonth(records, month)
		} else {
			records = year.FilterSemester(records, semester)
		}
		if len(records) == 0 {
			return noEntries(out, scope)
		}
	}
	report, err := librus.Collect(ctx, client, records, librus.DefaultDelay)
	if err != nil {
		return reportError(errOut, err)
	}
	file, ok := out.(*os.File)
	return reportRenderError(errOut, render.Attendance(out, report, scope, ok && render.ColorEnabled(file)))
}

func runUpdate(_ commandDescriptor, ctx context.Context, deps Deps, _ []string, out, errOut io.Writer) int {
	if ctx.Err() != nil {
		return ExitInterrupted
	} else if deps.Update == nil {
		return missingDependency(errOut, "aktualizacja")
	}
	fmt.Fprintln(errOut, "Sprawdzanie i pobieranie aktualizacji…")
	url, err := deps.Update(ctx)
	if url != "" && err == nil {
		fmt.Fprintln(out, "Uruchomiono aktualizację. Instalator rozpocznie pracę po zakończeniu polecenia.")
	} else if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return ExitInterrupted
	} else if err != nil && url != "" {
		return fail(errOut, "nie udało się pobrać lub uruchomić instalatora. Pobierz i uruchom instalator ręcznie: "+url)
	} else if err != nil {
		return fail(errOut, "nie udało się odczytać poprawnych danych o najnowszym wydaniu z GitHuba.")
	} else {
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
	} else if !*yes && !confirm(context.Background(), deps.stdin(), out, "To usunie program librus i wszystkie jego dane (sesję). Kontynuować? [t/N] ", "t", "tak", "y", "yes") {
		fmt.Fprintln(out, "Anulowano.")
		return 0
	} else if deps.Uninstall == nil {
		return missingDependency(errOut, "deinstalator")
	}
	fmt.Fprintln(errOut, "Usuwanie programu i danych...")
	if err := deps.Uninstall(ctx, deps.Store); errors.Is(err, context.Canceled) {
		return ExitInterrupted
	} else if err != nil {
		return fail(errOut, fmt.Sprint(err))
	}
	fmt.Fprintln(out, "Uruchomiono deinstalator. Program i dane zostaną usunięte.")
	return 0
}

func runGrades(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags(cmd.name)
	average := flags.Bool("average", false, "")
	if done, code := parseFlags(flags, args, cmd.usage, out, errOut); done {
		return code
	}
	client, code := authClient(ctx, deps, errOut)
	if code != 0 {
		return code
	} else if *average {
		rows, err := client.Averages(ctx)
		return finishSchool(ctx, errOut, err, func() error { return render.Averages(out, rows) })
	}
	book, err := client.GradesBook(ctx)
	if err != nil || !render.Interactive(deps.stdin(), out) {
		return finishSchool(ctx, errOut, err, func() error { return render.Grades(out, book.Rows) })
	}
	averages, averageErr := client.AveragesFor(ctx, book)
	if errors.Is(averageErr, context.Canceled) {
		return ExitInterrupted
	} else if averageErr != nil {
		fmt.Fprint(errOut, "Średnie niedostępne. ")
		reportError(errOut, averageErr)
	}
	return finishSchool(ctx, errOut, nil, func() error {
		return render.GradesView(ctx, deps.stdin(), out, book.Rows, averages, averageErr == nil, func(ctx context.Context, id librus.FlexID) (librus.GradeDetails, error) {
			return client.GradeDetails(ctx, book, id)
		})
	})
}

func runTimetableCmd(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	flags := commandFlags(cmd.name)
	tomorrow, dateArg := flags.Bool("tomorrow", false, ""), flags.String("d", "", "")
	if done, code := parseFlags(flags, args, cmd.usage, out, errOut); done {
		return code
	}
	dateSpecified := false
	flags.Visit(func(f *flag.Flag) { dateSpecified = dateSpecified || f.Name == "d" })
	if dateSpecified && *tomorrow {
		return failUsage(errOut, "opcje --d i --tomorrow wykluczają się", cmd.usage)
	}
	var first, last time.Time
	warsaw, code := warsawLocation(errOut)
	if code != 0 {
		return code
	}
	if dateSpecified {
		var err error
		if first, last, err = parseTimetableDateRange(*dateArg, warsaw); err != nil {
			return failUsage(errOut, err.Error(), cmd.usage)
		}
	}
	var year *librus.SchoolYear
	client, code := authClient(ctx, deps, errOut)
	if code != 0 {
		return code
	}
	if dateSpecified {
		var err error
		if year, err = client.SchoolYear(ctx); err != nil {
			return reportError(errOut, err)
		}
	} else {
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
	load := func(ctx context.Context, from, to time.Time) ([]librus.PlanDay, error) {
		return loadTimetable(ctx, client, year, from, to, !dateSpecified && !*tomorrow)
	}
	days, err := load(ctx, first, last)
	return finishSchool(ctx, errOut, err, func() error { return render.TimetableView(ctx, deps.stdin(), out, days, load) })
}

func runExams(_ commandDescriptor, ctx context.Context, deps Deps, _ []string, out, errOut io.Writer) int {
	client, code := authClient(ctx, deps, errOut)
	if code != 0 {
		return code
	} else if deps.Now == nil {
		return missingDependency(errOut, "zegar")
	}
	warsaw, code := warsawLocation(errOut)
	if code != 0 {
		return code
	}
	items, err := client.Exams(ctx, deps.Now().In(warsaw))
	return finishSchool(ctx, errOut, err, func() error { return render.Exams(out, items) })
}

func runHomework(_ commandDescriptor, ctx context.Context, deps Deps, _ []string, out, errOut io.Writer) int {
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
	} else if err != nil {
		return reportError(errOut, err)
	}
	if err = writeReport(); ctx.Err() == context.Canceled {
		return ExitInterrupted
	}
	return reportRenderError(errOut, err)
}

func loadTimetable(ctx context.Context, client *librus.Client, year *librus.SchoolYear, first, last time.Time, weekly bool) (days []librus.PlanDay, err error) {
	if year != nil && (!year.IncludesDate(first) || !year.IncludesDate(last)) {
		return nil, errors.New("daty planu muszą mieścić się w roku szkolnym Twojej klasy")
	} else if weekly {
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
	} else if deps.Store == nil {
		return nil, missingDependency(errOut, "sesja")
	}
	state, err := deps.Store.Load()
	if err != nil {
		return nil, reportSessionError(errOut, err)
	} else if !state.Usable() {
		return nil, reportSessionError(errOut, session.ErrNoSession)
	} else if deps.NewClient == nil {
		return nil, missingDependency(errOut, "klient API")
	}
	credentials, remembered := state.Credentials, state.Credentials != nil && state.Credentials.Username != "" && state.Credentials.Password != ""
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
			current := saved
			fresh, err := deps.LoginWithCredentials(ctx, &current)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			} else if errors.Is(err, context.Canceled) {
				return nil, context.Canceled
			} else if err != nil || !fresh.Usable() {
				return nil, errors.New("nie udało się automatycznie zalogować; uruchom librus login")
			}
			replacement := *fresh
			replacement.Credentials = &saved
			if err := ctx.Err(); err != nil {
				return nil, err
			} else if err := deps.Store.Save(&replacement); err != nil {
				return nil, fmt.Errorf("nie można zapisać odnowionej sesji: %w", err)
			}
			return &replacement, nil
		}
	}
	fmt.Fprintln(errOut, "Pobieranie danych…")
	return client, 0
}

func warsawLocation(errOut io.Writer) (*time.Location, int) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		return nil, fail(errOut, "nie można wczytać strefy czasowej Europe/Warsaw: "+err.Error())
	}
	return warsaw, 0
}

func parseTimetableDateRange(value string, location *time.Location) (time.Time, time.Time, error) {
	value = strings.TrimSpace(value)
	if date, ok := parseTimetableDate(value, location); ok {
		return date, date, nil
	}
	for i := 0; i < len(value); i++ {
		if value[i] != '-' {
			continue
		}
		first, okFirst := parseTimetableDate(strings.TrimSpace(value[:i]), location)
		last, okLast := parseTimetableDate(strings.TrimSpace(value[i+1:]), location)
		if okFirst && okLast && !last.Before(first) && !last.After(first.AddDate(0, 0, 4)) {
			return first, last, nil
		}
	}
	return time.Time{}, time.Time{}, errors.New("nieprawidłowa data lub zakres (maksymalnie 5 dni)")
}

func parseTimetableDate(value string, location *time.Location) (time.Time, bool) {
	if len(value) == 10 && value[4] == '-' && value[7] == '-' {
		date, err := time.ParseInLocation("2006-01-02", value, location)
		return date, err == nil && date.Year() >= 1
	}
	i := strings.IndexAny(value, "/.-")
	if i < 0 {
		return time.Time{}, false
	}
	parts := strings.Split(value, value[i:i+1])
	if len(parts) != 3 || len(parts[0]) < 1 || len(parts[0]) > 2 || len(parts[1]) < 1 || len(parts[1]) > 2 || (len(parts[2]) != 2 && len(parts[2]) != 4) {
		return time.Time{}, false
	}
	a, aOK := decimal(parts[0])
	b, bOK := decimal(parts[1])
	year, yOK := decimal(parts[2])
	if !aOK || !bOK || !yOK {
		return time.Time{}, false
	}
	if len(parts[2]) == 2 {
		year += 2000
	}
	for _, md := range [2][2]int{{b, a}, {a, b}} {
		date := time.Date(year, time.Month(md[0]), md[1], 0, 0, 0, 0, location)
		if year > 0 && date.Year() == year && int(date.Month()) == md[0] && date.Day() == md[1] {
			return date, true
		}
	}
	return time.Time{}, false
}

func decimal(value string) (int, bool) {
	for i := range value {
		if value[i] < '0' || value[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(value)
	return n, err == nil
}

func usage(w io.Writer) {
	fmt.Fprint(w, "Użycie: librus <polecenie> [opcje]\n\nPolecenia:\n")
	listCommands(w, false)
	fmt.Fprint(w, "\nOpcje frekwencji:\n  --m MIESIĄC      Wybrany miesiąc roku szkolnego (listopad, november, 11)\n  --semestr N      Semestr 1 lub 2 według kalendarza klasy\n\nGlobalne:\n")
	listCommands(w, true)
}

func listCommands(w io.Writer, global bool) {
	for _, cmd := range commands {
		if cmd.global == global {
			fmt.Fprintf(w, "  %-13s%s\n", cmd.name, cmd.summary)
		}
	}
}

//go:build windows

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"librus/internal/librus"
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

	if len(args) > 0 {
		if cmd, ok := lookupCommand(args[0]); ok && cmd.beforeConflictCheck {
			return cmd.handler(cmd, ctx, deps, args[1:], out, errOut)
		}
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

	if len(args) == 0 {
		usage(out)
		return 0
	}
	if cmd, ok := lookupCommand(args[0]); ok && cmd.help {
		usage(out)
		return 0
	}

	command, rest := args[0], args[1:]
	cmd, _ := lookupCommand(command)
	code := dispatch(ctx, command, rest, deps, out, errOut)
	if code != ExitInterrupted && !cmd.skipsUpdateNotice && deps.NotifyUpdate != nil {
		deps.NotifyUpdate(ctx, errOut)
	}
	return code
}

// commandDescriptor describes one command; dispatch, the global usage
// list and the update-notice skip all read this table.
type commandDescriptor struct {
	name                string
	aliases             []string
	summary             string
	helpListing         bool
	global              bool
	help                bool
	beforeConflictCheck bool
	skipsUpdateNotice   bool
	handler             commandHandler
	usage               func(io.Writer)
}

type commandHandler func(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int

var commands []commandDescriptor

func init() {
	commands = []commandDescriptor{
		{name: "login", summary: "Zaloguj się przez przeglądarkę i zapisz sesję", helpListing: true, handler: runLogin, usage: loginUsage},
		{name: "logout", summary: "Usuń zapisaną sesję", helpListing: true, handler: runLogout, usage: logoutUsage},
		{name: "frekwencja", summary: "Pokaż frekwencję", helpListing: true, handler: runFrekwencja, usage: frekwencjaUsage},
		{name: "grades", summary: "Pokaż oceny", helpListing: true, handler: runGrades, usage: func(w io.Writer) { schoolUsage(w, "grades") }},
		{name: "timetable", summary: "Pokaż plan tygodnia (z --tomorrow: jutro, z --d: wybrany zakres)", helpListing: true, handler: runTimetableCmd, usage: func(w io.Writer) { schoolUsage(w, "timetable") }},
		{name: "exams", summary: "Pokaż nadchodzące sprawdziany i egzaminy", helpListing: true, handler: runExams, usage: func(w io.Writer) { schoolUsage(w, "exams") }},
		{name: "homework", summary: "Pokaż zadania domowe według terminu oddania", helpListing: true, handler: runHomework, usage: func(w io.Writer) { schoolUsage(w, "homework") }},
		{name: "update", summary: "Pobierz i zainstaluj nowszą wersję", helpListing: true, skipsUpdateNotice: true, handler: runUpdate, usage: updateUsage},
		{name: "uninstall", summary: "Usuń program i wszystkie dane", helpListing: true, skipsUpdateNotice: true, handler: runUninstall, usage: uninstallUsage},
		{name: "help", summary: "Pokaż tę pomoc", helpListing: true, help: true, skipsUpdateNotice: true, handler: runHelp, usage: usage},
		{name: "--version", aliases: []string{"-version"}, summary: "Pokaż wersję", helpListing: true, global: true, handler: runVersion},
		{name: "--convert", summary: "Usuń starą instalację i jej wpisy PATH", helpListing: true, global: true, beforeConflictCheck: true, skipsUpdateNotice: true, handler: runConvert, usage: convertUsage},
		{name: "--help", aliases: []string{"-h"}, summary: "Pokaż pomoc", helpListing: true, global: true, help: true, skipsUpdateNotice: true, handler: runHelp, usage: usage},
	}
}

// lookupCommand finds a descriptor by name or alias.
func lookupCommand(name string) (commandDescriptor, bool) {
	for _, cmd := range commands {
		if cmd.name == name {
			return cmd, true
		}
		for _, alias := range cmd.aliases {
			if alias == name {
				return cmd, true
			}
		}
	}
	return commandDescriptor{}, false
}

func dispatch(ctx context.Context, command string, rest []string, deps Deps, out, errOut io.Writer) int {
	cmd, ok := lookupCommand(command)
	if !ok {
		fmt.Fprintf(errOut, "Błąd: nieznane polecenie %q.\n\n", command)
		usage(errOut)
		return 1
	}
	return cmd.handler(cmd, ctx, deps, rest, out, errOut)
}

func runVersion(_ commandDescriptor, _ context.Context, _ Deps, _ []string, out, _ io.Writer) int {
	fmt.Fprintf(out, "librus %s\n", version.Version)
	return 0
}

func runHelp(_ commandDescriptor, _ context.Context, _ Deps, _ []string, out, _ io.Writer) int {
	usage(out)
	return 0
}

func runConvert(cmd commandDescriptor, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	if done, code := parseFlags(commandFlags(cmd.name), args, cmd.usage, out, errOut); done {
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

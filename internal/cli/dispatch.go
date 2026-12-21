//go:build windows

package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"librus/internal/librus"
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
	Stdout               io.Writer
	Stderr               io.Writer
}

func (d Deps) stdin() io.Reader {
	return cmp.Or[io.Reader](d.Stdin, os.Stdin)
}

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
	cmd, known := lookupCommand(args[0])
	if known && cmd.help {
		usage(out)
		return 0
	}
	code := dispatch(cmd, known, ctx, deps, args, out, errOut)
	if code != ExitInterrupted && !cmd.skipsUpdateNotice && deps.NotifyUpdate != nil {
		deps.NotifyUpdate(ctx, errOut)
	}
	return code
}

type commandDescriptor struct {
	name                string
	aliases             []string
	summary             string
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
		{name: "login", summary: "Zaloguj się przez przeglądarkę i zapisz sesję", handler: flagless(runLogin), usage: plainUsage("login")},
		{name: "logout", summary: "Usuń zapisaną sesję", handler: flagless(runLogout), usage: plainUsage("logout")},
		{name: "frekwencja", summary: "Pokaż frekwencję", handler: runFrekwencja, usage: frekwencjaUsage},
		{name: "grades", summary: "Pokaż oceny", handler: runGrades, usage: func(w io.Writer) { schoolUsage(w, "grades") }},
		{name: "timetable", summary: "Pokaż plan tygodnia (z --tomorrow: jutro, z --d: wybrany zakres)", handler: runTimetableCmd, usage: func(w io.Writer) { schoolUsage(w, "timetable") }},
		{name: "exams", summary: "Pokaż nadchodzące sprawdziany i egzaminy", handler: flagless(runExams), usage: func(w io.Writer) { schoolUsage(w, "exams") }},
		{name: "homework", summary: "Pokaż zadania domowe według terminu oddania", handler: flagless(runHomework), usage: func(w io.Writer) { schoolUsage(w, "homework") }},
		{name: "update", summary: "Pobierz i zainstaluj nowszą wersję", skipsUpdateNotice: true, handler: flagless(runUpdate), usage: updateUsage},
		{name: "uninstall", summary: "Usuń program i wszystkie dane", skipsUpdateNotice: true, handler: runUninstall, usage: uninstallUsage},
		{name: "help", summary: "Pokaż tę pomoc", help: true, skipsUpdateNotice: true, handler: runHelp, usage: usage},
		{name: "--version", aliases: []string{"-version"}, summary: "Pokaż wersję", global: true, handler: runVersion},
		{name: "--convert", summary: "Usuń starą instalację i jej wpisy PATH", global: true, beforeConflictCheck: true, skipsUpdateNotice: true, handler: flagless(runConvert), usage: plainUsage("--convert")},
		{name: "--help", aliases: []string{"-h"}, summary: "Pokaż pomoc", global: true, help: true, skipsUpdateNotice: true, handler: runHelp, usage: usage},
	}
}

func lookupCommand(name string) (commandDescriptor, bool) {
	for _, cmd := range commands {
		if cmd.name == name || slices.Contains(cmd.aliases, name) {
			return cmd, true
		}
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

func dispatch(cmd commandDescriptor, known bool, ctx context.Context, deps Deps, args []string, out, errOut io.Writer) int {
	if !known {
		fmt.Fprintf(errOut, "Błąd: nieznane polecenie %q.\n\n", args[0])
		usage(errOut)
		return 1
	}
	return cmd.handler(cmd, ctx, deps, args[1:], out, errOut)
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

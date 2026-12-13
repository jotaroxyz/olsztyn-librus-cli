//go:build windows

package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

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
